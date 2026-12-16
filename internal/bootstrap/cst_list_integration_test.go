//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// listCaller is a caller of a list read and of the read by ID it must follow.
type listCaller struct {
	name string
	ctx  context.Context
}

// sameSight fails unless the list shows each caller exactly the objects of universe its read by ID
// shows it: an ID get answers NOT_FOUND for is absent from the list, one it answers is in it. This
// is the rule of the list reads (S7-06): a list never shows a caller an object the read by ID would
// hide, and hides none it shows. A read by ID that refuses a caller in any other way fails the
// check: such an object would have to be listed restricted, as a cost snapshot is (sameReading).
func sameSight(t *testing.T, what string, callers []listCaller, universe []string, list func(context.Context) []string, get func(context.Context, string) error) {
	t.Helper()
	for _, c := range callers {
		listed := list(c.ctx)
		for _, id := range universe {
			answer := code(get(c.ctx, id))
			if answer != "OK" && answer != kernel.CodeNotFound {
				t.Errorf("%s %s for %s: the read by ID answers %s, neither the object nor NOT_FOUND", what, id, c.name, answer)
			}
			if in := slices.Contains(listed, id); in != (answer == "OK") {
				t.Errorf("%s %s for %s: in the list %v, the read by ID answers %s", what, id, c.name, in, answer)
			}
		}
		for _, id := range listed {
			if !slices.Contains(universe, id) {
				t.Errorf("%s: %s is listed %s, which the test does not know", what, c.name, id)
			}
		}
	}
}

// sameReading fails unless the list of cost snapshots gives each caller every snapshot of universe
// as cost_snapshot.get decides it: absent when get answers NOT_FOUND; in full, with what get shows,
// when get shows the snapshot; restricted when get answers PERMISSION_DENIED — then with nothing
// but what identifies it. Get refuses any other way: a failure.
func sameReading(t *testing.T, callers []listCaller, universe []string, list func(context.Context) cstapi.SnapshotPage,
	get func(context.Context, string) (cstapi.SnapshotView, error)) {
	t.Helper()
	for _, c := range callers {
		listed := map[string]cstapi.SnapshotSummary{}
		for _, e := range list(c.ctx).Snapshots {
			listed[e.SnapshotID] = e
		}
		for _, id := range universe {
			view, err := get(c.ctx, id)
			e, in := listed[id]
			switch answer := code(err); answer {
			case kernel.CodeNotFound:
				if in {
					t.Errorf("snapshot %s for %s: listed %+v, the read by ID answers NOT_FOUND", id, c.name, e)
				}
			case "OK":
				if !in || e.Restricted || e.ContextRevision == nil || e.RfqRowVersion == nil || e.CostBomRevision == nil {
					t.Errorf("snapshot %s for %s: the read by ID shows it, the list gives %+v (listed %v)", id, c.name, e, in)
					continue
				}
				if e.ScenarioID != view.ScenarioID || e.EvaluationID != view.EvaluationID || e.ContextID != view.Context.ContextID ||
					*e.ContextRevision != view.Context.Revision || e.RfqID != view.Rfq.RfqID || *e.RfqRowVersion != view.Rfq.RowVersion ||
					e.ResultHash != view.ResultHash || e.Currency != view.Currency || e.TotalMinor != view.TotalMinor ||
					e.SupersedesSnapshotID != view.SupersedesSnapshotID || e.SupersededBySnapshotID != view.SupersededBySnapshotID ||
					e.FrozenByID != view.FrozenBy.ID || !e.FrozenAt.Equal(view.FrozenAt) || e.OwnerActorID == "" {
					t.Errorf("snapshot %s for %s: the full entry %+v is not what the read by ID shows %+v", id, c.name, e, view)
				}
			case kernel.CodePermissionDenied:
				// Nothing but the identity: every other member is empty, the revisions nil.
				only := cstapi.SnapshotSummary{SnapshotID: id, ScenarioID: e.ScenarioID, Restricted: true, SupersedesSnapshotID: e.SupersedesSnapshotID,
					SupersededBySnapshotID: e.SupersededBySnapshotID, OwnerActorID: e.OwnerActorID, FrozenAt: e.FrozenAt}
				if !in || !reflect.DeepEqual(e, only) || e.ScenarioID == "" || e.OwnerActorID == "" || e.FrozenAt.IsZero() {
					t.Errorf("snapshot %s for %s: the read by ID answers PERMISSION_DENIED, the list gives %+v (listed %v)", id, c.name, e, in)
				}
			default:
				t.Errorf("snapshot %s for %s: the read by ID answers %s", id, c.name, answer)
			}
		}
		for id := range listed {
			if !slices.Contains(universe, id) {
				t.Errorf("%s is listed snapshot %s, which the test does not know", c.name, id)
			}
		}
	}
}

// costing_context.list, cost_scenario.list, cost_snapshot.list (the page read) and cost_bom.list
// (S7-06 read models, unit F): a page of what the caller sees, most recently changed first,
// narrowed by the customer RFQ, the costing context, the scenario, the style and the SKU. Each
// list shows a caller exactly what its read by ID does not hide; a scenario states the RFQ of its
// costing context only to a caller who sees that costing context; a snapshot is listed in full
// exactly when cost_snapshot.get shows it and restricted, with nothing but what identifies it,
// exactly when get answers PERMISSION_DENIED; a refused query is audited.
func TestCostingListsFollowTheReadByID(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	// The fixture: context.1 (active, rfq.1), scenario.1 frozen as q.snap, all owned by the author
	// (company scope, team trade). An apparel costing of rfq.apparel beside it, with its cost BOM.
	apparelRfq, apparel := q.freezeBasis("apparel", "120", "apparel")

	human := func(company, id string, ds authorization.DataScope, team string) context.Context {
		return q.provision(bootstrap.Grant{Scope: q.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: allPermissions, DataScope: ds, Team: team})
	}
	lead := q.author
	mate := human("company.A", "cst.mate", authorization.DataScopeTeam, "trade") // sees the author's team
	eve := human("company.A", "cst.eve", authorization.DataScopeCompany, "east") // owns what the east team sees
	ann := human("company.A", "cst.ann", authorization.DataScopeTeam, "east")    // sees eve's, not the author's
	solo := human("company.A", "cst.solo", "own", "west")
	outside := human("company.B", "cst.outside", authorization.DataScopeCompany, "")
	// A teammate who sees what the author's team owns and holds no evd.read: the sources every
	// evaluation rests on are not readable to it, an upstream input of a snapshot it sees.
	noSources := q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "cst.nosources"},
		Permissions: slices.DeleteFunc(slices.Clone(allPermissions), func(p string) bool { return p == "evd.read" }),
		DataScope:   authorization.DataScopeTeam, Team: "trade"})
	callers := []listCaller{{"the author", lead}, {"a teammate", mate}, {"the east owner", eve}, {"the east team", ann}, {"an own-scope actor", solo},
		{"another company", outside}, {"a teammate without evd.read", noSources}}

	// eve drafts a what-if costing context of rfq.1, and a scenario on the author's context.1 that
	// the reviewer evaluates and freezes: the snapshot is eve's, as its scenario is.
	whatIf := q.contextData()
	whatIf.Kind = cstapi.ContextWhatIf
	_, err := q.c.CST.SaveContext(eve, cstapi.SaveContext{IdempotencyKey: q.key(), ContextID: "context.eve", Data: whatIf})
	q.must(err)
	_, err = q.saveScenario(eve, "scenario.eve", 0, q.scenario("offer.1", "log.1"))
	q.must(err)
	evaluated, err := q.evaluate(q.reviewer, "scenario.eve", 1)
	q.must(err)
	east, err := q.freeze(q.reviewer, evaluated, 1)
	q.must(err)
	// solo keeps drafts that name nothing.
	_, err = q.c.CST.SaveContext(solo, cstapi.SaveContext{IdempotencyKey: q.key(), ContextID: "context.solo", Data: cstapi.ContextData{Kind: cstapi.ContextActual}})
	q.must(err)
	_, err = q.saveScenario(solo, "scenario.solo", 0, cstapi.ScenarioData{SelectionReason: "尚未选定"})
	q.must(err)
	bom := func(ctx context.Context, id string, d cstapi.CostBOMData) {
		t.Helper()
		d.BaseSizeCode = "M"
		d.Lines = []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingUniform,
			ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect}}
		_, err := q.c.CST.SaveCostBOM(ctx, cstapi.SaveCostBOM{IdempotencyKey: q.key(), BomID: id, Data: d})
		q.must(err)
	}
	bom(eve, "bom.eve", cstapi.CostBOMData{DocumentProfile: "generic", SkuID: "sku.1", SpecRevision: q.spec})
	bom(solo, "bom.solo", cstapi.CostBOMData{DocumentProfile: "apparel", ItemID: "item.st01"})

	// Costing contexts.
	contexts := func(q2 cstapi.ContextListQuery) func(context.Context) []string {
		return func(ctx context.Context) []string {
			t.Helper()
			p, err := q.c.CST.ListContexts(ctx, q2)
			q.must(err)
			ids := []string{}
			for _, r := range p.Contexts {
				ids = append(ids, r.ContextID)
			}
			return ids
		}
	}
	allContexts := contexts(cstapi.ContextListQuery{})
	sameSight(t, "costing context", callers, []string{"context.1", "context.apparel", "context.eve", "context.solo"}, allContexts,
		func(ctx context.Context, id string) error { _, err := q.c.CST.GetContext(ctx, id); return err })
	if got := allContexts(lead); !slices.Equal(got, []string{"context.solo", "context.eve", "context.apparel", "context.1"}) {
		t.Fatalf("company scope sees the costing contexts %v", got)
	}
	if got := allContexts(mate); !slices.Equal(got, []string{"context.apparel", "context.1"}) {
		t.Fatalf("the author's team sees the costing contexts %v", got)
	}
	if got := allContexts(ann); !slices.Equal(got, []string{"context.eve"}) {
		t.Fatalf("the east team sees the costing contexts %v", got)
	}
	if got := allContexts(solo); !slices.Equal(got, []string{"context.solo"}) {
		t.Fatalf("own scope sees the costing contexts %v", got)
	}
	if got := allContexts(outside); len(got) != 0 {
		t.Fatalf("another company sees the costing contexts %v", got)
	}
	if got := contexts(cstapi.ContextListQuery{RfqID: "rfq.1"})(lead); !slices.Equal(got, []string{"context.eve", "context.1"}) {
		t.Fatalf("costing contexts of rfq.1 %v", got)
	}
	if got := contexts(cstapi.ContextListQuery{RfqID: "rfq.1"})(mate); !slices.Equal(got, []string{"context.1"}) {
		t.Fatalf("costing contexts of rfq.1 the author's team sees %v", got)
	}
	if got := contexts(cstapi.ContextListQuery{Status: cstapi.StatusActive})(lead); !slices.Equal(got, []string{"context.apparel", "context.1"}) {
		t.Fatalf("active costing contexts %v", got)
	}
	if got := contexts(cstapi.ContextListQuery{Status: cstapi.StatusWorking, RfqID: "rfq.1"})(lead); !slices.Equal(got, []string{"context.eve"}) {
		t.Fatalf("working costing contexts of rfq.1 %v", got)
	}
	if got := contexts(cstapi.ContextListQuery{RfqID: "rfq.none"})(lead); len(got) != 0 {
		t.Fatalf("costing contexts of another RFQ %v", got)
	}
	page, err := q.c.CST.ListContexts(lead, cstapi.ContextListQuery{Limit: 3})
	q.must(err)
	rest, err := q.c.CST.ListContexts(lead, cstapi.ContextListQuery{Limit: 3, After: page.Next})
	q.must(err)
	if page.Next == "" || len(page.Contexts) != 3 || rest.Next != "" || len(rest.Contexts) != 1 {
		t.Fatalf("pages %+v then %+v", page, rest)
	}
	if c := rest.Contexts[0]; c.ContextID != "context.1" || c.RootVersion != 2 || c.LastRevision != 1 || c.Status != cstapi.StatusActive ||
		c.ActiveRevision != 1 || c.RfqID != "rfq.1" || c.ContextKind != cstapi.ContextActual || c.Lines != 1 || c.OwnerActorID != "editor" || c.UpdatedAt.IsZero() {
		t.Fatalf("verified costing context %+v", c)
	}
	if c := page.Contexts[0]; c.ContextID != "context.solo" || c.Status != cstapi.StatusWorking || c.ActiveRevision != 0 || c.RfqID != "" || c.Lines != 0 ||
		c.ContextKind != cstapi.ContextActual || c.OwnerActorID != "cst.solo" {
		t.Fatalf("empty draft %+v", c)
	}
	// A revision of the active context: the list shows the working revision and still names the one in force.
	_, err = q.c.CST.ReviseContext(lead, cstapi.ReviseContext{IdempotencyKey: q.key(), ContextID: "context.1", ExpectedVersion: 2, BaseRevision: 1, Reason: "数量有变"})
	q.must(err)
	page, err = q.c.CST.ListContexts(lead, cstapi.ContextListQuery{Limit: 1})
	q.must(err)
	if c := page.Contexts[0]; c.ContextID != "context.1" || c.Status != cstapi.StatusWorking || c.LastRevision != 2 || c.ActiveRevision != 1 || c.RfqID != "rfq.1" {
		t.Fatalf("revised costing context %+v", c)
	}

	// Cost scenarios.
	scenarios := func(q2 cstapi.ScenarioListQuery) func(context.Context) []string {
		return func(ctx context.Context) []string {
			t.Helper()
			p, err := q.c.CST.ListScenarios(ctx, q2)
			q.must(err)
			ids := []string{}
			for _, r := range p.Scenarios {
				ids = append(ids, r.ScenarioID)
			}
			return ids
		}
	}
	allScenarios := scenarios(cstapi.ScenarioListQuery{})
	sameSight(t, "cost scenario", callers, []string{"scenario.1", "scenario.apparel", "scenario.eve", "scenario.solo"}, allScenarios,
		func(ctx context.Context, id string) error { _, err := q.c.CST.GetScenario(ctx, id); return err })
	if got := allScenarios(lead); !slices.Equal(got, []string{"scenario.solo", "scenario.eve", "scenario.apparel", "scenario.1"}) {
		t.Fatalf("company scope sees the scenarios %v", got)
	}
	if got := allScenarios(mate); !slices.Equal(got, []string{"scenario.apparel", "scenario.1"}) {
		t.Fatalf("the author's team sees the scenarios %v", got)
	}
	if got := allScenarios(outside); len(got) != 0 {
		t.Fatalf("another company sees the scenarios %v", got)
	}
	if got := scenarios(cstapi.ScenarioListQuery{ContextID: "context.1"})(lead); !slices.Equal(got, []string{"scenario.eve", "scenario.1"}) {
		t.Fatalf("scenarios of context.1 %v", got)
	}
	if got := scenarios(cstapi.ScenarioListQuery{RfqID: "rfq.1"})(lead); !slices.Equal(got, []string{"scenario.eve", "scenario.1"}) {
		t.Fatalf("scenarios of rfq.1 %v", got)
	}
	if got := scenarios(cstapi.ScenarioListQuery{RfqID: "rfq.apparel", Status: cstapi.ScenarioFrozen})(lead); !slices.Equal(got, []string{"scenario.apparel"}) {
		t.Fatalf("frozen scenarios of rfq.apparel %v", got)
	}
	if got := scenarios(cstapi.ScenarioListQuery{Status: cstapi.ScenarioDraft})(lead); !slices.Equal(got, []string{"scenario.solo"}) {
		t.Fatalf("draft scenarios %v", got)
	}
	// The east team sees eve's scenario and not the author's costing context it names: the scenario
	// says which costing context it names (cost_scenario.get shows that), and not that context's RFQ.
	_, err = q.c.CST.GetContext(ann, "context.1")
	q.want(err, kernel.CodeNotFound)
	if got := scenarios(cstapi.ScenarioListQuery{RfqID: "rfq.1"})(ann); len(got) != 0 {
		t.Fatalf("the RFQ of a costing context the caller does not see narrows to %v", got)
	}
	if got := scenarios(cstapi.ScenarioListQuery{ContextID: "context.1"})(ann); !slices.Equal(got, []string{"scenario.eve"}) {
		t.Fatalf("the east team's scenarios of context.1 %v", got)
	}
	seenByAnn, err := q.c.CST.ListScenarios(ann, cstapi.ScenarioListQuery{})
	q.must(err)
	if s := seenByAnn.Scenarios[0]; s.ContextID != "context.1" || s.ContextRevision != 1 || s.RfqID != "" || s.SnapshotID != east.SnapshotID {
		t.Fatalf("eve's scenario as the east team sees it %+v", s)
	}
	head, err := q.c.CST.ListScenarios(lead, cstapi.ScenarioListQuery{Limit: 1})
	q.must(err)
	sp, err := q.c.CST.ListScenarios(lead, cstapi.ScenarioListQuery{Limit: 2, After: head.Next})
	q.must(err)
	if head.Next == "" || len(sp.Scenarios) != 2 || sp.Next == "" {
		t.Fatalf("pages of scenarios %+v then %+v", head, sp)
	}
	if s := sp.Scenarios[0]; s.ScenarioID != "scenario.eve" || s.Status != cstapi.ScenarioFrozen || s.RootVersion != 2 || s.ContextID != "context.1" ||
		s.ContextRevision != 1 || s.RfqID != "rfq.1" || s.LastEvaluation != 1 || s.SourcingMode != "" || s.CostBomID != "" || s.CostBomRevision != 0 ||
		s.SnapshotID != east.SnapshotID || s.OwnerActorID != "cst.eve" || s.UpdatedAt.IsZero() {
		t.Fatalf("eve's scenario %+v", s)
	}
	if s := sp.Scenarios[1]; s.ScenarioID != "scenario.apparel" || s.RfqID != "rfq.apparel" || s.SourcingMode != cstapi.SourcingFullPackage ||
		s.CostBomID != "bom.apparel" || s.CostBomRevision != 1 || s.SnapshotID != apparel.SnapshotID || s.OwnerActorID != "editor" {
		t.Fatalf("the apparel scenario %+v", s)
	}

	// Cost snapshots: most recently frozen first.
	snapshots := func(q2 cstapi.SnapshotListQuery) func(context.Context) []string {
		return func(ctx context.Context) []string {
			t.Helper()
			p, err := q.c.CST.ListSnapshots(ctx, q2)
			q.must(err)
			ids := []string{}
			for _, r := range p.Snapshots {
				ids = append(ids, r.SnapshotID)
			}
			return ids
		}
	}
	allSnapshots := snapshots(cstapi.SnapshotListQuery{})
	listedTo := func(ctx context.Context) cstapi.SnapshotPage {
		t.Helper()
		p, err := q.c.CST.ListSnapshots(ctx, cstapi.SnapshotListQuery{})
		q.must(err)
		return p
	}
	sameReading(t, callers, []string{q.snap.SnapshotID, apparel.SnapshotID, east.SnapshotID}, listedTo, q.c.CST.GetSnapshot)
	if got := allSnapshots(lead); !slices.Equal(got, []string{east.SnapshotID, apparel.SnapshotID, q.snap.SnapshotID}) {
		t.Fatalf("company scope sees the snapshots %v", got)
	}
	if got := allSnapshots(mate); !slices.Equal(got, []string{apparel.SnapshotID, q.snap.SnapshotID}) {
		t.Fatalf("the author's team sees the snapshots %v", got)
	}
	if got := allSnapshots(ann); !slices.Equal(got, []string{east.SnapshotID}) {
		t.Fatalf("the east team sees the snapshots %v", got)
	}
	for _, c := range []listCaller{{"an own-scope actor", solo}, {"another company", outside}} {
		if got := allSnapshots(c.ctx); len(got) != 0 {
			t.Fatalf("%s sees the snapshots %v", c.name, got)
		}
	}
	// The two ways cost_snapshot.get refuses a snapshot it does not hide, and the list restricts.
	// The east team sees eve's snapshot and not the author's costing context it was computed from
	// (an input CST owns): the entry says the snapshot exists and whose it is, and not what it
	// costs, which RFQ it costs or what it was computed from; the RFQ does not find it either.
	_, err = q.c.CST.GetSnapshot(ann, east.SnapshotID)
	q.want(err, kernel.CodePermissionDenied)
	eastView, err := q.c.CST.GetSnapshot(lead, east.SnapshotID)
	q.must(err)
	if got := listedTo(ann).Snapshots; len(got) != 1 || !reflect.DeepEqual(got[0], cstapi.SnapshotSummary{SnapshotID: east.SnapshotID, ScenarioID: "scenario.eve",
		Restricted: true, OwnerActorID: "cst.eve", FrozenAt: got[0].FrozenAt}) || !got[0].FrozenAt.Equal(eastView.FrozenAt) {
		t.Fatalf("eve's snapshot as the east team is listed it: %+v", got)
	}
	if got := snapshots(cstapi.SnapshotListQuery{RfqID: "rfq.1"})(ann); len(got) != 0 {
		t.Fatalf("the RFQ of a costing context the caller does not see finds the snapshots %v", got)
	}
	if got := snapshots(cstapi.SnapshotListQuery{ScenarioID: "scenario.eve"})(ann); !slices.Equal(got, []string{east.SnapshotID}) {
		t.Fatalf("the east team's snapshot of scenario.eve %v", got)
	}
	// The teammate without evd.read sees the author's snapshots and their costing contexts, and
	// reads none of the sources they rest on (an input another context owns): restricted, both.
	_, err = q.c.CST.GetSnapshot(noSources, q.snap.SnapshotID)
	q.want(err, kernel.CodePermissionDenied)
	_, err = q.c.CST.GetContext(noSources, "context.1")
	q.must(err)
	for _, e := range listedTo(noSources).Snapshots {
		if !e.Restricted || e.TotalMinor != "" || e.Currency != "" || e.ResultHash != "" || e.RfqID != "" || e.ContextID != "" || e.OwnerActorID != "editor" {
			t.Fatalf("a snapshot whose sources the caller does not read is listed %+v", e)
		}
	}
	if got := allSnapshots(noSources); !slices.Equal(got, []string{apparel.SnapshotID, q.snap.SnapshotID}) {
		t.Fatalf("the teammate without evd.read is listed the snapshots %v", got)
	}
	// The same page and the same cursor, whoever may read the entries.
	cut, err := q.c.CST.ListSnapshots(noSources, cstapi.SnapshotListQuery{Limit: 1})
	q.must(err)
	next, err := q.c.CST.ListSnapshots(noSources, cstapi.SnapshotListQuery{Limit: 1, After: cut.Next})
	q.must(err)
	if cut.Next == "" || next.Next != "" || len(next.Snapshots) != 1 || next.Snapshots[0].SnapshotID != q.snap.SnapshotID || !next.Snapshots[0].Restricted {
		t.Fatalf("pages of restricted snapshots %+v then %+v", cut, next)
	}
	// A restricted entry does not state the snapshot's RFQ, so the RFQ finds no snapshot the caller
	// may not read (review of the list reads, 2026-12-16: listing it for rfq_id told the caller its
	// RFQ): the teammate without evd.read is answered alike for the RFQ the restricted snapshot
	// costs, for another RFQ and for none — an empty page without a cursor, whatever the limit. Its
	// scenario, which the restricted entry states, still finds it.
	for _, rfq := range []string{"rfq.1", "rfq.apparel", "rfq.none"} {
		for _, limit := range []int{0, 1} {
			if p, err := q.c.CST.ListSnapshots(noSources, cstapi.SnapshotListQuery{RfqID: rfq, Limit: limit}); err != nil || len(p.Snapshots) != 0 || p.Next != "" {
				t.Fatalf("rfq_id=%s limit=%d for the teammate without evd.read: %+v %v", rfq, limit, p, err)
			}
		}
	}
	if p, err := q.c.CST.ListSnapshots(noSources, cstapi.SnapshotListQuery{ScenarioID: "scenario.1"}); err != nil || len(p.Snapshots) != 1 ||
		p.Snapshots[0].SnapshotID != q.snap.SnapshotID || !p.Snapshots[0].Restricted {
		t.Fatalf("scenario.1 for the teammate without evd.read: %+v %v", p, err)
	}
	// A page of an RFQ is filled past the snapshots left out, and paged to its end.
	if p, err := q.c.CST.ListSnapshots(lead, cstapi.SnapshotListQuery{RfqID: "rfq.1", Limit: 1}); err != nil || len(p.Snapshots) != 1 ||
		p.Snapshots[0].SnapshotID != east.SnapshotID || p.Snapshots[0].Restricted || p.Next == "" {
		t.Fatalf("the first snapshot of rfq.1: %+v %v", p, err)
	} else if p, err = q.c.CST.ListSnapshots(lead, cstapi.SnapshotListQuery{RfqID: "rfq.1", Limit: 1, After: p.Next}); err != nil ||
		len(p.Snapshots) != 1 || p.Snapshots[0].SnapshotID != q.snap.SnapshotID || p.Next != "" {
		t.Fatalf("the second snapshot of rfq.1: %+v %v", p, err)
	}
	if got := snapshots(cstapi.SnapshotListQuery{RfqID: "rfq.1"})(lead); !slices.Equal(got, []string{east.SnapshotID, q.snap.SnapshotID}) {
		t.Fatalf("snapshots of rfq.1 %v", got)
	}
	if got := snapshots(cstapi.SnapshotListQuery{RfqID: "rfq.1"})(mate); !slices.Equal(got, []string{q.snap.SnapshotID}) {
		t.Fatalf("snapshots of rfq.1 the author's team sees %v", got)
	}
	if got := snapshots(cstapi.SnapshotListQuery{ScenarioID: "scenario.apparel"})(lead); !slices.Equal(got, []string{apparel.SnapshotID}) {
		t.Fatalf("the snapshot of scenario.apparel %v", got)
	}
	if got := snapshots(cstapi.SnapshotListQuery{RfqID: "rfq.apparel", ScenarioID: "scenario.1"})(lead); len(got) != 0 {
		t.Fatalf("a scenario of another RFQ %v", got)
	}
	first, err := q.c.CST.ListSnapshots(lead, cstapi.SnapshotListQuery{Limit: 1})
	q.must(err)
	second, err := q.c.CST.ListSnapshots(lead, cstapi.SnapshotListQuery{Limit: 1, After: first.Next})
	q.must(err)
	last, err := q.c.CST.ListSnapshots(lead, cstapi.SnapshotListQuery{Limit: 1, After: second.Next})
	q.must(err)
	if first.Next == "" || second.Next == "" || last.Next != "" || len(last.Snapshots) != 1 || last.Snapshots[0].SnapshotID != q.snap.SnapshotID {
		t.Fatalf("snapshot pages %+v, %+v, %+v", first, second, last)
	}
	view, err := q.c.CST.GetSnapshot(lead, apparel.SnapshotID)
	q.must(err)
	if s := second.Snapshots[0]; s.SnapshotID != apparel.SnapshotID || s.ScenarioID != "scenario.apparel" || s.EvaluationID != view.EvaluationID ||
		s.Restricted || s.ContextID != "context.apparel" || *s.ContextRevision != 1 || s.RfqID != "rfq.apparel" || *s.RfqRowVersion != apparelRfq ||
		s.ResultHash != apparel.ResultHash || s.Currency != "USD" || s.TotalMinor != "66000" || s.TotalMinor != view.TotalMinor || s.Currency != view.Currency ||
		s.SourcingMode != cstapi.SourcingFullPackage || s.CostBomID != "bom.apparel" || *s.CostBomRevision != 1 ||
		s.SupersedesSnapshotID != "" || s.SupersededBySnapshotID != "" || s.FrozenByID != "reviewer" || s.OwnerActorID != "editor" || !s.FrozenAt.Equal(view.FrozenAt) {
		t.Fatalf("the apparel snapshot %+v, read by ID %+v", s, view)
	}
	if s := last.Snapshots[0]; s.Restricted || s.SourcingMode != "" || s.CostBomID != "" || *s.CostBomRevision != 0 || s.RfqID != "rfq.1" ||
		*s.RfqRowVersion != q.rfqVersion || s.ResultHash != q.snap.ResultHash {
		t.Fatalf("the generic snapshot %+v", s)
	}
	// A snapshot that supersedes another: both entries say so.
	again, err := q.evaluated(q.scenario("offer.1", "log.1"))
	q.must(err)
	cmd := q.freezeCmd(again, 1)
	cmd.SupersedesSnapshotID = q.snap.SnapshotID
	successor, err := q.c.CST.FreezeSnapshot(q.reviewer, cmd)
	q.must(err)
	of1, err := q.c.CST.ListSnapshots(lead, cstapi.SnapshotListQuery{RfqID: "rfq.1"})
	q.must(err)
	if n := len(of1.Snapshots); n != 3 || of1.Snapshots[0].SnapshotID != successor.SnapshotID || of1.Snapshots[0].SupersedesSnapshotID != q.snap.SnapshotID ||
		of1.Snapshots[n-1].SnapshotID != q.snap.SnapshotID || of1.Snapshots[n-1].SupersededBySnapshotID != successor.SnapshotID {
		t.Fatalf("superseded snapshot %+v", of1)
	}
	// And one that supersedes eve's: the east team's restricted entry names its successor, as the
	// read by ID of a snapshot names a successor its reader may not see.
	over, err := q.evaluated(q.scenario("offer.1", "log.1"))
	q.must(err)
	cmd = q.freezeCmd(over, 1)
	cmd.SupersedesSnapshotID = east.SnapshotID
	eastSuccessor, err := q.c.CST.FreezeSnapshot(q.reviewer, cmd)
	q.must(err)
	if got := listedTo(ann).Snapshots; len(got) != 1 || !got[0].Restricted || got[0].SupersededBySnapshotID != eastSuccessor.SnapshotID || got[0].TotalMinor != "" {
		t.Fatalf("eve's superseded snapshot as the east team is listed it: %+v", got)
	}
	sameReading(t, callers, []string{q.snap.SnapshotID, apparel.SnapshotID, east.SnapshotID, successor.SnapshotID, eastSuccessor.SnapshotID}, listedTo,
		q.c.CST.GetSnapshot)

	// Cost BOMs.
	boms := func(q2 cstapi.CostBOMListQuery) func(context.Context) []string {
		return func(ctx context.Context) []string {
			t.Helper()
			p, err := q.c.CST.ListCostBOMs(ctx, q2)
			q.must(err)
			ids := []string{}
			for _, r := range p.CostBoms {
				ids = append(ids, r.BomID)
			}
			return ids
		}
	}
	allBOMs := boms(cstapi.CostBOMListQuery{})
	sameSight(t, "cost BOM", callers, []string{"bom.apparel", "bom.eve", "bom.solo"}, allBOMs,
		func(ctx context.Context, id string) error { _, err := q.c.CST.GetCostBOM(ctx, id); return err })
	if got := allBOMs(lead); !slices.Equal(got, []string{"bom.solo", "bom.eve", "bom.apparel"}) {
		t.Fatalf("company scope sees the cost BOMs %v", got)
	}
	if got := allBOMs(mate); !slices.Equal(got, []string{"bom.apparel"}) {
		t.Fatalf("the author's team sees the cost BOMs %v", got)
	}
	if got := allBOMs(ann); !slices.Equal(got, []string{"bom.eve"}) {
		t.Fatalf("the east team sees the cost BOMs %v", got)
	}
	if got := allBOMs(outside); len(got) != 0 {
		t.Fatalf("another company sees the cost BOMs %v", got)
	}
	for _, c := range []struct {
		q    cstapi.CostBOMListQuery
		want []string
	}{
		{cstapi.CostBOMListQuery{Status: "verified"}, []string{"bom.apparel"}},
		{cstapi.CostBOMListQuery{Status: "draft"}, []string{"bom.solo", "bom.eve"}},
		{cstapi.CostBOMListQuery{ItemID: "item.st01"}, []string{"bom.solo", "bom.apparel"}},
		{cstapi.CostBOMListQuery{ItemID: "item.st01", Status: "verified"}, []string{"bom.apparel"}},
		{cstapi.CostBOMListQuery{SkuID: "sku.1"}, []string{"bom.eve"}},
		{cstapi.CostBOMListQuery{DocumentProfile: "generic"}, []string{"bom.eve"}},
		{cstapi.CostBOMListQuery{DocumentProfile: "apparel"}, []string{"bom.solo", "bom.apparel"}},
		{cstapi.CostBOMListQuery{Search: "M.APP"}, []string{"bom.apparel"}},
		{cstapi.CostBOMListQuery{Search: "%"}, []string{}},
		{cstapi.CostBOMListQuery{ItemID: "item.none"}, []string{}},
	} {
		if got := boms(c.q)(lead); !slices.Equal(got, c.want) {
			t.Fatalf("cost BOMs %+v: %v, want %v", c.q, got, c.want)
		}
	}
	bp, err := q.c.CST.ListCostBOMs(lead, cstapi.CostBOMListQuery{Limit: 2})
	q.must(err)
	br, err := q.c.CST.ListCostBOMs(lead, cstapi.CostBOMListQuery{Limit: 2, After: bp.Next})
	q.must(err)
	if bp.Next == "" || br.Next != "" || len(br.CostBoms) != 1 {
		t.Fatalf("cost BOM pages %+v then %+v", bp, br)
	}
	if b := br.CostBoms[0]; b.BomID != "bom.apparel" || b.Status != "verified" || b.DocumentProfile != "apparel" || b.BaseSizeCode != "M" ||
		b.ItemID != "item.st01" || b.SkuID != "" || b.SpecRevision != 0 || b.RootVersion != 2 || b.ActiveRevision != 1 || b.LastRevision != 1 ||
		b.OwnerActorID != "editor" || b.UpdatedAt.IsZero() {
		t.Fatalf("the verified cost BOM %+v", b)
	}
	if b := bp.CostBoms[1]; b.BomID != "bom.eve" || b.Status != "draft" || b.SkuID != "sku.1" || b.SpecRevision != q.spec || b.ItemID != "" ||
		b.ActiveRevision != 0 || b.OwnerActorID != "cst.eve" {
		t.Fatalf("a draft cost BOM of a SKU %+v", b)
	}

	// Refusals.
	for _, bad := range []cstapi.ContextListQuery{{Status: "frozen"}, {RfqID: "has space"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}} {
		_, err = q.c.CST.ListContexts(lead, bad)
		q.want(err, kernel.CodeSchemaInvalid)
	}
	for _, bad := range []cstapi.ScenarioListQuery{{Status: cstapi.StatusActive}, {ContextID: "a b"}, {RfqID: "a b"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}} {
		_, err = q.c.CST.ListScenarios(lead, bad)
		q.want(err, kernel.CodeSchemaInvalid)
	}
	for _, bad := range []cstapi.SnapshotListQuery{{RfqID: "a b"}, {ScenarioID: "a b"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}} {
		_, err = q.c.CST.ListSnapshots(lead, bad)
		q.want(err, kernel.CodeSchemaInvalid)
	}
	for _, bad := range []cstapi.CostBOMListQuery{{Status: "active"}, {ItemID: "a b"}, {SkuID: "a b"}, {DocumentProfile: "footwear"}, {Search: " "},
		{After: "x"}, {Limit: kernel.MaxListPage + 1}} {
		_, err = q.c.CST.ListCostBOMs(lead, bad)
		q.want(err, kernel.CodeSchemaInvalid)
	}
	none := q.actor("cst.none")
	_, err = q.c.CST.ListContexts(none, cstapi.ContextListQuery{})
	q.want(err, kernel.CodePermissionDenied)
	_, err = q.c.CST.ListScenarios(none, cstapi.ScenarioListQuery{})
	q.want(err, kernel.CodePermissionDenied)
	_, err = q.c.CST.ListSnapshots(none, cstapi.SnapshotListQuery{})
	q.want(err, kernel.CodePermissionDenied)
	_, err = q.c.CST.ListCostBOMs(none, cstapi.CostBOMListQuery{})
	q.want(err, kernel.CodePermissionDenied)
	trail, err := q.c.CST.Audit(lead)
	q.must(err)
	refused, read := map[string]int{}, map[string]int{}
	for _, e := range trail {
		switch {
		case e.Code == kernel.CodeSchemaInvalid:
			refused[e.Command]++
		case e.Outcome == "read":
			read[e.Command]++
		}
	}
	for command, n := range map[string]int{"costing_context.list": 5, "cost_scenario.list": 5, "cost_snapshot.list": 4, "cost_bom.list": 7} {
		if refused[command] != n || read[command] == 0 {
			t.Errorf("%s: %d refused queries and %d reads in the audit trail, want %d refused", command, refused[command], read[command], n)
		}
	}
}

// otherCallers are the callers a list's visibility is checked for besides the people of a test (S7-12
// follow-up review): an AI actor of the east team, a system actor with the company's sight, and an
// actor of company.A in another tenant, each holding permissions. Their IDs start with prefix.
//
// A team-scope actor without a team is not among them because it cannot exist: its grant is refused
// (SetDataScope, and the constraint actor_grant_team_scope), as otherCallers checks.
func otherCallers(w *world, prefix string, permissions []string) []listCaller {
	w.t.Helper()
	if _, err := w.platform.Provision(context.Background(), bootstrap.Grant{Scope: w.scope("company.A"),
		Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: prefix + ".teamless"}, Permissions: permissions, DataScope: authorization.DataScopeTeam}); !errors.Is(err, authorization.ErrInvalidPolicy) {
		w.t.Fatalf("a team-scope grant without a team: %v", err)
	}
	foreign, err := kernel.NewScope(pgtest.UniqueID(w.t, "tn."), "company.A")
	w.must(err)
	grant := func(scope kernel.Scope, kind kernel.ActorKind, id string, ds authorization.DataScope, team string) context.Context {
		return w.provision(bootstrap.Grant{Scope: scope, Actor: kernel.ActorRef{Kind: kind, ID: prefix + id}, Permissions: permissions,
			DataScope: ds, Team: team})
	}
	return []listCaller{
		{"an AI actor of the east team", grant(w.scope("company.A"), kernel.ActorAI, ".agent", authorization.DataScopeTeam, "east")},
		{"a system actor", grant(w.scope("company.A"), kernel.ActorSystem, ".system", authorization.DataScopeCompany, "")},
		{"another tenant", grant(foreign, kernel.ActorHuman, ".foreign", authorization.DataScopeCompany, "")},
	}
}
