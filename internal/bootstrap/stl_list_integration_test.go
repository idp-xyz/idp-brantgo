//go:build integration

package bootstrap_test

import (
	"context"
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

// stlListFixture is the documents of the settlement list tests and of their schema test, in the world of the
// settlement numbers (stand-ins for TRD, FUL and PUR; order.sa of customer.1 with shipment.60 and shipment.40 and
// PUR's commitment.sa, delivery.sa) with a second order, order.sb of customer.2 (shipment.sb of 30, shipment.rev of
// 20; commitment.sb of supplier.sb, delivery.sb). Three people write, each owning what it writes: the lead (company
// scope, team fin), eve (company scope, team east) and solo (own scope, team west; it cites its own evidence and its
// own party customer.solo, since it sees no one else's). In the order they were last changed, oldest first:
//
//	statements    st.p.lead (lead, purchase, supplier.sa), st.p.eve (eve, purchase, supplier.sb), st.solo (solo, sales,
//	              order.sa; a credit note requested), st.rev (lead, sales, order.sb; reversed), st.lead (lead, sales,
//	              order.sa; a credit note confirmed), st.eve (eve, sales, order.sb; a credit note rejected)
//	fund records  fund.eve (eve, receipt of customer.2), fund.solo (solo, receipt of customer.solo), fund.pay (lead,
//	              payment to supplier.sa in CNY), fund.fx (eve, conversion of fund.eve), fund.lead (lead, receipt of
//	              customer.1 with a difference, resolved), fund.rev (solo, receipt, reversed)
//	credit notes  cn.solo (solo, requested), cn.cross (requested by eve, of team east, on the lead's statement st.lead:
//	              the note's owner is not its statement's), cn.lead (lead, return, confirmed), cn.eve (eve, price
//	              allowance, rejected)
//	charges       ch.solo (solo, an internal estimate, order.sa), ch.lead (lead, billed and confirmed, order.sa),
//	              ch.eve (eve, billed, shipment.sb of order.sb)
//
// Readers: ann (team scope, east), mate (team scope, fin), outside (company.B), none (no stl.read).
type stlListFixture struct {
	*stlNumberWorld
	lead, eve, solo, ann, mate, outside, none context.Context
	adviceSolo                                string // solo's own bank advice: an own-scope actor cites what it sees
}

// stlReaders is what a reader of the settlement lists holds; stlWriters what the three owners hold: every permission
// of the harness and those of the documents they write.
var (
	stlReaders = []string{stlapi.PermissionRead, stlapi.PermissionAudit}
	stlWriters = slices.Concat(allPermissions, stlReaders, []string{stlapi.CommandConfirmSettlement, stlapi.CommandRecordFund,
		stlapi.CommandRequestCreditNote, stlapi.CommandRecordCharge, "number.issue"})
)

const (
	stlEarly = "2026-03-01T00:00:00.000000Z" // the value date of fund.lead
	stlLate  = "2026-09-01T00:00:00.000000Z" // the value date of fund.pay
)

func newStlListFixture(t *testing.T) *stlListFixture {
	t.Helper()
	w := &stlListFixture{stlNumberWorld: newStlNumberWorld(t)}
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.lead = human("company.A", "stl.lead", authorization.DataScopeCompany, "fin", stlWriters)
	w.eve = human("company.A", "stl.eve", authorization.DataScopeCompany, "east", stlWriters)
	w.solo = human("company.A", "stl.solo", "own", "west", stlWriters)
	w.ann = human("company.A", "stl.ann", authorization.DataScopeTeam, "east", stlReaders)
	w.mate = human("company.A", "stl.mate", authorization.DataScopeTeam, "fin", stlReaders)
	w.outside = human("company.B", "stl.outside", authorization.DataScopeCompany, "", stlReaders)
	w.none = human("company.A", "stl.none", authorization.DataScopeCompany, "", []string{stlapi.PermissionAudit})

	w.party(w.editor, "supplier.sb", true, "evidence")
	w.adviceSolo = w.source(w.solo, "advice.solo", "合成银行入账通知（solo 自己登记）")
	w.party(w.solo, "customer.solo", true, w.adviceSolo)
	sb := w.activeOrder("order.sb", "customer.2", w.usd, payStage("P1", "order_confirmed", "10000"),
		stl.OrderStage{StageID: "P2", Trigger: "after_shipment", Days: 30, Percent: "80", AmountMinor: "40000"})
	sb.Analysis = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: "CNY", Rate: "7.0", CurrencyRevision: w.cny.Revision}
	sb.NetMinor = "50000"
	w.orders.put(sb)
	w.ful.shipped(sb, "shipment.sb", "30", "30000", time.Now().Add(-36*time.Hour))
	w.ful.shipped(sb, "shipment.rev", "20", "20000", time.Now().Add(-30*time.Hour))
	w.ful.shipped(sb, "shipment.new", "1", "1000", time.Now().Add(-6*time.Hour)) // settled by no statement of the fixture
	w.pur.bought(sb, "commitment.sb", "supplier.sb", "delivery.sb", "50", "150000")

	confirm := func(ctx context.Context, cmd stlapi.ConfirmSettlement) {
		t.Helper()
		_, err := w.stl.ConfirmSettlement(ctx, cmd)
		w.must(err)
	}
	confirm(w.lead, salesCmd(w.key(), "st.lead", "shipment.60"))
	confirm(w.eve, salesCmd(w.key(), "st.eve", "shipment.sb"))
	confirm(w.solo, salesCmd(w.key(), "st.solo", "shipment.40"))
	confirm(w.lead, w.purchaseCmd("st.p.lead"))
	confirm(w.eve, stlapi.ConfirmSettlement{IdempotencyKey: w.key(), StatementID: "st.p.eve", StatementKind: stlapi.StatementPurchase,
		Sources: []stlapi.SettlementSourceRef{{DeliveryID: "delivery.sb", LineID: "L1", Version: 1}}})
	confirm(w.lead, salesCmd(w.key(), "st.rev", "shipment.rev"))

	record := func(ctx context.Context, cmd stlapi.RecordFund) {
		t.Helper()
		_, err := w.stl.RecordFund(ctx, cmd)
		w.must(err)
	}
	lead := w.receiptCmd("fund.lead", "990.00")
	lead.RemittedAmount, lead.ValueDate, lead.BankReference = "1000.00", stlEarly, "MT103-LEAD"
	record(w.lead, lead)
	eve := w.receiptCmd("fund.eve", "300.00")
	eve.CounterpartyID = "customer.2"
	record(w.eve, eve)
	record(w.solo, w.soloReceipt("fund.solo", "50.00"))
	record(w.lead, stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: "fund.pay", FundKind: stlapi.FundPayment, CounterpartyID: "supplier.sa",
		Currency: stlRef(w.cny), BankAccount: stlRef(w.bankPay), ReceivedAmount: "4000.00", ValueDate: stlLate, BankReference: "pay.fund.pay",
		EvidenceIDs: []string{w.advice}})
	record(w.eve, stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: "fund.fx", FundKind: stlapi.FundFXConversion, SourceFundRecordID: "fund.eve",
		Currency: stlRef(w.cny), BankAccount: stlRef(w.bankCNY), ReceivedAmount: "700.00", ValueDate: kernel.FormatTimestamp(time.Now()),
		BankReference: "fx.fund.fx", EvidenceIDs: []string{w.advice}, FX: &stlapi.FXSale{SoldAmount: "100.00", BankRate: "7.0"}})
	record(w.solo, w.soloReceipt("fund.rev", "10.00"))

	credit := func(ctx context.Context, id, statement, order, kind, amount string) {
		t.Helper()
		_, err := w.requestCredit(ctx, id, statement, order, kind, amount)
		w.must(err)
	}
	credit(w.lead, "cn.lead", "st.lead", "order.sa", stlapi.CreditReturn, "10.00")
	credit(w.eve, "cn.eve", "st.eve", "order.sb", stlapi.CreditPriceAllowance, "5.00")
	w.soloCredit("cn.solo")
	credit(w.eve, "cn.cross", "st.lead", "order.sa", stlapi.CreditPriceAllowance, "2.00")

	charge := func(ctx context.Context, cmd stlapi.RecordCharge) {
		t.Helper()
		_, err := w.record(ctx, cmd)
		w.must(err)
	}
	charge(w.lead, w.estimate("ch.lead", "OFFER-L", "500.00", orderTarget("order.sa")))
	e := w.estimate("ch.eve", "OFFER-E", "80.00", shipmentTarget("order.sb", "shipment.sb"))
	e.CostComponent = stlapi.ComponentMainCarriage
	charge(w.eve, e)
	own := w.estimate("ch.solo", "", "20.00", orderTarget("order.sa"))
	own.Source, own.CostComponent, own.OccurredOn, own.AnalysisOn = stlapi.ChargeSource{Kind: stlapi.ChargeSourceInternal}, stlapi.ComponentOther,
		"2026-12-01", "2026-12-01"
	charge(w.solo, own)

	// What changed afterwards, in this order: the order of the lists.
	_, err := w.reverse(w.treasury2, "st.rev", 1)
	w.must(err)
	_, err = w.resolve(w.manager, "fund.lead", 1, "10.00")
	w.must(err)
	_, err = w.stl.ReverseFund(w.treasury2, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.rev", ExpectedVersion: 1,
		Reason: "银行退回（合成）", EvidenceIDs: []string{w.advice}})
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.lead", 1, stlapi.DecisionConfirm)
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.eve", 1, stlapi.DecisionReject)
	w.must(err)
	charge(w.lead, w.billOf("ch.lead", 1, "BILL-L", "650.00", "2026-11-10"))
	_, err = w.confirmCharge(w.treasury, "ch.lead", 2)
	w.must(err)
	charge(w.eve, w.billOf("ch.eve", 1, "BILL-E", "90.00", "2026-11-20"))
	return w
}

// soloReceipt is fund.record of a USD receipt from solo's own party, resting on solo's own evidence.
func (w *stlListFixture) soloReceipt(id, received string) stlapi.RecordFund {
	cmd := w.receiptCmd(id, received)
	cmd.CounterpartyID, cmd.EvidenceIDs = "customer.solo", []string{w.adviceSolo}
	return cmd
}

// soloCredit has solo request a price allowance of 1.00 on its statement st.solo.
func (w *stlListFixture) soloCredit(id string) {
	w.t.Helper()
	_, err := w.stl.RequestCreditNote(w.solo, stlapi.RequestCreditNote{IdempotencyKey: w.key(), CreditNoteID: id, CreditKind: stlapi.CreditPriceAllowance,
		OrderID: "order.sa", StatementID: "st.solo", Amount: "1.00", Basis: "合成：协商折让", EvidenceIDs: []string{w.adviceSolo}})
	w.must(err)
}

// stlTampered runs statements on table as the migrator, in the world's company and with the table's guards lifted
// for those statements only: a state of stored rows no command reaches on purpose (two rows changed at one instant).
func stlTampered(w *world, table string, statements ...string) {
	w.t.Helper()
	ctx := context.Background()
	tx, err := migratorOf(w.t).Begin(ctx)
	w.must(err)
	defer func() { _ = tx.Rollback(ctx) }()
	all := append([]string{"SELECT set_config('app.tenant_id', '" + w.tenant + "', true), set_config('app.company_id', 'company.A', true)",
		"ALTER TABLE " + table + " DISABLE TRIGGER USER"}, statements...)
	for _, sql := range append(all, "ALTER TABLE "+table+" ENABLE TRIGGER USER") {
		_, err = tx.Exec(ctx, sql)
		w.must(err)
	}
	w.must(tx.Commit(ctx))
}

// scListedIDs asks list for the whole page of q as ctx and returns its IDs in order.
func scListedIDs[Q, P any](t *testing.T, ctx context.Context, list func(context.Context, Q) (P, error), q Q, ids func(P) []string) []string {
	t.Helper()
	p, err := list(ctx, q)
	if err != nil {
		t.Fatalf("%+v: %v", q, err)
	}
	return ids(p)
}

func stlStatementIDs(p stlapi.StatementPage) []string {
	out := []string{}
	for _, e := range p.Statements {
		out = append(out, e.StatementID)
	}
	return out
}

func stlReceivableIDs(p stlapi.ReceivablePage) []string {
	out := []string{}
	for _, e := range p.Receivables {
		out = append(out, e.StatementID)
	}
	return out
}

func stlPayableIDs(p stlapi.PayablePage) []string {
	out := []string{}
	for _, e := range p.Payables {
		out = append(out, e.StatementID)
	}
	return out
}

func stlFundIDs(p stlapi.FundRecordPage) []string {
	out := []string{}
	for _, e := range p.FundRecords {
		out = append(out, e.FundRecordID)
	}
	return out
}

func stlCreditNoteIDs(p stlapi.CreditNotePage) []string {
	out := []string{}
	for _, e := range p.CreditNotes {
		out = append(out, e.CreditNoteID)
	}
	return out
}

func stlChargeIDs(p stlapi.ChargePage) []string {
	out := []string{}
	for _, e := range p.Charges {
		out = append(out, e.ChargeID)
	}
	return out
}

// stlListCallers are the callers the settlement lists are checked for: the three owners, the two team readers,
// another company, the role-template people of the world, and the AI, system and other-tenant callers.
func (w *stlListFixture) callers() []listCaller {
	return append([]listCaller{{"the lead", w.lead}, {"the east owner", w.eve}, {"an own-scope owner", w.solo}, {"the east team", w.ann},
		{"the lead's team", w.mate}, {"another company", w.outside}, {"treasury", w.treasury}, {"the credit manager", w.manager}},
		otherCallers(w.world, "stl", stlReaders)...)
}

// scExpectLists fails unless list answers each named caller the IDs it is to see, in order.
func scExpectLists(t *testing.T, what string, callers []listCaller, list func(context.Context) []string, want map[string][]string) {
	t.Helper()
	for _, c := range callers {
		w, ok := want[c.name]
		if !ok {
			continue
		}
		if got := list(c.ctx); !slices.Equal(got, w) {
			t.Errorf("%s: %s lists %v, want %v (most recently changed first)", what, c.name, got, w)
		}
	}
}

// refusedAndAudited fails unless each of n refused queries of command and at least one answered one are in STL's
// audit trail.
func (w *stlListFixture) refusedAndAudited(command string, n int) {
	w.t.Helper()
	trail, err := w.stl.Audit(w.lead)
	w.must(err)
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
		w.t.Errorf("%s: %d refused and %d answered entries in the audit trail, want %d refused", command, refused, read, n)
	}
}

// settlement_statement.list (GET /stl/settlement_statements): a page of the statements the caller sees, most
// recently changed first. A statement is listed to a caller exactly when settlement_statement.get shows it — its
// confirmer within the caller's data scope, for the company, the team, the owner, another company and another tenant
// alike — and an entry states what the read by ID shows of the stored row. Each filter narrows, the cursor pages, a
// refused query is audited, and a caller without stl.read is refused.
func TestStatementListFollowsTheReadByID(t *testing.T) {
	w := newStlListFixture(t)
	callers := w.callers()
	universe := []string{"st.lead", "st.eve", "st.solo", "st.p.lead", "st.p.eve", "st.rev"}
	list := func(ctx context.Context, q stlapi.StatementListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListStatements, q, stlStatementIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, stlapi.StatementListQuery{}) }
	sameSight(t, "statement", callers, universe, all, func(ctx context.Context, id string) error {
		_, err := w.stl.GetStatement(ctx, id)
		return err
	})
	whole := []string{"st.eve", "st.lead", "st.rev", "st.solo", "st.p.eve", "st.p.lead"}
	scExpectLists(t, "statements", callers, all, map[string][]string{
		"the lead": whole, "the east owner": whole, "treasury": whole, "a system actor": whole,
		"an own-scope owner":           {"st.solo"},
		"the east team":                {"st.eve", "st.p.eve"},
		"the lead's team":              {"st.lead", "st.rev", "st.p.lead"},
		"an AI actor of the east team": {"st.eve", "st.p.eve"},
		"another company":              {}, "another tenant": {},
	})

	// Every entry states what the read by ID shows of the statement's row.
	page, err := w.stl.ListStatements(w.lead, stlapi.StatementListQuery{})
	w.must(err)
	numbers := map[string]string{}
	for _, e := range page.Statements {
		v, err := w.stl.GetStatement(w.lead, e.StatementID)
		w.must(err)
		if e.Number == "" || e.Number != v.Number || e.Kind != v.Kind || e.Status != v.Status || e.Version != v.Version ||
			e.CounterpartyID != v.CounterpartyID || e.OrderID != v.OrderID || e.OrderRevision != v.OrderRevision || !e.ShippedAt.Equal(v.ShippedAt) ||
			e.Currency != v.Currency || e.NetMinor != v.NetMinor || e.TaxMinor != v.TaxMinor || e.AmountMinor != v.AmountMinor ||
			e.OpeningID != v.OpeningID || e.ConfirmedBy != v.ConfirmedBy || !e.ConfirmedAt.Equal(v.ConfirmedAt) || e.UpdatedAt.Before(e.ConfirmedAt) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		orders, commitments := []string{}, []string{}
		for _, l := range v.Lines {
			if v.Kind == stlapi.StatementPurchase {
				orders, commitments = append(orders, l.OrderID), append(commitments, l.CommitmentID)
			}
		}
		if !slices.Equal(append([]string{}, e.OrderIDs...), orders) || !slices.Equal(append([]string{}, e.CommitmentIDs...), commitments) {
			t.Errorf("%s lists the orders %v and commitments %v, its lines are of %v and %v", e.StatementID, e.OrderIDs, e.CommitmentIDs, orders, commitments)
		}
		numbers[e.StatementID] = e.Number
	}
	byID := map[string]stlapi.StatementSummary{}
	for _, e := range page.Statements {
		byID[e.StatementID] = e
	}
	if e := byID["st.lead"]; e.Kind != stlapi.StatementSales || e.Status != stlapi.StatementConfirmed || e.Version != 4 || e.CounterpartyID != "customer.1" ||
		e.OrderID != "order.sa" || e.Currency != "USD" || e.MinorUnits != 2 || e.AmountMinor != "60000" || e.NetMinor != "60000" || e.TaxMinor != "0" ||
		e.ShippedAt.IsZero() || e.ConfirmedBy.ID != "stl.lead" || !e.UpdatedAt.After(e.ConfirmedAt) || len(e.OrderIDs) != 0 || len(e.CommitmentIDs) != 0 {
		t.Errorf("st.lead is listed %+v", e)
	}
	if e := byID["st.p.eve"]; e.Kind != stlapi.StatementPurchase || e.CounterpartyID != "supplier.sb" || e.OrderID != "" || e.OrderRevision != 0 ||
		e.Currency != "CNY" || e.AmountMinor != "150000" || !e.ShippedAt.IsZero() || !slices.Equal(e.OrderIDs, []string{"order.sb"}) ||
		!slices.Equal(e.CommitmentIDs, []string{"commitment.sb"}) || !e.UpdatedAt.Equal(e.ConfirmedAt) {
		t.Errorf("st.p.eve is listed %+v", e)
	}
	if e := byID["st.rev"]; e.Status != stlapi.StatementReversed || e.Version != 2 || e.Number == "" {
		t.Errorf("st.rev is listed %+v", e)
	}

	// Each filter narrows.
	confirmed := kernel.FormatTimestamp(byID["st.solo"].ConfirmedAt)
	for _, c := range []struct {
		q    stlapi.StatementListQuery
		want []string
	}{
		{stlapi.StatementListQuery{Kind: stlapi.StatementSales}, []string{"st.eve", "st.lead", "st.rev", "st.solo"}},
		{stlapi.StatementListQuery{Kind: stlapi.StatementPurchase}, []string{"st.p.eve", "st.p.lead"}},
		{stlapi.StatementListQuery{Status: stlapi.StatementReversed}, []string{"st.rev"}},
		{stlapi.StatementListQuery{Status: stlapi.StatementConfirmed, Kind: stlapi.StatementSales}, []string{"st.eve", "st.lead", "st.solo"}},
		{stlapi.StatementListQuery{CounterpartyID: "customer.2"}, []string{"st.eve", "st.rev"}},
		{stlapi.StatementListQuery{CounterpartyID: "supplier.sa"}, []string{"st.p.lead"}},
		{stlapi.StatementListQuery{CounterpartyID: "customer.none"}, []string{}},
		{stlapi.StatementListQuery{OrderID: "order.sa"}, []string{"st.lead", "st.solo", "st.p.lead"}},
		{stlapi.StatementListQuery{OrderID: "order.sb", Kind: stlapi.StatementPurchase}, []string{"st.p.eve"}},
		{stlapi.StatementListQuery{OrderID: "order.none"}, []string{}},
		{stlapi.StatementListQuery{CommitmentID: "commitment.sa"}, []string{"st.p.lead"}},
		{stlapi.StatementListQuery{CommitmentID: "commitment.none"}, []string{}},
		{stlapi.StatementListQuery{Number: numbers["st.p.eve"]}, []string{"st.p.eve"}},
		{stlapi.StatementListQuery{Number: "ARS-199901-99999"}, []string{}},
		{stlapi.StatementListQuery{From: confirmed}, []string{"st.rev", "st.solo", "st.p.eve", "st.p.lead"}},
		{stlapi.StatementListQuery{Until: confirmed}, []string{"st.eve", "st.lead"}},
		{stlapi.StatementListQuery{From: confirmed, Until: kernel.FormatTimestamp(byID["st.p.lead"].ConfirmedAt)}, []string{"st.solo"}},
		{stlapi.StatementListQuery{Until: "0001-01-01T00:00:00Z"}, []string{}},
		{stlapi.StatementListQuery{Search: "P.LEAD"}, []string{"st.p.lead"}},
		{stlapi.StatementListQuery{Search: strings.ToLower(numbers["st.rev"])}, []string{"st.rev"}},
		{stlapi.StatementListQuery{Search: "st%"}, []string{}},
		{stlapi.StatementListQuery{Kind: stlapi.StatementSales, Status: stlapi.StatementConfirmed, CounterpartyID: "customer.1", OrderID: "order.sa",
			Number: numbers["st.solo"], From: confirmed, Search: "solo"}, []string{"st.solo"}},
	} {
		if got := list(w.lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// A filter does not widen what a caller sees.
	if got := list(w.ann, stlapi.StatementListQuery{OrderID: "order.sa"}); len(got) != 0 {
		t.Errorf("the east team lists the statements of order.sa: %v", got)
	}
	if got := list(w.solo, stlapi.StatementListQuery{Number: numbers["st.lead"]}); len(got) != 0 {
		t.Errorf("an own-scope actor lists the lead's statement by its number: %v", got)
	}

	// Paging: two at a time to the end, while a statement not yet met changes (a credit note is requested on st.solo:
	// it moves to the front and is not met in this pass) and a new one is confirmed (st.new, of shipment.new): no
	// statement twice, none of the others missed.
	first, err := w.stl.ListStatements(w.lead, stlapi.StatementListQuery{Limit: 2})
	w.must(err)
	if got := stlStatementIDs(first); !slices.Equal(got, whole[:2]) || first.Next == "" {
		t.Fatalf("the first page %v, next %q", got, first.Next)
	}
	w.soloCredit("cn.solo.2")
	_, err = w.stl.ConfirmSettlement(w.eve, salesCmd(w.key(), "st.new", "shipment.new"))
	w.must(err)
	met, next := stlStatementIDs(first), first.Next
	for next != "" {
		p, err := w.stl.ListStatements(w.lead, stlapi.StatementListQuery{Limit: 2, After: next})
		w.must(err)
		if len(p.Statements) == 0 || len(p.Statements) > 2 {
			t.Fatalf("a page of %d after %q", len(p.Statements), next)
		}
		met, next = append(met, stlStatementIDs(p)...), p.Next
	}
	if want := []string{"st.eve", "st.lead", "st.rev", "st.p.eve", "st.p.lead"}; !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v (st.solo changed, st.new is new: both are before the first page now)", met, want)
	}
	if got := all(w.lead); !slices.Equal(got, []string{"st.new", "st.solo", "st.eve", "st.lead", "st.rev", "st.p.eve", "st.p.lead"}) {
		t.Errorf("after the change the list is %v", got)
	}

	// Refusals, each audited; a caller without stl.read.
	bad := []stlapi.StatementListQuery{{Kind: "opening"}, {Status: "open"}, {CounterpartyID: "a b"}, {OrderID: "-o"}, {CommitmentID: "c/1"},
		{Number: "ars-1"}, {From: "2026-12-01"}, {Until: "yesterday"}, {From: confirmed, Until: confirmed}, {From: stlLate, Until: stlEarly},
		{Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.stl.ListStatements(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.stl.ListStatements(w.lead, stlapi.StatementListQuery{From: confirmed, Until: confirmed})
	wantRefused(t, "an empty period", err, kernel.CodeSchemaInvalid, "/until")
	_, err = w.stl.ListStatements(w.none, stlapi.StatementListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	w.refusedAndAudited(stlapi.CommandListStatements, len(bad)+1)
}

// receivable.list and payable.list (GET /stl/receivables, GET /stl/payables): the sales statements as receivables
// and the purchase statements as payables, each listed to a caller exactly when receivable.get or payable.get shows
// it, with the installments as stored; each filter narrows — the due period among them — the cursor pages, a refused
// query is audited, and a caller without stl.read is refused.
func TestReceivableAndPayableListsFollowTheReadsByID(t *testing.T) {
	w := newStlListFixture(t)
	callers := w.callers()
	universe := []string{"st.lead", "st.eve", "st.solo", "st.p.lead", "st.p.eve", "st.rev"}
	receivables := func(ctx context.Context, q stlapi.BalanceListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListReceivables, q, stlReceivableIDs)
	}
	payables := func(ctx context.Context, q stlapi.BalanceListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListPayables, q, stlPayableIDs)
	}
	allReceivables := func(ctx context.Context) []string { return receivables(ctx, stlapi.BalanceListQuery{}) }
	allPayables := func(ctx context.Context) []string { return payables(ctx, stlapi.BalanceListQuery{}) }
	// A purchase statement is no receivable and a sales statement no payable: the read by ID answers NOT_FOUND,
	// and the list leaves it out.
	sameSight(t, "receivable", callers, universe, allReceivables, func(ctx context.Context, id string) error {
		_, err := w.stl.GetReceivable(ctx, id)
		return err
	})
	sameSight(t, "payable", callers, universe, allPayables, func(ctx context.Context, id string) error {
		_, err := w.stl.GetPayable(ctx, id)
		return err
	})
	sales := []string{"st.eve", "st.lead", "st.rev", "st.solo"}
	scExpectLists(t, "receivables", callers, allReceivables, map[string][]string{
		"the lead": sales, "the east owner": sales, "a system actor": sales,
		"an own-scope owner": {"st.solo"}, "the east team": {"st.eve"}, "the lead's team": {"st.lead", "st.rev"},
		"an AI actor of the east team": {"st.eve"}, "another company": {}, "another tenant": {},
	})
	purchases := []string{"st.p.eve", "st.p.lead"}
	scExpectLists(t, "payables", callers, allPayables, map[string][]string{
		"the lead": purchases, "the east owner": purchases, "a system actor": purchases,
		"an own-scope owner": {}, "the east team": {"st.p.eve"}, "the lead's team": {"st.p.lead"},
		"an AI actor of the east team": {"st.p.eve"}, "another company": {}, "another tenant": {},
	})

	// Every entry states what the read by ID shows of the stored rows: the statement and its installments.
	rp, err := w.stl.ListReceivables(w.lead, stlapi.BalanceListQuery{})
	w.must(err)
	due := map[string]time.Time{}
	numbers := map[string]string{}
	for _, e := range rp.Receivables {
		v, err := w.stl.GetReceivable(w.lead, e.StatementID)
		w.must(err)
		if e.Number == "" || e.Number != v.Number || e.Kind != v.Kind || e.Kind != stlapi.TargetReceivable || e.Status != v.Status ||
			e.CounterpartyID != v.CounterpartyID || e.OrderID != v.OrderID || e.OrderID == "" || e.OrderRevision != v.OrderRevision ||
			e.Currency != v.Currency || e.AmountMinor != v.AmountMinor || e.OpeningID != "" || !e.ConfirmedAt.Equal(v.ConfirmedAt) ||
			len(e.Installments) != len(v.Installments) || len(e.Installments) == 0 || e.MinorUnits != 2 || e.UpdatedAt.Before(e.ConfirmedAt) {
			t.Fatalf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		for i, x := range e.Installments {
			y := v.Installments[i]
			if x.Seq != y.Seq || x.StageID != y.StageID || x.Trigger != y.Trigger || x.Days != y.Days || x.ReleaseControl != y.ReleaseControl ||
				x.Instrument != y.Instrument || x.AmountMinor != y.AmountMinor || !x.DueAt.Equal(y.DueAt) || x.DueAt.IsZero() {
				t.Errorf("%s: the installment %+v is not what the read by ID shows: %+v", e.StatementID, x, y)
			}
		}
		due[e.StatementID], numbers[e.StatementID] = e.Installments[len(e.Installments)-1].DueAt, e.Number
	}
	pp, err := w.stl.ListPayables(w.lead, stlapi.BalanceListQuery{})
	w.must(err)
	for _, e := range pp.Payables {
		v, err := w.stl.GetPayable(w.lead, e.StatementID)
		w.must(err)
		st, err := w.stl.GetStatement(w.lead, e.StatementID)
		w.must(err)
		if e.Number == "" || e.Number != v.Number || e.Kind != v.Kind || e.Kind != stlapi.TargetPayable || e.Status != v.Status ||
			e.CounterpartyID != v.CounterpartyID || e.Currency != v.Currency || e.AmountMinor != v.AmountMinor || e.OpeningID != "" ||
			!e.ConfirmedAt.Equal(v.ConfirmedAt) || len(e.Installments) != 1 || len(v.Installments) != 1 || e.MinorUnits != 2 ||
			!slices.Equal(e.OrderIDs, []string{st.Lines[0].OrderID}) || !slices.Equal(e.CommitmentIDs, []string{st.Lines[0].CommitmentID}) {
			t.Fatalf("the entry %+v is not what the reads by ID show: %+v, %+v", e, v, st.Lines)
		}
		if x, y := e.Installments[0], v.Installments[0]; x.Seq != y.Seq || x.AmountMinor != y.AmountMinor || !x.DueAt.Equal(y.DueAt) || x.DueAt.IsZero() ||
			y.StageID != "" {
			t.Errorf("%s: the installment %+v is not what the read by ID shows: %+v", e.StatementID, x, y)
		}
		due[e.StatementID], numbers[e.StatementID] = e.Installments[0].DueAt, e.Number
	}
	if e := rp.Receivables[1]; e.StatementID != "st.lead" || len(e.Installments) != 2 || e.Installments[0].StageID != "P1" ||
		e.Installments[1].StageID != "P2" || e.Installments[1].Days != 30 || e.Installments[1].Trigger != "after_shipment" ||
		e.Installments[0].AmountMinor != "20000" || e.Installments[1].AmountMinor != "40000" {
		t.Errorf("st.lead's receivable is listed %+v", e)
	}

	// Each filter narrows. A receivable's last installment (stage P2) falls due 30 days after its shipment left:
	// st.lead's first, then st.eve's, st.rev's and st.solo's; the first installments of st.lead and st.eve (stage P1)
	// were due when their shipments left.
	at := func(t time.Time) string { return kernel.FormatTimestamp(t) }
	for _, c := range []struct {
		q    stlapi.BalanceListQuery
		want []string
	}{
		{stlapi.BalanceListQuery{Status: stlapi.StatementReversed}, []string{"st.rev"}},
		{stlapi.BalanceListQuery{Status: stlapi.StatementConfirmed}, []string{"st.eve", "st.lead", "st.solo"}},
		{stlapi.BalanceListQuery{Open: true}, []string{"st.eve", "st.lead", "st.solo"}}, // TestAgingAddsUpToTheReadsByID pays some of them
		{stlapi.BalanceListQuery{Open: true, Status: stlapi.StatementReversed}, []string{}},
		{stlapi.BalanceListQuery{Currency: "USD"}, []string{"st.eve", "st.lead", "st.rev", "st.solo"}},
		{stlapi.BalanceListQuery{Currency: "CNY"}, []string{}},
		{stlapi.BalanceListQuery{CounterpartyID: "customer.1"}, []string{"st.lead", "st.solo"}},
		{stlapi.BalanceListQuery{CounterpartyID: "supplier.sa"}, []string{}},
		{stlapi.BalanceListQuery{OrderID: "order.sb"}, []string{"st.eve", "st.rev"}},
		{stlapi.BalanceListQuery{OrderID: "order.none"}, []string{}},
		{stlapi.BalanceListQuery{Number: numbers["st.solo"]}, []string{"st.solo"}},
		{stlapi.BalanceListQuery{Number: numbers["st.p.lead"]}, []string{}},
		{stlapi.BalanceListQuery{DueFrom: at(due["st.solo"])}, []string{"st.solo"}},
		{stlapi.BalanceListQuery{DueFrom: at(due["st.lead"]), DueUntil: at(due["st.solo"])}, []string{"st.eve", "st.lead", "st.rev"}},
		{stlapi.BalanceListQuery{DueFrom: at(due["st.lead"]), DueUntil: at(due["st.lead"].Add(time.Microsecond))}, []string{"st.lead"}},
		{stlapi.BalanceListQuery{DueUntil: at(due["st.lead"])}, []string{"st.eve", "st.lead"}},
		{stlapi.BalanceListQuery{DueFrom: at(due["st.solo"].Add(time.Microsecond))}, []string{}},
		{stlapi.BalanceListQuery{Search: "REV"}, []string{"st.rev"}},
		{stlapi.BalanceListQuery{Status: stlapi.StatementConfirmed, CounterpartyID: "customer.1", OrderID: "order.sa", Number: numbers["st.lead"],
			DueFrom: at(due["st.lead"]), DueUntil: at(due["st.solo"]), Search: "lead"}, []string{"st.lead"}},
	} {
		if got := receivables(w.lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("receivables %+v lists %v, want %v", c.q, got, c.want)
		}
	}
	for _, c := range []struct {
		q    stlapi.BalanceListQuery
		want []string
	}{
		{stlapi.BalanceListQuery{Status: stlapi.StatementReversed}, []string{}},
		{stlapi.BalanceListQuery{Currency: "CNY", Open: true}, []string{"st.p.eve", "st.p.lead"}},
		{stlapi.BalanceListQuery{Currency: "USD"}, []string{}},
		{stlapi.BalanceListQuery{CounterpartyID: "supplier.sb"}, []string{"st.p.eve"}},
		{stlapi.BalanceListQuery{CounterpartyID: "customer.1"}, []string{}},
		{stlapi.BalanceListQuery{OrderID: "order.sa"}, []string{"st.p.lead"}},
		{stlapi.BalanceListQuery{CommitmentID: "commitment.sb"}, []string{"st.p.eve"}},
		{stlapi.BalanceListQuery{CommitmentID: "commitment.none"}, []string{}},
		{stlapi.BalanceListQuery{Number: numbers["st.p.lead"]}, []string{"st.p.lead"}},
		{stlapi.BalanceListQuery{DueFrom: at(due["st.p.eve"]), DueUntil: at(due["st.p.eve"].Add(time.Microsecond))}, []string{"st.p.eve"}},
		{stlapi.BalanceListQuery{DueUntil: at(due["st.p.lead"])}, []string{}},
		{stlapi.BalanceListQuery{Search: "p.e"}, []string{"st.p.eve"}},
		{stlapi.BalanceListQuery{Status: stlapi.StatementConfirmed, CounterpartyID: "supplier.sa", OrderID: "order.sa", CommitmentID: "commitment.sa",
			Number: numbers["st.p.lead"], DueFrom: at(due["st.p.lead"]), Search: "st.p"}, []string{"st.p.lead"}},
	} {
		if got := payables(w.lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("payables %+v lists %v, want %v", c.q, got, c.want)
		}
	}
	if got := receivables(w.ann, stlapi.BalanceListQuery{OrderID: "order.sa"}); len(got) != 0 {
		t.Errorf("the east team lists the receivables of order.sa: %v", got)
	}
	if got := payables(w.mate, stlapi.BalanceListQuery{CommitmentID: "commitment.sb"}); len(got) != 0 {
		t.Errorf("the lead's team lists eve's payable by its commitment: %v", got)
	}

	// Paging: one at a time, in the order of the whole list, the last page without a cursor.
	met, next := []string{}, ""
	for {
		p, err := w.stl.ListReceivables(w.lead, stlapi.BalanceListQuery{Limit: 1, After: next})
		w.must(err)
		if len(p.Receivables) != 1 || len(p.Receivables[0].Installments) == 0 {
			t.Fatalf("a page %+v", p)
		}
		met, next = append(met, p.Receivables[0].StatementID), p.Next
		if next == "" {
			break
		}
	}
	if !slices.Equal(met, sales) {
		t.Errorf("paging the receivables met %v, want %v", met, sales)
	}
	one, err := w.stl.ListPayables(w.lead, stlapi.BalanceListQuery{Limit: 1})
	w.must(err)
	two, err := w.stl.ListPayables(w.lead, stlapi.BalanceListQuery{Limit: 1, After: one.Next})
	w.must(err)
	if len(one.Payables) != 1 || one.Next == "" || len(two.Payables) != 1 || two.Payables[0].StatementID != "st.p.lead" || two.Next != "" {
		t.Errorf("the pages of payables %+v then %+v", one, two)
	}

	// Refusals, each audited; a receivable settles no commitment; a caller without stl.read.
	bad := []stlapi.BalanceListQuery{{Status: "open"}, {Currency: "usd"}, {CounterpartyID: "a b"}, {OrderID: "-o"}, {Number: "x y"}, {DueFrom: "2026-12-01"},
		{DueUntil: "soon"}, {DueFrom: stlLate, DueUntil: stlEarly}, {Search: "\n"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.stl.ListReceivables(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("receivables %+v: %s", q, code(err))
		}
		if _, err = w.stl.ListPayables(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("payables %+v: %s", q, code(err))
		}
	}
	_, err = w.stl.ListReceivables(w.lead, stlapi.BalanceListQuery{CommitmentID: "commitment.sa"})
	wantRefused(t, "a receivable's commitment", err, kernel.CodeSchemaInvalid, "/commitment_id")
	_, err = w.stl.ListPayables(w.lead, stlapi.BalanceListQuery{CommitmentID: "c/1"})
	wantRefused(t, "a malformed commitment", err, kernel.CodeSchemaInvalid, "/commitment_id")
	_, err = w.stl.ListPayables(w.lead, stlapi.BalanceListQuery{DueFrom: stlEarly, DueUntil: stlEarly})
	wantRefused(t, "an empty due period", err, kernel.CodeSchemaInvalid, "/due_until")
	_, err = w.stl.ListReceivables(w.none, stlapi.BalanceListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.stl.ListPayables(w.none, stlapi.BalanceListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	w.refusedAndAudited(stlapi.CommandListReceivables, len(bad)+1)
	w.refusedAndAudited(stlapi.CommandListPayables, len(bad)+2)
}

// fund_record.list (GET /stl/fund_records): a page of the fund records the caller sees, most recently changed first,
// each listed exactly when fund_record.get shows it — its recorder within the caller's data scope — with what the
// read by ID shows of the stored row. Each filter narrows, the cursor pages while records change, a refused query is
// audited, and a caller without stl.read is refused.
func TestFundRecordListFollowsTheReadByID(t *testing.T) {
	w := newStlListFixture(t)
	callers := w.callers()
	universe := []string{"fund.lead", "fund.eve", "fund.solo", "fund.pay", "fund.fx", "fund.rev"}
	list := func(ctx context.Context, q stlapi.FundRecordListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListFundRecords, q, stlFundIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, stlapi.FundRecordListQuery{}) }
	sameSight(t, "fund record", callers, universe, all, func(ctx context.Context, id string) error {
		_, err := w.stl.GetFundRecord(ctx, id)
		return err
	})
	whole := []string{"fund.rev", "fund.lead", "fund.fx", "fund.pay", "fund.solo", "fund.eve"}
	scExpectLists(t, "fund records", callers, all, map[string][]string{
		"the lead": whole, "the east owner": whole, "the credit manager": whole, "a system actor": whole,
		"an own-scope owner":           {"fund.rev", "fund.solo"},
		"the east team":                {"fund.fx", "fund.eve"},
		"the lead's team":              {"fund.lead", "fund.pay"},
		"an AI actor of the east team": {"fund.fx", "fund.eve"},
		"another company":              {}, "another tenant": {},
	})

	// Every entry states what the read by ID shows of the record's row.
	page, err := w.stl.ListFundRecords(w.lead, stlapi.FundRecordListQuery{})
	w.must(err)
	byID := map[string]stlapi.FundRecordSummary{}
	for _, e := range page.FundRecords {
		v, err := w.stl.GetFundRecord(w.lead, e.FundRecordID)
		w.must(err)
		if e.Number == "" || e.Number != v.Number || e.Kind != v.Kind || e.Direction != v.Direction || e.Status != v.Status || e.Version != v.Version ||
			e.CounterpartyID != v.CounterpartyID || e.Currency != v.Currency || e.ReceivedMinor != v.ReceivedMinor || e.RemittedMinor != v.RemittedMinor ||
			e.BankChargesMinor != v.BankChargesMinor || e.BankAccount != v.BankAccount || e.BankReference != v.BankReference ||
			!e.ValueDate.Equal(v.ValueDate) || e.SourceFundRecordID != v.SourceFundRecordID || e.RecordedBy != v.RecordedBy ||
			!e.RecordedAt.Equal(v.RecordedAt) || e.UpdatedAt.Before(e.RecordedAt) || e.MinorUnits != 2 {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		byID[e.FundRecordID] = e
	}
	if e := byID["fund.lead"]; e.Kind != stlapi.FundReceipt || e.Direction != stlapi.DirectionIn || e.Status != stlapi.FundDifferenceResolved ||
		e.Version != 2 || e.CounterpartyID != "customer.1" || e.Currency != "USD" || e.ReceivedMinor != "99000" || e.RemittedMinor != "100000" ||
		e.BankChargesMinor != "0" || e.BankReference != "MT103-LEAD" || kernel.FormatTimestamp(e.ValueDate) != stlEarly ||
		e.BankAccount.Kind != stlapi.KindBankAccount || e.BankAccount.ConfigID != "bank.usd" || e.RecordedBy.ID != "stl.lead" ||
		!strings.HasPrefix(e.Number, "RV-") || !e.UpdatedAt.After(e.RecordedAt) {
		t.Errorf("fund.lead is listed %+v", e)
	}
	if e := byID["fund.pay"]; e.Kind != stlapi.FundPayment || e.Direction != stlapi.DirectionOut || e.CounterpartyID != "supplier.sa" ||
		e.Currency != "CNY" || e.ReceivedMinor != "400000" || !strings.HasPrefix(e.Number, "PV-") || !e.UpdatedAt.Equal(e.RecordedAt) {
		t.Errorf("fund.pay is listed %+v", e)
	}
	if e := byID["fund.fx"]; e.Kind != stlapi.FundFXConversion || e.Direction != stlapi.DirectionIn || e.CounterpartyID != "" ||
		e.SourceFundRecordID != "fund.eve" || e.Currency != "CNY" || e.ReceivedMinor != "70000" {
		t.Errorf("fund.fx is listed %+v", e)
	}
	if e := byID["fund.rev"]; e.Status != stlapi.FundReversed || e.Version != 2 {
		t.Errorf("fund.rev is listed %+v", e)
	}

	// Each filter narrows.
	for _, c := range []struct {
		q    stlapi.FundRecordListQuery
		want []string
	}{
		{stlapi.FundRecordListQuery{Direction: stlapi.DirectionOut}, []string{"fund.pay"}},
		{stlapi.FundRecordListQuery{Direction: stlapi.DirectionIn}, []string{"fund.rev", "fund.lead", "fund.fx", "fund.solo", "fund.eve"}},
		{stlapi.FundRecordListQuery{Kind: stlapi.FundReceipt}, []string{"fund.rev", "fund.lead", "fund.solo", "fund.eve"}},
		{stlapi.FundRecordListQuery{Kind: stlapi.FundFXConversion}, []string{"fund.fx"}},
		{stlapi.FundRecordListQuery{Kind: stlapi.FundRefund}, []string{}},
		{stlapi.FundRecordListQuery{Status: stlapi.FundReversed}, []string{"fund.rev"}},
		{stlapi.FundRecordListQuery{Status: stlapi.FundDifferenceResolved}, []string{"fund.lead"}},
		{stlapi.FundRecordListQuery{Status: stlapi.FundRecorded}, []string{"fund.fx", "fund.pay", "fund.solo", "fund.eve"}},
		{stlapi.FundRecordListQuery{Currency: "CNY"}, []string{"fund.fx", "fund.pay"}},
		{stlapi.FundRecordListQuery{Currency: "USD", Direction: stlapi.DirectionOut}, []string{}},
		{stlapi.FundRecordListQuery{CounterpartyID: "customer.2"}, []string{"fund.eve"}},
		{stlapi.FundRecordListQuery{CounterpartyID: "supplier.sa"}, []string{"fund.pay"}},
		{stlapi.FundRecordListQuery{CounterpartyID: "customer.none"}, []string{}},
		{stlapi.FundRecordListQuery{Number: byID["fund.pay"].Number}, []string{"fund.pay"}},
		{stlapi.FundRecordListQuery{Number: "RV-199901-99999"}, []string{}},
		{stlapi.FundRecordListQuery{Until: stlLate}, []string{"fund.lead"}},
		{stlapi.FundRecordListQuery{From: stlEarly, Until: "2026-09-01T00:00:00.000001Z"}, []string{"fund.lead", "fund.pay"}},
		{stlapi.FundRecordListQuery{From: "2026-03-01T00:00:00.000001Z", Until: "2026-09-02T00:00:00Z"}, []string{"fund.pay"}},
		{stlapi.FundRecordListQuery{Until: "0001-01-01T00:00:00Z"}, []string{}},
		{stlapi.FundRecordListQuery{Search: "mt103"}, []string{"fund.lead"}},
		{stlapi.FundRecordListQuery{Search: "FUND.FX"}, []string{"fund.fx"}},
		{stlapi.FundRecordListQuery{Search: strings.ToLower(byID["fund.solo"].Number)}, []string{"fund.solo"}},
		{stlapi.FundRecordListQuery{Search: "fund_"}, []string{}},
		{stlapi.FundRecordListQuery{Direction: stlapi.DirectionIn, Kind: stlapi.FundReceipt, Status: stlapi.FundDifferenceResolved,
			CounterpartyID: "customer.1", Number: byID["fund.lead"].Number, From: stlEarly, Until: stlLate, Search: "lead"}, []string{"fund.lead"}},
	} {
		if got := list(w.lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	if got := list(w.ann, stlapi.FundRecordListQuery{CounterpartyID: "customer.1"}); len(got) != 0 {
		t.Errorf("the east team lists the receipts of customer.1: %v", got)
	}

	// Paging: two at a time to the end, while a record not yet met is reversed (it moves to the front) and a new one
	// is recorded: no record twice, none of the others missed.
	first, err := w.stl.ListFundRecords(w.lead, stlapi.FundRecordListQuery{Limit: 2})
	w.must(err)
	_, err = w.stl.RecordFund(w.eve, w.receiptCmd("fund.new", "1.00"))
	w.must(err)
	_, err = w.stl.ReverseFund(w.treasury2, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: "fund.solo", ExpectedVersion: 1,
		Reason: "银行退回（合成）", EvidenceIDs: []string{w.advice}})
	w.must(err)
	met, next := stlFundIDs(first), first.Next
	for next != "" {
		p, err := w.stl.ListFundRecords(w.lead, stlapi.FundRecordListQuery{Limit: 2, After: next})
		w.must(err)
		if len(p.FundRecords) == 0 {
			t.Fatalf("an empty page after %q", next)
		}
		met, next = append(met, stlFundIDs(p)...), p.Next
	}
	if want := []string{"fund.rev", "fund.lead", "fund.fx", "fund.pay", "fund.eve"}; !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v (fund.solo changed, fund.new is new: both are before the first page now)", met, want)
	}
	if got := all(w.lead); !slices.Equal(got, []string{"fund.solo", "fund.new", "fund.rev", "fund.lead", "fund.fx", "fund.pay", "fund.eve"}) {
		t.Errorf("after the changes the list is %v", got)
	}

	// Refusals, each audited; a caller without stl.read.
	bad := []stlapi.FundRecordListQuery{{Direction: "inbound"}, {Currency: "RMBY"}, {Kind: "deposit"}, {Status: "applied"}, {CounterpartyID: "a b"}, {Number: "rv-1"},
		{From: "2026-03-01"}, {Until: "2026-03-01T00:00:00+08:00"}, {From: stlLate, Until: stlEarly}, {From: stlEarly, Until: stlEarly}, {Search: " "},
		{After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.stl.ListFundRecords(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.stl.ListFundRecords(w.none, stlapi.FundRecordListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	w.refusedAndAudited(stlapi.CommandListFundRecords, len(bad))
}

// credit_note.list and charge.list (GET /stl/credit_notes, GET /stl/charges): pages of the credit notes and of the
// charges the caller sees, most recently changed first, each listed exactly when its read by ID shows it — its
// requester or recorder within the caller's data scope — with what the read by ID shows of the stored rows. Each
// filter narrows, the cursor pages, a refused query is audited, and a caller without stl.read is refused.
func TestCreditNoteAndChargeListsFollowTheReadsByID(t *testing.T) {
	w := newStlListFixture(t)
	callers := w.callers()
	notes := func(ctx context.Context, q stlapi.CreditNoteListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListCreditNotes, q, stlCreditNoteIDs)
	}
	charges := func(ctx context.Context, q stlapi.ChargeListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListCharges, q, stlChargeIDs)
	}
	allNotes := func(ctx context.Context) []string { return notes(ctx, stlapi.CreditNoteListQuery{}) }
	allCharges := func(ctx context.Context) []string { return charges(ctx, stlapi.ChargeListQuery{}) }
	// cn.cross is eve's note on the lead's statement: whoever sees eve sees the note, whether or not they see the
	// statement, and whoever sees only the lead does not.
	sameSight(t, "credit note", callers, []string{"cn.lead", "cn.eve", "cn.solo", "cn.cross"}, allNotes, func(ctx context.Context, id string) error {
		_, err := w.stl.GetCreditNote(ctx, id)
		return err
	})
	sameSight(t, "charge", callers, []string{"ch.lead", "ch.eve", "ch.solo"}, allCharges, func(ctx context.Context, id string) error {
		_, err := w.stl.GetCharge(ctx, id)
		return err
	})
	wholeNotes := []string{"cn.eve", "cn.lead", "cn.cross", "cn.solo"}
	scExpectLists(t, "credit notes", callers, allNotes, map[string][]string{
		"the lead": wholeNotes, "the east owner": wholeNotes, "the credit manager": wholeNotes, "a system actor": wholeNotes,
		"an own-scope owner": {"cn.solo"}, "the east team": {"cn.eve", "cn.cross"}, "the lead's team": {"cn.lead"},
		"an AI actor of the east team": {"cn.eve", "cn.cross"}, "another company": {}, "another tenant": {},
	})
	for _, c := range []struct {
		name      string
		ctx       context.Context
		statement bool
		note      bool
	}{{"the east team", w.ann, false, true}, {"the lead's team", w.mate, true, false}} {
		_, errStatement := w.stl.GetStatement(c.ctx, "st.lead")
		_, errNote := w.stl.GetCreditNote(c.ctx, "cn.cross")
		if (errStatement == nil) != c.statement || (errNote == nil) != c.note {
			t.Errorf("%s reads st.lead: %v, and eve's credit note on it: %v", c.name, errStatement, errNote)
		}
	}
	wholeCharges := []string{"ch.eve", "ch.lead", "ch.solo"}
	scExpectLists(t, "charges", callers, allCharges, map[string][]string{
		"the lead": wholeCharges, "the east owner": wholeCharges, "treasury": wholeCharges, "a system actor": wholeCharges,
		"an own-scope owner": {"ch.solo"}, "the east team": {"ch.eve"}, "the lead's team": {"ch.lead"},
		"an AI actor of the east team": {"ch.eve"}, "another company": {}, "another tenant": {},
	})

	// Every entry states what the read by ID shows of the stored rows.
	np, err := w.stl.ListCreditNotes(w.lead, stlapi.CreditNoteListQuery{})
	w.must(err)
	noteNumber := map[string]string{}
	for _, e := range np.CreditNotes {
		v, err := w.stl.GetCreditNote(w.lead, e.CreditNoteID)
		w.must(err)
		if e.Number != v.Number || e.CreditKind != v.CreditKind || e.Status != v.Status || e.Version != v.Version || e.StatementID != v.StatementID ||
			e.OrderID != v.OrderID || e.CounterpartyID != v.CounterpartyID || e.Currency != v.Currency || e.AmountMinor != v.AmountMinor ||
			e.Basis != v.Basis || e.RequestedBy != v.RequestedBy || !e.RequestedAt.Equal(v.RequestedAt) || e.DecidedBy != v.DecidedBy ||
			!e.DecidedAt.Equal(v.DecidedAt) || e.UpdatedAt.Before(e.RequestedAt) || e.MinorUnits != 2 {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		noteNumber[e.CreditNoteID] = e.Number
	}
	if e := np.CreditNotes[1]; e.CreditNoteID != "cn.lead" || e.CreditKind != stlapi.CreditReturn || e.Status != stlapi.CreditConfirmed ||
		!strings.HasPrefix(e.Number, "CN-") || e.StatementID != "st.lead" || e.OrderID != "order.sa" || e.CounterpartyID != "customer.1" ||
		e.Currency != "USD" || e.AmountMinor != "1000" || e.RequestedBy.ID != "stl.lead" || e.DecidedBy.ID != "manager.1" || e.DecidedAt.IsZero() ||
		!e.UpdatedAt.Equal(e.DecidedAt) {
		t.Errorf("cn.lead is listed %+v", e)
	}
	if e := np.CreditNotes[0]; e.Status != stlapi.CreditRejected || e.Number != "" || e.CounterpartyID != "customer.2" || e.DecidedAt.IsZero() {
		t.Errorf("cn.eve is listed %+v", e)
	}
	if e := np.CreditNotes[3]; e.CreditNoteID != "cn.solo" || e.Status != stlapi.CreditRequested || e.Number != "" ||
		e.DecidedBy != (kernel.ActorRef{}) || !e.DecidedAt.IsZero() || !e.UpdatedAt.Equal(e.RequestedAt) {
		t.Errorf("cn.solo is listed %+v", e)
	}
	if e := np.CreditNotes[2]; e.CreditNoteID != "cn.cross" || e.Status != stlapi.CreditRequested || e.StatementID != "st.lead" ||
		e.OrderID != "order.sa" || e.CounterpartyID != "customer.1" || e.RequestedBy.ID != "stl.eve" || e.AmountMinor != "200" {
		t.Errorf("cn.cross is listed %+v", e)
	}
	cp, err := w.stl.ListCharges(w.lead, stlapi.ChargeListQuery{})
	w.must(err)
	chargeNumber := map[string]string{}
	for _, e := range cp.Charges {
		v, err := w.stl.GetCharge(w.lead, e.ChargeID)
		w.must(err)
		if e.Number != v.Number || e.Status != v.Status || e.Version != v.Version || e.Source != v.Source || e.EstimateReference != v.EstimateReference ||
			e.FeeCategory != v.FeeCategory || e.Currency != v.Currency || e.EstimateMinor != v.EstimateMinor || e.AmountMinor != v.AmountMinor ||
			e.CostComponent != v.CostComponent || e.Recharged != v.Recharged || e.OccurredOn != v.OccurredOn || e.AnalysisOn != v.AnalysisOn ||
			!slices.Equal(e.Beneficiaries, v.Beneficiaries) || e.AllocationSeq != v.AllocationSeq || e.RecordedBy != v.RecordedBy ||
			!e.RecordedAt.Equal(v.RecordedAt) || e.BilledBy != v.BilledBy || !e.BilledAt.Equal(v.BilledAt) || e.ConfirmedBy != v.ConfirmedBy ||
			!e.ConfirmedAt.Equal(v.ConfirmedAt) || e.UpdatedAt.Before(e.RecordedAt) || e.MinorUnits != 2 {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		chargeNumber[e.ChargeID] = e.Number
	}
	if e := cp.Charges[1]; e.ChargeID != "ch.lead" || e.Status != stlapi.ChargeConfirmed || !strings.HasPrefix(e.Number, "CHG-") ||
		e.Source != (stlapi.ChargeSource{Kind: stlapi.ChargeSourceSupplierBill, PartyID: "forwarder.1", Reference: "BILL-L"}) ||
		e.EstimateReference != "OFFER-L" || e.Currency != "CNY" || e.EstimateMinor != "50000" || e.AmountMinor != "65000" ||
		e.CostComponent != stlapi.ComponentPreCarriage || e.OccurredOn != "2026-11-10" ||
		!slices.Equal(e.Beneficiaries, []stlapi.ChargeTarget{orderTarget("order.sa")}) || e.RecordedBy.ID != "stl.lead" ||
		e.BilledBy.ID != "stl.lead" || e.ConfirmedBy.ID != "treasury.1" || e.ConfirmedAt.IsZero() || e.FeeCategory.ConfigID != "freight" {
		t.Errorf("ch.lead is listed %+v", e)
	}
	if e := cp.Charges[0]; e.ChargeID != "ch.eve" || e.Status != stlapi.ChargePending || e.Number != "" ||
		e.Source != (stlapi.ChargeSource{Kind: stlapi.ChargeSourceSupplierBill, PartyID: "forwarder.1", Reference: "BILL-E"}) ||
		e.EstimateReference != "OFFER-E" || e.CostComponent != stlapi.ComponentMainCarriage || e.OccurredOn != "2026-11-20" ||
		!slices.Equal(e.Beneficiaries, []stlapi.ChargeTarget{shipmentTarget("order.sb", "shipment.sb")}) || e.BilledBy.ID != "stl.eve" ||
		e.BilledAt.IsZero() || e.ConfirmedBy != (kernel.ActorRef{}) || !e.ConfirmedAt.IsZero() || e.EstimateMinor != "8000" || e.AmountMinor != "9000" {
		t.Errorf("ch.eve is listed %+v", e)
	}
	if e := cp.Charges[2]; e.ChargeID != "ch.solo" || e.Status != stlapi.ChargeEstimated || e.Number != "" ||
		e.Source != (stlapi.ChargeSource{Kind: stlapi.ChargeSourceInternal}) || e.EstimateReference != "" || e.CostComponent != stlapi.ComponentOther ||
		e.OccurredOn != "2026-12-01" || e.BilledBy != (kernel.ActorRef{}) || !e.BilledAt.IsZero() || e.AmountMinor != "2000" ||
		!e.UpdatedAt.Equal(e.RecordedAt) {
		t.Errorf("ch.solo is listed %+v", e)
	}

	// Each filter narrows.
	requested := kernel.FormatTimestamp(np.CreditNotes[0].RequestedAt) // cn.eve's request, after cn.lead's
	for _, c := range []struct {
		q    stlapi.CreditNoteListQuery
		want []string
	}{
		{stlapi.CreditNoteListQuery{Kind: stlapi.CreditReturn}, []string{"cn.lead"}},
		{stlapi.CreditNoteListQuery{Kind: stlapi.CreditPriceAllowance}, []string{"cn.eve", "cn.cross", "cn.solo"}},
		{stlapi.CreditNoteListQuery{Kind: stlapi.CreditClaim}, []string{}},
		{stlapi.CreditNoteListQuery{Status: stlapi.CreditRequested}, []string{"cn.cross", "cn.solo"}},
		{stlapi.CreditNoteListQuery{Status: stlapi.CreditRejected}, []string{"cn.eve"}},
		{stlapi.CreditNoteListQuery{StatementID: "st.solo"}, []string{"cn.solo"}},
		{stlapi.CreditNoteListQuery{StatementID: "st.lead"}, []string{"cn.lead", "cn.cross"}},
		{stlapi.CreditNoteListQuery{StatementID: "st.none"}, []string{}},
		{stlapi.CreditNoteListQuery{OrderID: "order.sa"}, []string{"cn.lead", "cn.cross", "cn.solo"}},
		{stlapi.CreditNoteListQuery{CounterpartyID: "customer.2"}, []string{"cn.eve"}},
		{stlapi.CreditNoteListQuery{CounterpartyID: "customer.1"}, []string{"cn.lead", "cn.cross", "cn.solo"}},
		{stlapi.CreditNoteListQuery{CounterpartyID: "supplier.sa"}, []string{}},
		{stlapi.CreditNoteListQuery{Number: noteNumber["cn.lead"]}, []string{"cn.lead"}},
		{stlapi.CreditNoteListQuery{Number: "CN-199901-99999"}, []string{}},
		{stlapi.CreditNoteListQuery{From: requested}, []string{"cn.eve", "cn.cross", "cn.solo"}},
		{stlapi.CreditNoteListQuery{Until: requested}, []string{"cn.lead"}},
		{stlapi.CreditNoteListQuery{Search: "N.SO"}, []string{"cn.solo"}},
		{stlapi.CreditNoteListQuery{Search: strings.ToLower(noteNumber["cn.lead"])}, []string{"cn.lead"}},
		{stlapi.CreditNoteListQuery{Kind: stlapi.CreditReturn, Status: stlapi.CreditConfirmed, StatementID: "st.lead", OrderID: "order.sa",
			CounterpartyID: "customer.1", Number: noteNumber["cn.lead"], Until: requested, Search: "cn"}, []string{"cn.lead"}},
	} {
		if got := notes(w.lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("credit notes %+v lists %v, want %v", c.q, got, c.want)
		}
	}
	for _, c := range []struct {
		q    stlapi.ChargeListQuery
		want []string
	}{
		{stlapi.ChargeListQuery{Status: stlapi.ChargeEstimated}, []string{"ch.solo"}},
		{stlapi.ChargeListQuery{Status: stlapi.ChargePending}, []string{"ch.eve"}},
		{stlapi.ChargeListQuery{Status: stlapi.ChargeConfirmed}, []string{"ch.lead"}},
		{stlapi.ChargeListQuery{SourceKind: stlapi.ChargeSourceSupplierBill}, []string{"ch.eve", "ch.lead"}},
		{stlapi.ChargeListQuery{SourceKind: stlapi.ChargeSourceInternal}, []string{"ch.solo"}},
		{stlapi.ChargeListQuery{SourceKind: stlapi.ChargeSourceLogistics}, []string{}},
		{stlapi.ChargeListQuery{SourcePartyID: "forwarder.1"}, []string{"ch.eve", "ch.lead"}},
		{stlapi.ChargeListQuery{SourcePartyID: "supplier.sa"}, []string{}},
		{stlapi.ChargeListQuery{OrderID: "order.sa"}, []string{"ch.lead", "ch.solo"}},
		{stlapi.ChargeListQuery{OrderID: "order.sb"}, []string{"ch.eve"}},
		{stlapi.ChargeListQuery{OrderID: "order.none"}, []string{}},
		{stlapi.ChargeListQuery{CostComponent: stlapi.ComponentMainCarriage}, []string{"ch.eve"}},
		{stlapi.ChargeListQuery{CostComponent: stlapi.ComponentInsurance}, []string{}},
		{stlapi.ChargeListQuery{Number: chargeNumber["ch.lead"]}, []string{"ch.lead"}},
		{stlapi.ChargeListQuery{Number: "CHG-199901-99999"}, []string{}},
		{stlapi.ChargeListQuery{From: "2026-11-20"}, []string{"ch.eve", "ch.solo"}},
		{stlapi.ChargeListQuery{Until: "2026-11-20"}, []string{"ch.lead"}},
		{stlapi.ChargeListQuery{From: "2026-11-10", Until: "2026-11-21"}, []string{"ch.eve", "ch.lead"}},
		{stlapi.ChargeListQuery{Search: "bill-e"}, []string{"ch.eve"}},
		{stlapi.ChargeListQuery{Search: "CH.S"}, []string{"ch.solo"}},
		{stlapi.ChargeListQuery{Search: strings.ToLower(chargeNumber["ch.lead"])}, []string{"ch.lead"}},
		{stlapi.ChargeListQuery{Status: stlapi.ChargeConfirmed, SourceKind: stlapi.ChargeSourceSupplierBill, SourcePartyID: "forwarder.1",
			OrderID: "order.sa", CostComponent: stlapi.ComponentPreCarriage, Number: chargeNumber["ch.lead"], From: "2026-11-10", Until: "2026-11-11",
			Search: "BILL"}, []string{"ch.lead"}},
	} {
		if got := charges(w.lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("charges %+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// The filters that name the statement, its customer and its order narrow by the note's own sight, not by the
	// statement's: the east team finds eve's note on the lead's statement and not the lead's own; the lead's team the
	// reverse.
	for _, q := range []stlapi.CreditNoteListQuery{{StatementID: "st.lead"}, {CounterpartyID: "customer.1"}, {OrderID: "order.sa"}} {
		if got := notes(w.ann, q); !slices.Equal(got, []string{"cn.cross"}) {
			t.Errorf("the east team lists %v by %+v, want eve's cn.cross only", got, q)
		}
		if got := notes(w.mate, q); !slices.Equal(got, []string{"cn.lead"}) {
			t.Errorf("the lead's team lists %v by %+v, want the lead's cn.lead only", got, q)
		}
	}
	if got := charges(w.mate, stlapi.ChargeListQuery{OrderID: "order.sb"}); len(got) != 0 {
		t.Errorf("the lead's team lists eve's charge by its order: %v", got)
	}

	// Paging: one at a time, in the order of the whole list, the last page without a cursor.
	met, next := []string{}, ""
	for {
		p, err := w.stl.ListCreditNotes(w.lead, stlapi.CreditNoteListQuery{Limit: 1, After: next})
		w.must(err)
		met, next = append(met, stlCreditNoteIDs(p)...), p.Next
		if next == "" {
			break
		}
	}
	if !slices.Equal(met, wholeNotes) {
		t.Errorf("paging the credit notes met %v, want %v", met, wholeNotes)
	}
	met, next = []string{}, ""
	for {
		p, err := w.stl.ListCharges(w.lead, stlapi.ChargeListQuery{Limit: 2, After: next})
		w.must(err)
		for _, e := range p.Charges {
			if len(e.Beneficiaries) != 1 {
				t.Errorf("a paged charge without its beneficiary: %+v", e)
			}
		}
		met, next = append(met, stlChargeIDs(p)...), p.Next
		if next == "" {
			break
		}
	}
	if !slices.Equal(met, wholeCharges) {
		t.Errorf("paging the charges met %v, want %v", met, wholeCharges)
	}

	// Refusals, each audited; a caller without stl.read.
	badNotes := []stlapi.CreditNoteListQuery{{Kind: "discount"}, {Status: "open"}, {StatementID: "a b"}, {OrderID: "-o"}, {CounterpartyID: "c/1"},
		{Number: "cn-1"}, {From: "2026-12-01"}, {Until: "x"}, {From: stlLate, Until: stlEarly}, {Search: "\t"}, {After: "x"},
		{Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range badNotes {
		if _, err = w.stl.ListCreditNotes(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("credit notes %+v: %s", q, code(err))
		}
	}
	badCharges := []stlapi.ChargeListQuery{{Status: "paid"}, {SourceKind: "invoice"}, {SourcePartyID: "a b"}, {OrderID: "-o"}, {CostComponent: "freight"},
		{Number: "chg 1"}, {From: stlEarly}, {Until: "2026-13-01"}, {From: "2026-11-10", Until: "2026-11-10"}, {From: "2026-12-01", Until: "2026-11-01"},
		{Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range badCharges {
		if _, err = w.stl.ListCharges(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("charges %+v: %s", q, code(err))
		}
	}
	_, err = w.stl.ListCharges(w.lead, stlapi.ChargeListQuery{From: "2026-11-10", Until: "2026-11-10"})
	wantRefused(t, "an empty period of days", err, kernel.CodeSchemaInvalid, "/until")
	_, err = w.stl.ListCreditNotes(w.none, stlapi.CreditNoteListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.stl.ListCharges(w.none, stlapi.ChargeListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	w.refusedAndAudited(stlapi.CommandListCreditNotes, len(badNotes))
	w.refusedAndAudited(stlapi.CommandListCharges, len(badCharges)+1)
}

// Two rows changed at one instant are paged in the order of their IDs, descending, and neither is met twice or
// missed, wherever the page ends: the page boundary is the pair (updated at, ID). fund.solo is given fund.pay's
// instant of change, which no command does on purpose, so that the ID decides against the order they were written in.
func TestListPagesBreakATieOfInstantsByID(t *testing.T) {
	w := newStlListFixture(t)
	stlTampered(w.world, "brant_stl.fund_record", `UPDATE brant_stl.fund_record SET updated_at = (SELECT p.updated_at FROM brant_stl.fund_record p
		WHERE p.fund_record_id = 'fund.pay') WHERE fund_record_id = 'fund.solo'`)
	whole := []string{"fund.rev", "fund.lead", "fund.fx", "fund.solo", "fund.pay", "fund.eve"}
	page, err := w.stl.ListFundRecords(w.lead, stlapi.FundRecordListQuery{})
	w.must(err)
	if got := stlFundIDs(page); !slices.Equal(got, whole) || !page.FundRecords[3].UpdatedAt.Equal(page.FundRecords[4].UpdatedAt) {
		t.Fatalf("the list is %v, want %v with fund.solo and fund.pay changed at one instant", got, whole)
	}
	for _, size := range []int{1, 2, 3, 4, 5} {
		met, next := []string{}, ""
		for {
			p, err := w.stl.ListFundRecords(w.lead, stlapi.FundRecordListQuery{Limit: size, After: next})
			w.must(err)
			met, next = append(met, stlFundIDs(p)...), p.Next
			if next == "" {
				break
			}
		}
		if !slices.Equal(met, whole) {
			t.Errorf("pages of %d met %v, want %v", size, met, whole)
		}
	}
}
