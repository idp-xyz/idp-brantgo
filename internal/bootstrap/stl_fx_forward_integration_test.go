//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Forward exchange contracts (WBS S8-01, CN-M06; tactical model STL-AGG-FxForward, SM-STL-FX-FORWARD; STL-INV-026,
// STL-INV-027; Context Map R32, R33) on PostgreSQL 16. Python V0.50 has no STL.
//
// The world is the ledger's (stl_gl_export_integration_test.go): S-A's order of USD 1,000.00, analysed in CNY at 7.0, its two
// shipments and a posting profile, with company.A's profile in Asia/Shanghai. treasury.1 records contracts and conversions,
// treasury.2 (treasury and credit_manager) closes out what treasury.1 recorded, manager.1 reverses fund records.

type forwardWorld struct {
	*glWorld
	zone *time.Location
}

func newForwardWorld(t *testing.T) *forwardWorld {
	t.Helper()
	w := &forwardWorld{glWorld: newGLWorld(t), zone: time.FixedZone("Asia/Shanghai", 8*3600)}
	w.company(w.editor, w.reviewer, newWindow())
	return w
}

// noon is 12:00 of the day n days from today in Shanghai, day that day.
func (w *forwardWorld) noon(n int) time.Time {
	y, m, d := time.Now().In(w.zone).Date()
	return time.Date(y, m, d+n, 12, 0, 0, 0, w.zone)
}

func (w *forwardWorld) day(n int) string { return w.noon(n).Format(time.DateOnly) }

// forwardCmd is contract id with the bank of bank.usd: sold USD at rate into CNY, traded ten days ago and delivered from
// five days ago until yesterday, for orders given as "id amount".
func (w *forwardWorld) forwardCmd(id, sold, rate string, orders ...string) stlapi.RecordFXForward {
	account := stlRef(w.bankUSD)
	return stlapi.RecordFXForward{IdempotencyKey: w.key(), ForwardID: id, ContractNumber: "FWD-" + id, Bank: stlapi.ForwardBank{BankAccount: &account},
		SoldCurrency: stlRef(w.usd), SoldAmount: sold, BoughtCurrency: stlRef(w.cny), Rate: rate, TradeDate: w.day(-10), DeliverFrom: w.day(-5),
		DeliverUntil: w.day(-1), Orders: hedged(orders...), EvidenceIDs: []string{w.advice}}
}

func hedged(orders ...string) []stlapi.ForwardOrder {
	out := []stlapi.ForwardOrder{}
	for _, o := range orders {
		id, amount, _ := strings.Cut(o, " ")
		out = append(out, stlapi.ForwardOrder{OrderID: id, Amount: amount})
	}
	return out
}

func (w *forwardWorld) forward(id, sold, rate string, orders ...string) {
	w.t.Helper()
	w.must2(w.stl.RecordFXForward(w.treasury, w.forwardCmd(id, sold, rate, orders...)))
}

// deliveryCmd is a conversion id of sold USD of fund for received CNY at rate, valued at, under contract forward.
func (w *forwardWorld) deliveryCmd(id, forward, fund, sold, rate, received string, at time.Time) stlapi.RecordFund {
	return stlapi.RecordFund{IdempotencyKey: w.key(), FundRecordID: id, FundKind: stlapi.FundFXConversion, SourceFundRecordID: fund,
		Currency: stlRef(w.cny), BankAccount: stlRef(w.bankCNY), ReceivedAmount: received, ValueDate: kernel.FormatTimestamp(at), BankReference: "ref." + id,
		EvidenceIDs: []string{w.advice}, FX: &stlapi.FXSale{SoldAmount: sold, BankRate: rate, ForwardID: forward}}
}

func (w *forwardWorld) reverseFund(id string) {
	w.t.Helper()
	w.must2(w.stl.ReverseFund(w.manager, stlapi.ReverseFund{IdempotencyKey: w.key(), FundRecordID: id, ExpectedVersion: 1, Reason: "银行退回该笔结汇（合成）",
		EvidenceIDs: []string{w.advice}}))
}

func (w *forwardWorld) contract(id string, reference ...stlapi.ConfigRef) stlapi.FXForwardView {
	w.t.Helper()
	var ref *stlapi.ConfigRef
	if len(reference) > 0 {
		ref = &reference[0]
	}
	v, err := w.stl.GetFXForward(w.treasury, id, ref)
	w.must(err)
	return v
}

func (w *forwardWorld) closeOutCmd(id string, version int64, amount, gainLoss string) stlapi.CloseOutFXForward {
	return stlapi.CloseOutFXForward{IdempotencyKey: w.key(), ForwardID: id, ExpectedVersion: version, Amount: amount, GainLoss: gainLoss,
		Reason: "买方推迟付款，与银行平仓（合成）", EvidenceIDs: []string{w.advice}}
}

// STL-INV-026: a contract is what the bank confirmed, once for each number of a bank, with the company's own bank account or
// the bank's name; its terms never change. The orders it hedges are in the sold currency and take no more than it sells;
// they are stated whole each time, and an order's settlement names its contracts. What is left is closed out whole by
// another person. Only treasury does any of it, never an AI agent, nor who does not see the contract. The state follows the
// calendar of the company's time zone.
func TestAForwardContractIsRecordedAssignedAndClosedOut(t *testing.T) {
	w := newForwardWorld(t)
	w.orders.put(stl.Order{Binding: stl.OrderBinding{OrderID: "order.eur.1", OrderRevision: 1, OrderHash: orderHashOf("order.eur.1", 1)}, Status: stl.OrderActive,
		CustomerID: "customer.2", Currency: stl.CurrencyRef{ID: w.eur.ConfigID, Revision: w.eur.Revision}})
	commands := []string{stlapi.CommandRecordFXForward, stlapi.CommandAssignForwardOrders, stlapi.CommandCloseOutFXForward}
	all := append(slices.Clone(commands), stlapi.PermissionRead, "pol.read", "evd.read", "trd.read")
	agent := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.treasury"), Permissions: all, DataScope: "company"})
	own := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "clerk.own"), Permissions: all, DataScope: "own"})
	other := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: actorRef("human", "treasury.b"), Permissions: all, DataScope: "company"})

	for _, c := range []struct {
		what   string
		ctx    context.Context
		code   string
		path   string
		change func(*stlapi.RecordFXForward)
	}{
		{"a credit officer", w.officer, kernel.CodePermissionDenied, "/", func(*stlapi.RecordFXForward) {}},
		{"an AI agent", agent, kernel.CodePermissionDenied, "/", func(*stlapi.RecordFXForward) {}},
		{"another party's bank account", w.treasury, stlapi.CodePartyEntityMismatch, "/args/bank/bank_account", func(c *stlapi.RecordFXForward) {
			a := stlRef(w.bankOfAgent)
			c.Bank.BankAccount = &a
		}},
		{"unknown evidence", w.treasury, kernel.CodeReferenceInvalid, "/args/evidence_ids/0", func(c *stlapi.RecordFXForward) { c.EvidenceIDs = []string{"none"} }},
		{"a part of a cent", w.treasury, kernel.CodeInvalidKnownValue, "/args/sold_amount", func(c *stlapi.RecordFXForward) { c.SoldAmount = "800.001" }},
		{"a rate of nothing", w.treasury, kernel.CodeInvalidKnownValue, "/args/rate", func(c *stlapi.RecordFXForward) { c.Rate = "0" }},
		{"traded tomorrow", w.treasury, kernel.CodeInvalidKnownValue, "/args/trade_date", func(c *stlapi.RecordFXForward) {
			c.TradeDate, c.DeliverFrom, c.DeliverUntil = w.day(1), w.day(2), w.day(3)
		}},
		{"delivered before it was traded", w.treasury, kernel.CodeInvalidKnownValue, "/args/deliver_from", func(c *stlapi.RecordFXForward) { c.DeliverFrom = w.day(-11) }},
		{"a window that ends before it begins", w.treasury, kernel.CodeInvalidKnownValue, "/args/deliver_until", func(c *stlapi.RecordFXForward) { c.DeliverUntil = w.day(-6) }},
		{"an order TRD does not know", w.treasury, kernel.CodeReferenceInvalid, "/args/orders/0/order_id", func(c *stlapi.RecordFXForward) { c.Orders = hedged("order.none 1.00") }},
		{"an order in another currency", w.treasury, stlapi.CodeFXScopeMismatch, "/args/orders/1/order_id", func(c *stlapi.RecordFXForward) {
			c.Orders = hedged("order.sa 1.00", "order.eur.1 1.00")
		}},
		{"more hedged than sold", w.treasury, stlapi.CodeFXForwardExceeded, "/args/orders", func(c *stlapi.RecordFXForward) { c.Orders = hedged("order.sa 800.01") }},
	} {
		cmd := w.forwardCmd("fwd.1", "800.00", "6.87654321", "order.sa 800.00")
		c.change(&cmd)
		_, err := w.stl.RecordFXForward(c.ctx, cmd)
		wantRefused(t, c.what, err, c.code, c.path)
	}
	cmd := w.forwardCmd("fwd.1", "800.00", "6.87654321", "order.sa 800.00")
	r, err := w.stl.RecordFXForward(w.treasury, cmd)
	w.must(err)
	again, err := w.stl.RecordFXForward(w.treasury, cmd)
	w.must(err)
	if r.ObjectID != "fwd.1" || r.RowVersion != 1 || r.Status != stlapi.ForwardRecorded || !again.Replayed || again.ActionID != r.ActionID {
		t.Fatalf("recorded %+v, again %+v", r, again)
	}
	_, err = w.stl.RecordFXForward(w.treasury, w.forwardCmd("fwd.1", "900.00", "6.87654321"))
	wantRefused(t, "the ID with other terms", err, kernel.CodeInvalidState, "/args/forward_id")
	twice := w.forwardCmd("fwd.2", "800.00", "6.87654321")
	twice.ContractNumber = "FWD-fwd.1"
	_, err = w.stl.RecordFXForward(w.treasury, twice)
	wantRefused(t, "the bank's number twice", err, stlapi.CodeBusinessKeyConflict, "/args/contract_number")
	twice.Bank = stlapi.ForwardBank{Name: "合成银行上海分行"} // another bank numbers its contracts for itself
	twice.TradeDate, twice.DeliverFrom, twice.DeliverUntil = w.day(0), w.day(3), w.day(3)
	w.must2(w.stl.RecordFXForward(w.treasury, twice))

	v := w.contract("fwd.1")
	if v.State != stlapi.ForwardLapsed || v.LeftMinor != "80000" || v.Rate != "6.87654321" || v.SoldCurrency != "USD" || v.BoughtCurrency != "CNY" ||
		v.TimeZone != "Asia/Shanghai" || v.DeliverFrom != w.day(-5) || v.DeliverUntil != w.day(-1) || v.BankAccount == nil || v.BankAccount.ConfigID != "bank.usd" ||
		len(v.Assignments) != 1 || len(v.Orders) != 1 || v.Orders[0].HedgedMinor != "80000" || v.Orders[0].ConvertedMinor != "0" || v.Orders[0].DifferenceMinor != "0" {
		t.Fatalf("recorded %+v", v)
	}
	one := w.contract("fwd.2")
	if one.State != stlapi.ForwardPending || one.BankName != "合成银行上海分行" || one.BankAccount != nil || len(one.Orders) != 0 {
		t.Fatalf("of a bank by its name %+v", one)
	}
	for after, want := range map[time.Duration]string{time.Until(w.noon(3)) - 12*time.Hour - time.Second: stlapi.ForwardPending,
		time.Until(w.noon(3)) - 12*time.Hour + time.Second: stlapi.ForwardDeliverable, time.Until(w.noon(4)) - 12*time.Hour + time.Second: stlapi.ForwardLapsed} {
		w.stl.Clock = laterClock{after}
		if s := w.contract("fwd.2").State; s != want {
			t.Errorf("%s from now %s, want %s", after, s, want)
		}
	}
	w.stl.Clock = laterClock{}

	assign := func(ctx context.Context, id string, version int64, orders ...string) error {
		_, err := w.stl.AssignForwardOrders(ctx, stlapi.AssignForwardOrders{IdempotencyKey: w.key(), ForwardID: id, ExpectedVersion: version,
			Orders: hedged(orders...), Reason: "订单调整（合成）"})
		return err
	}
	w.must(assign(w.treasury, "fwd.2", 1, "order.sa 200.00"))
	s, err := w.stl.GetOrderSettlement(w.treasury, "order.sa")
	w.must(err)
	var named []string
	for _, f := range s.Forwards {
		named = append(named, f.ForwardID+" "+f.HedgedMinor+" "+f.State)
	}
	if slices.Sort(named); !slices.Equal(named, []string{"fwd.1 80000 lapsed", "fwd.2 20000 pending"}) {
		t.Fatalf("the order's settlement names %v", named)
	}
	w.must(assign(w.treasury, "fwd.2", 2))
	if s, err = w.stl.GetOrderSettlement(w.treasury, "order.sa"); err != nil || len(s.Forwards) != 1 {
		t.Fatalf("after its removal %+v %v", s.Forwards, err)
	}
	wantRefused(t, "an old version", assign(w.treasury, "fwd.2", 2), kernel.CodeVersionConflict, "/args/expected_version")
	wantRefused(t, "more than the contract sells", assign(w.treasury, "fwd.2", 3, "order.sa 800.01"), stlapi.CodeFXForwardExceeded, "/args/orders")
	wantRefused(t, "an AI agent assigns", assign(agent, "fwd.2", 3), kernel.CodePermissionDenied, "/")
	wantRefused(t, "who sees only what is theirs", assign(own, "fwd.2", 3), kernel.CodeNotFound, "/args/forward_id")
	wantRefused(t, "another company", assign(other, "fwd.2", 3), kernel.CodeNotFound, "/args/forward_id")

	for _, c := range []struct {
		what       string
		ctx        context.Context
		cmd        stlapi.CloseOutFXForward
		code, path string
	}{
		{"who recorded it", w.treasury, w.closeOutCmd("fwd.1", 1, "800.00", "-120.50"), stlapi.CodeIndependentReviewRequired, "/args/forward_id"},
		{"a credit manager", w.manager, w.closeOutCmd("fwd.1", 1, "800.00", "-120.50"), kernel.CodePermissionDenied, "/"},
		{"an AI agent", agent, w.closeOutCmd("fwd.1", 1, "800.00", "-120.50"), kernel.CodePermissionDenied, "/"},
		{"a part of what is left", w.treasury2, w.closeOutCmd("fwd.1", 1, "799.99", "-120.50"), kernel.CodeInvalidKnownValue, "/args/amount"},
		{"no contract", w.treasury2, w.closeOutCmd("fwd.none", 1, "800.00", "0"), kernel.CodeNotFound, "/args/forward_id"},
	} {
		_, err = w.stl.CloseOutFXForward(c.ctx, c.cmd)
		wantRefused(t, c.what+" closes out", err, c.code, c.path)
	}
	r, err = w.stl.CloseOutFXForward(w.treasury2, w.closeOutCmd("fwd.1", 1, "800.00", "-120.50"))
	w.must(err)
	if v = w.contract("fwd.1"); r.Status != stlapi.ForwardClosedOut || r.RowVersion != 2 || v.State != stlapi.ForwardClosedOut || v.LeftMinor != "0" ||
		v.ClosedOutMinor != "80000" || len(v.CloseOuts) != 1 || v.CloseOuts[0].GainLossMinor != "-12050" || v.CloseOuts[0].ClosedBy.ID != "treasury.2" {
		t.Fatalf("closed out %+v %+v", r, v)
	}
	_, err = w.stl.CloseOutFXForward(w.treasury2, w.closeOutCmd("fwd.1", 2, "800.00", "0"))
	wantRefused(t, "twice", err, kernel.CodeInvalidState, "/args/forward_id")

	for typ, n := range map[string]int{stlapi.EventFXForwardRecorded: 2, stlapi.EventFXForwardOrdersAssigned: 2, stlapi.EventFXForwardClosedOut: 1} {
		got := 0
		for _, e := range w.events("company.A", stlapi.Source) {
			if e.Type == typ {
				got++
			}
		}
		if got != n {
			t.Errorf("%d events %s, want %d", got, typ, n)
		}
	}
	for what, statement := range map[string]string{
		"terms that change":                `UPDATE brant_stl.fx_forward SET rate = 7`,
		"a version without what it is for": `UPDATE brant_stl.fx_forward SET row_version = row_version + 1`,
		"an order's amount that changes":   `UPDATE brant_stl.fx_forward_order SET amount_minor = 1`,
		"a close-out that changes":         `UPDATE brant_stl.fx_forward_close_out SET gain_loss_minor = 0`,
		"a contract that is deleted":       `DELETE FROM brant_stl.fx_forward`,
	} {
		if err := w.exec(statement); err == nil {
			t.Errorf("%s: the database took it", what)
		}
	}
}

// STL-INV-026: a conversion delivers under a contract at the contract's rate to its last digit, in its currencies, valued on
// a day of its window in the company's time zone, and sells no more than is left. USD 800.00 at 6.87654321 is delivered in
// two parts that do not divide it evenly (333.33 brings CNY 2,292.16, 466.67 brings 3,209.08); the second is exactly what is
// left, a cent more is refused; the reversed one gives its amount back, and another takes it. A conversion that names no
// contract is what it was.
func TestDeliveriesTakeAForwardsRateInsideItsWindow(t *testing.T) {
	w := newForwardWorld(t)
	w.usdReceipt("fund.800", "800.00")
	w.usdReceipt("fund.more", "800.00")
	w.money("fund.cny", stlapi.FundReceipt, "customer.2", "", w.cny, w.bankCNY, "100.00")
	w.forward("fwd.1", "800.00", "6.87654321")
	for _, c := range []struct {
		what       string
		code, path string
		change     func(*stlapi.RecordFund)
	}{
		{"the last digit of the rate", kernel.CodeInvalidKnownValue, "/args/fx/bank_rate", func(c *stlapi.RecordFund) { c.FX.BankRate = "6.87654322" }},
		{"the day before the window", kernel.CodeInvalidKnownValue, "/args/value_date", func(c *stlapi.RecordFund) {
			c.ValueDate = kernel.FormatTimestamp(w.noon(-5).Add(-12*time.Hour - time.Microsecond))
		}},
		{"the day after the window", kernel.CodeInvalidKnownValue, "/args/value_date", func(c *stlapi.RecordFund) {
			c.ValueDate = kernel.FormatTimestamp(w.noon(0).Add(-12 * time.Hour))
		}},
		{"the other way round", stlapi.CodeFXScopeMismatch, "/args/fx/forward_id", func(c *stlapi.RecordFund) {
			c.SourceFundRecordID, c.Currency, c.BankAccount = "fund.cny", stlRef(w.usd), stlRef(w.bankUSD)
			c.FX.SoldAmount, c.ReceivedAmount = "10.00", "68.77"
		}},
		{"a contract nobody recorded", kernel.CodeReferenceInvalid, "/args/fx/forward_id", func(c *stlapi.RecordFund) { c.FX.ForwardID = "fwd.none" }},
		{"the bank's figure off by a cent", kernel.CodeInvalidKnownValue, "/args/fx/bank_rate", func(c *stlapi.RecordFund) { c.ReceivedAmount = "2292.15" }},
	} {
		x := w.deliveryCmd("fx.x", "fwd.1", "fund.800", "333.33", "6.87654321", "2292.16", w.noon(-3))
		c.change(&x)
		_, err := w.stl.RecordFund(w.treasury, x)
		wantRefused(t, c.what, err, c.code, c.path)
	}
	// The first and the last instant of the window.
	w.must2(w.stl.RecordFund(w.treasury, w.deliveryCmd("fx.1", "fwd.1", "fund.800", "333.33", "6.87654321", "2292.16", w.noon(-5).Add(-12*time.Hour))))
	v := w.contract("fwd.1")
	if v.LeftMinor != "46667" || v.DeliveredMinor != "33333" || v.State != stlapi.ForwardLapsed || v.RowVersion != 1 || len(v.Deliveries) != 1 ||
		v.Deliveries[0].ProceedsMinor != "229216" || v.Deliveries[0].ValueDate != w.day(-5) || v.Deliveries[0].DifferenceMinor != "" {
		t.Fatalf("one part %+v", v)
	}
	over := w.deliveryCmd("fx.2", "fwd.1", "fund.more", "466.68", "6.87654321", "3209.15", w.noon(-1))
	_, err := w.stl.RecordFund(w.treasury, over)
	wantRefused(t, "a cent more than is left", err, stlapi.CodeFXForwardExceeded, "/args/fx/sold_amount")
	if rej, _ := kernel.AsRejection(err); !strings.Contains(rej.Fields[0].Reason, "466.67 USD is left of contract fwd.1") {
		t.Fatalf("the refusal names no figure: %+v", rej.Fields)
	}
	w.must2(w.stl.RecordFund(w.treasury, w.deliveryCmd("fx.2", "fwd.1", "fund.800", "466.67", "6.87654321", "3209.08",
		w.noon(0).Add(-12*time.Hour-time.Microsecond))))
	if v = w.contract("fwd.1"); v.LeftMinor != "0" || v.State != stlapi.ForwardDelivered || len(v.Deliveries) != 2 {
		t.Fatalf("delivered %+v", v)
	}
	_, err = w.stl.RecordFund(w.treasury, w.deliveryCmd("fx.3", "fwd.1", "fund.more", "0.01", "6.87654321", "0.07", w.noon(-1)))
	wantRefused(t, "a third part", err, stlapi.CodeFXForwardExceeded, "/args/fx/sold_amount")
	_, err = w.stl.CloseOutFXForward(w.treasury2, w.closeOutCmd("fwd.1", 1, "0.01", "0"))
	wantRefused(t, "closing out nothing", err, kernel.CodeInvalidState, "/args/forward_id")
	f, err := w.stl.GetFundRecord(w.treasury, "fx.2")
	w.must(err)
	if f.FX == nil || f.FX.ForwardID != "fwd.1" || f.FX.BankRate != "6.87654321" {
		t.Fatalf("conversion %+v", f.FX)
	}

	w.reverseFund("fx.2")
	if v = w.contract("fwd.1"); v.LeftMinor != "46667" || len(v.Deliveries) != 2 || v.Deliveries[1].Status != stlapi.FundReversed || v.Deliveries[1].DifferenceMinor != "" {
		t.Fatalf("given back %+v", v)
	}
	// With the bank's fee: what the rate brings less the fee comes in.
	last := w.deliveryCmd("fx.4", "fwd.1", "fund.more", "466.67", "6.87654321", "3199.08", w.noon(-2))
	last.FX.Fee = "10.00"
	w.must2(w.stl.RecordFund(w.treasury, last))
	if v = w.contract("fwd.1"); v.LeftMinor != "0" || v.Deliveries[2].ProceedsMinor != "320908" {
		t.Fatalf("taken again %+v", v)
	}
	w.money("fund.plain", stlapi.FundReceipt, "customer.1", "", w.usd, w.bankUSD, "10.00")
	w.convert("fx.plain", "fund.plain", "10.00", "6.9", "69.00")
	if f, err = w.stl.GetFundRecord(w.treasury, "fx.plain"); err != nil || f.FX.ForwardID != "" {
		t.Fatalf("a conversion under no contract %+v %v", f.FX, err)
	}

	// The database holds it whatever the code does.
	w.forward("fwd.2", "100.00", "6.9")
	raw := func(id, sold, received, rate, valued string) error {
		return w.exec(`INSERT INTO brant_stl.fund_record (tenant_id, company_id, fund_record_id, kind, direction, status, version, currency, minor_units,
			currency_revision, bank_account_id, bank_account_revision, received_minor, remitted_minor, bank_charges_minor, value_date, bank_reference,
			evidence_ids, source_fund_record_id, sold_currency, sold_minor_units, sold_minor, bank_rate, fee_minor, owner_actor_id, recorded_by_kind,
			recorded_by_id, record_epoch, recorded_at, updated_at, number, fx_forward_id)
			SELECT tenant_id, company_id, '` + id + `', 'fx_conversion', 'in', 'recorded', 1, 'CNY', 2, 1, 'bank.cny', 1, ` + received + `, ` + received + `, 0,
			'` + valued + `', 'raw.` + id + `', ARRAY['x'], 'fund.more', 'USD', 2, ` + sold + `, ` + rate + `, 0, 'treasury.1', 'human', 'treasury.1', 1, now(), now(),
			'` + strings.ToUpper(strings.ReplaceAll(id, ".", "-")) + `', 'fwd.2' FROM brant_stl.fx_forward WHERE forward_id = 'fwd.2'`)
	}
	inside, outside := kernel.FormatTimestamp(w.noon(-2)), kernel.FormatTimestamp(w.noon(0))
	for what, err := range map[string]error{"at another rate": raw("raw.1", "1000", "7000", "7.0", inside), "outside the window": raw("raw.2", "1000", "6900", "6.9", outside),
		"more than the contract sells": raw("raw.3", "10001", "69007", "6.9", inside)} {
		if err == nil || !strings.Contains(err.Error(), "STL-INV-026") {
			t.Errorf("a raw delivery %s: %v", what, err)
		}
	}
	w.must(raw("raw.4", "10000", "69000", "6.9", inside)) // exactly it
}

// STL-INV-027: what a contract brought an order is the order result's own exchange difference, to the cent. S-A's order is
// paid USD 200.00, converted at the analysis rate 7.0 without a contract, and USD 800.00, 400.00 on each of its two
// statements, delivered under a contract at 6.87654321 in parts of 333.33 and 466.67. Each 400.00 realises CNY 2,750.62
// against 2,800.00: −49.38 twice, which is the whole difference of the order's result, and its net cash takes what came in.
// Against the reference rate 6.9 the contract cost 18.76. The ledger's vouchers of the deliveries carry the bank's figures and
// balance. A receipt of another order delivered under the contract is stated for that order.
func TestWhatAForwardBroughtIsTheOrderResultsOwnDifference(t *testing.T) {
	w := newForwardWorld(t)
	w.usdReceipt("fund.200", "200.00")
	w.must2(w.apply("app.pre", "fund.200", "order.sa", "P1", "200.00"))
	w.settle("st.600", "shipment.60")
	w.settle("st.400", "shipment.40")
	w.usdReceipt("fund.800", "800.00")
	w.must2(w.applyTo("app.600", "fund.800", "st.600", "P2", "400.00"))
	w.must2(w.applyTo("app.400", "fund.800", "st.400", "P2", "400.00"))
	w.convert("fx.200", "fund.200", "200.00", "7.0", "1400.00")
	w.forward("fwd.1", "900.00", "6.87654321", "order.sa 800.00")
	w.must2(w.stl.RecordFund(w.treasury, w.deliveryCmd("fx.1", "fwd.1", "fund.800", "333.33", "6.87654321", "2292.16", w.noon(-3))))
	w.must2(w.stl.RecordFund(w.treasury, w.deliveryCmd("fx.2", "fwd.1", "fund.800", "466.67", "6.87654321", "3209.08", w.noon(-2))))

	reference := stlRef(w.fxRate("usd.reference", "USD", "CNY", "6.9", polapi.PurposeSettlement))
	v := w.contract("fwd.1", reference)
	if len(v.Orders) != 1 || v.Reference == nil || v.Reference.Rate != "6.9" || v.LeftMinor != "10000" {
		t.Fatalf("contract %+v", v)
	}
	o, r := v.Orders[0], w.result("order.sa").Live
	if o.OrderID != "order.sa" || o.ConvertedMinor != "80000" || o.RealizedMinor != "550124" || o.AnalysisRate != "7" || o.DifferenceMinor != "-9876" ||
		o.ReferenceDifferenceMinor != "-1876" || o.Gap != "" || len(o.Items) != 2 {
		t.Fatalf("the order %+v", o)
	}
	if fx := r.FXDifference; fx.DifferenceMinor != o.DifferenceMinor || fx.RealizedMinor != "-9876" || fx.UnrealizedMinor != "0" || len(fx.Gaps) != 0 ||
		r.NetCash.ReceiptsMinor != "690124" {
		t.Fatalf("the order's result: difference %+v, receipts %s", r.FXDifference, r.NetCash.ReceiptsMinor)
	}
	for _, i := range o.Items { // each is an item of the result
		if !slices.ContainsFunc(r.FXDifference.Items, func(x stlapi.FXItemView) bool { return fmt.Sprintf("%+v", x) == fmt.Sprintf("%+v", i) }) ||
			i.DifferenceMinor != "-4938" || i.Rate != "6.87654321" {
			t.Errorf("item %+v is not the result's", i)
		}
	}
	var parts, against int64
	for _, d := range v.Deliveries {
		parts += minorOf(t, d.DifferenceMinor)
		against += minorOf(t, d.ReferenceDifferenceMinor)
	}
	if parts != -9876 || v.Deliveries[0].DifferenceMinor != "-4114" || v.Deliveries[1].DifferenceMinor != "-5762" || against != -1876 ||
		v.Deliveries[0].ReferenceDifferenceMinor != "-782" || v.Deliveries[1].ReferenceDifferenceMinor != "-1094" {
		t.Fatalf("deliveries %+v", v.Deliveries)
	}
	for what, ref := range map[string]stlapi.ConfigRef{"into another currency": stlRef(w.eurSettlement), "that POL does not know": {Kind: polapi.KindFXRate, ConfigID: "none", Revision: 1}} {
		if _, err := w.stl.GetFXForward(w.treasury, "fwd.1", &ref); path(err) != "/reference_rate_id" {
			t.Errorf("a reference rate %s: %v", what, err)
		}
	}

	w.prepare("gl.1", w.from, time.Now())
	export, posting := w.export("gl.1"), map[string][]string{}
	balanced(t, export)
	for _, x := range export.Vouchers {
		posting[x.SourceID] = append(posting[x.SourceID], posted(t, x)[1:]...)
	}
	for id, want := range map[string][]string{
		"fx.1": {"  Dr 1002.bank.cny CNY 2292.16", "  Cr currency_clearing CNY 2292.16", "  Dr currency_clearing USD 333.33 = 2366.64",
			"  Cr 1002.bank.usd USD 333.33 = 2366.64"},
		"fx.2": {"  Dr 1002.bank.cny CNY 3209.08", "  Cr currency_clearing CNY 3209.08", "  Dr currency_clearing USD 466.67 = 3313.36",
			"  Cr 1002.bank.usd USD 466.67 = 3313.36"},
	} {
		if !slices.Equal(posting[id], want) {
			t.Errorf("%s posts\n%s\nwant\n%s", id, strings.Join(posting[id], "\n"), strings.Join(want, "\n"))
		}
	}

	// The rest goes to an order the contract does not hedge.
	b := w.activeOrder("order.b", "customer.1", w.usd, payStage("P1", "order_confirmed", "10000"))
	b.Analysis = &stl.OrderAnalysis{OrderCurrency: "USD", Currency: "CNY", Rate: "6.8", CurrencyRevision: w.cny.Revision}
	w.orders.put(b)
	w.usdReceipt("fund.b", "100.00")
	w.must2(w.apply("app.b", "fund.b", "order.b", "P1", "100.00"))
	w.must2(w.stl.RecordFund(w.treasury, w.deliveryCmd("fx.3", "fwd.1", "fund.b", "100.00", "6.87654321", "687.65", w.noon(-1))))
	v = w.contract("fwd.1")
	i := slices.IndexFunc(v.Orders, func(x stlapi.ForwardOrderResultView) bool { return x.OrderID == "order.b" })
	if i < 0 || v.Orders[i].HedgedMinor != "" || v.Orders[i].DifferenceMinor != "765" || v.Orders[i].RealizedMinor != "68765" || v.Deliveries[2].DifferenceMinor != "765" ||
		w.result("order.b").Live.FXDifference.DifferenceMinor != "765" {
		t.Fatalf("another order's receipt %+v", v.Orders)
	}
	// A reversed delivery brought nothing: the receipt is unconverted again, and the order's result says so.
	w.reverseFund("fx.2")
	v = w.contract("fwd.1")
	i = slices.IndexFunc(v.Orders, func(x stlapi.ForwardOrderResultView) bool { return x.OrderID == "order.sa" })
	if fx := w.result("order.sa").Live.FXDifference; v.Orders[i].DifferenceMinor != fx.RealizedMinor || v.Orders[i].ConvertedMinor != "33334" || len(fx.Gaps) != 2 {
		t.Fatalf("after the reversal: contract %+v, result %+v", v.Orders[i], fx)
	}
}

// The list of contracts over HTTP against the read by ID (list_proof_integration_test.go): one contract in each state, of
// olive (lapsed, delivered), tess (closed out by olive) and wes (to come with a bank known by its name; deliverable, CNY sold).
func TestTheForwardListShowsWhatTheReadByIDShows(t *testing.T) {
	w := newForwardWorld(t)
	olive, tess, wes := finance(w.world, "olive", "east"), finance(w.world, "tess", "east"), finance(w.world, "wes", "west")
	record := func(by context.Context, id string, change func(*stlapi.RecordFXForward)) {
		t.Helper()
		cmd := w.forwardCmd(id, "100.00", "6.9")
		change(&cmd)
		w.must2(w.stl.RecordFXForward(by, cmd))
	}
	record(olive, "fwd.lapsed", func(c *stlapi.RecordFXForward) { c.Orders = hedged("order.sa 60.00") })
	record(olive, "fwd.delivered", func(*stlapi.RecordFXForward) {})
	record(tess, "fwd.closed", func(*stlapi.RecordFXForward) {})
	record(wes, "fwd.pending", func(c *stlapi.RecordFXForward) {
		c.Bank, c.DeliverFrom, c.DeliverUntil = stlapi.ForwardBank{Name: "合成银行上海分行"}, w.day(20), w.day(30)
	})
	record(wes, "fwd.deliverable", func(c *stlapi.RecordFXForward) {
		c.SoldCurrency, c.BoughtCurrency, c.Rate, c.DeliverUntil = stlRef(w.cny), stlRef(w.usd), "0.145", w.day(10)
	})
	w.usdReceipt("fund.1", "100.00")
	w.must2(w.stl.RecordFund(w.treasury, w.deliveryCmd("fx.1", "fwd.delivered", "fund.1", "100.00", "6.9", "690.00", w.noon(-1))))
	w.must2(w.stl.CloseOutFXForward(olive, w.closeOutCmd("fwd.closed", 1, "100.00", "5.00")))

	l := newListProof(t, w.world, "east", "olive", "tess", stlapi.PermissionRead, stlapi.PermissionAudit, "trd.read")
	const forwards = apiRoot + "/stl/fx_forwards"
	l.prove(t, provedList{route: forwards, rows: "forwards", id: by("forward_id"), at: "updated_at", command: "stl/" + stlapi.CommandListFXForwards,
		get: under(forwards, "forward_id"), filters: map[string]func(row) bool{
			"state=pending":                 is("forward_id", "fwd.pending"),
			"state=deliverable":             is("forward_id", "fwd.deliverable"),
			"state=lapsed":                  is("forward_id", "fwd.lapsed"),
			"state=delivered":               is("forward_id", "fwd.delivered"),
			"state=closed_out":              is("forward_id", "fwd.closed"),
			"bank_account_id=bank.usd":      func(r row) bool { return r["bank_account"] != nil },
			"sold_currency=CNY":             is("forward_id", "fwd.deliverable"),
			"deliver_before=" + w.day(11):   func(r row) bool { return r["deliver_until"].(string) < w.day(11) },
			"q=上海":                          is("forward_id", "fwd.pending"),
			"q=FWD-fwd.L&sold_currency=USD": is("forward_id", "fwd.lapsed"),
		}})
}

// Two deliveries race for the last of a contract, and a close-out behind them: each waits for the contract's row, the first
// takes what is left, the second is refused and records nothing, and there is nothing to close out.
func TestDeliveriesRaceForTheLastOfAForward(t *testing.T) {
	w := newForwardWorld(t)
	w.usdReceipt("fund.a", "100.00")
	w.usdReceipt("fund.b", "100.00")
	w.forward("fwd.1", "100.00", "6.9")
	pool := pgtest.AppPool(t)
	_, release := w.holding(`SELECT 1 FROM brant_stl.fx_forward WHERE forward_id = 'fwd.1' FOR UPDATE`)
	results := make(chan error, 3)
	for _, x := range []string{"a", "b"} {
		go func() {
			_, err := w.stl.RecordFund(w.treasury, w.deliveryCmd("fx."+x, "fwd.1", "fund."+x, "100.00", "6.9", "690.00", w.noon(-1)))
			results <- err
		}()
	}
	awaitWaiters(t, pool, "brant_stl.fx_forward", 2)
	go func() {
		_, err := w.stl.CloseOutFXForward(w.treasury2, w.closeOutCmd("fwd.1", 1, "100.00", "-20.00"))
		results <- err
	}()
	awaitWaiters(t, pool, "brant_stl.fx_forward", 3)
	release()
	var got []string
	for range 3 {
		got = append(got, code(<-results))
	}
	if slices.Sort(got); !slices.Equal(got, []string{stlapi.CodeFXForwardExceeded, kernel.CodeInvalidState, "OK"}) {
		t.Fatalf("outcomes %q", got)
	}
	if v := w.contract("fwd.1"); v.LeftMinor != "0" || len(v.Deliveries) != 1 || len(v.CloseOuts) != 0 || v.State != stlapi.ForwardDelivered {
		t.Fatalf("contract %+v", v)
	}
}

// Over HTTP with OIDC access tokens on the composed platform: the treasurer records a contract (replayed and reconciled with
// the same action), delivers under it and reads what it brought against a reference rate, each answer in the structure the
// OpenAPI document states; an AI agent holding every permission is refused each command.
func TestForwardContractOverHTTP(t *testing.T) {
	w := newForwardWorld(t)
	w.usdReceipt("fund.200", "200.00")
	w.must2(w.apply("app.pre", "fund.200", "order.sa", "P1", "200.00"))
	w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("ai", "agent.treasury"), DataScope: "company", Permissions: []string{
		stlapi.CommandRecordFXForward, stlapi.CommandAssignForwardOrders, stlapi.CommandCloseOutFXForward, stlapi.PermissionRead, "pol.read"}})
	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	treasurer := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "treasury.1", "human"), n: 300}
	agent := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "agent.treasury", "ai"), n: 500}
	ref := func(r polapi.ConfigRef) map[string]any {
		return map[string]any{"kind": r.Kind, "id": r.ConfigID, "revision": r.Revision}
	}

	const commands = "/api/brant/v1/stl/commands/"
	for _, command := range []string{stlapi.CommandRecordFXForward, stlapi.CommandAssignForwardOrders, stlapi.CommandCloseOutFXForward} {
		if status, out := agent.do("POST", commands+command, map[string]any{"command": command}); status != http.StatusForbidden || out["code"] != kernel.CodePermissionDenied {
			t.Errorf("an agent's %s: %d %v", command, status, out)
		}
	}
	record := map[string]any{"contract": stlapi.Contract, "command": stlapi.CommandRecordFXForward, "idempotency_key": "forward.http.record",
		"args": map[string]any{"forward_id": "fwd.http", "contract_number": "DF2026-118", "bank": map[string]any{"bank_account": ref(w.bankUSD)},
			"sold_currency": ref(w.usd), "sold_amount": "200.00", "bought_currency": ref(w.cny), "rate": "7.05", "trade_date": w.day(-10),
			"deliver_from": w.day(-5), "deliver_until": w.day(-1), "evidence_ids": []any{w.advice}}}
	status, first := treasurer.do("POST", commands+stlapi.CommandRecordFXForward, record)
	if status != http.StatusOK || first["object_id"] != "fwd.http" || first["status"] != stlapi.ForwardRecorded {
		t.Fatalf("fx_forward.record %d %v", status, first)
	}
	if status, again := treasurer.do("POST", commands+stlapi.CommandRecordFXForward, record); status != http.StatusOK || again["replayed"] != true ||
		again["action_id"] != first["action_id"] {
		t.Errorf("the same request again %d %v", status, again)
	}
	if status, rec := treasurer.do("POST", commands+stlapi.CommandRecordFXForward+"/reconcile", record); status != http.StatusOK || rec["state"] != "committed" ||
		rec["action_id"] != first["action_id"] {
		t.Errorf("reconcile %d %v", status, rec)
	}
	treasurer.command("stl", stlapi.Contract, stlapi.CommandRecordFund, map[string]any{"fund_record_id": "fx.http", "kind": stlapi.FundFXConversion,
		"source_fund_record_id": "fund.200", "currency": ref(w.cny), "bank_account": ref(w.bankCNY), "received_amount": "1410.00",
		"value_date": kernel.FormatTimestamp(w.noon(-2)), "bank_reference": "FX-0118", "evidence_ids": []any{w.advice},
		"fx": map[string]any{"sold_amount": "200.00", "bank_rate": "7.05", "forward_id": "fwd.http"}})
	reference := w.fxRate("usd.reference", "USD", "CNY", "7.1", polapi.PurposeSettlement)
	// The composed platform's TRD does not have the stand-in's order: the contract's read says so.
	w.must2(w.stl.AssignForwardOrders(w.treasury, stlapi.AssignForwardOrders{IdempotencyKey: w.key(), ForwardID: "fwd.http", ExpectedVersion: 1,
		Orders: hedged("order.sa 200.00"), Reason: "补登对应订单（合成）"}))

	p := newSchemaProbe(t, treasurer)
	const forwards = "/api/brant/v1/stl/fx_forwards"
	list := p.get(forwards, forwards+"?state=delivered&bank_account_id=bank.usd&sold_currency=USD&deliver_before="+w.day(0)+"&q=DF2026&limit=10")
	if x, _ := list["forwards"].([]any); len(x) != 1 || brcDig(x[0], "contract_number") != "DF2026-118" || brcDig(x[0], "left_minor") != "0" {
		t.Fatalf("listed %v", list)
	}
	view := p.get(forwards+"/{id}", fmt.Sprintf("%s/fwd.http?reference_rate_id=%s&reference_rate_revision=%d", forwards, reference.ConfigID, reference.Revision))
	if brcDig(view, "orders", 0, "gap") != stlapi.ForwardGapNotShown || brcDig(view, "orders", 0, "hedged_minor") != "20000" || brcDig(view, "deliveries", 0, "reference_difference_minor") != "-1000" ||
		brcDig(view, "reference", "rate") != "7.1" {
		t.Fatalf("read %v", view)
	}
	// Every member the document names was met, but those of a bank by its name, a close-out, a next page and an order TRD shows.
	for _, member := range slices.Concat(p.unmet(forwards), p.unmet(forwards+"/{id}")) {
		if !strings.HasSuffix(member, "bank_name") && member != "next" && !strings.HasPrefix(member, "close_outs") && !strings.HasPrefix(member, "orders[].") &&
			member != "deliveries[].difference_minor" {
			t.Errorf("no answer held %s", member)
		}
	}
	fund := p.get("/api/brant/v1/stl/fund_records/{id}", "/api/brant/v1/stl/fund_records/fx.http")
	settlement := p.get("/api/brant/v1/stl/orders/{id}/settlement", "/api/brant/v1/stl/orders/order.sa/settlement")
	if brcDig(fund, "fx", "forward_id") != "fwd.http" || brcDig(settlement, "forwards", 0, "forward_id") != "fwd.http" {
		t.Fatalf("the conversion %v, the order's contracts %v", fund["fx"], settlement["forwards"])
	}
	for _, q := range []string{"?state=open", "?deliver_before=2026-13-01", "?sold_currency=usd", "?bank=x"} {
		if status, out := treasurer.do("GET", forwards+q, nil); status != http.StatusUnprocessableEntity || out["code"] != kernel.CodeSchemaInvalid {
			t.Errorf("%s: %d %v", q, status, out)
		}
	}
}
