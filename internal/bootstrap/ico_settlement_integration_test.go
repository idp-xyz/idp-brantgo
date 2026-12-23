//go:build integration

package bootstrap_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ICO-INV-007, ICO-INV-008: each company states what its own settlement has, brought to the group's currency at the rate
// revisions it names, none of which is assumed. The two are compared by document to the cent; a difference is accepted by a
// person of each company and stays one. Where the agreement keeps the seller's cost from the buyer, it never reaches the
// buyer, which has no margin of the group and is told why, while the seller has it.
//
// hk sells L1 24 × 8.05 = 193.20 USD and buys them inside at 6.843, 164.23 USD; they cost cn 24 × 30.00 = 720.00 CNY. The
// group's currency is CNY; cn brings USD to it at 7.1, hk at 7.2. While hk holds them: 164.23 × 7.1 = 1166.033 → 1166.03
// held, the profit in it 1166.033 − 720.00 → 446.03, margin 0 − 720.00 + 1166.03 − 446.03 = 0.00. Once they are sold
// outside: 193.20 × 7.2 = 1391.04, margin 1391.04 − 720.00 = 671.04.
func TestSettlementsAreComparedAndAnUndisclosedCostStaysWithTheSeller(t *testing.T) {
	x := newIcoTrade(t)
	hk, cn := x.hk, x.cn
	service := hk.c.ICO
	rate := func(c *icoCompany, id, rate, purpose string) *icoapi.ConfigRef {
		c.s.rateConfig(id, map[string]any{"from_currency": "USD", "to_currency": "CNY", "rate": rate, "purpose": purpose, "source_name": "SYNTHETIC RATE",
			"observed_at": kernel.FormatTimestamp(c.s.from)})
		return &icoapi.ConfigRef{Kind: icoapi.KindFXRate, ConfigID: id, Revision: 1}
	}
	hk.s.config("currency", "CNY", map[string]any{"code": "CNY", "name": "人民币", "minor_units": 2, "rounding": polapi.RoundingHalfUp})
	hkRate, cnRate := rate(hk, "fx.group.usd", "7.2", polapi.PurposeGroupConsolidation), rate(cn, "fx.group.usd", "7.1", polapi.PurposeGroupConsolidation)
	otherPurpose := rate(cn, "fx.booking.usd", "7.1", polapi.PurposeGLBooking)

	external := &s5scDeal{id: "hk", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"L1", "ST01.red.S", "24", "8.05", "6.843"},
		{"L2", "ST01.red.M", "36", "8.00", "4.85"}}}
	sale := &s5scDeal{id: "cn1", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"M1", "ST01.red.S", "24", "6.843", "30.00"}}}
	purchase := &s5scDeal{id: "hk1", of: "hk", lines: external.lines[:1]}
	hk.sells(external)
	x.carry()
	agreement := x.agreed(func(c *icoapi.ProposeAgreement) {
		c.SkuIDs, c.GroupCurrency, c.DisclosesCost = []string{"ST01.red.S"}, "CNY", false
		c.Price = icoapi.PriceRule{Rule: icoapi.RuleResaleMinus, Ratio: "0.15", Digits: 3}
	})
	id := x.ordered(agreement, external.order(), "L1", "24")
	state := func(c *icoCompany, result, agreed *icoapi.ConfigRef) icoapi.StateSettlement {
		return icoapi.StateSettlement{IdempotencyKey: c.key(), InternalOrderID: id, ResultRate: result, AgreementRate: agreed, ExpectedVersion: c.order(id).RowVersion}
	}
	refused := func(c *icoCompany, cmd icoapi.StateSettlement, code, path string, texts ...string) {
		t.Helper()
		_, err := service.StateSettlement(c.treasury, cmd)
		c.refusal(err, code, path, texts...)
	}
	refused(cn, state(cn, nil, cnRate), kernel.CodeInvalidState, "/args/internal_order_id", "This company has bound no document to the internal order")

	cn.sells(sale)
	hk.buys(external, purchase)
	x.bound(id, "L1", sale, purchase)
	const name = "Name the fx_rate revision of purpose group_consolidation from USD to CNY"
	refused(cn, state(cn, nil, nil), icoapi.CodeFXScopeMismatch, "/args/agreement_rate", name)
	refused(cn, state(cn, cnRate, cnRate), kernel.CodeInvalidKnownValue, "/args/result_rate", "The figures are in CNY, the group's currency: no rate applies")
	refused(cn, state(cn, nil, otherPurpose), icoapi.CodeFXScopeMismatch, "/args/agreement_rate", "Not a rate in force of purpose group_consolidation from USD to CNY")
	refused(hk, state(hk, nil, nil), icoapi.CodeFXScopeMismatch, "/args/result_rate", name)
	refused(hk, state(hk, hkRate, hkRate), kernel.CodeInvalidKnownValue, "/args/agreement_rate", "The selling company states the rate of the agreement's currency")

	// cn has shipped and settled its sale. hk has the goods and has not settled its purchase: what it states has nothing.
	cn.buys(sale, sale)
	all := [][2]string{{"M1", "24"}}
	cn.s.deliver(sale, "delivery.cn1", all, all)
	cn.s.ship(sale, "shipment.cn1", all)
	x.carry()
	cn.s.settle("stmt.cn1", "shipment.cn1", 1)
	cn.billed(sale)
	document := brcStr(cn.s.get(brcMerchandiser, "/api/brant/v1/ful/shipments/shipment.cn1")["number"])
	hk.receives(purchase, document)
	x.carry()
	settlement := func(c *icoCompany) icoapi.SettlementView {
		t.Helper()
		v, err := service.GetSettlement(c.credit, id)
		c.must(err)
		return v
	}
	once(cn, cn.treasury, icoapi.CommandStateSettlement, service.StateSettlement, state(cn, nil, cnRate), func(c *icoapi.StateSettlement) { c.AgreementRate = nil })
	x.carry()
	if v := settlement(hk); v.State != "awaiting" || v.Buyer != nil || v.Seller.AmountMinor != "16423" || len(v.Differences) != 0 {
		t.Fatalf("only cn stated: %+v", v)
	}
	margins := func(when, buyer, seller string) {
		t.Helper()
		if a, b := hk.margin("group_margins/"+id), cn.margin("group_margins/"+id); a != buyer || b != seller {
			t.Fatalf("%s: hk reads %q, cn %q; want %q, %q", when, a, b, buyer, seller)
		}
	}
	margins("only cn stated", "- - - - - - seller_cost_not_disclosed buyer_not_stated", "- - 72000 - - - buyer_not_stated")
	hk.must2(service.StateSettlement(hk.treasury, state(hk, hkRate, nil)))
	x.carry()
	difference := icoapi.Difference{What: icoapi.DifferenceGoods, Document: document, LineID: "L1", SellerQuantity: "24", BuyerQuantity: "0", SellerMinor: "16423", BuyerMinor: "0"}
	for _, c := range x.companies() {
		if v := settlement(c); v.State != "differing" || len(v.Differences) != 1 || v.Differences[0].Difference != difference {
			t.Fatalf("%s: hk has not settled its purchase: %+v", c.home, v)
		}
	}
	unaccepted := func(when string, want int) {
		t.Helper()
		for _, c := range x.companies() {
			p, err := service.ListSettlements(c.credit, icoapi.SettlementListQuery{Unaccepted: true})
			if c.must(err); len(p.Settlements) != want {
				t.Fatalf("%s: %s: %d settlements with a difference nobody accepted, want %d", c.home, when, len(p.Settlements), want)
			}
		}
	}
	unaccepted("nobody has accepted it", 1)
	margins("the internal sale has no purchase", "0 0 - 116603 - - seller_cost_not_disclosed internal_amounts_differ", "0 0 72000 116603 44603 - internal_amounts_differ")

	// A difference is accepted exactly as it stands, by a person of each company, two different ones, until the earlier of
	// their two dates. It stays a difference.
	week := kernel.Instant(time.Now().Add(7 * 24 * time.Hour))
	accept := func(c *icoCompany, d icoapi.Difference, until time.Time) icoapi.AcceptDifference {
		return icoapi.AcceptDifference{IdempotencyKey: c.key(), InternalOrderID: id, Difference: d, Reason: "供应商结算单待确认", Until: kernel.FormatTimestamp(until),
			ExpectedVersion: c.order(id).RowVersion}
	}
	cent := difference
	cent.BuyerMinor = "1"
	_, err := service.AcceptDifference(cn.credit, accept(cn, cent, week))
	cn.refusal(err, kernel.CodeInvalidState, "/args/difference", "The two companies' statements do not differ so: read the settlement again")
	_, err = service.AcceptDifference(cn.credit, accept(cn, difference, time.Now().Add(-time.Minute)))
	cn.refusal(err, kernel.CodeInvalidKnownValue, "/args/until", "The acceptance would end before it begins")
	once(cn, cn.credit, icoapi.CommandAcceptDifference, service.AcceptDifference, accept(cn, difference, week), func(c *icoapi.AcceptDifference) { c.Reason = "其他" })
	x.carry()
	_, err = service.AcceptDifference(cn.credit, accept(cn, difference, week.Add(time.Hour)))
	cn.refusal(err, kernel.CodeInvalidState, "/args/difference", "The company accepted the difference")
	_, err = service.AcceptDifference(hk.with("credit.manager.B", icoapi.CommandAcceptDifference), accept(hk, difference, week))
	hk.refusal(err, icoapi.CodeIndependentReviewNeeded, "/", "Two different people accept a difference")
	if v := settlement(hk).Differences[0]; v.SellerAcceptance == nil || v.BuyerAcceptance != nil || !v.AcceptedUntil.IsZero() {
		t.Fatalf("one company accepted: %+v", v)
	}
	unaccepted("one company accepted it", 1)
	hk.must2(service.AcceptDifference(hk.credit, accept(hk, difference, week.Add(-24*time.Hour))))
	x.carry()
	for _, c := range x.companies() {
		if v := settlement(c); v.State != "differing" || !v.Differences[0].AcceptedUntil.Equal(week.Add(-24*time.Hour)) || v.Differences[0].BuyerAcceptance.By.Actor.ID != "credit.manager.A" {
			t.Fatalf("%s: both accepted: %+v", c.home, v)
		}
		p, err := service.ListSettlements(c.credit, icoapi.SettlementListQuery{State: "differing"})
		if c.must(err); len(p.Settlements) != 1 || p.Settlements[0].Differences != 1 || !p.Settlements[0].AcceptedUntil.Equal(week.Add(-24*time.Hour)) {
			t.Fatalf("%s: both accepted, in the list: %+v", c.home, p.Settlements)
		}
	}

	unaccepted("both accepted it", 0)

	// hk settles its purchase and states again: nothing differs. The group has earned nothing yet, which only cn can tell.
	hk.billed(purchase)
	x.carry()
	hk.must2(service.StateSettlement(hk.treasury, state(hk, hkRate, nil)))
	x.carry()
	for _, c := range x.companies() {
		if v := settlement(c); v.State != "matched" || len(v.Differences) != 0 || v.Buyer.Number != 2 || v.Seller.OpenMinor != "16423" || v.Buyer.OpenMinor != "16423" {
			t.Fatalf("%s: both settled: %+v", c.home, v)
		}
	}
	margins("hk holds the goods", "0 0 - 116603 - - seller_cost_not_disclosed", "0 0 72000 116603 44603 0")
	hk.s.ship(purchase, "shipment.hk1", [][2]string{{"L1", "24"}})
	x.carry()
	hk.s.settle("stmt.hk1", "shipment.hk1", 1)
	hk.must2(service.StateSettlement(hk.treasury, state(hk, hkRate, nil)))
	x.carry()
	margins("the goods are with the customer", "139104 0 - 0 - - seller_cost_not_disclosed", "139104 0 72000 0 0 67104")

	// The margin names what each company's figures were converted with, and hk not even the currency of cn's result.
	v, err := service.GetGroupMargin(cn.treasury, id)
	cn.must(err)
	rates := func(s icoapi.GroupStatementView) string {
		of := func(r *icoapi.GroupRateView) string {
			if r == nil {
				return "-"
			}
			return fmt.Sprintf("%s %s r%d %s/%s %s %d", r.FXRate.Kind, r.FXRate.ConfigID, r.FXRate.Revision, r.FromCurrency, r.ToCurrency, r.Rate, len(r.FXRateHash))
		}
		return s.CompanyID + ": " + s.ResultCurrency + " " + of(s.ResultRate) + "; " + of(s.AgreementRate)
	}
	if got := []string{rates(v.Statements[0]), rates(v.Statements[1])}; !slices.Equal(got, []string{"company.B: CNY -; fx_rate fx.group.usd r1 USD/CNY 7.1 64",
		"company.A: USD fx_rate fx.group.usd r1 USD/CNY 7.2 64; -"}) {
		t.Fatalf("rates: %q", got)
	}
	v, err = service.GetGroupMargin(hk.treasury, id)
	hk.must(err)
	if got := v.Statements[0]; got.CompanyID != "company.B" || got.ResultCurrency != "" || got.ResultRate != nil {
		t.Fatalf("hk is told of cn's result: %+v", got)
	}
	// The cost is in nothing hk holds.
	for table, text := range map[string]string{"incoming_message": "content", "internal_settlement": "internal_settlement::text", "outgoing_message": "content"} {
		if n := hk.count("company.A", "brant_ico."+table+" WHERE "+text+" LIKE '%72000%'"); n != 0 {
			t.Fatalf("hk holds cn's cost in %d rows of %s", n, table)
		}
	}
	if n := cn.count("company.B", "brant_ico.outgoing_message WHERE kept::text LIKE '%72000%'"); n != 1 {
		t.Fatalf("cn keeps its cost in %d messages", n)
	}
	x.apart()
}
