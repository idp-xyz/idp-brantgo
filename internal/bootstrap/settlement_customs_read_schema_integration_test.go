//go:build integration

package bootstrap_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// scStructures tells, for the reads by ID of one context, which members of which structures some answer held. The
// reads share structures: an application is written under a statement, a receivable, a fund record, a credit note, a
// charge and an order account, a receivable under an order's settlement position and an opening item. A structure is
// known by the names of its members, wherever it is written, so a member is met when any answer held it in any place
// of that structure — the generator describes a structure the same way in every place. A read's own "ok" and what a view
// adds to the reference it embeds (a fund record's view "checked_at", "statement_lines" and "remedy" to FundRecordRef v1)
// do not make another structure. named keeps, for each member of each structure, the first place (by route, then path) a schema names it.
type scStructures struct {
	named map[string]string
	met   map[string]bool
}

func scStructureOf(props map[string]any) string {
	names := slices.DeleteFunc(slices.Sorted(maps.Keys(props)), func(k string) bool {
		return k == "ok" || k == "checked_at" || k == "statement_lines" || k == "remedy"
	})
	return strings.Join(names, ",")
}

// name records the members schema names, at the place at.
func (s *scStructures) name(schema map[string]any, at string) {
	switch schema["type"] {
	case "object":
		props, _ := schema["properties"].(map[string]any)
		for k, v := range props {
			key := scStructureOf(props) + " " + k
			if old, ok := s.named[key]; !ok || at+k < old {
				s.named[key] = at + k
			}
			s.name(v.(map[string]any), at+k+".")
		}
	case "array":
		if items, ok := schema["items"].(map[string]any); ok {
			s.name(items, strings.TrimSuffix(at, ".")+"[].")
		}
	}
}

// meet records the members v holds of the structures schema describes.
func (s *scStructures) meet(schema map[string]any, v any) {
	switch schema["type"] {
	case "object":
		props, _ := schema["properties"].(map[string]any)
		m, _ := v.(map[string]any)
		for k, mv := range m {
			if ps, ok := props[k].(map[string]any); ok {
				s.met[scStructureOf(props)+" "+k] = true
				s.meet(ps, mv)
			}
		}
	case "array":
		items, _ := schema["items"].(map[string]any)
		l, _ := v.([]any)
		for _, e := range l {
			s.meet(items, e)
		}
	}
}

// unmet returns the places of the members no answer held, in order.
func (s *scStructures) unmet() []string {
	out := []string{}
	for key, at := range s.named {
		if !s.met[key] {
			out = append(out, at)
		}
	}
	slices.Sort(out)
	return out
}

// scList is the list an answer holds at member, and nil when it holds none: an assertion on it fails, it does not
// stop the test binary. scEntry is entry i of that list, an empty object when there is none.
func scList(out map[string]any, member string) []any {
	l, _ := out[member].([]any)
	return l
}

func scEntry(out map[string]any, member string, i int) map[string]any {
	if l := scList(out, member); i < len(l) {
		if e, ok := l[i].(map[string]any); ok {
			return e
		}
	}
	return map[string]any{}
}

// scUnder is each member of names at the place prefix.
func scUnder(prefix string, names ...string) []string {
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, prefix+n)
	}
	return out
}

// scReadsAnswerBut reads each path of each read by ID of reads — every answer must satisfy its route's schema — and
// fails unless the members of the structures those schemas describe that no answer held are exactly unreached, each
// named by its first place: one more is a member a handler may never write, one fewer a member to take off the list.
func scReadsAnswerBut(t *testing.T, p *schemaProbe, reads map[string][]string, unreached []string) {
	t.Helper()
	s := &scStructures{named: map[string]string{}, met: map[string]bool{}}
	for _, route := range slices.Sorted(maps.Keys(reads)) {
		s.name(p.schema(route), strings.TrimPrefix(route, "/api/brant/v1/")+" ")
		for _, path := range reads[route] {
			s.meet(p.schema(route), p.get(route, path))
		}
	}
	want := append([]string{}, unreached...)
	slices.Sort(want)
	if unmet := s.unmet(); !slices.Equal(unmet, want) {
		t.Errorf("no answer held %q;\nthe fixtures are known not to reach %q", unmet, want)
	}
}

// stlSchemaFixture is the settlement list fixture with what the reads by ID show beyond the lists: applications
// (to a receivable, unapplied, in another currency with its conversion, of a credit note, of a payment to a charge,
// by a verified third-party payer), a refund drawn on a receipt, and the opening items of a cutoff (a receivable, a
// customer prepayment).
func newStlSchemaFixture(t *testing.T) *stlListFixture {
	t.Helper()
	w := newStlListFixture(t)
	apply := func(id, fund, statement, amount string) {
		t.Helper()
		_, err := w.stl.Apply(w.treasury, stlapi.Apply{IdempotencyKey: w.key(), ApplicationID: id, FundRecordID: fund,
			Target: toStatement(stlapi.TargetReceivable, statement, ""), Amount: amount})
		w.must(err)
	}
	apply("app.r", "fund.lead", "st.lead", "100.00")
	apply("app.u", "fund.lead", "st.lead", "50.00")
	_, err := w.unapply("app.u", 1)
	w.must(err)
	w.cnyReceipt("fund.cny", "1400.00")
	_, err = w.applyAt("app.fx", "fund.cny", toStatement(stlapi.TargetReceivable, "st.lead", ""), "700.00", &w.preRate)
	w.must(err)
	_, err = w.applyCredit("app.cn", "cn.lead", "st.lead", "10.00")
	w.must(err)
	w.payment("fund.fwd", "forwarder.1", "650.00")
	_, err = w.payCharge(w.treasury, "app.ch", "fund.fwd", "ch.lead", "650.00")
	w.must(err)
	third := w.receiptCmd("fund.agent", "30.00")
	third.CounterpartyID = "agent.9"
	_, err = w.stl.RecordFund(w.treasury, third)
	w.must(err)
	_, err = w.stl.VerifyPayer(w.manager, stlapi.VerifyPayer{IdempotencyKey: w.key(), FundRecordID: "fund.agent", ExpectedVersion: 1,
		CustomerID: "customer.1", EvidenceIDs: []string{w.advice}, Reason: "客户书面付款委托（合成）"})
	w.must(err)
	apply("app.agent", "fund.agent", "st.lead", "30.00")
	_, err = w.stl.RecordFund(w.treasury, w.drawnCmd("fund.refund", stlapi.FundRefund, "fund.eve", "20.00"))
	w.must(err)

	// order.sc: a prepayment on its first stage, moved to the receivable when its shipment is settled; its second
	// stage releases the documents against payment. The statement is then reversed with evidence.
	sc := w.activeOrder("order.sc", "customer.1", w.usd, payStage("P1", "order_confirmed", "10000"),
		stl.OrderStage{StageID: "P2", Trigger: "after_shipment", Days: 30, Percent: "80", AmountMinor: "40000", ReleaseControl: "documents",
			Instrument: stlapi.InstrumentDocumentsAgainstPayment})
	sc.Analysis = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: "CNY", Rate: "7.0", CurrencyRevision: w.cny.Revision}
	sc.NetMinor = "50000"
	w.orders.put(sc)
	settlement := stlRef(w.fxRate("usd.cny.settlement", "USD", "CNY", "6.9", polapi.PurposeSettlement))
	w.usdReceipt("fund.pre", "100.00")
	pre := w.applyCmd("app.pre", "fund.pre", "order.sc", "P1", "100.00")
	pre.SettlementFXRate = &settlement
	_, err = w.stl.Apply(w.treasury, pre)
	w.must(err)
	w.ful.shipped(sc, "shipment.sc", "50", "50000", time.Now().Add(-20*time.Hour))
	w.settle("st.sc", "shipment.sc")
	w.ful.shipped(sc, "shipment.sc.2", "1", "1000", time.Now().Add(-10*time.Hour))
	w.settle("st.sc.rev", "shipment.sc.2")
	_, err = w.stl.ReverseSettlement(w.treasury2, stlapi.ReverseSettlement{IdempotencyKey: w.key(), StatementID: "st.sc.rev", ExpectedVersion: 1,
		Reason: "结算单价格错误（合成）", EvidenceIDs: []string{w.advice}})
	w.must(err)

	// ch.lead is allocated by quantity to the order's two shipments, on evidence; ch.usd is a charge in USD that
	// converts into the order's analysis currency at a POL rate.
	_, err = w.stl.AllocateCharge(w.officer, stlapi.AllocateCharge{IdempotencyKey: w.key(), ChargeID: "ch.lead", ExpectedVersion: 3,
		Basis: stlapi.AllocationByQuantity, DataBasis: "FUL 实际出运数量 / 合成数据", EvidenceIDs: []string{w.bill}, Lines: []stlapi.AllocationLine{
			{LineID: "A", Target: shipmentTarget("order.sa", "shipment.60"), Weight: "60"},
			{LineID: "B", Target: shipmentTarget("order.sa", "shipment.40"), Weight: "40"}}})
	w.must(err)
	fee, usd := stlRef(w.freight), stlRef(w.usd)
	_, err = w.record(w.officer, stlapi.RecordCharge{ChargeID: "ch.usd", Status: stlapi.ChargeEstimated,
		Source: stlapi.ChargeSource{Kind: stlapi.ChargeSourceInternal}, Beneficiaries: []stlapi.ChargeTarget{orderTarget("order.sa")},
		FeeCategory: &fee, Currency: &usd, Conversion: &stlapi.ChargeConversion{Kind: stlapi.ConversionFXRate, FXRate: &settlement},
		CostComponent: stlapi.ComponentOther, Amount: "10.00", OccurredOn: "2026-12-01", AnalysisOn: "2026-12-01", Basis: "合成：美元计的内部费用"})
	w.must(err)

	cutoff := kernel.Instant(time.Now().Add(-12 * 24 * time.Hour).Truncate(time.Second))
	_, err = w.stl.RecordOpening(w.treasury, stlapi.RecordOpening{IdempotencyKey: w.key(), OpeningID: "ob.ar", OpeningKind: stlapi.OpeningReceivable,
		CutoffAt:       kernel.FormatTimestamp(cutoff),
		Source:         stlapi.OpeningSource{Document: "AR-2026-0107", IssuedAt: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -40)), Amount: "10000.00"},
		CounterpartyID: "customer.1", OrderReference: "SO-LEGACY-42", Currency: stlRef(w.usd), Amount: "7000.00", EvidenceIDs: []string{w.advice},
		Installments: []stlapi.OpeningInstallment{{Amount: "7000.00", DueAt: kernel.FormatTimestamp(time.Now().Add(15 * 24 * time.Hour))}}})
	w.must(err)
	bank := stlRef(w.bankUSD)
	_, err = w.stl.RecordOpening(w.treasury, stlapi.RecordOpening{IdempotencyKey: w.key(), OpeningID: "ob.pre", OpeningKind: stlapi.OpeningCustomerPrepayment,
		CutoffAt:       kernel.FormatTimestamp(cutoff),
		Source:         stlapi.OpeningSource{Document: "RCV-0311", IssuedAt: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -20)), Amount: "5000.00"},
		CounterpartyID: "customer.1", Currency: stlRef(w.usd), Amount: "2000.00", BankAccount: &bank, BankReference: "BOC-0311-B",
		ValueDate: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -20)), EvidenceIDs: []string{w.advice}})
	w.must(err)
	apply("app.ob", "fund.lead", "ob.ar", "10.00") // an application on an opening receivable
	_, err = w.stl.Apply(w.treasury, stlapi.Apply{IdempotencyKey: w.key(), ApplicationID: "app.pay", FundRecordID: "fund.pay",
		Target: toStatement(stlapi.TargetPayable, "st.p.lead", ""), Amount: "4000.00"}) // and a payment on a payable
	w.must(err)
	_, err = w.c.PTY.SaveParty(w.editor, ptyapi.SaveParty{IdempotencyKey: w.key(), PartyID: "supplier.ob", Name: "supplier.ob",
		Roles: []string{ptyapi.RoleSupplier}})
	w.must(err)
	_, err = w.c.PTY.ConfirmParty(w.editor, ptyapi.ConfirmParty{IdempotencyKey: w.key(), PartyID: "supplier.ob", ExpectedVersion: 1,
		EvidenceIDs: []string{"evidence"}})
	w.must(err)
	_, err = w.stl.RecordOpening(w.treasury, stlapi.RecordOpening{IdempotencyKey: w.key(), OpeningID: "ob.ap", OpeningKind: stlapi.OpeningPayable,
		CutoffAt:       kernel.FormatTimestamp(cutoff),
		Source:         stlapi.OpeningSource{Document: "AP-SUP-88", IssuedAt: kernel.FormatTimestamp(cutoff.AddDate(0, 0, -30)), Amount: "2400.00"},
		CounterpartyID: "supplier.ob", Currency: stlRef(w.usd), Amount: "1800.00", EvidenceIDs: []string{w.advice},
		Installments: []stlapi.OpeningInstallment{{Amount: "1800.00", DueAt: kernel.FormatTimestamp(time.Now().Add(20 * 24 * time.Hour))}}})
	w.must(err)
	return w
}

// The response schemas of the reads the workbench's settlement and customs pages use (owner 2026-12-15) say what the
// handlers write: the workbench's types are generated from them. Every answer of the nine list reads — whole,
// narrowed by every filter at once, empty, and a page at a time with the cursor — and of the reads by ID satisfies
// its schema: no member the schema does not name, none it requires absent, every value of the type it says; every
// member a list entry's schema names appears in a real entry. The reads by ID are read on objects in every state the
// fixtures reach; the members of their schemas that no answer held are exactly the ones named here, each with why the
// fixtures do not reach it. An object the caller does not see is answered exactly as one that does not exist: by the
// reads by ID (404 NOT_FOUND at the same path) and by the lists narrowed to it.
func TestSettlementAndCustomsReadsAnswerWhatTheirSchemasSay(t *testing.T) {
	const api = "/api/brant/v1"
	t.Run("stl", func(t *testing.T) {
		w := newStlSchemaFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "stl.lead")
		lead, err := w.stl.GetStatement(w.lead, "st.lead")
		w.must(err)
		purchase, err := w.stl.GetStatement(w.lead, "st.p.lead")
		w.must(err)
		fund, err := w.stl.GetFundRecord(w.lead, "fund.lead")
		w.must(err)
		note, err := w.stl.GetCreditNote(w.lead, "cn.lead")
		w.must(err)
		charge, err := w.stl.GetCharge(w.lead, "ch.lead")
		w.must(err)
		at := func(t time.Time) string { return url.QueryEscape(kernel.FormatTimestamp(t)) }
		due := lead.Installments[len(lead.Installments)-1].DueAt
		listsAnswer(t, p, map[string][]string{
			api + "/stl/settlement_statements": {"", "?kind=sales&status=confirmed&counterparty_id=customer.1&order_id=order.sa&number=" + lead.Number +
				"&from=" + at(lead.ConfirmedAt) + "&until=" + at(lead.ConfirmedAt.Add(time.Second)) + "&q=lead",
				"?kind=purchase&commitment_id=commitment.sa", "?status=reversed", "?q=nothing", "?limit=1"},
			api + "/stl/receivables": {"", "?status=confirmed&counterparty_id=customer.1&order_id=order.sa&number=" + lead.Number +
				"&due_from=" + at(due) + "&due_until=" + at(due.Add(time.Second)) + "&q=lead", "?status=reversed", "?q=nothing", "?limit=1"},
			api + "/stl/payables": {"", "?status=confirmed&counterparty_id=supplier.sa&order_id=order.sa&commitment_id=commitment.sa&number=" +
				purchase.Number + "&due_from=" + at(purchase.Installments[0].DueAt) + "&due_until=" + at(purchase.Installments[0].DueAt.Add(time.Second)) +
				"&q=p.lead", "?q=nothing", "?limit=1"},
			api + "/stl/fund_records": {"", "?direction=in&kind=receipt&status=difference_resolved&counterparty_id=customer.1&number=" + fund.Number +
				"&from=" + at(fund.ValueDate) + "&until=" + at(fund.ValueDate.Add(time.Second)) + "&q=mt103", "?direction=out", "?kind=fx_conversion",
				"?kind=refund", "?q=nothing", "?limit=1"},
			api + "/stl/credit_notes": {"", "?kind=return&status=confirmed&statement_id=st.lead&order_id=order.sa&counterparty_id=customer.1&number=" +
				note.Number + "&from=" + at(note.RequestedAt) + "&until=" + at(note.RequestedAt.Add(time.Second)) + "&q=lead", "?status=requested",
				"?q=nothing", "?limit=1"},
			api + "/stl/charges": {"", "?status=confirmed&source_kind=supplier_bill&source_party_id=forwarder.1&order_id=order.sa" +
				"&cost_component=pre_carriage&number=" + charge.Number + "&from=2026-11-10&until=2026-11-11&q=bill-l", "?status=estimated",
				"?q=nothing", "?limit=1"},
		})
		// The prepayment on order.sc's first stage moved to st.sc's receivable as an application of its own.
		moved := ""
		settled, err := w.stl.GetStatement(w.lead, "st.sc")
		w.must(err)
		for _, a := range settled.Applications {
			if a.MovedFrom == "app.pre" {
				moved = a.ApplicationID
			}
		}
		if moved == "" {
			t.Fatalf("st.sc holds no application moved from app.pre: %+v", settled.Applications)
		}
		paths := func(prefix string, ids ...string) []string {
			out := []string{}
			for _, id := range ids {
				out = append(out, api+prefix+id)
			}
			return out
		}
		scReadsAnswerBut(t, p, map[string][]string{
			api + "/stl/settlement_statements/{id}": paths("/stl/settlement_statements/", "st.lead", "st.eve", "st.solo", "st.p.lead", "st.p.eve", "st.rev",
				"st.sc", "st.sc.rev", "ob.ar", "ob.ap"),
			api + "/stl/receivables/{id}": paths("/stl/receivables/", "st.lead", "st.eve", "st.solo", "st.rev", "st.sc", "ob.ar"),
			api + "/stl/payables/{id}":    paths("/stl/payables/", "st.p.lead", "st.p.eve", "ob.ap"),
			api + "/stl/fund_records/{id}": paths("/stl/fund_records/", "fund.lead", "fund.eve", "fund.solo", "fund.pay", "fund.fx", "fund.rev", "fund.cny",
				"fund.fwd", "fund.agent", "fund.refund", "fund.pre", "ob.pre"),
			api + "/stl/applications/{id}":      paths("/stl/applications/", "app.r", "app.u", "app.fx", "app.cn", "app.ch", "app.agent", "app.pre", "app.ob", "app.pay", moved),
			api + "/stl/credit_notes/{id}":      paths("/stl/credit_notes/", "cn.lead", "cn.eve", "cn.solo", "cn.cross"),
			api + "/stl/charges/{id}":           paths("/stl/charges/", "ch.lead", "ch.eve", "ch.solo", "ch.usd"),
			api + "/stl/order_accounts/{id}":    paths("/stl/order_accounts/", "order.sa", "order.sb", "order.sc"),
			api + "/stl/orders/{id}/settlement": {api + "/stl/orders/order.sa/settlement", api + "/stl/orders/order.sb/settlement", api + "/stl/orders/order.sc/settlement"},
			api + "/stl/opening_balances": {api + "/stl/opening_balances", api + "/stl/opening_balances?cutoff_at=" + at(time.Now().Add(-12*24*time.Hour).Truncate(time.Second)),
				api + "/stl/opening_balances?limit=1"}, // a page, with next (stl-read-followups)
			api + "/stl/opening_balances/{id}": paths("/stl/opening_balances/", "ob.ar", "ob.ap", "ob.pre"),
		}, slices.Concat(
			// A purchase statement's payable adjustments and the purchase invoices of its lines come from CNX's purchase
			// invoices (PurchaseInvoiceRef v1): an adjustment is requested against a reversed invoice matched to a
			// commitment line the statement settles. The composed STL of this test reads CNX's real invoices, of which
			// the stand-in world has none; TestS5RD20PayableAdjustmentAndInvoiceReversed reads both in process.
			[]string{"stl/settlement_statements/{id} adjustments", "stl/settlement_statements/{id} invoices",
				"stl/orders/{id}/settlement payables[].adjustments", "stl/orders/{id}/settlement payables[].invoices",
				"stl/opening_balances items[].balance.adjustments", "stl/opening_balances items[].balance.invoices"},
			scUnder("stl/opening_balances items[].balance.adjustments[].", "adjustment_id", "amount_minor", "basis", "currency", "decided_at", "decided_by",
				"decision_reason", "effective", "evidence_ids", "kind", "net_minor", "number", "purchase_invoice_id", "requested_at", "requested_by",
				"status", "tax_minor", "version"),
			scUnder("stl/opening_balances items[].balance.invoices[].", "colour", "number", "purchase_invoice_id", "red_of", "reversal", "reversed_by", "status"),
			// An allocation by what a consolidation measured (S7-05) needs FUL's loaded container, which the stand-in
			// shipments of this world have none of; TestAllocationByAConsolidationOverHTTP reads one.
			[]string{"stl/charges/{id} allocations[].consolidation"},
			scUnder("stl/charges/{id} allocations[].consolidation.", "consolidation_id", "measure", "version"),
			// No forward exchange contract (S8-01) hedges these orders; TestForwardContractOverHTTP reads both of these.
			[]string{"stl/fund_records/{id} fx.forward_id", "stl/orders/{id}/settlement forwards"},
			scUnder("stl/orders/{id}/settlement forwards[].", "bought_currency", "contract_number", "deliver_from", "deliver_until", "forward_id",
				"hedged_minor", "rate", "sold_currency", "sold_minor_units", "state"),
			// No claim is behind the credit notes and refunds of this world; TestClaimCreditRefundAndOpenClaimBlocksClose reads both over HTTP.
			[]string{"stl/credit_notes/{id} remedy", "stl/credit_notes/{id} remedy.claim_id", "stl/credit_notes/{id} remedy.remedy_id",
				"stl/fund_records/{id} remedy"},
			// No fund record of this world is made from a line of a bank statement (S8-03); TestBankStatementsOverHTTP reads one.
			[]string{"stl/fund_records/{id} statement_line", "stl/fund_records/{id} statement_lines"},
			scUnder("stl/fund_records/{id} statement_line.", "file_id", "line", "side", "statement_id"),
			// The orders of this world are paid by remittance, one against its documents; TestAnOrderPaidByLetterOfCreditOverHTTP reads
			// one paid by letter of credit (S8-01). What we owe a supplier is paid by remittance only: a payable's installment
			// never names an instrument.
			[]string{"stl/orders/{id}/settlement letters_of_credit", "stl/orders/{id}/settlement presentations",
				"stl/orders/{id}/settlement payables[].installments[].instrument"},
			scUnder("stl/order_accounts/{id} conditions[].", "letter_of_credit_ids", "secured_minor"),
			scUnder("stl/orders/{id}/settlement letters_of_credit[].", "covered_minor", "currency", "drawn_minor", "expires_on", "latest_shipment_on",
				"letter_of_credit_id", "number", "status"),
			scUnder("stl/orders/{id}/settlement presentations[].", "amount_minor", "currency", "instrument", "last_day", "letter_of_credit_id",
				"matures_on", "minor_units", "open_discrepancies", "order_id", "presentation_id", "presented_on", "shipment_id", "status")))

		// A purchase statement is written with its flags whether or not CNX shows invoices; a reversed fund record and
		// a moved prepayment are read as such.
		payable := p.get(api+"/stl/payables/{id}", api+"/stl/payables/st.p.lead")
		if payable["invoices_shown"] != true || payable["invoice_reversed"] != false || payable["number"] != purchase.Number || payable["kind"] != "payable" {
			t.Errorf("st.p.lead's payable over HTTP: %v", payable)
		}
		if v := p.get(api+"/stl/fund_records/{id}", api+"/stl/fund_records/fund.rev"); v["status"] != "reversed" || v["reversal"] == nil ||
			v["number"] == nil || v["checked_at"] == nil {
			t.Errorf("fund.rev over HTTP: %v", v)
		}
		if v := p.get(api+"/stl/applications/{id}", api+"/stl/applications/"+moved); v["moved_from"] != "app.pre" || v["settlement_rate"] == nil {
			t.Errorf("the moved prepayment over HTTP: %v", v)
		}
		// An entry of each list holds exactly the members of its stored row.
		for route, want := range map[string][]string{
			api + "/stl/fund_records?q=fund.pay": {"bank_account", "bank_charges_minor", "bank_reference", "counterparty_id", "currency", "direction",
				"fund_record_id", "kind", "minor_units", "number", "received_minor", "recorded_at", "recorded_by", "remitted_minor", "status",
				"updated_at", "value_date", "version"},
			api + "/stl/payables?q=st.p.lead": {"amount_minor", "commitment_ids", "confirmed_at", "counterparty_id", "currency", "installments", "kind",
				"minor_units", "number", "order_ids", "statement_id", "status", "updated_at"},
			api + "/stl/credit_notes?q=cn.solo": {"amount_minor", "basis", "counterparty_id", "credit_note_id", "currency", "decided_by", "kind",
				"minor_units", "order_id", "requested_at", "requested_by", "statement_id", "status", "updated_at", "version"},
		} {
			base, _, _ := strings.Cut(route, "?")
			out := p.get(base, route)
			var entry map[string]any
			for _, v := range out {
				if l, ok := v.([]any); ok && len(l) == 1 {
					entry, _ = l[0].(map[string]any)
				}
			}
			if got := slices.Sorted(maps.Keys(entry)); !slices.Equal(got, want) {
				t.Errorf("GET %s: the entry holds %v, want %v", route, got, want)
			}
		}

		// The east team's reader sees eve's documents and not the lead's: over HTTP a document of the lead is answered
		// exactly as one that does not exist, by the reads by ID and by the lists narrowed to it.
		ann := documentProbe(t, w.platform, w.tenant, "stl.ann")
		if out := ann.get(api+"/stl/settlement_statements", api+"/stl/settlement_statements"); len(scList(out, "statements")) != 2 {
			t.Errorf("the east team lists %v", out)
		}
		ann.get(api+"/stl/fund_records/{id}", api+"/stl/fund_records/fund.eve")
		// A credit note is seen by its own owner's sight, not its statement's: eve's note on the lead's statement is
		// read and listed by the east team, which is refused the statement; the lead's team, which reads the statement,
		// is answered as if the note did not exist.
		if v := ann.get(api+"/stl/credit_notes/{id}", api+"/stl/credit_notes/cn.cross"); v["statement_id"] != "st.lead" || v["counterparty_id"] != "customer.1" {
			t.Errorf("the east team reads eve's note on the lead's statement as %v", v)
		}
		if out := ann.get(api+"/stl/credit_notes", api+"/stl/credit_notes?statement_id=st.lead"); len(scList(out, "credit_notes")) != 1 ||
			brcDig(out, "credit_notes", 0, "credit_note_id") != "cn.cross" {
			t.Errorf("the east team lists the notes of st.lead as %v", out)
		}
		mate := documentProbe(t, w.platform, w.tenant, "stl.mate")
		mate.get(api+"/stl/settlement_statements/{id}", api+"/stl/settlement_statements/st.lead")
		unseenAsMissing(t, mate.client, [][2]string{
			{api + "/stl/credit_notes/cn.cross", api + "/stl/credit_notes/cn.none"},
			{api + "/stl/credit_notes?statement_id=st.lead&status=requested", api + "/stl/credit_notes?statement_id=st.none&status=requested"},
			{api + "/stl/credit_notes?q=cn.cross", api + "/stl/credit_notes?q=cn.none"},
		})
		unseenAsMissing(t, ann.client, [][2]string{
			{api + "/stl/settlement_statements/st.lead", api + "/stl/settlement_statements/st.none"},
			{api + "/stl/receivables/st.lead", api + "/stl/receivables/st.none"},
			{api + "/stl/payables/st.p.lead", api + "/stl/payables/st.none"},
			{api + "/stl/fund_records/fund.lead", api + "/stl/fund_records/fund.none"},
			{api + "/stl/applications/app.r", api + "/stl/applications/app.none"},
			{api + "/stl/credit_notes/cn.lead", api + "/stl/credit_notes/cn.none"},
			{api + "/stl/charges/ch.lead", api + "/stl/charges/ch.none"},
			{api + "/stl/order_accounts/order.sa", api + "/stl/order_accounts/order.none"},
			{api + "/stl/orders/order.sa/settlement", api + "/stl/orders/order.none/settlement"},
			{api + "/stl/opening_balances/ob.ar", api + "/stl/opening_balances/ob.none"},
			{api + "/stl/settlement_statements?number=" + lead.Number, api + "/stl/settlement_statements?number=ARS-199901-99999"},
			{api + "/stl/settlement_statements?q=st.lead", api + "/stl/settlement_statements?q=st.none"},
			{api + "/stl/settlement_statements?order_id=order.sa", api + "/stl/settlement_statements?order_id=order.none"},
			{api + "/stl/settlement_statements?commitment_id=commitment.sa", api + "/stl/settlement_statements?commitment_id=commitment.none"},
			{api + "/stl/receivables?counterparty_id=customer.1", api + "/stl/receivables?counterparty_id=customer.none"},
			{api + "/stl/receivables?number=" + lead.Number, api + "/stl/receivables?number=ARS-199901-99999"},
			{api + "/stl/payables?commitment_id=commitment.sa", api + "/stl/payables?commitment_id=commitment.none"},
			{api + "/stl/payables?number=" + purchase.Number, api + "/stl/payables?number=APS-199901-99999"},
			{api + "/stl/fund_records?number=" + fund.Number, api + "/stl/fund_records?number=RV-199901-99999"},
			{api + "/stl/fund_records?q=mt103-lead", api + "/stl/fund_records?q=mt103-none"},
			{api + "/stl/credit_notes?q=cn.lead", api + "/stl/credit_notes?q=cn.none"},
			{api + "/stl/credit_notes?number=" + note.Number, api + "/stl/credit_notes?number=CN-199901-99999"},
			{api + "/stl/charges?order_id=order.sa", api + "/stl/charges?order_id=order.none"},
			{api + "/stl/charges?number=" + charge.Number, api + "/stl/charges?number=CHG-199901-99999"},
		})
	})

	t.Run("cnx", func(t *testing.T) {
		w := newCnxListFixture(t)
		p := documentProbe(t, w.platform, w.tenant, "doc.c3a")
		b, err := w.cnx.GetDeclaration(w.doc, w.decl["b"])
		w.must(err)
		at := func(t time.Time) string { return url.QueryEscape(kernel.FormatTimestamp(t)) }
		bundle, err := w.cnx.GetBundle(w.doc, w.bundle["a"])
		w.must(err)
		listsAnswer(t, p, map[string][]string{
			api + "/cnx/declaration_cases": {"", "?status=confirmed&shipment_id=ship.lot.b&export_lot_id=lot.b&order_id=order.1&number=" + b.Number +
				"&from=" + at(b.OpenedAt) + "&until=" + at(b.OpenedAt.Add(time.Second)) + "&q=" + w.decl["b"], "?status=released", "?q=nothing", "?limit=1"},
			api + "/cnx/document_bundles": {"", "?status=complete&export_lot_id=lot.a&order_id=order.1&from=" + at(bundle.OpenedAt) + "&until=" +
				at(bundle.OpenedAt.Add(time.Second)) + "&q=lot.a", "?status=incomplete", "?q=nothing", "?limit=1"},
		})
		scReadsAnswerBut(t, p, map[string][]string{
			api + "/cnx/declaration_cases/{id}": {api + "/cnx/declaration_cases/" + w.decl["a"], api + "/cnx/declaration_cases/" + w.decl["b"],
				api + "/cnx/declaration_cases/" + w.decl["c"]},
			api + "/cnx/document_bundles/{id}": {api + "/cnx/document_bundles/" + w.bundle["a"], api + "/cnx/document_bundles/" + w.bundle["b"]},
			api + "/cnx/certificates/{id}": {api + "/cnx/certificates/" + w.cert["de"], api + "/cnx/certificates/" + w.cert["us"],
				api + "/cnx/certificates/" + w.cert["expired"], api + "/cnx/certificates/" + w.cert["pref"]},
		}, slices.Concat(
			// The world of this test stands in for FUL and TRD: its export lots state no currency and its order no sales
			// documents; no line is in a unit POL converts, no declaration is amended by customs or names a customs
			// office, no submission is made by a broker (a PTY service role), no bundle requirement is met by a
			// certificate result or reconciled against an STL credit note or with a party responsible, and no licence
			// copy names an export licence. The tests of those rules read these members in process: TestCNAT02…,
			// TestCNAT03…, TestCNAT06… (cnx_declaration_integration_test.go), TestCNAT14CertificateResults…
			// (cnx_certificate_integration_test.go), cnx_credit_note_integration_test.go, s5r_cnx_integration_test.go.
			scUnder("cnx/declaration_cases/{id} versions[].", "lot_currency", "sales_documents", "sales_documents[].current",
				"sales_documents[].document_sha256", "sales_documents[].kind", "sales_documents[].number", "sales_documents[].order_revision",
				"sales_documents[].signatures", "items[].lines[].conversion.content_hash", "items[].lines[].conversion.id", "items[].lines[].reason",
				"amendments", "amendments[].after", "amendments[].before", "amendments[].item_no", "receipt_id", "customs_office"),
			scUnder("cnx/declaration_cases/{id} submissions[].", "service_role_kind", "submitter.party_id", "submitter.service_role",
				"submitter.service_role.id", "submitter.service_role.revision"),
			[]string{"cnx/document_bundles/{id} checks[].requirements[].certificates"},
			scUnder("cnx/document_bundles/{id} checks[].requirements[].certificates[].", "certificate_id", "covered", "document_sha256", "issuer", "kind",
				"market", "number", "revision", "state", "valid_from", "valid_until"),
			[]string{"cnx/document_bundles/{id} reconciliations[].credit_note", "cnx/document_bundles/{id} reconciliations[].responsibility.party_id"},
			scUnder("cnx/document_bundles/{id} reconciliations[].credit_note.", "amount_minor", "credit_note_id", "currency", "kind", "lot_line_ids",
				"order_id", "statement_id", "version"),
			[]string{"cnx/certificates/{id} revisions[].license_id"}))
		// The certificate list, with a certificate it cannot verify: the expired one's current revision no longer
		// matches its hash. It is an entry that says so and holds nothing of a revision; the read by ID refuses it.
		w.tamperCertificates("UPDATE brant_cnx.certificate_revision SET document_sha256 = repeat('0', 64) WHERE certificate_id = '" + w.cert["expired"] + "'")
		listsAnswer(t, p, map[string][]string{
			api + "/cnx/certificates": {"", "?kind=certificate_of_origin&market=FR&object_kind=export_lot&object_id=lot.a&number=SYN-CO-US&q=syn",
				"?market=DE", "?number=SYN-CO-OLD", "?q=nothing", "?limit=1"},
		})
		broken := scEntry(p.get(api+"/cnx/certificates", api+"/cnx/certificates?number=SYN-CO-OLD"), "certificates", 0)
		if got, want := slices.Sorted(maps.Keys(broken)), []string{"certificate_id", "checked_at", "current_revision", "intact", "issuer", "kind",
			"not_intact_kind", "not_intact_reason", "number", "registered_at", "row_version", "updated_at"}; !slices.Equal(got, want) ||
			broken["intact"] != false || broken["not_intact_kind"] != cnxapi.CertificateRevisionMismatch ||
			broken["not_intact_reason"] != "A certificate revision is not intact" {
			t.Errorf("a certificate that is not intact is listed %v", broken)
		}
		// The schema states the closed set not_intact_kind is of.
		kinds, _ := brcDig(p.schema(api+"/cnx/certificates"), "properties", "certificates", "items", "properties", "not_intact_kind", "enum").([]any)
		if !slices.Equal(kinds, []any{cnxapi.CertificateNoRevision, cnxapi.CertificateRevisionMismatch, cnxapi.CertificateUnreadable}) {
			t.Errorf("the schema says not_intact_kind is one of %v", kinds)
		}
		if status, out := p.client.do("GET", api+"/cnx/certificates/"+w.cert["expired"], nil); status != http.StatusUnprocessableEntity ||
			out["code"] != kernel.CodeReferenceInvalid {
			t.Errorf("the read by ID of a certificate that is not intact: %d %v", status, out)
		}
		released := p.get(api+"/cnx/declaration_cases/{id}", api+"/cnx/declaration_cases/"+w.decl["a"])
		if released["customs_released"] != true || released["declaration_number"] != "SYN-DECL-lot.a" || released["number"] == nil ||
			len(scList(released, "receipts")) != 1 || released["exported_at"] == nil {
			t.Errorf("the released case over HTTP: %v", released)
		}
		if draft := p.get(api+"/cnx/declaration_cases/{id}", api+"/cnx/declaration_cases/"+w.decl["c"]); draft["number"] != nil ||
			draft["customs_released"] != false || draft["status"] != "draft" {
			t.Errorf("the draft over HTTP: %v", draft)
		}
		entry := scEntry(p.get(api+"/cnx/declaration_cases", api+"/cnx/declaration_cases?status=released"), "declaration_cases", 0)
		if got, want := slices.Sorted(maps.Keys(entry)), []string{"attempt", "current_version", "declaration_id", "declaration_number", "export_lot_id",
			"exported_at", "mapping", "number", "opened_at", "opened_by", "order_id", "row_version", "shipment_id", "status", "updated_at"}; !slices.Equal(got, want) {
			t.Errorf("a released case's entry holds %v, want %v", got, want)
		}

		// The three objects are the company's: a reader whose data scope is its own reads them; another company is
		// answered as if they did not exist.
		own := documentProbe(t, w.platform, w.tenant, "cnx.own")
		own.get(api+"/cnx/declaration_cases/{id}", api+"/cnx/declaration_cases/"+w.decl["a"])
		if out := own.get(api+"/cnx/certificates", api+"/cnx/certificates"); len(scList(out, "certificates")) != 4 {
			t.Errorf("an own-scope reader lists %v", out)
		}
		is := newIssuer(t)
		handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
		w.must(err)
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		outside := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.B", "cnx.outside", "human")}
		if status, out := outside.do("GET", api+"/cnx/declaration_cases", nil); status != http.StatusOK || len(out) != 1 || out["ok"] != true {
			t.Errorf("another company lists %d %v", status, out)
		}
		unseenAsMissing(t, outside, [][2]string{
			{api + "/cnx/declaration_cases/" + w.decl["a"], api + "/cnx/declaration_cases/dcl-none"},
			{api + "/cnx/document_bundles/" + w.bundle["a"], api + "/cnx/document_bundles/dbn-none"},
			{api + "/cnx/certificates/" + w.cert["de"], api + "/cnx/certificates/crt-none"},
			{api + "/cnx/declaration_cases?number=" + b.Number, api + "/cnx/declaration_cases?number=DEC-1999-999999"},
			{api + "/cnx/declaration_cases?shipment_id=ship.lot.a", api + "/cnx/declaration_cases?shipment_id=ship.none"},
			{api + "/cnx/document_bundles?export_lot_id=lot.a", api + "/cnx/document_bundles?export_lot_id=lot.none"},
			{api + "/cnx/certificates?number=SYN-CO-DE", api + "/cnx/certificates?number=SYN-CO-NONE"},
			{api + "/cnx/certificates?q=syn", api + "/cnx/certificates?q=nothing"},
		})
	})
}
