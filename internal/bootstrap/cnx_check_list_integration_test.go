//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// checkListFixture is the trade compliance checks of the check list tests and of their schema test (unit ui-reads-c,
// the page 贸易合规), in the compliance world (newCnxWorld: the order world's draft orders, the synthetic CN and UN
// programme lists, the screening_regulation "screening"). A check is its opener's: the officers west and east open
// theirs with the company's data scope and their teams, the agent (AI, company scope, no team) its own; the
// compliance officer decides. In the order they were last changed, oldest first:
//
//	a  order.quote.1, opened by west, evaluated no_match (DE), decided clear
//	c  order.quote.3, opened by west, evaluated match (AQ, the synthetic embargo), decided blocked
//	b  order.quote.2, opened by east, evaluated incomplete (no destination, no address country, no end use): pending
//	d  order.quote.4, opened by east, evaluated no_match, decided clear, then reopened by the system when the CN
//	   programme list got version v2 (a, which used v1 too, stays clear and is pending list_updated in its state)
//	e  order.quote.5, opened by the agent, evaluated no_match: pending, awaiting a decision
//
// Readers of company.A: westReader and eastReader (team scope, teams west and east), ownReader (own scope), none
// (no cnx.read); outside is company.B's officer.
type checkListFixture struct {
	*cnxWorld
	west, east, westReader, eastReader, ownReader, none context.Context
	check, order                                        map[string]string // the fixture's name → the check's or order's ID
	evaluated                                           map[string]cnxapi.CheckReceipt
}

func newCheckListFixture(t *testing.T) *checkListFixture {
	t.Helper()
	w := &checkListFixture{cnxWorld: newCnxWorld(t), check: map[string]string{}, order: map[string]string{}, evaluated: map[string]cnxapi.CheckReceipt{}}
	grant := func(id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.west = grant("officer.west", authorization.DataScopeCompany, "west", cnxCompliancePermissions)
	w.east = grant("officer.east", authorization.DataScopeCompany, "east", cnxCompliancePermissions)
	w.westReader = grant("reader.west", authorization.DataScopeTeam, "west", cnxReaders)
	w.eastReader = grant("reader.east", authorization.DataScopeTeam, "east", cnxReaders)
	w.ownReader = grant("reader.own", "own", "", cnxReaders)
	w.none = grant("reader.none", authorization.DataScopeCompany, "", []string{"evd.read"})
	for i, name := range []string{"a", "b", "c", "d", "e"} {
		_, o := w.prepared("quote." + string(rune('1'+i)))
		w.order[name] = o.ObjectID
	}
	w.evaluate("a", w.west, syntheticClear)
	w.decide("a", cnxapi.ConclusionClear)
	w.evaluate("c", w.west, syntheticEmbargoed)
	w.decide("c", cnxapi.ConclusionBlocked)
	b, err := w.cnx.Evaluate(w.east, cnxapi.Evaluate{IdempotencyKey: w.key(), OrderID: w.order["b"], OrderRevision: 1, RegulationID: "screening",
		RegulationRevision: w.regulation.Revision, ProgrammeLists: []string{cnProgrammeList, unProgrammeList}, CodeTableVersion: codeTable})
	w.must(err)
	w.check["b"], w.evaluated["b"] = b.CheckID, b
	w.evaluate("d", w.east, syntheticClear)
	d := w.decide("d", cnxapi.ConclusionClear)
	cmd := syntheticCountryProgrammes(cnProgrammeList, "v2", "2026-11-10")
	cmd.IdempotencyKey = w.key()
	_, err = w.c.REF.ImportCountryProgrammes(w.compliance, cmd)
	w.must(err)
	_, err = w.cnx.Reopen(w.system, cnxapi.Reopen{IdempotencyKey: w.key(), Cause: cnxapi.CauseProgrammeUpdated, CheckID: d.CheckID,
		ExpectedVersion: d.RowVersion, Reason: "合规复核：国别方案清单更新（合成）"})
	w.must(err)
	w.evaluate("e", w.agent, syntheticClear)
	return w
}

// evaluate has ctx evaluate the order of name for destination, opening its check.
func (w *checkListFixture) evaluate(name string, ctx context.Context, destination string) {
	w.t.Helper()
	cmd := w.evaluateCmd(w.order[name], 1, 0, destination)
	if r, ok := w.evaluated[name]; ok {
		cmd.ExpectedVersion = r.RowVersion
	}
	r, err := w.cnx.Evaluate(ctx, cmd)
	w.must(err)
	w.check[name], w.evaluated[name] = r.CheckID, r
}

// decide has the compliance officer conclude the latest evaluation of the check of name.
func (w *checkListFixture) decide(name, conclusion string) cnxapi.CheckReceipt {
	w.t.Helper()
	d, err := w.cnx.Decide(w.compliance, w.decideCmd(w.evaluated[name], conclusion, false))
	w.must(err)
	return d
}

func (w *checkListFixture) ids(names ...string) []string {
	out := []string{}
	for _, n := range names {
		out = append(out, w.check[n])
	}
	return out
}

// callers are the callers the check list is checked for: the officer who decides (company scope), the officers who
// opened checks, the two team readers, the own-scope reader, another company, and the AI, system and other-tenant
// callers.
func (w *checkListFixture) callers() []listCaller {
	return append([]listCaller{{"the compliance officer", w.compliance}, {"the west officer", w.west}, {"the agent", w.agent},
		{"the west team's reader", w.westReader}, {"the east team's reader", w.eastReader}, {"an own-scope reader", w.ownReader},
		{"another company", w.outside}}, otherCallers(w.world, "cnx", cnxReaders)...)
}

func cnxCheckIDs(p cnxapi.CheckPage) []string {
	out := []string{}
	for _, e := range p.Checks {
		out = append(out, e.CheckID)
	}
	return out
}

// cnxRefusedAndAudited fails unless each of n refused queries of command and at least one answered one are in CNX's
// audit trail, read by auditor.
func cnxRefusedAndAudited(t *testing.T, list interface {
	Audit(context.Context) ([]kernel.AuditEntry, error)
}, auditor context.Context, command string, n int) {
	t.Helper()
	trail, err := list.Audit(auditor)
	if err != nil {
		t.Fatal(err)
	}
	refused, read := 0, 0
	for _, e := range trail {
		switch {
		case e.Command == command && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == command && e.Outcome == "read":
			read++
		}
	}
	if refused != n || read == 0 {
		t.Errorf("%s: %d refused and %d answered entries in the audit trail, want %d refused", command, refused, read, n)
	}
}

// trade_compliance.list (GET /cnx/trade_compliance_checks, new for the page 贸易合规): a page of the checks the caller
// sees across orders, most recently changed first. A check is its opener's, as trade_compliance.get decides: each
// caller is listed exactly the checks the read by ID shows it — the company's readers all of them, a team's reader
// its team's, an own-scope reader its own (none), another company or tenant none. An entry states what the read by ID
// shows: the stored status and the state now, the current, latest evaluation and decision, the reopenings. Each filter
// narrows, the cursor pages while a check changes and one is opened, a refused query is audited, and a caller without
// cnx.read is refused.
func TestTheCheckListFollowsTheReadByID(t *testing.T) {
	w := newCheckListFixture(t)
	list := func(ctx context.Context, q cnxapi.CheckListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListChecks, q, cnxCheckIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, cnxapi.CheckListQuery{}) }
	whole := w.ids("e", "d", "b", "c", "a")
	sameSight(t, "trade compliance check", w.callers(), whole, all, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetCheck(ctx, id)
		return err
	})
	for _, c := range w.callers() {
		want := whole
		switch c.name {
		case "the west team's reader":
			want = w.ids("c", "a")
		case "the east team's reader", "an AI actor of the east team":
			want = w.ids("d", "b")
		case "an own-scope reader", "another company", "another tenant":
			want = []string{}
		}
		if got := all(c.ctx); !slices.Equal(got, want) {
			t.Errorf("%s lists %v, want %v (most recently changed first)", c.name, got, want)
		}
	}
	// A filter never widens sight: the east team's reader asks for the west team's order.
	if got := list(w.eastReader, cnxapi.CheckListQuery{OrderID: w.order["a"]}); len(got) != 0 {
		t.Errorf("the east team's reader lists the west team's check by its order: %v", got)
	}

	// Every entry states what the read by ID shows.
	page, err := w.cnx.ListChecks(w.compliance, cnxapi.CheckListQuery{})
	w.must(err)
	for _, e := range page.Checks {
		v, err := w.cnx.GetCheck(w.compliance, e.CheckID)
		w.must(err)
		if e.OrderID != v.OrderID || e.OrderRevision != v.OrderRevision || e.OrderHash != v.OrderHash || e.Status != v.Status || e.State != v.State ||
			e.Reason != v.Reason || e.RowVersion != v.RowVersion || e.CurrentEvaluationID != v.CurrentEvaluationID ||
			e.CurrentDecisionID != v.CurrentDecisionID || e.PreviousCheckID != v.PreviousCheckID || e.OpenedBy != v.OpenedBy ||
			!e.OpenedAt.Equal(v.OpenedAt) || e.Reopenings != len(v.Reopenings) || e.UpdatedAt.Before(e.OpenedAt) || e.CheckedAt.IsZero() {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		if n := len(v.Evaluations); n == 0 {
			if e.Evaluation != nil {
				t.Errorf("%s: an evaluation the read by ID lacks: %+v", e.CheckID, e.Evaluation)
			}
		} else if ev, x := v.Evaluations[n-1], e.Evaluation; x == nil || x.EvaluationID != ev.EvaluationID || x.Seq != ev.Seq || x.Outcome != ev.Outcome ||
			x.RegulationID != ev.Regulation.ID || x.RegulationRevision != ev.Regulation.Revision || x.EvaluatedBy != ev.EvaluatedBy ||
			!x.EvaluatedAt.Equal(ev.EvaluatedAt) || !x.ValidUntil.Equal(ev.ValidUntil) || len(x.ProgrammeLists) != len(ev.Programmes) {
			t.Errorf("%s: the latest evaluation %+v, the read by ID's %+v", e.CheckID, x, ev)
		} else {
			for i, p := range x.ProgrammeLists {
				if p.Code != ev.Programmes[i].Code || p.Version != ev.Programmes[i].Version || p.Jurisdiction != ev.Programmes[i].Jurisdiction ||
					p.ContentHash != ev.Programmes[i].ContentHash {
					t.Errorf("%s: programme list %+v, the read by ID's %+v", e.CheckID, p, ev.Programmes[i])
				}
			}
		}
		if n := len(v.Decisions); n == 0 {
			if e.Decision != nil {
				t.Errorf("%s: a decision the read by ID lacks: %+v", e.CheckID, e.Decision)
			}
		} else if d, x := v.Decisions[n-1], e.Decision; x == nil || x.DecisionID != d.DecisionID || x.EvaluationID != d.EvaluationID ||
			x.Conclusion != d.Conclusion || x.LicenseRequired != d.LicenseRequired || !x.ValidUntil.Equal(d.ValidUntil) || x.DecidedBy != d.DecidedBy ||
			!x.DecidedAt.Equal(d.DecidedAt) {
			t.Errorf("%s: the latest decision %+v, the read by ID's %+v", e.CheckID, x, d)
		}
		if n := len(v.Reopenings); n == 0 {
			if e.LastReopening != nil {
				t.Errorf("%s: a reopening the read by ID lacks: %+v", e.CheckID, e.LastReopening)
			}
		} else if r, x := v.Reopenings[n-1], e.LastReopening; x == nil || x.ReopeningID != r.ReopeningID || x.Cause != r.Cause ||
			x.ReopenedBy != r.ReopenedBy || !x.ReopenedAt.Equal(r.ReopenedAt) {
			t.Errorf("%s: the latest reopening %+v, the read by ID's %+v", e.CheckID, x, r)
		}
	}
	entry := map[string]cnxapi.CheckEntry{}
	for _, e := range page.Checks {
		entry[e.CheckID] = e
	}
	if e := entry[w.check["a"]]; e.Status != cnxapi.StatusClear || e.State != cnxapi.StatusPending || e.Reason != cnxapi.ReasonListUpdated ||
		e.Evaluation == nil || e.Evaluation.Outcome != cnxapi.OutcomeNoMatch || e.Decision == nil || e.Decision.Conclusion != cnxapi.ConclusionClear ||
		e.Decision.ValidUntil.IsZero() || e.CurrentDecisionID != e.Decision.DecisionID || e.OpenedBy.ID != "officer.west" || e.Decision.DecidedBy.ID != "officer" {
		t.Errorf("a, clear on a programme list since updated: %+v", e)
	}
	if e := entry[w.check["c"]]; e.Status != cnxapi.StatusBlocked || e.State != cnxapi.StatusBlocked || e.Evaluation.Outcome != cnxapi.OutcomeMatch ||
		e.Decision.Conclusion != cnxapi.ConclusionBlocked || !e.Decision.ValidUntil.IsZero() {
		t.Errorf("c, blocked: %+v", e)
	}
	if e := entry[w.check["b"]]; e.Status != cnxapi.StatusPending || e.Reason != cnxapi.ReasonAwaitingDecision ||
		e.Evaluation.Outcome != cnxapi.OutcomeIncomplete || e.Decision != nil || e.OpenedBy.ID != "officer.east" {
		t.Errorf("b, incomplete: %+v", e)
	}
	if e := entry[w.check["d"]]; e.Status != cnxapi.StatusPending || e.Reason != cnxapi.ReasonNotEvaluated || e.CurrentEvaluationID != "" ||
		e.CurrentDecisionID != "" || e.Evaluation == nil || e.Decision == nil || e.Reopenings != 1 || e.LastReopening == nil ||
		e.LastReopening.Cause != cnxapi.CauseProgrammeUpdated || e.LastReopening.ReopenedBy.Kind != kernel.ActorSystem || e.RowVersion != 3 {
		t.Errorf("d, reopened: %+v", e)
	}
	if e := entry[w.check["e"]]; e.Status != cnxapi.StatusPending || e.OpenedBy.Kind != kernel.ActorAI || e.Evaluation == nil || e.Decision != nil ||
		e.Reopenings != 0 || e.LastReopening != nil || len(e.Evaluation.ProgrammeLists) != 2 {
		t.Errorf("e, the agent's: %+v", e)
	}

	// Each filter narrows; a filter on the latest evaluation keeps a reopened check, whose evaluation stays its latest.
	openedB := kernel.FormatTimestamp(entry[w.check["b"]].OpenedAt)
	for _, x := range []struct {
		q    cnxapi.CheckListQuery
		want []string
	}{
		{cnxapi.CheckListQuery{Status: cnxapi.StatusClear}, w.ids("a")},
		{cnxapi.CheckListQuery{Status: cnxapi.StatusBlocked}, w.ids("c")},
		{cnxapi.CheckListQuery{Status: cnxapi.StatusPending}, w.ids("e", "d", "b")},
		{cnxapi.CheckListQuery{Outcome: cnxapi.OutcomeNoMatch}, w.ids("e", "d", "a")},
		{cnxapi.CheckListQuery{Outcome: cnxapi.OutcomeMatch}, w.ids("c")},
		{cnxapi.CheckListQuery{Outcome: cnxapi.OutcomeIncomplete}, w.ids("b")},
		{cnxapi.CheckListQuery{OrderID: w.order["c"]}, w.ids("c")},
		{cnxapi.CheckListQuery{OrderID: "order.none"}, []string{}},
		{cnxapi.CheckListQuery{RegulationID: "screening"}, whole},
		{cnxapi.CheckListQuery{RegulationID: "screening.other"}, []string{}},
		{cnxapi.CheckListQuery{ListCode: cnProgrammeList}, whole},
		{cnxapi.CheckListQuery{ListCode: "xx.country_programmes"}, []string{}},
		{cnxapi.CheckListQuery{From: openedB}, w.ids("e", "d", "b")},
		{cnxapi.CheckListQuery{Until: openedB}, w.ids("c", "a")},
		{cnxapi.CheckListQuery{Until: "0001-01-01T00:00:00Z"}, []string{}},
		{cnxapi.CheckListQuery{Search: strings.ToUpper(w.order["d"])}, w.ids("d")},
		{cnxapi.CheckListQuery{Search: w.check["e"][4:]}, w.ids("e")},
		{cnxapi.CheckListQuery{Search: "quote_"}, []string{}},
		{cnxapi.CheckListQuery{Status: cnxapi.StatusPending, Outcome: cnxapi.OutcomeNoMatch, OrderID: w.order["d"], RegulationID: "screening",
			ListCode: unProgrammeList, From: openedB, Search: "quote"}, w.ids("d")},
	} {
		if got := list(w.compliance, x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}
	if got := list(w.westReader, cnxapi.CheckListQuery{Status: cnxapi.StatusPending}); len(got) != 0 {
		t.Errorf("the west team's pending checks: %v", got)
	}

	// Paging: one at a time to the end, while a check not yet met changes (it moves to the front and is not met in
	// this pass) and a new one is opened: no check twice, none of the others missed.
	first, err := w.cnx.ListChecks(w.compliance, cnxapi.CheckListQuery{Limit: 1})
	w.must(err)
	if got := cnxCheckIDs(first); !slices.Equal(got, w.ids("e")) || first.Next == "" {
		t.Fatalf("the first page %v, next %q", got, first.Next)
	}
	w.decide("b", cnxapi.ConclusionBlocked)
	_, o := w.prepared("quote.6")
	w.order["f"] = o.ObjectID
	w.evaluate("f", w.west, syntheticClear)
	met, next := cnxCheckIDs(first), first.Next
	for next != "" {
		p, err := w.cnx.ListChecks(w.compliance, cnxapi.CheckListQuery{Limit: 1, After: next})
		w.must(err)
		if len(p.Checks) != 1 {
			t.Fatalf("a page of %d after %q", len(p.Checks), next)
		}
		met, next = append(met, cnxCheckIDs(p)...), p.Next
	}
	if want := w.ids("e", "d", "c", "a"); !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v (b changed, f is new: both are before the first page now)", met, want)
	}
	if got, want := all(w.compliance), w.ids("f", "b", "e", "d", "c", "a"); !slices.Equal(got, want) {
		t.Errorf("after the changes the list is %v, want %v", got, want)
	}
	if got, want := all(w.westReader), w.ids("f", "c", "a"); !slices.Equal(got, want) {
		t.Errorf("after the changes the west team's reader lists %v, want %v", got, want)
	}

	// Refusals, each audited; a caller without cnx.read.
	bad := []cnxapi.CheckListQuery{{Status: cnxapi.StatusExpired}, {Outcome: "clear"}, {OrderID: "o/1"}, {RegulationID: "a b"}, {ListCode: "-l"},
		{From: "2026-12-01"}, {From: openedB, Until: openedB}, {Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.cnx.ListChecks(w.compliance, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListChecks(w.compliance, cnxapi.CheckListQuery{From: openedB, Until: openedB})
	wantRefused(t, "an empty period", err, kernel.CodeSchemaInvalid, "/until")
	_, err = w.cnx.ListChecks(w.none, cnxapi.CheckListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	cnxRefusedAndAudited(t, w.cnx, w.compliance, cnxapi.CommandChecks, len(bad)+1)
}
