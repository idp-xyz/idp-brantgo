//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The follow-ups of the settlement reads the workbench's pages found (unit stl-read-followups, owner 2026-12-16).

// srfShippedFrom has FUL show line S1 of confirmed shipment id of order o as shipped does, its goods from purchase
// commitment commitment of supplier: a direct shipment, whose sales statement line records the commitment.
func srfShippedFrom(f *shipmentLines, o stl.Order, id, quantity, payableMinor, commitment, supplier string, at time.Time) {
	f.shipped(o, id, quantity, payableMinor, at)
	f.mu.Lock()
	defer f.mu.Unlock()
	k := stlapi.SettlementSourceRef{ShipmentID: id, LineID: "S1"}
	s := f.lines[k]
	s.Line.CommitmentID, s.Line.SupplierID = commitment, supplier
	f.lines[k] = s
}

// GET /stl/settlement_statements?commitment_id= keeps the purchase statements with a line of the commitment, as its
// contract says and as /stl/payables?commitment_id= does: a sales statement whose line records the commitment its
// goods came from is not kept, with or without a kind, and with kind sales the page is empty. Before the fix the list
// kept st.direct (found on the workbench's copy: a customer statement for uia.pc.1).
func TestTheStatementListFindsOnlyPurchaseStatementsByCommitment(t *testing.T) {
	w := newStlListFixture(t)
	w.orders.mu.Lock()
	sb, ok := w.orders.orders["order.sb"]
	w.orders.mu.Unlock()
	if !ok {
		t.Fatal("the fixture has no order.sb")
	}
	srfShippedFrom(w.ful, sb, "shipment.direct", "1", "1000", "commitment.sb", "supplier.sb", time.Now().Add(-3*time.Hour))
	_, err := w.stl.ConfirmSettlement(w.lead, salesCmd(w.key(), "st.direct", "shipment.direct"))
	w.must(err)
	direct, err := w.stl.GetStatement(w.lead, "st.direct")
	w.must(err)
	if direct.Kind != stlapi.StatementSales || len(direct.Lines) != 1 || direct.Lines[0].CommitmentID != "commitment.sb" {
		t.Fatalf("st.direct is not a sales statement whose line names commitment.sb: %+v", direct)
	}

	statements := func(q stlapi.StatementListQuery) []string {
		return scListedIDs(t, w.lead, w.stl.ListStatements, q, stlStatementIDs)
	}
	for _, x := range []struct {
		q    stlapi.StatementListQuery
		want []string
	}{
		{stlapi.StatementListQuery{CommitmentID: "commitment.sb"}, []string{"st.p.eve"}},
		{stlapi.StatementListQuery{Kind: stlapi.StatementPurchase, CommitmentID: "commitment.sb"}, []string{"st.p.eve"}},
		{stlapi.StatementListQuery{Kind: stlapi.StatementSales, CommitmentID: "commitment.sb"}, []string{}},
		{stlapi.StatementListQuery{CommitmentID: "commitment.sa"}, []string{"st.p.lead"}},
		// The order and the counterparty still find the sales statement.
		{stlapi.StatementListQuery{Kind: stlapi.StatementSales, OrderID: "order.sb"}, []string{"st.direct", "st.eve", "st.rev"}},
		{stlapi.StatementListQuery{Search: "st.direct"}, []string{"st.direct"}},
	} {
		if got := statements(x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}
	if got := scListedIDs(t, w.lead, w.stl.ListPayables, stlapi.BalanceListQuery{CommitmentID: "commitment.sb"}, stlPayableIDs); !slices.Equal(got,
		[]string{"st.p.eve"}) {
		t.Errorf("the payables of commitment.sb are %v", got)
	}
	// The entry of the sales statement names no commitment: commitment_ids are a purchase statement's.
	page, err := w.stl.ListStatements(w.lead, stlapi.StatementListQuery{Search: "st.direct"})
	w.must(err)
	if len(page.Statements) != 1 || len(page.Statements[0].CommitmentIDs) != 0 || len(page.Statements[0].OrderIDs) != 0 ||
		page.Statements[0].OrderID != "order.sb" {
		t.Errorf("the entry of st.direct %+v", page.Statements)
	}
}

// srfAdjustments are the payable adjustments of the settlement list fixture, read by
// TestAPayableAdjustmentIsReadAsItsPayableShowsIt: requested by adj.fin (company scope, team fin) and adj.east (company
// scope, team east) through the STL that reads CNX's purchase invoices (the stand-in), decided by the credit manager.
//
//	adj.req    adj.fin on st.p.lead (the lead's, team fin), requested
//	adj.ok     adj.fin on st.p.lead, confirmed: numbered, effective
//	adj.no     adj.fin on st.p.lead, rejected
//	adj.cross  adj.east on st.p.lead: its requester is not its statement's team
//	adj.east   adj.east on st.p.eve (eve's, team east), under_invoiced, requested
var srfAdjustments = []string{"adj.req", "adj.ok", "adj.no", "adj.cross", "adj.east"}

// srfAdjustmentFixture is the settlement list fixture with srfAdjustments.
func srfAdjustmentFixture(t *testing.T) *stlListFixture {
	t.Helper()
	w := newStlListFixture(t)
	requester := func(id, team string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: slices.Concat(allPermissions, stlReaders, []string{stlapi.CommandRequestPayableAdjustment}),
			DataScope:   authorization.DataScopeCompany, Team: team})
	}
	fin, east := requester("adj.fin", "fin"), requester("adj.east", "east")
	invoice := func(id, colour, supplier, commitment, redOf string, reversedBy ...string) stl.PurchaseInvoice {
		p := stl.PurchaseInvoice{PurchaseInvoiceID: id, Status: "verified", Colour: colour, Number: "SYN-" + id, SupplierPartyID: supplier,
			CurrencyCode: "CNY", RedOf: redOf, ReversedBy: reversedBy}
		if commitment != "" {
			p.Matches, p.Reversal = []stl.PurchaseInvoiceMatch{{LineNo: 1, CommitmentID: commitment, OrderLineID: "L1"}}, "partial"
		}
		return p
	}
	w.invoices.set(invoice("inv.blue.sa", "blue", "supplier.sa", "commitment.sa", "", "inv.red.sa"), invoice("inv.red.sa", "red", "supplier.sa", "", "inv.blue.sa"),
		invoice("inv.blue.sb", "blue", "supplier.sb", "commitment.sb", "", "inv.red.sb"), invoice("inv.red.sb", "red", "supplier.sb", "", "inv.blue.sb"))
	request := func(ctx context.Context, id, statement, kind, invoice string) {
		t.Helper()
		_, err := w.withCNX.RequestPayableAdjustment(ctx, stlapi.RequestPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: id,
			StatementID: statement, AdjustmentKind: kind, Amount: "10.00", PurchaseInvoiceID: invoice, Basis: "工厂价格折让（合成）",
			EvidenceIDs: []string{w.bill}})
		w.must(err)
	}
	request(fin, "adj.req", "st.p.lead", stlapi.AdjustmentPriceAllowance, "inv.red.sa")
	request(fin, "adj.ok", "st.p.lead", stlapi.AdjustmentPriceAllowance, "inv.red.sa")
	request(fin, "adj.no", "st.p.lead", stlapi.AdjustmentPriceAllowance, "inv.red.sa")
	request(east, "adj.cross", "st.p.lead", stlapi.AdjustmentPriceAllowance, "inv.red.sa")
	request(east, "adj.east", "st.p.eve", stlapi.AdjustmentUnderInvoiced, "inv.blue.sb")
	_, err := w.withCNX.ConfirmPayableAdjustment(w.manager, stlapi.ConfirmPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: "adj.ok",
		ExpectedVersion: 1, Decision: stlapi.DecisionConfirm, Reason: "红票核对一致"})
	w.must(err)
	_, err = w.withCNX.ConfirmPayableAdjustment(w.manager, stlapi.ConfirmPayableAdjustment{IdempotencyKey: w.key(), AdjustmentID: "adj.no",
		ExpectedVersion: 1, Decision: stlapi.DecisionReject, Reason: "红票金额不符（合成）"})
	w.must(err)
	return w
}

// GET /stl/payable_adjustments/{id} (payable_adjustment.get, stl.read): a payable adjustment by its ID, read exactly
// when payable.get of its statement shows it — for each of the fixture's callers and each adjustment, the read by ID
// answers the adjustment when the payable lists it, member for member, and NOT_FOUND when the payable does not show it
// (its statement unseen, or its requester unseen) or is NOT_FOUND itself. Its statement's ID, number, status and
// supplier are the statement's. A malformed ID is refused and audited, a read is audited, a caller without stl.read is
// refused. Over HTTP every answer satisfies the read's 200 schema, every member of the schema is met, and an unseen
// adjustment is answered exactly as a missing one.
func TestAPayableAdjustmentIsReadAsItsPayableShowsIt(t *testing.T) {
	w := srfAdjustmentFixture(t)
	statementOf := map[string]string{"adj.req": "st.p.lead", "adj.ok": "st.p.lead", "adj.no": "st.p.lead", "adj.cross": "st.p.lead",
		"adj.east": "st.p.eve"}
	seen := map[string]map[string]bool{} // caller → adjustments read by ID
	for _, c := range w.callers() {
		seen[c.name] = map[string]bool{}
		for _, id := range srfAdjustments {
			v, err := w.stl.GetPayableAdjustment(c.ctx, id)
			var shown *stlapi.PayableAdjustmentView
			p, perr := w.stl.GetPayable(c.ctx, statementOf[id])
			if perr == nil {
				for i := range p.Adjustments {
					if p.Adjustments[i].AdjustmentID == id {
						shown = &p.Adjustments[i]
					}
				}
			} else if code(perr) != kernel.CodeNotFound {
				t.Fatalf("%s: payable.get of %s: %v", c.name, statementOf[id], perr)
			}
			switch {
			case shown == nil && code(err) != kernel.CodeNotFound:
				t.Errorf("%s reads %s, which its payable does not show: %v %+v", c.name, id, err, v)
			case shown == nil && path(err) != "/id":
				t.Errorf("%s: %s refused at %s", c.name, id, path(err))
			case shown != nil && err != nil:
				t.Errorf("%s: the payable shows %s, its read by ID answers %v", c.name, id, err)
			case shown != nil && !reflect.DeepEqual(v.PayableAdjustmentView, *shown):
				t.Errorf("%s: %s reads %+v, its payable shows %+v", c.name, id, v.PayableAdjustmentView, *shown)
			case shown != nil && (v.StatementID != p.StatementID || v.StatementNumber != p.Number || v.StatementStatus != p.Status ||
				v.CounterpartyID != p.CounterpartyID || v.StatementNumber == "" || v.CheckedAt.IsZero()):
				t.Errorf("%s: %s states its statement as %q %q %q %q, the payable is %q %q %q %q", c.name, id, v.StatementID, v.StatementNumber,
					v.StatementStatus, v.CounterpartyID, p.StatementID, p.Number, p.Status, p.CounterpartyID)
			}
			seen[c.name][id] = err == nil
		}
	}
	// Who reads which: the statement's owner and the adjustment's requester, both within the caller's data scope.
	for name, want := range map[string][]string{
		"the lead":                     {"adj.req", "adj.ok", "adj.no", "adj.cross", "adj.east"},
		"the east owner":               {"adj.req", "adj.ok", "adj.no", "adj.cross", "adj.east"},
		"treasury":                     {"adj.req", "adj.ok", "adj.no", "adj.cross", "adj.east"},
		"the lead's team":              {"adj.req", "adj.ok", "adj.no"},
		"the east team":                {"adj.east"},
		"an own-scope owner":           {},
		"another company":              {},
		"another tenant":               {},
		"a system actor":               {"adj.req", "adj.ok", "adj.no", "adj.cross", "adj.east"},
		"the credit manager":           {"adj.req", "adj.ok", "adj.no", "adj.cross", "adj.east"},
		"an AI actor of the east team": {"adj.east"},
	} {
		got := []string{}
		for _, id := range srfAdjustments {
			if seen[name][id] {
				got = append(got, id)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s reads %v, want %v", name, got, want)
		}
	}
	ok, err := w.stl.GetPayableAdjustment(w.lead, "adj.ok")
	w.must(err)
	no, err := w.stl.GetPayableAdjustment(w.lead, "adj.no")
	w.must(err)
	east, err := w.stl.GetPayableAdjustment(w.lead, "adj.east")
	w.must(err)
	if ok.Status != stlapi.AdjustmentConfirmed || !strings.HasPrefix(ok.Number, "APA-") || !ok.Effective || ok.DecidedBy.ID != "manager.1" ||
		ok.StatementID != "st.p.lead" || ok.CounterpartyID != "supplier.sa" || ok.StatementStatus != stlapi.StatementConfirmed ||
		no.Status != stlapi.AdjustmentRejected || no.Number != "" || no.Effective || no.DecisionReason != "红票金额不符（合成）" ||
		east.AdjustmentKind != stlapi.AdjustmentUnderInvoiced || east.RequestedBy.ID != "adj.east" || east.CounterpartyID != "supplier.sb" {
		t.Errorf("the adjustments read %+v\n%+v\n%+v", ok, no, east)
	}
	_, err = w.stl.GetPayableAdjustment(w.lead, "adj.none")
	wantRefused(t, "a missing adjustment", err, kernel.CodeNotFound, "/id")
	_, err = w.stl.GetPayableAdjustment(w.lead, "st.p.lead") // a statement's ID is no adjustment's
	wantRefused(t, "a statement's ID", err, kernel.CodeNotFound, "/id")
	_, err = w.stl.GetPayableAdjustment(w.lead, "bad id")
	wantRefused(t, "a malformed ID", err, kernel.CodeSchemaInvalid, "/id")
	_, err = w.stl.GetPayableAdjustment(w.none, "adj.ok")
	wantRefused(t, "a caller without stl.read", err, kernel.CodePermissionDenied, "/")
	trail, err := w.stl.Audit(w.lead)
	w.must(err)
	refused, read := 0, 0
	for _, e := range trail {
		switch {
		case e.Command == stlapi.CommandGetPayableAdjustment && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == stlapi.CommandGetPayableAdjustment && e.Outcome == "read" && e.ObjectID == "adj.ok":
			read++
		}
	}
	if refused != 1 || read == 0 {
		t.Errorf("payable_adjustment.get in the audit trail: %d refused, %d reads of adj.ok", refused, read)
	}

	// Over HTTP, through the composed platform (it reads the adjustments the other STL wrote).
	const api = "/api/brant/v1"
	route := api + "/stl/payable_adjustments/{id}"
	p := documentProbe(t, w.platform, w.tenant, "stl.lead")
	paths := []string{}
	for _, id := range srfAdjustments {
		paths = append(paths, api+"/stl/payable_adjustments/"+id)
	}
	scReadsAnswerBut(t, p, map[string][]string{route: paths}, nil)
	if v := p.get(route, api+"/stl/payable_adjustments/adj.ok"); v["number"] != ok.Number || v["statement_number"] != ok.StatementNumber ||
		v["kind"] != stlapi.AdjustmentPriceAllowance || v["amount_minor"] != "1000" || v["currency"] != "CNY" || v["effective"] != true {
		t.Errorf("adj.ok over HTTP: %v", v)
	}
	if v := p.get(route, api+"/stl/payable_adjustments/adj.req"); v["number"] != nil || !reflect.DeepEqual(v["decided_by"], map[string]any{}) ||
		v["decided_at"] != nil || v["decision_reason"] != nil {
		t.Errorf("a requested adjustment over HTTP: %v", v)
	}
	mate := documentProbe(t, w.platform, w.tenant, "stl.mate")
	mate.get(route, api+"/stl/payable_adjustments/adj.ok")
	unseenAsMissing(t, mate.client, [][2]string{
		{api + "/stl/payable_adjustments/adj.cross", api + "/stl/payable_adjustments/adj.none"},
		{api + "/stl/payable_adjustments/adj.east", api + "/stl/payable_adjustments/adj.none"},
	})
	ann := documentProbe(t, w.platform, w.tenant, "stl.ann")
	ann.get(route, api+"/stl/payable_adjustments/adj.east")
	unseenAsMissing(t, ann.client, [][2]string{
		{api + "/stl/payable_adjustments/adj.cross", api + "/stl/payable_adjustments/adj.none"},
		{api + "/stl/payable_adjustments/adj.ok", api + "/stl/payable_adjustments/adj.none"},
	})
	if status, out := p.client.do("GET", api+"/stl/payable_adjustments/bad%20id", nil); status != http.StatusUnprocessableEntity ||
		out["code"] != kernel.CodeSchemaInvalid {
		t.Errorf("a malformed ID over HTTP: %d %v", status, out)
	}
}
