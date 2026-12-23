//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// mfgReaders are MFG's commands and its read, as the purchaser's and the merchandiser's jobs hold
// them between them, with number.issue (POL numbers a subcontract as its issuer, S7-12).
var mfgReaders = []string{mfgapi.CommandConfigure, mfgapi.CommandPublish, mfgapi.CommandIssue, mfgapi.CommandProgress, mfgapi.PermissionRead,
	mfgapi.PermissionAudit, "number.issue", "pol.read"}

// mfgFixture is the subcontracts of TestSubcontractListFollowsTheReadByID and of the schema test, in
// the order world with its purchase commitment:
//
//	sc.nt    plan.nt op.1, factory.3  2 PCS, names order.nt                    a company-scope owner without a team   issued
//	sc.lead  plan.a op.1, factory.1   10 PCS, fee 125.00, cites commitment.1   the lead (make)   in progress
//	sc.eve   plan.a op.1, factory.1   20.5 PCS, names order.other              eve (east)        cancelled
//	sc.solo  plan.solo op.1, factory.2  5 PCS                                  solo (own)        issued
//
// The lead handed 20 of cloth to factory.1 under sc.lead (mv.lead) and eve recorded 3 of it used there
// (mv.eve).
type mfgFixture struct {
	*fulPurWorld
	lead, eve, ann, mate, solo, outside, none, noTeam context.Context
}

func newMfgFixture(t *testing.T) *mfgFixture {
	w := &mfgFixture{fulPurWorld: newFulPurWorld(t)}
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	stock := append(slices.Clone(mfgReaders), stkapi.CommandConfigure, stkapi.CommandReceive, stkapi.CommandIssue, stkapi.PermissionRead)
	w.lead = human("company.A", "mfg.lead", authorization.DataScopeCompany, "make", stock)
	w.eve = human("company.A", "mfg.eve", authorization.DataScopeCompany, "east", stock)
	w.ann = human("company.A", "mfg.ann", authorization.DataScopeTeam, "east", mfgReaders)
	w.mate = human("company.A", "mfg.mate", authorization.DataScopeTeam, "make", mfgReaders)
	w.solo = human("company.A", "mfg.solo", "own", "west", mfgReaders)
	w.outside = human("company.B", "mfg.outside", authorization.DataScopeCompany, "", mfgReaders)
	w.none = human("company.A", "mfg.none", authorization.DataScopeCompany, "", []string{mfgapi.CommandIssue})
	w.noTeam = human("company.A", "mfg.noteam", authorization.DataScopeCompany, "", mfgReaders)
	lead, eve, solo := w.lead, w.eve, w.solo
	_, err := w.c.MFG.ConfigureModule(lead, mfgapi.ConfigureModule{IdempotencyKey: w.key(), Enabled: true})
	w.must(err)
	sku, unit := w.line.Sku, w.line.UnitRef
	plan := func(ctx context.Context, id, factory, qty, note, loss string) {
		t.Helper()
		_, err := w.c.MFG.PublishPlan(ctx, mfgapi.PublishPlan{IdempotencyKey: w.key(), PlanID: id, Target: mfgapi.StatusPublished,
			FactoryPartyID: factory, Note: note, Operations: []mfgapi.OperationInput{{OperationID: "op.1", Name: "sew", Sequence: 1, SkuID: sku.SkuID,
				SpecRevision: sku.SpecRevision, Quantity: qty, UnitID: unit.ID, UnitRevision: unit.Revision}},
			Materials: []mfgapi.MaterialInput{{MaterialID: "mat.1", Kind: mfgapi.MaterialOurSupply, SkuID: "sku.cloth", Quantity: qty,
				UnitID: unit.ID, UnitRevision: unit.Revision, LossBasis: loss}}})
		w.must(err)
	}
	issue := func(ctx context.Context, id, planID, qty, fee, commitment, order string) {
		t.Helper()
		_, err := w.c.MFG.IssueSubcontract(ctx, mfgapi.IssueSubcontract{IdempotencyKey: w.key(), SubcontractID: id, PlanID: planID, OperationID: "op.1",
			Quantity: qty, UnitID: unit.ID, UnitRevision: unit.Revision, Currency: "USD", MinorUnits: 2, ProcessingFeeMinor: fee,
			CommitmentID: commitment, OrderID: order, OrderLineID: "L1"})
		w.must(err)
	}
	progress := func(ctx context.Context, id string, version int64, kind, qty string) {
		t.Helper()
		_, err := w.c.MFG.RecordProgress(ctx, mfgapi.RecordProgress{IdempotencyKey: w.key(), SubcontractID: id, ProgressID: "pg." + id + "." + kind,
			ExpectedVersion: version, OperationID: "op.1", ProgressKind: kind, Quantity: qty, UnitID: unit.ID, ReportedAt: "2026-01-02T00:00:00.000000Z"})
		w.must(err)
	}
	// The lead's subcontract cites the world's purchase commitment and is in progress; eve's names an
	// order TRD does not have (S6 admits that without a commitment) and is cancelled; solo and an owner
	// without a team (whose subcontract has no owner team) issue on plans of their own, with other
	// factories.
	plan(w.noTeam, "plan.nt", "factory.3", "10", "", "")
	issue(w.noTeam, "sc.nt", "plan.nt", "2", "0", "", "order.nt")
	plan(lead, "plan.a", "factory.1", "200", "首单，面料由我方提供", "按款式损耗 3%")
	plan(solo, "plan.solo", "factory.2", "10", "", "")
	issue(lead, "sc.lead", "plan.a", "10", "12500", "commitment.1", w.order.ObjectID)
	progress(lead, "sc.lead", 1, mfgapi.StatusInProgress, "4")
	issue(eve, "sc.eve", "plan.a", "20.5", "0", "", "order.other")
	progress(eve, "sc.eve", 1, mfgapi.StatusCancelled, "1")
	issue(solo, "sc.solo", "plan.solo", "5", "300", "", w.order.ObjectID)
	w.must(enable(w.world, lead))
	w.knownSkus("sku.cloth")
	cloth := receive("mv.cloth", "sku.cloth", "100", "100", "1", "2026-01-01T00:00:00.000000Z")
	cloth.UnitID, cloth.UnitRevision = unit.ID, unit.Revision
	_, err = w.c.STK.ReceiveStock(lead, cloth)
	w.must(err)
	for _, h := range []struct {
		by  context.Context
		cmd mfgapi.RecordMaterialHandover
	}{{lead, mfgHandover("sc.lead", "mv.lead", "mv.lead.in", mfgapi.HandoverTransfer, "loc.1", "loc.factory", "20")},
		{eve, mfgHandover("sc.lead", "mv.eve", "", mfgapi.HandoverConsume, "loc.factory", "", "3")}} {
		h.cmd.UnitID, h.cmd.UnitRevision = unit.ID, unit.Revision
		_, err = w.c.MFG.RecordMaterialHandover(h.by, h.cmd)
		w.must(err)
	}
	return w
}

// subcontract_order.list (S7-12 follow-up, ADR-BR-NUM-007): a page of the subcontract orders the
// caller sees, most recently issued first, each with its formal number. A subcontract is listed to a
// caller exactly when subcontract_order.get shows it — its owner within the caller's data scope, for
// the company, the team, the owner and another company alike — and an entry states what the read by
// ID shows of it. Each filter narrows (status, plan, factory, the sales order served, the purchase
// commitment cited, the number, the text of the ID or the number), the cursor pages, a refused query
// is audited, and a caller without mfg.read is refused.
func TestSubcontractListFollowsTheReadByID(t *testing.T) {
	w := newMfgFixture(t)
	lead, eve, ann, mate, solo, outside, none := w.lead, w.eve, w.ann, w.mate, w.solo, w.outside, w.none
	callers := append([]listCaller{{"the lead", lead}, {"the east owner", eve}, {"the east team", ann}, {"the lead's team", mate},
		{"an own-scope actor", solo}, {"another company", outside}, {"an owner without a team", w.noTeam}},
		otherCallers(w.world, "mfg", mfgReaders)...)
	universe := []string{"sc.nt", "sc.lead", "sc.eve", "sc.solo"}

	list := func(ctx context.Context, q mfgapi.SubcontractListQuery) []string {
		t.Helper()
		p, err := w.c.MFG.ListSubcontracts(ctx, q)
		w.must(err)
		ids := []string{}
		for _, s := range p.Subcontracts {
			ids = append(ids, s.SubcontractID)
		}
		return ids
	}
	all := func(ctx context.Context) []string { return list(ctx, mfgapi.SubcontractListQuery{}) }
	get := func(ctx context.Context, id string) error {
		_, err := w.c.MFG.GetSubcontract(ctx, id)
		return err
	}
	sameSight(t, "subcontract", callers, universe, all, get)
	for name, want := range map[string][]string{"the lead": {"sc.solo", "sc.eve", "sc.lead", "sc.nt"}, "the east team": {"sc.eve"},
		"the lead's team": {"sc.lead"}, "an own-scope actor": {"sc.solo"}, "another company": {}, "an owner without a team": {"sc.solo", "sc.eve", "sc.lead", "sc.nt"},
		"an AI actor of the east team": {"sc.eve"}, "a system actor": {"sc.solo", "sc.eve", "sc.lead", "sc.nt"}, "another tenant": {}} {
		for _, c := range callers {
			if c.name == name {
				if got := all(c.ctx); !slices.Equal(got, want) {
					t.Errorf("%s lists %v, want %v (most recently issued first)", name, got, want)
				}
			}
		}
	}

	// Every entry states what the read by ID shows of the subcontract.
	page, err := w.c.MFG.ListSubcontracts(lead, mfgapi.SubcontractListQuery{})
	w.must(err)
	numbers := map[string]string{}
	for _, e := range page.Subcontracts {
		v, err := w.c.MFG.GetSubcontract(lead, e.SubcontractID)
		w.must(err)
		if e.Number == "" || e.Number != v.Number || e.Status != v.Status || e.RowVersion != v.RowVersion || e.PlanID != v.PlanID ||
			e.OperationID != v.OperationID || e.FactoryPartyID != v.FactoryPartyID || e.SkuID != v.SkuID || e.SpecRevision != v.SpecRevision ||
			e.Quantity != v.Quantity || e.UnitID != v.UnitID || e.UnitRevision != v.UnitRevision || e.Currency != v.Currency ||
			e.MinorUnits != v.MinorUnits || e.ProcessingFeeMinor != v.ProcessingFeeMinor || e.CommitmentID != v.CommitmentID ||
			e.OrderID != v.OrderID || e.OrderLineID != v.OrderLineID || e.OwnerActorID != v.IssuedBy.ID || !e.IssuedAt.Equal(v.IssuedAt) ||
			e.IssuedAt.IsZero() {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		numbers[e.SubcontractID] = e.Number
	}
	lead1 := page.Subcontracts[2]
	if lead1.SubcontractID != "sc.lead" || lead1.Number != "SUB-"+shanghaiYear()+"-00002" || lead1.Status != mfgapi.StatusInProgress ||
		lead1.RowVersion != 2 || lead1.FactoryPartyID != "factory.1" || lead1.Quantity != "10" || lead1.ProcessingFeeMinor != "12500" ||
		lead1.CommitmentID != "commitment.1" || lead1.OrderID != w.order.ObjectID || lead1.OwnerActorID != "mfg.lead" {
		t.Errorf("sc.lead is listed %+v", lead1)
	}
	if e := page.Subcontracts[1]; e.Quantity != "20.5" || e.Status != mfgapi.StatusCancelled || e.CommitmentID != "" || e.OrderID != "order.other" {
		t.Errorf("sc.eve is listed %+v", e)
	}
	v, err := w.c.MFG.GetSubcontract(lead, "sc.lead")
	w.must(err)
	if v.IssuedBy != actorRef("human", "mfg.lead") || v.OrderRevision < 1 || len(v.Progress) != 1 || v.Progress[0].Kind != mfgapi.StatusInProgress ||
		v.Progress[0].Quantity != "4" || v.Progress[0].RecordedBy != actorRef("human", "mfg.lead") ||
		kernel.FormatTimestamp(v.Progress[0].ReportedAt) != "2026-01-02T00:00:00.000000Z" {
		t.Errorf("the read by ID of sc.lead: %+v", v)
	}

	// Each filter narrows.
	for _, c := range []struct {
		q    mfgapi.SubcontractListQuery
		want []string
	}{
		{mfgapi.SubcontractListQuery{Status: mfgapi.StatusInProgress}, []string{"sc.lead"}},
		{mfgapi.SubcontractListQuery{Status: mfgapi.StatusCancelled}, []string{"sc.eve"}},
		{mfgapi.SubcontractListQuery{Status: mfgapi.StatusIssued}, []string{"sc.solo", "sc.nt"}},
		{mfgapi.SubcontractListQuery{Status: mfgapi.StatusCompleted}, []string{}},
		{mfgapi.SubcontractListQuery{PlanID: "plan.a"}, []string{"sc.eve", "sc.lead"}},
		{mfgapi.SubcontractListQuery{PlanID: "plan.none"}, []string{}},
		{mfgapi.SubcontractListQuery{FactoryID: "factory.2"}, []string{"sc.solo"}},
		{mfgapi.SubcontractListQuery{OrderID: "order.other"}, []string{"sc.eve"}},
		{mfgapi.SubcontractListQuery{OrderID: w.order.ObjectID}, []string{"sc.solo", "sc.lead"}},
		{mfgapi.SubcontractListQuery{CommitmentID: "commitment.1"}, []string{"sc.lead"}},
		{mfgapi.SubcontractListQuery{CommitmentID: "commitment.none"}, []string{}},
		{mfgapi.SubcontractListQuery{Number: numbers["sc.eve"]}, []string{"sc.eve"}},
		{mfgapi.SubcontractListQuery{Number: "SUB-1999-99999"}, []string{}},
		{mfgapi.SubcontractListQuery{Search: "EVE"}, []string{"sc.eve"}},
		{mfgapi.SubcontractListQuery{Search: strings.ToLower(numbers["sc.solo"][4:])}, []string{"sc.solo"}},
		{mfgapi.SubcontractListQuery{Search: "sc."}, []string{"sc.solo", "sc.eve", "sc.lead", "sc.nt"}},
		{mfgapi.SubcontractListQuery{Search: "%"}, []string{}},
		{mfgapi.SubcontractListQuery{PlanID: "plan.a", Status: mfgapi.StatusInProgress, OrderID: w.order.ObjectID, CommitmentID: "commitment.1",
			FactoryID: "factory.1", Number: numbers["sc.lead"], Search: "lead"}, []string{"sc.lead"}},
	} {
		if got := list(lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// A filter does not widen the sight: the east team asks for the lead's.
	if got := list(ann, mfgapi.SubcontractListQuery{CommitmentID: "commitment.1"}); len(got) != 0 {
		t.Errorf("the east team lists the lead's subcontract by its commitment: %v", got)
	}

	// Paging: one at a time, in the order of the whole list, the last page without a cursor.
	var paged []string
	after := ""
	for range 5 {
		p, err := w.c.MFG.ListSubcontracts(lead, mfgapi.SubcontractListQuery{Limit: 1, After: after})
		w.must(err)
		for _, s := range p.Subcontracts {
			paged = append(paged, s.SubcontractID)
		}
		if after = p.Next; after == "" {
			break
		}
	}
	if !slices.Equal(paged, []string{"sc.solo", "sc.eve", "sc.lead", "sc.nt"}) || after != "" {
		t.Errorf("paged %v, last cursor %q", paged, after)
	}
	if p, err := w.c.MFG.ListSubcontracts(lead, mfgapi.SubcontractListQuery{Limit: 4}); err != nil || len(p.Subcontracts) != 4 || p.Next != "" {
		t.Errorf("a page that holds them all: %+v %v", p, err)
	}

	// Refusals, each audited; a caller without mfg.read.
	bad := []mfgapi.SubcontractListQuery{{Status: mfgapi.StatusDraft}, {PlanID: "has space"}, {FactoryID: "a b"}, {OrderID: "-x"},
		{CommitmentID: "c/1"}, {Number: "sub-1"}, {Search: "a\x01b"}, {Search: strings.Repeat("x", kernel.MaxSearchText+1)}, {After: "x"},
		{Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		_, err = w.c.MFG.ListSubcontracts(lead, q)
		if code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.c.MFG.ListSubcontracts(none, mfgapi.SubcontractListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.c.MFG.GetSubcontract(none, "sc.lead")
	w.want(err, kernel.CodePermissionDenied)
	trail, err := w.c.MFG.Audit(lead)
	w.must(err)
	refused, read := 0, 0
	for _, e := range trail {
		switch {
		case e.Command == mfgapi.CommandListSubcontracts && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == mfgapi.CommandListSubcontracts && e.Outcome == "read":
			read++
		}
	}
	if refused != len(bad) || read == 0 {
		t.Errorf("%d refused and %d answered subcontract_order.list entries in the audit trail", refused, read)
	}
}
