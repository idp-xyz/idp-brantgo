//go:build integration

package bootstrap_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// icoTrade is the group at work: each company has its own customers, orders, purchases, shipments and statements, made by
// its own people over the HTTP API with the deal builder (s5sc). In hk customer.1 is the customer abroad and supplier.A
// stands for cn; in cn customer.1 stands for hk and supplier.A is a factory. hk's costs and results are in USD, cn's in CNY.
type icoTrade struct{ *icoWorld }

// icoSkus are in the catalogs of both companies.
var icoSkus = []string{"ST01.red.S", "ST01.red.M", "ST01.blue.S"}

func newIcoTrade(t *testing.T) *icoTrade {
	t.Helper()
	w := newWorld(t)
	at := func(w *world) *s5sc {
		return newBRC001On(w, false).s5().s5sc(s5scMeta{ID: "S8-02." + w.home, Title: "集团两家公司的一笔贸易 (S8-02)", Design: []string{"CN-M05", "ICO-INV-001..009"}})
	}
	hk, cn := at(w), at(w.in("company.B"))
	x := &icoTrade{newIcoWorldIn(w)}
	x.hk.s, x.cn.s = hk, cn
	terms := s5scTenant{terms: "O/A 60 days after shipment", stages: []any{map[string]any{"stage_id": "P1", "percent": "100", "trigger": polapi.TriggerAfterShipment,
		"days": 60}}, incoterm: "FCA", place: "TEST NAMED PLACE", calc: "USD", purchase: "USD", skus: icoSkus, limit: "10000.00"}
	hk.dealFoundation(terms)
	terms.calc, terms.salesRate, terms.purchase = "CNY", "7.0", "CNY"
	cn.dealFoundation(terms)
	x.registered()
	return x
}

// person is the ID of the company's person with role template role.
func (c *icoCompany) person(role string) string {
	return strings.ReplaceAll(role, "_", ".") + "." + strings.TrimPrefix(c.home, "company.")
}

// do has the company's person with role run an ICO command over HTTP.
func (c *icoCompany) do(role, command string, args map[string]any) map[string]any {
	c.t.Helper()
	return c.s.cmd(c.person(role), "ico", icoapi.Contract, command, args)
}

// read has the company's person with role read path of ICO over HTTP.
func (c *icoCompany) read(role, path string) map[string]any {
	c.t.Helper()
	return c.s.get(c.person(role), "/api/brant/v1/ico/"+path)
}

// sells takes the company's export order d from the inquiry to its activation.
func (c *icoCompany) sells(d *s5scDeal) {
	c.t.Helper()
	c.s.form(d)
	c.s.clear(d, false)
	if r := c.s.reserve(d, "res."+d.id); r["status"] != stlapi.ReservationReserved {
		c.t.Fatalf("reserve %v", r)
	}
	c.s.activate(d)
}

// buys has the purchaser commit part, lines of d's order, to d's supplier at its offer, and quality release the goods.
func (c *icoCompany) buys(d, part *s5scDeal) {
	c.t.Helper()
	c.s.phase = "deal " + part.id + ": purchase draft"
	var lines []any
	for _, l := range part.lines {
		at := slices.IndexFunc(d.lines, func(o s5scLine) bool { return o.id == l.id }) + 1
		lines = append(lines, map[string]any{"order_line_id": l.id, "quantity": l.qty,
			"source": map[string]any{"kind": purapi.KindSupplierOffer, "id": "offer." + d.id, "revision": 1, "condition_line_id": fmt.Sprintf("OL%d", at)}})
	}
	c.s.cmd(brcPurchaser, "pur", purapi.Contract, "purchase.draft.prepare", map[string]any{"draft_id": "purchase." + part.id, "order_id": part.order(),
		"selection_reason": "按成本快照选定报价（" + part.id + "）", "lines": lines})
	c.s.commit(part, "purchase."+part.id)
	c.s.inspect(part, nil)
}

// receives has the goods of part's commitment recorded as delivered on the supplier's document reference, and verified.
func (c *icoCompany) receives(part *s5scDeal, reference string) {
	c.t.Helper()
	c.s.phase = "deal " + part.id + ": supplier delivery"
	id := "delivery." + part.id
	c.s.source(brcMerchandiser, "receipt."+id, "合成提单副本："+id+"，货物由供应商直发客户。")
	var claim, check []any
	for _, l := range part.lines {
		claim = append(claim, map[string]any{"order_line_id": l.id, "quantity": l.qty})
		check = append(check, map[string]any{"order_line_id": l.id, "verified_quantity": l.qty})
	}
	evidence := []any{map[string]any{"source_id": "receipt." + id, "locator": "提单"}}
	c.s.cmd(brcMerchandiser, "pur", purapi.Contract, purapi.CommandRecordSupplierDelivery, map[string]any{"delivery_id": id, "expected_version": 0,
		"commitment_id": part.commitment, "lines": claim, "handover_place": "CNNGB", "handed_over_at": now(), "evidence": evidence, "supplier_reference": reference})
	c.s.cmd(brcPurchaser, "pur", purapi.Contract, purapi.CommandVerifySupplierDelivery, map[string]any{"delivery_id": id, "expected_version": 1, "decision": "verify",
		"lines": check, "evidence": evidence})
	part.delivery = id
}

// billed has treasury confirm the purchase statement of part's delivery.
func (c *icoCompany) billed(part *s5scDeal) {
	c.t.Helper()
	c.s.phase = "deal " + part.id + ": purchase statement"
	var sources []any
	for _, l := range part.lines {
		sources = append(sources, map[string]any{"delivery_id": part.delivery, "line_id": l.id, "version": 1})
	}
	c.s.cmd(brcTreasury, "stl", stlapi.Contract, stlapi.CommandConfirmSettlement, map[string]any{"statement_id": "stmt.purchase." + part.id,
		"kind": stlapi.StatementPurchase, "sources": sources, "evidence_ids": []string{"supplier.ack." + part.id}})
}

// pays has treasury pay amount USD to part's supplier and apply it to its purchase statement.
func (c *icoCompany) pays(part *s5scDeal, amount string) {
	c.t.Helper()
	c.s.payOut("fund.pay."+part.id, part.supplierID(), "USD", amount, "TT-"+strings.ToUpper(part.id), c.s.bank)
	c.s.applyOn("app.pay."+part.id, "fund.pay."+part.id, map[string]any{"kind": "payable", "statement_id": "stmt.purchase." + part.id}, amount, nil)
}

// paid has treasury receive amount USD for sales statement stmt.<id> and apply it.
func (c *icoCompany) paid(id, amount string) {
	c.t.Helper()
	c.s.fundOf("fund."+id, "USD", c.s.bank, amount, "MT103-"+strings.ToUpper(id))
	c.s.applyOn("app."+id, "fund."+id, s5scInstallment("stmt."+id, "P1"), amount, nil)
}

// states has treasury state what the company's settlement has on internal order id, at the group's rate when it is given.
func (c *icoCompany) states(id string, rate map[string]any) map[string]any {
	c.t.Helper()
	args := map[string]any{"internal_order_id": id, "expected_version": c.read("treasury", "internal_orders/"+id)["row_version"]}
	if rate != nil {
		args["result_rate"] = rate
	}
	return c.do("treasury", icoapi.CommandStateSettlement, args)
}

// margin reads the group's margin at path: revenue, the buyer's costs, the seller's costs, held, unrealised profit and the
// margin in minor units, "-" for one that is absent, and what is open.
func (c *icoCompany) margin(path string) string {
	c.t.Helper()
	v := c.read("treasury", path)
	var out []string
	for _, k := range []string{"revenue", "buyer_costs", "seller_costs", "held", "unrealised_profit", "margin"} {
		if s, ok := v[k+"_minor"].(string); ok {
			out = append(out, s)
		} else {
			out = append(out, "-")
		}
	}
	for _, o := range brcList(v["open"]) {
		out = append(out, brcStr(o))
	}
	return strings.Join(out, " ")
}

// signed has the agreement of args proposed by cn, signed by a person of each company, and returns its ID.
func (x *icoTrade) signed(args map[string]any) string {
	x.t.Helper()
	for k, v := range map[string]any{"counterpart_company_id": "company.A", "side": icoapi.SideSells, "currency": "USD", "group_currency": "USD",
		"trade_terms": "FCA, Incoterms 2020", "payment_days": 60, "notice_days": 30, "valid_from": kernel.FormatTimestamp(time.Now().Add(-time.Hour)),
		"valid_until": kernel.FormatTimestamp(time.Now().Add(365 * 24 * time.Hour)), "evidence_ids": []string{"evidence"}, "expected_version": 0} {
		if _, ok := args[k]; !ok {
			args[k] = v
		}
	}
	id := brcStr(x.cn.do("costing", icoapi.CommandProposeAgreement, args)["object_id"])
	x.carry()
	for _, c := range x.companies() {
		v := c.read("margin_approver", "internal_agreements/"+id)
		c.do("margin_approver", icoapi.CommandSignAgreement, map[string]any{"agreement_id": id, "version": 1,
			"content_sha256": brcDig(v, "versions", 0, "content_sha256"), "expected_version": v["row_version"]})
	}
	x.carry()
	return id
}

// ordered has hk place an internal order for quantity of line of its order, and cn accept it. What is placed has the price
// the read before it gave the line, found in the same way.
func (x *icoTrade) ordered(agreement, order, line, quantity string) string {
	x.t.Helper()
	before := x.hk.read("purchaser", "orders/"+order+"/placement?agreement_id="+agreement)
	id := brcStr(x.hk.do("purchaser", icoapi.CommandPlaceOrder, map[string]any{"agreement_id": agreement, "order_id": order,
		"lines": []any{map[string]any{"order_line_id": line, "quantity": quantity}}, "expected_version": 0})["object_id"])
	x.carry()
	placed, _ := brcDig(x.hk.read("purchaser", "internal_orders/"+id), "versions", 0, "lines", 0).(map[string]any)
	found := false
	for _, l := range brcList(before["lines"]) {
		if open, _ := l.(map[string]any); open["line_id"] == line {
			found = true
			for _, k := range []string{"unit_price", "derivation", "amount_minor", "sku_id", "spec_revision", "unit_id"} {
				if (k != "amount_minor" || open["open"] == quantity) && !reflect.DeepEqual(open[k], placed[k]) {
					x.t.Fatalf("before %s of %s was placed, its %s was %v; placed %v", quantity, line, k, open[k], placed)
				}
			}
		}
	}
	if !found {
		x.t.Fatalf("the placement read of %s has no line %s: %v", order, line, before)
	}
	x.cn.do("order_reviewer", icoapi.CommandAcceptOrder, map[string]any{"internal_order_id": id, "version": 1,
		"expected_version": x.cn.read("order_reviewer", "internal_orders/"+id)["row_version"]})
	x.carry()
	return id
}

// bound has cn bind its order, whose line M1 is line of the internal order, and hk its commitment.
func (x *icoTrade) bound(id, line string, sale, purchase *s5scDeal) {
	x.t.Helper()
	x.cn.do("merchandiser", icoapi.CommandBindOrder, map[string]any{"internal_order_id": id, "order_id": sale.order(),
		"lines":            []any{map[string]any{"line_id": line, "order_line_id": "M1"}},
		"expected_version": x.cn.read("merchandiser", "internal_orders/"+id)["row_version"]})
	x.carry()
	x.hk.do("purchaser", icoapi.CommandBindCommitments, map[string]any{"internal_order_id": id, "commitment_ids": []string{purchase.commitment},
		"expected_version": x.hk.read("purchaser", "internal_orders/"+id)["row_version"]})
	x.carry()
}

// WBS S8-02, CN-M05 (ICO-INV-002..008): one trade of two companies of one group, from the agreements to the group's margin,
// over the HTTP API and with the ordinary documents of each company — the export orders, purchase commitments, shipments,
// deliveries and statements are TRD's, PUR's, FUL's and STL's own.
//
// hk sells to the customer abroad (order.hk, USD): L1 24 × 8.05 = 193.20, L2 36 × 8.00 = 288.00, L3 3 × 9.00 = 27.00,
// together 508.20. It buys the goods from cn under three agreements, none of whose prices divides evenly:
//
//	L1 resale minus 15 %, three digits: 8.05 × 0.85 = 6.8425 → 6.843; 24 × 6.843 = 164.232 → 164.23
//	L2 cost plus 11 %, two digits:      4.37 × 1.11 = 4.8507 → 4.85;  36 × 4.85  = 174.60
//	L3 stated:                          5.125;                        3 × 5.125  = 15.375  → 15.38
//
// cn buys them from a factory (CNY): 24 × 30.00 = 720.00, 36 × 24.00 = 864.00, 3 × 22.50 = 67.50, and pays 50.00 of
// inland freight for L1. The group's rate is 0.1395 USD for one CNY.
//
// Before the customer has any of it (cn has sold everything inside, hk nothing outside), by internal order in USD:
//
//	L1 cn's costs (720.00 + 50.00) × 0.1395 = 107.415 → 107.42; held 164.23; the profit in it 164.23 − 720.00 × 0.1395 =
//	   164.23 − 100.44 = 63.79; margin 0 − 0 − 107.42 + 164.23 − 63.79 = −6.98: the freight, and nothing else
//	L2 864.00 × 0.1395 = 120.528 → 120.53; held 174.60; 174.60 − 120.528 = 54.072 → 54.07; margin 0.00
//	L3 67.50 × 0.1395 = 9.41625 → 9.42; held 15.38; 15.38 − 9.41625 = 5.96375 → 5.96; margin 0.00
//
// Once 10 of L1's 24 are with the customer: revenue 80.50; held 164.23 × 14/24 = 95.8008… → 95.80; the profit in it
// 63.79 × 14/24 = 37.2108… → 37.21; margin 80.50 − 107.42 + 95.80 − 37.21 = 31.67.
//
// Once all of it is, and hk paid 12.00 of freight for order.hk, split over its internal orders by the net value ordered
// (12.00 × 193.20/508.20 = 4.5619…, 6.8004…, 0.6375… → 4.56, 6.80, 0.64): L1 193.20 − 4.56 − 107.42 = 81.22, L2
// 288.00 − 6.80 − 120.53 = 160.67, L3 27.00 − 0.64 − 9.42 = 16.94, together 508.20 − 12.00 − 237.37 = 258.83. The internal
// sale and purchase, 354.21, are in none of them.
func TestOneTradeOfTwoCompaniesOverHTTP(t *testing.T) {
	x := newIcoTrade(t)
	hk, cn := x.hk, x.cn
	group := cn.s.rateConfig("fx.group.cny", map[string]any{"from_currency": "CNY", "to_currency": "USD", "rate": "0.1395", "purpose": polapi.PurposeGroupConsolidation,
		"source_name": "SYNTHETIC GROUP RATE", "observed_at": kernel.FormatTimestamp(cn.s.from)})

	external := &s5scDeal{id: "hk", consignee: "cons.de", freight: "12.00", lines: []s5scLine{{"L1", "ST01.red.S", "24", "8.05", "6.843"},
		{"L2", "ST01.red.M", "36", "8.00", "4.85"}, {"L3", "ST01.blue.S", "3", "9.00", "5.125"}}}
	hk.sells(external)
	x.carry()

	item := func(sku, amount string) []any {
		return []any{map[string]any{"sku_id": sku, "unit_id": "PCS", "amount": amount}}
	}
	legs := []*struct {
		number, line, quantity, price, total string
		rule                                 map[string]any
		sale, purchase                       *s5scDeal // cn's order with its own purchase, hk's purchase
		id                                   string
	}{
		{number: "ICA-RM", line: "L1", quantity: "24", price: "6.843", total: "16423", rule: map[string]any{"rule": icoapi.RuleResaleMinus, "ratio": "0.15", "digits": 3},
			sale:     &s5scDeal{id: "cn1", consignee: "cons.de", freight: "50.00", lines: []s5scLine{{"M1", "ST01.red.S", "24", "6.843", "30.00"}}},
			purchase: &s5scDeal{id: "hk1", of: "hk", lines: external.lines[:1]}},
		{number: "ICA-CP", line: "L2", quantity: "36", price: "4.85", total: "17460", rule: map[string]any{"rule": icoapi.RuleCostPlus, "ratio": "0.11", "digits": 2,
			"items": item("ST01.red.M", "4.37")},
			sale:     &s5scDeal{id: "cn2", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"M1", "ST01.red.M", "36", "4.85", "24.00"}}},
			purchase: &s5scDeal{id: "hk2", of: "hk", lines: external.lines[1:2]}},
		{number: "ICA-ST", line: "L3", quantity: "3", price: "5.125", total: "1538", rule: map[string]any{"rule": icoapi.RuleStated, "digits": 3,
			"items": item("ST01.blue.S", "5.125")},
			sale:     &s5scDeal{id: "cn3", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"M1", "ST01.blue.S", "3", "5.125", "22.50"}}},
			purchase: &s5scDeal{id: "hk3", of: "hk", lines: external.lines[2:]}},
	}

	// The three agreements, each signed by a person of each company; the three internal orders, placed by hk and accepted
	// by cn: both hold one content.
	for _, l := range legs {
		sku := external.lines[slices.IndexFunc(external.lines, func(e s5scLine) bool { return e.id == l.line })].sku
		l.id = x.ordered(x.signed(map[string]any{"number": l.number, "price": l.rule, "sku_ids": []string{sku}, "discloses_cost": true}), external.order(), l.line, l.quantity)
		a, b := hk.read("purchaser", "internal_orders/"+l.id), cn.read("order_reviewer", "internal_orders/"+l.id)
		for _, v := range []map[string]any{a, b} {
			got := fmt.Sprint(v["state"], " ", brcDig(v, "versions", 0, "lines", 0, "unit_price"), " ", brcDig(v, "versions", 0, "lines", 0, "amount_minor"), " ",
				brcDig(v, "versions", 0, "total_minor"))
			if want := "accepted " + l.price + " " + l.total + " " + l.total; got != want {
				t.Fatalf("internal order %s: got %s, want %s", l.line, got, want)
			}
		}
		if h := brcDig(a, "versions", 0, "content_sha256"); h == nil || h != brcDig(b, "versions", 0, "content_sha256") {
			t.Fatalf("the two copies of %s are of two contents: %v, %v", l.id, a, b)
		}
	}

	// Each company's ordinary documents, bound to the pair.
	for _, l := range legs {
		cn.sells(l.sale)
		hk.buys(external, l.purchase)
		x.bound(l.id, l.line, l.sale, l.purchase)
		for _, c := range x.companies() {
			v := c.read("treasury", "internal_orders/"+l.id)
			if got := fmt.Sprint(brcDig(v, "seller_binding", "state"), " ", brcDig(v, "seller_binding", "documents", 0, "document_id"), " ",
				brcDig(v, "buyer_binding", "state"), " ", brcDig(v, "buyer_binding", "documents", 0, "document_id"), " ", v["deviating"]); got !=
				"bound "+l.sale.order()+" bound "+l.purchase.commitment+" false" {
				t.Fatalf("%s: bindings of %s: %s", c.home, l.line, got)
			}
		}
	}

	// cn buys the goods and ships them to the customer; hk takes them as delivered by cn's shipment. Each settles its side.
	for _, l := range legs {
		cn.buys(l.sale, l.sale)
		all := [][2]string{{"M1", l.quantity}}
		cn.s.deliver(l.sale, "delivery."+l.sale.id, all, all)
		cn.s.ship(l.sale, "shipment."+l.sale.id, all)
		x.carry()
		cn.s.settle("stmt."+l.sale.id, "shipment."+l.sale.id, 1)
		cn.billed(l.sale)
		number := brcStr(cn.s.get(brcMerchandiser, "/api/brant/v1/ful/shipments/shipment."+l.sale.id)["number"])
		if number == "" {
			t.Fatal("cn's shipment has no number")
		}
		hk.receives(l.purchase, number)
		hk.billed(l.purchase)
	}
	cn.s.freightOf(legs[0].sale, "CNY", "50.00")
	x.carry()

	// Both state what their settlement has: every document is the same to the cent, and the group has earned nothing yet.
	state := func() {
		t.Helper()
		for _, l := range legs {
			cn.states(l.id, group)
			x.carry()
			hk.states(l.id, nil)
			x.carry()
			for _, c := range x.companies() {
				v := c.read("treasury", "internal_settlements/"+l.id)
				if got := fmt.Sprint(v["state"], " ", brcDig(v, "seller", "amount_minor"), " ", brcDig(v, "buyer", "amount_minor")); got != "matched "+l.total+" "+l.total ||
					v["seller_company_id"] != "company.B" || v["buyer_company_id"] != "company.A" {
					t.Fatalf("%s: settlement of %s: %s, %v", c.home, l.line, got, v)
				}
			}
		}
	}
	margins := func(when string, want ...string) {
		t.Helper()
		for _, c := range x.companies() {
			for i, l := range legs {
				if got := c.margin("group_margins/" + l.id); got != want[i] {
					t.Fatalf("%s, %s: the group's margin on %s is %s, want %s", when, c.home, l.line, got, want[i])
				}
			}
		}
		if got := hk.margin("orders/" + external.order() + "/group_margin"); got != want[len(legs)] {
			t.Fatalf("%s: the group's margin on %s is %s, want %s", when, external.order(), got, want[len(legs)])
		}
	}
	state()
	margins("nothing sold outside", "0 0 10742 16423 6379 -698", "0 0 12053 17460 5407 0", "0 0 942 1538 596 0", "0 0 23737 35421 12382 -698")

	// 10 of L1's 24 pieces reach the customer.
	first := legs[0].purchase
	hk.s.ship(first, "shipment.hk1", [][2]string{{"L1", "10"}})
	x.carry()
	hk.s.settle("stmt.hk1", "shipment.hk1", 1)
	hk.states(legs[0].id, nil)
	x.carry()
	if got := hk.margin("group_margins/" + legs[0].id); got != "8050 0 10742 9580 3721 3167" {
		t.Fatalf("10 of 24 sold outside: %s", got)
	}
	// The statements hk made on L2 and L3 are of its order before that sale: the order as a whole has no margin until it
	// states them again.
	if got := hk.margin("orders/" + external.order() + "/group_margin"); !strings.HasSuffix(got, "- statements_of_other_figures") {
		t.Fatalf("statements of two states of one order: %s", got)
	}

	// The rest reaches the customer, hk confirms the freight it paid.
	hk.s.ship(first, "shipment.hk1b", [][2]string{{"L1", "14"}})
	hk.s.ship(legs[1].purchase, "shipment.hk2", [][2]string{{"L2", "36"}})
	hk.s.ship(legs[2].purchase, "shipment.hk3", [][2]string{{"L3", "3"}})
	x.carry()
	for _, id := range []string{"hk1b", "hk2", "hk3"} {
		hk.s.settle("stmt."+id, "shipment."+id, 1)
	}
	hk.s.freightOf(external, "USD", "12.00")
	x.carry()
	state()
	// What the margin is of, in each company; and before a next version of the internal order what was delivered of the first.
	for _, c := range x.companies() {
		v := c.read("treasury", "group_margins/"+legs[0].id)
		if got := fmt.Sprint(v["side"], " ", v["counterpart_company_id"], " ", v["external_order_id"]); got != c.side+" "+c.other+" "+external.order() {
			t.Fatalf("%s: the group's margin is of %s", c.home, got)
		}
	}
	next := hk.read("purchaser", "orders/"+external.order()+"/placement?internal_order_id="+legs[0].id)
	if got := fmt.Sprint(next["agreement_number"], " ", next["counterpart_company_id"], " ", brcDig(next, "lines", 0, "line_id"), " ", brcDig(next, "lines", 0, "delivered"), " ",
		brcDig(next, "lines", 0, "open"), " ", brcDig(next, "lines", 0, "held_elsewhere")); got != "ICA-RM company.B L1 24 24 0" {
		t.Fatalf("before a next version of %s: %s, %v", legs[0].id, got, next)
	}
	// cn sells under the agreement: under it, it places nothing on an export order of its own.
	selling := cn.read("purchaser", "orders/"+legs[0].sale.order()+"/placement?agreement_id="+brcStr(next["agreement_id"]))
	if got := fmt.Sprint(brcDig(selling, "refusal", "code"), " ", brcDig(selling, "refusal", "path"), " ", brcDig(selling, "lines", 0, "open")); got !=
		"INVALID_STATE /args/agreement_id 24" {
		t.Fatalf("cn, which sells under the agreement: %s, %v", got, selling)
	}
	margins("everything sold outside", "19320 456 10742 0 0 8122", "28800 680 12053 0 0 16067", "2700 64 942 0 0 1694", "50820 1200 23737 0 0 25883")

	// The list has the three with their sum.
	page := hk.read("treasury", "group_margins?counterpart_company_id=company.B")
	if got := fmt.Sprint(len(brcList(page["margins"])), " ", brcDig(page, "totals", 0, "currency"), " ", brcDig(page, "totals", 0, "internal_orders"), " ",
		brcDig(page, "totals", 0, "without_margin"), " ", brcDig(page, "totals", 0, "revenue_minor"), " ", brcDig(page, "totals", 0, "margin_minor")); got !=
		"3 USD 3 0 50820 25883" {
		t.Fatalf("list of the group's margin: %s: %v", got, page)
	}

	// hk pays for L1. Until cn has booked the receipt, the two say something else of what was paid; two people accept that
	// for a week, which changes no figure. Then cn books it, and nothing differs.
	hk.pays(first, "164.23")
	hk.states(legs[0].id, nil)
	x.carry()
	difference := map[string]any{"what": icoapi.DifferencePaid, "document": brcDig(cn.read("treasury", "internal_settlements/"+legs[0].id), "seller", "entries", 0, "document"),
		"seller_minor": "0", "buyer_minor": "16423"}
	for _, c := range x.companies() {
		v := c.read("credit_manager", "internal_settlements/"+legs[0].id)
		if got := fmt.Sprint(v["state"], " ", len(brcList(v["differences"])), " ", brcDig(v, "differences", 0, "what"), " ", brcDig(v, "differences", 0, "seller_minor"), " ",
			brcDig(v, "differences", 0, "buyer_minor")); got != "differing 1 paid 0 16423" {
			t.Fatalf("%s: paid and not received: %s", c.home, got)
		}
		c.do("credit_manager", icoapi.CommandAcceptDifference, map[string]any{"internal_order_id": legs[0].id, "difference": difference, "reason": "款项在途",
			"until": kernel.FormatTimestamp(time.Now().Add(7 * 24 * time.Hour)), "expected_version": v["row_version"]})
		x.carry()
	}
	for _, c := range x.companies() {
		v := c.read("credit_manager", "internal_settlements/"+legs[0].id)
		if v["state"] != "differing" || brcStr(brcDig(v, "differences", 0, "accepted_until")) == "" {
			t.Fatalf("%s: the accepted difference: %v", c.home, v)
		}
	}
	cn.paid("cn1", "164.23")
	cn.states(legs[0].id, group)
	x.carry()
	for _, c := range x.companies() {
		v := c.read("treasury", "internal_settlements/"+legs[0].id)
		if got := fmt.Sprint(v["state"], " ", brcDig(v, "seller", "paid_minor"), " ", brcDig(v, "seller", "open_minor"), " ", brcDig(v, "buyer", "open_minor")); got !=
			"matched 16423 0 0" {
			t.Fatalf("%s: paid and received: %s", c.home, got)
		}
	}
	margins("paid", "19320 456 10742 0 0 8122", "28800 680 12053 0 0 16067", "2700 64 942 0 0 1694", "50820 1200 23737 0 0 25883")
	// What the receipt's exchange difference is, cn's result does not know yet: it is absent for both, and cn reads why.
	for _, c := range x.companies() {
		v := c.read("treasury", "group_margins/"+legs[0].id)
		_, known := v["seller_fx_difference_minor"]
		gaps := fmt.Sprint(v["gaps"])
		if known || v["buyer_fx_difference_minor"] != "0" || strings.Contains(gaps, "app.cn1") != (c == cn) {
			t.Fatalf("%s: exchange differences %v", c.home, v)
		}
	}
	// hk pays a part of L2 that cn has not booked: a difference, which nobody has accepted when the lists are read.
	hk.pays(legs[1].purchase, "1.00")
	hk.states(legs[1].id, nil)
	x.carry()
	x.lists(t)
}
