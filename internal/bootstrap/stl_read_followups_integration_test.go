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

// GET /stl/orders/{id}/settlement (order_settlement.get) is the order account's position, read by whoever reads the
// account: for each of the fixture's callers and each order the read answers exactly when GET /stl/order_accounts/{id}
// does, and NOT_FOUND otherwise, as an order that does not exist — a caller who sees a statement of the order and not
// its account (the east team on order.sb; the lead's team on order.sa, order.sb and order.sd; the own-scope owner on
// order.sa) is no longer answered the part it sees, and still lists its statements of the order by order_id. A reader
// of the account who does not see every statement of the order (the east team on order.sd, whose account a person of
// that team opened) reads the account's figures, which count every statement, the receivables and payables it sees,
// and totals that add up the receivables listed. Over HTTP the answer satisfies its schema and an unread order's
// position is answered exactly as a missing one.
func TestTheOrderSettlementIsReadByTheReadersOfTheOrderAccount(t *testing.T) {
	w := newStlListFixture(t)
	opener := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "acct.east"},
		Permissions: slices.Concat(allPermissions, stlReaders, []string{stlapi.PermissionOpenOrderAccount}), DataScope: authorization.DataScopeCompany,
		Team: "east"})
	sd := stl.Order{Binding: stl.OrderBinding{OrderID: "order.sd", OrderRevision: 1, OrderHash: orderHashOf("order.sd", 1)}, Status: stl.OrderActive,
		CustomerID: "customer.1", Currency: stl.CurrencyRef{ID: w.usd.ConfigID, Revision: w.usd.Revision}, Stages: []stl.OrderStage{
			payStage("P1", "order_confirmed", "10000"), {StageID: "P2", Trigger: "after_shipment", Days: 30, Percent: "90", AmountMinor: "90000"}}}
	w.orders.put(sd)
	_, err := w.stl.OpenOrderAccount(opener, w.openCmd(sd))
	w.must(err)
	w.ful.shipped(sd, "shipment.sd.lead", "30", "30000", time.Now().Add(-5*time.Hour))
	w.ful.shipped(sd, "shipment.sd.eve", "20", "20000", time.Now().Add(-4*time.Hour))
	_, err = w.stl.ConfirmSettlement(w.lead, salesCmd(w.key(), "st.sd.lead", "shipment.sd.lead"))
	w.must(err)
	_, err = w.stl.ConfirmSettlement(w.eve, salesCmd(w.key(), "st.sd.eve", "shipment.sd.eve"))
	w.must(err)
	w.pur.bought(sd, "commitment.sd", "supplier.sb", "delivery.sd", "50", "100000")
	_, err = w.stl.ConfirmSettlement(w.lead, stlapi.ConfirmSettlement{IdempotencyKey: w.key(), StatementID: "st.p.sd", StatementKind: stlapi.StatementPurchase,
		Sources: []stlapi.SettlementSourceRef{{DeliveryID: "delivery.sd", LineID: "L1", Version: 1}}})
	w.must(err)

	orders := []string{"order.sa", "order.sb", "order.sd", "order.none"}
	reads := map[string][]string{}
	for _, c := range w.callers() {
		reads[c.name] = []string{}
		for _, id := range orders {
			pos, err := w.stl.GetOrderSettlement(c.ctx, id)
			_, aerr := w.stl.GetOrderAccount(c.ctx, id)
			if code(err) != code(aerr) || err != nil && path(err) != "/id" {
				t.Errorf("%s: the settlement of %s answers %v, its account %v", c.name, id, err, aerr)
			}
			if err == nil {
				reads[c.name] = append(reads[c.name], id)
				if pos.OrderRevision != 1 || pos.Currency != "USD" || len(pos.Stages) != 2 || pos.SettledMinor == "" {
					t.Errorf("%s reads %s without its account's figures: %+v", c.name, id, pos)
				}
			}
		}
	}
	every := []string{"order.sa", "order.sb", "order.sd"}
	for name, want := range map[string][]string{
		"the lead": every, "the east owner": every, "treasury": every, "the credit manager": every, "a system actor": every,
		"the east team": {"order.sd"}, "an AI actor of the east team": {"order.sd"},
		"the lead's team": {}, "an own-scope owner": {}, "another company": {}, "another tenant": {},
	} {
		if !slices.Equal(reads[name], want) {
			t.Errorf("%s reads the settlement of %v, want %v", name, reads[name], want)
		}
	}
	_, err = w.stl.GetOrderSettlement(w.none, "order.sa")
	wantRefused(t, "a caller without stl.read", err, kernel.CodePermissionDenied, "/")

	receivables := func(v stlapi.OrderSettlementView) []string {
		out := []string{}
		for _, b := range v.Receivables {
			out = append(out, b.StatementID)
		}
		slices.Sort(out)
		return out
	}
	payables := func(v stlapi.OrderSettlementView) []string {
		out := []string{}
		for _, b := range v.Payables {
			out = append(out, b.StatementID)
		}
		return out
	}
	// The company sees the whole order.
	whole, err := w.stl.GetOrderSettlement(w.lead, "order.sd")
	w.must(err)
	if !slices.Equal(receivables(whole), []string{"st.sd.eve", "st.sd.lead"}) || !slices.Equal(payables(whole), []string{"st.p.sd"}) ||
		len(whole.PurchaseLines) != 1 || whole.SettledMinor != "50000" || whole.Stages[0].SettledMinor != "10000" || whole.Stages[1].SettledMinor != "40000" {
		t.Errorf("the lead reads order.sd as %+v", whole)
	}
	// The east team reads the account's figures (every statement), its own receivable, and totals of what it lists.
	east, err := w.stl.GetOrderSettlement(w.ann, "order.sd")
	w.must(err)
	if !slices.Equal(receivables(east), []string{"st.sd.eve"}) || len(east.Payables) != 0 || len(east.PurchaseLines) != 0 ||
		east.SettledMinor != "20000" || east.OpenMinor != "20000" || east.Stages[0].SettledMinor != "10000" || east.Stages[1].SettledMinor != "40000" ||
		east.PrepaidMinor != whole.PrepaidMinor || !reflect.DeepEqual(east.Stages, whole.Stages) {
		t.Errorf("the east team reads order.sd as %+v", east)
	}
	// A reader of statements of an order whose account it does not read finds them in the lists by the order.
	if got := scListedIDs(t, w.ann, w.stl.ListReceivables, stlapi.BalanceListQuery{OrderID: "order.sb"}, stlReceivableIDs); !slices.Equal(got,
		[]string{"st.eve"}) {
		t.Errorf("the east team lists the receivables of order.sb as %v", got)
	}
	if got := scListedIDs(t, w.ann, w.stl.ListPayables, stlapi.BalanceListQuery{OrderID: "order.sb"}, stlPayableIDs); !slices.Equal(got,
		[]string{"st.p.eve"}) {
		t.Errorf("the east team lists the payables of order.sb as %v", got)
	}

	const api = "/api/brant/v1"
	route := api + "/stl/orders/{id}/settlement"
	ann := documentProbe(t, w.platform, w.tenant, "stl.ann")
	if v := ann.get(route, api+"/stl/orders/order.sd/settlement"); v["currency"] != "USD" || v["order_revision"] != float64(1) ||
		len(scList(v, "stages")) != 2 || len(scList(v, "receivables")) != 1 || v["settled_minor"] != "20000" {
		t.Errorf("the east team reads order.sd over HTTP as %v", v)
	}
	unseenAsMissing(t, ann.client, [][2]string{
		{api + "/stl/orders/order.sb/settlement", api + "/stl/orders/order.none/settlement"},
		{api + "/stl/orders/order.sa/settlement", api + "/stl/orders/order.none/settlement"},
	})
	mate := documentProbe(t, w.platform, w.tenant, "stl.mate")
	unseenAsMissing(t, mate.client, [][2]string{
		{api + "/stl/orders/order.sa/settlement", api + "/stl/orders/order.none/settlement"},
		{api + "/stl/orders/order.sd/settlement", api + "/stl/orders/order.none/settlement"},
		{api + "/stl/order_accounts/order.sd", api + "/stl/order_accounts/order.none"},
	})
	lead := documentProbe(t, w.platform, w.tenant, "stl.lead")
	if v := lead.get(route, api+"/stl/orders/order.sd/settlement"); len(scList(v, "receivables")) != 2 || len(scList(v, "payables")) != 1 {
		t.Errorf("the lead reads order.sd over HTTP as %v", v)
	}
}
