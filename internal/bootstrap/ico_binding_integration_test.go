//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico"
	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// otherOrders reads TRD's export orders as change makes them.
type otherOrders struct {
	trdapi.OrderSnapshotLookups
	trdapi.OrderSnapshotQueries
	change func(*trdapi.OrderSnapshotFact)
}

func (o *otherOrders) ResolveOrderSnapshots(ctx context.Context, ids []string) (map[string]trdapi.OrderSnapshotFact, error) {
	found, err := o.OrderSnapshotLookups.ResolveOrderSnapshots(ctx, ids)
	for id, f := range found {
		o.change(&f)
		found[id] = f
	}
	return found, err
}

// otherCommitments reads PUR's commitments as change makes them.
type otherCommitments struct {
	purapi.CommitmentRefs
	change func(*purapi.CommitmentRef)
}

func (o *otherCommitments) ResolveCommitments(ctx context.Context, ids []string) (map[string]purapi.CommitmentRef, error) {
	found, err := o.CommitmentRefs.ResolveCommitments(ctx, ids)
	for id, c := range found {
		o.change(&c)
		found[id] = c
	}
	return found, err
}

// amended has the company amend its export order d to quantities, approved by the order reviewer and applied.
func (c *icoCompany) amended(d *s5scDeal, id string, quantities map[string]string) {
	c.t.Helper()
	s := c.s
	s.phase = "deal " + d.id + ": amendment " + id
	const trd = trdapi.Contract
	s.source(brcSales, "po."+id, "合成客户 PO 修订："+id+"。")
	var lines, impact []any
	for _, l := range d.lines {
		q := l.qty
		if x, ok := quantities[l.id]; ok {
			q = x
		}
		lines = append(lines, map[string]any{"line_id": l.id, "sku_ref": map[string]any{"sku_id": l.sku, "spec_revision": 1}, "quantity": q, "unit_ref": s.pcs,
			"unit_price": l.price, "price_basis_quantity": d.basis(), "discount_ratio": "0", "tax_application_ref": s.sale[l.sku]})
	}
	for _, area := range trdapi.ImpactAreas() {
		impact = append(impact, map[string]any{"area": area, "status": trdapi.ImpactAffected, "note": "按修订数量复核"})
	}
	o := s.get(brcSales, "/api/brant/v1/trd/orders/"+d.order())
	at := func(version any) map[string]any {
		return map[string]any{"order_id": d.order(), "amendment_id": id, "expected_version": version}
	}
	args := at(0)
	args["expected_order_revision"], args["expected_order_hash"] = o["order_revision"], o["order_hash"]
	args["source"] = map[string]any{"kind": trdapi.SourceCustomerPORevision, "evidence": []any{map[string]any{"source_id": "po." + id, "locator": "PO 修订"}}}
	args["lines"], args["impact"] = lines, impact
	args["terms"] = map[string]any{"trade_terms_ref": s.trade, "named_place_ref": s.place, "payment_terms_ref": s.payment, "delivery": map[string]any{
		"kind": trdapi.DeliveryFixed, "date": "2027-01-31", "milestone": trdapi.MilestoneHandover, "place_ref": s.place, "time_zone": "Asia/Shanghai"}}
	r := s.cmd(brcSales, "trd", trd, "order.amendment.prepare", args)
	r = s.cmd(brcSales, "trd", trd, "order.amendment.submit", at(r["row_version"]))
	args = at(r["row_version"])
	args["decision"], args["reason"] = trdapi.DecisionApprove, "客户书面确认"
	for _, a := range brcList(s.get(brcSales, "/api/brant/v1/trd/orders/"+d.order())["amendments"]) {
		if brcDig(a, "amendment_id") == id {
			args["amendment_hash"] = brcDig(a, "amendment_hash")
		}
	}
	r = s.cmd(brcOrderReviewer, "trd", trd, "order.amendment.decide", args)
	s.cmd(brcOrderReviewer, "trd", trd, "order.amendment.apply", at(r["row_version"]))
}

// changed has the purchaser change part's commitment to quantity of its one line, line at of d's offer.
func (c *icoCompany) changed(d, part *s5scDeal, id string, at int, quantity string) {
	c.t.Helper()
	s := c.s
	s.phase = "deal " + part.id + ": commitment change " + id
	const pur = purapi.Contract
	s.source(brcPurchaser, "change."+id, "合成供应商确认：同意数量变更（"+id+"）。")
	s.cmd(brcPurchaser, "pur", pur, purapi.CommandPrepareCommitmentChange, map[string]any{"change_id": id, "commitment_id": part.commitment, "revision": 1,
		"lines": []any{map[string]any{"order_line_id": part.lines[0].id, "quantity": quantity, "source": map[string]any{"kind": purapi.KindSupplierOffer,
			"id": "offer." + d.id, "revision": 1, "condition_line_id": fmt.Sprintf("OL%d", at)}}}, "reason": "按内部订单变更",
		"evidence": []any{map[string]any{"source_id": "change." + id, "locator": "确认函"}}})
	v := s.get(brcPurchaser, "/api/brant/v1/pur/purchase_commitment_changes/"+id)
	decide := map[string]any{"change_id": id, "expected_version": 1, "change_hash": v["change_hash"], "decision": purapi.DecisionApprove}
	var acks []any
	for _, d := range brcList(v["deviations"]) {
		acks = append(acks, map[string]any{"order_line_id": brcDig(d, "order_line_id"), "kind": brcDig(d, "kind"), "reason": "已核对（合成）"})
	}
	if len(acks) > 0 {
		decide["acknowledgements"] = acks
	}
	s.cmd(brcOrderReviewer, "pur", pur, purapi.CommandDecideCommitmentChange, decide)
	s.cmd(brcPurchaser, "pur", pur, purapi.CommandApplyCommitmentChange, map[string]any{"change_id": id, "expected_version": 2})
}

// bindingText is what both companies hold of the bindings of internal order id: the state of each and its differences. It
// fails the test when they do not hold the same.
func (x *icoWorld) bindingText(id string) string {
	x.t.Helper()
	of := func(b *icoapi.BindingView) string {
		if b == nil {
			return "none"
		}
		out := fmt.Sprintf("%s v%d", b.State, b.Version)
		for _, d := range b.Differences {
			out += fmt.Sprintf(" %s %s %s/%s", d.What, d.LineID, d.InternalOrder, d.Document)
		}
		return out
	}
	a, b := x.hk.order(id), x.cn.order(id)
	text := "cn " + of(a.SellerBinding) + "; hk " + of(a.BuyerBinding)
	if other := "cn " + of(b.SellerBinding) + "; hk " + of(b.BuyerBinding); other != text || a.Deviating != b.Deviating || a.Deviating != strings.Contains(text, "deviating") {
		x.t.Fatalf("hk holds %q, cn %q", text, other)
	}
	return text
}

// ICO-INV-006: a company's ordinary document is bound to the internal order only when it says what the order says, line by
// line: one digit of the unit price, one piece or one cent off is refused with both figures. What is bound is watched: when
// a document or the buyer's export order changes, or a new version of the internal order comes in force, both companies see
// what deviates until it is put right. Below what was shipped or received nothing is changed or cancelled.
func TestDocumentsAreBoundAsTheInternalOrderSaysAndWatched(t *testing.T) {
	x := newIcoTrade(t)
	hk, cn := x.hk, x.cn
	service := hk.c.ICO
	external := &s5scDeal{id: "hk", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"L1", "ST01.red.S", "24", "8.05", "6.843"},
		{"L2", "ST01.red.M", "36", "8.00", "4.85"}}}
	hk.sells(external)
	x.carry()
	agreed := func(sku string, price icoapi.PriceRule) string {
		t.Helper()
		return x.agreed(func(c *icoapi.ProposeAgreement) { c.SkuIDs, c.Price = []string{sku}, price })
	}
	resale := agreed("ST01.red.S", icoapi.PriceRule{Rule: icoapi.RuleResaleMinus, Ratio: "0.15", Digits: 3})
	stated := agreed("ST01.red.M", icoapi.PriceRule{Rule: icoapi.RuleStated, Digits: 2, Items: []icoapi.PriceItem{{SkuID: "ST01.red.M", UnitID: "PCS", Amount: "4.85"}}})
	place := func(id, agreement, line, quantity string) string {
		t.Helper()
		cmd := icoapi.PlaceOrder{IdempotencyKey: hk.key(), InternalOrderID: id, AgreementID: agreement, OrderID: external.order(),
			Lines: []icoapi.PlacedLine{{OrderLineID: line, Quantity: quantity}}}
		if id != "" {
			cmd.ExpectedVersion = hk.order(id).RowVersion
		}
		r, err := service.PlaceOrder(hk.purchaser, cmd)
		hk.must(err)
		x.carry()
		return r.ObjectID
	}
	acceptCmd := func(id string) icoapi.AcceptOrder {
		v := cn.order(id)
		return icoapi.AcceptOrder{IdempotencyKey: cn.key(), InternalOrderID: id, Version: v.WaitingVersion, ExpectedVersion: v.RowVersion}
	}
	accept := func(id string) {
		t.Helper()
		cn.must2(service.AcceptOrder(cn.reviewer, acceptCmd(id)))
		x.carry()
	}
	want := func(when, id, text string) {
		t.Helper()
		x.carry()
		if got := x.bindingText(id); got != text {
			t.Fatalf("%s: %s, want %s", when, got, text)
		}
	}

	sale := &s5scDeal{id: "cn1", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"M1", "ST01.red.S", "24", "6.843", "30.00"}}}
	red, medium := &s5scDeal{id: "hk1", of: "hk", lines: external.lines[:1]}, &s5scDeal{id: "hk2", of: "hk", lines: external.lines[1:]}
	cn.sells(sale)
	hk.buys(external, red)
	hk.buys(external, medium)
	x.carry()
	io, other := place("", resale, "L1", "24"), place("", stated, "L2", "36")
	bindOrder := func(id, line string, d *s5scDeal) icoapi.BindOrder {
		return icoapi.BindOrder{IdempotencyKey: cn.key(), InternalOrderID: id, OrderID: d.order(), Lines: []icoapi.BoundLine{{LineID: line, OrderLineID: "M1"}},
			ExpectedVersion: cn.order(id).RowVersion}
	}
	bindCommitments := func(id string, commitments ...string) icoapi.BindCommitments {
		return icoapi.BindCommitments{IdempotencyKey: hk.key(), InternalOrderID: id, CommitmentIDs: commitments, ExpectedVersion: hk.order(id).RowVersion}
	}
	_, err := service.BindOrder(cn.merchandiser, bindOrder(io, "L1", sale))
	cn.refusal(err, kernel.CodeInvalidState, "/args/internal_order_id", "The internal order is placed, not accepted")
	accept(io)
	accept(other)

	// ICO as another process has it, whose TRD and PUR say something else in one member.
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	hk.must(err)
	orders, commitments := &otherOrders{OrderSnapshotLookups: hk.c.TRD, OrderSnapshotQueries: hk.c.TRD}, &otherCommitments{CommitmentRefs: hk.c.PUR}
	wrong, err := ico.New(db, ico.Upstream{Parties: hk.c.PTY, Orders: orders, Commitments: commitments, Shipments: hk.c.FUL, Figures: hk.c.STL, Rates: hk.c.POL, Sources: hk.c.EVD})
	hk.must(err)
	for _, c := range []struct {
		what   string
		change func(*trdapi.OrderSnapshotFact)
		texts  []string
	}{
		{"one digit of the unit price", func(f *trdapi.OrderSnapshotFact) { f.Lines[0].UnitPrice = "6.842" },
			[]string{"line L1, unit_price: the internal order says 6.843, the document 6.842"}},
		{"one piece", func(f *trdapi.OrderSnapshotFact) { f.Lines[0].Quantity = "23" }, []string{"line L1, quantity: the internal order says 24, the document 23"}},
		{"one cent", func(f *trdapi.OrderSnapshotFact) { f.Lines[0].PayableMinor, f.PayableMinor = "16424", "16424" },
			[]string{"line L1, amount: the internal order says 164.23 USD, the document 164.24 USD", "total: the internal order says 164.23 USD, the document 164.24 USD"}},
		{"another customer", func(f *trdapi.OrderSnapshotFact) { f.CustomerRef.PartyID = "customer.2" },
			[]string{"counterparty: the internal order says customer.1, the document customer.2"}},
		{"another SKU", func(f *trdapi.OrderSnapshotFact) { f.Lines[0].Sku.SkuID = "ST01.blue.S" },
			[]string{"line L1, sku: the internal order says ST01.red.S, the document ST01.blue.S"}},
		{"another currency", func(f *trdapi.OrderSnapshotFact) { f.AnalysisFX.OrderCurrency = "EUR" }, []string{"currency: the internal order says USD, the document EUR"}},
		{"a discount", func(f *trdapi.OrderSnapshotFact) { f.Lines[0].DiscountRatio = "0.5" }, []string{"line L1, unit_price: the internal order says 6.843, the document 3.4215"}},
	} {
		orders.change = c.change
		_, err = wrong.BindOrder(cn.merchandiser, bindOrder(io, "L1", sale))
		for _, text := range c.texts {
			cn.refusal(err, icoapi.CodeInternalOrderMismatch, "/args/order_id", text)
		}
		if rej, _ := kernel.AsRejection(err); len(rej.Fields) != len(c.texts) {
			t.Fatalf("%s: %d differences: %+v", c.what, len(rej.Fields), rej.Fields)
		}
	}
	orders.change = func(*trdapi.OrderSnapshotFact) {}
	for _, c := range []struct {
		what   string
		change func(*purapi.CommitmentRef)
		texts  []string
	}{
		{"one digit of the unit price", func(c *purapi.CommitmentRef) { c.Lines[0].UnitPrice = "6.844" },
			[]string{"line L1, unit_price: the internal order says 6.843, the document 6.844"}},
		{"one piece", func(c *purapi.CommitmentRef) { c.Lines[0].Quantity = "25" }, []string{"line L1, quantity: the internal order says 24, the document 25"}},
		{"one cent", func(c *purapi.CommitmentRef) { c.Lines[0].GrossMinor, c.GrossMinor = "16422", "16422" },
			[]string{"line L1, amount: the internal order says 164.23 USD, the document 164.22 USD", "total: the internal order says 164.23 USD, the document 164.22 USD"}},
		{"another supplier", func(c *purapi.CommitmentRef) { c.SupplierID = "supplier.B" },
			[]string{"counterparty: the internal order says supplier.A, the document supplier.B"}},
		{"another order's line", func(c *purapi.CommitmentRef) { c.OrderID = "order.other" },
			[]string{"line: the internal order says none, the document commitment.hk1 L1 ST01.red.S 24", "line L1, line: the internal order says ST01.red.S 24, the document none"}},
		{"not issued", func(c *purapi.CommitmentRef) { c.Status = purapi.CommitmentApproved }, []string{"state: the internal order says none, the document commitment.hk1 approved"}},
	} {
		commitments.change = c.change
		_, err = wrong.BindCommitments(hk.purchaser, bindCommitments(io, red.commitment))
		for _, text := range c.texts {
			hk.refusal(err, icoapi.CodeInternalOrderMismatch, "/args/commitment_ids", text)
		}
		if rej, _ := kernel.AsRejection(err); len(rej.Fields) != len(c.texts) {
			t.Fatalf("%s: %d differences: %+v", c.what, len(rej.Fields), rej.Fields)
		}
	}
	want("nothing was bound", io, "cn none; hk none")

	// The documents as they are.
	once(cn, cn.merchandiser, icoapi.CommandBindOrder, service.BindOrder, bindOrder(io, "L1", sale), func(c *icoapi.BindOrder) { c.OrderID = "order.other" })
	once(hk, hk.purchaser, icoapi.CommandBindCommitments, service.BindCommitments, bindCommitments(io, red.commitment),
		func(c *icoapi.BindCommitments) { c.CommitmentIDs = []string{medium.commitment} })
	want("bound", io, "cn bound v1; hk bound v1")
	_, err = service.BindOrder(cn.merchandiser, bindOrder(other, "L2", sale))
	cn.refusal(err, icoapi.CodeBusinessKeyConflict, "/args/order_id", sale.order()+" is bound to internal order "+io)
	_, err = service.BindCommitments(hk.purchaser, bindCommitments(other, medium.commitment, red.commitment))
	hk.refusal(err, icoapi.CodeBusinessKeyConflict, "/args/commitment_ids", red.commitment+" is bound to internal order "+io)
	hk.must2(service.BindCommitments(hk.purchaser, bindCommitments(other, medium.commitment)))
	want("the other", other, "cn none; hk bound v1")

	// hk's customer takes 20 instead of 24. Both companies see that the internal order is of more than hk sells; its next
	// version is of 20, and then the documents of both are of too much, until each company amends its own.
	hk.amended(external, "amendment.hk", map[string]string{"L1": "20"})
	want("hk's export order is amended", io, "cn bound v1; hk deviating v1 external_quantity L1 24/20")
	want("the other line is as it was", other, "cn none; hk bound v1")
	for _, c := range x.companies() {
		p, err := service.ListOrders(c.purchaser, icoapi.InternalOrderListQuery{Deviating: true})
		if c.must(err); len(p.InternalOrders) != 1 || p.InternalOrders[0].InternalOrderID != io {
			t.Fatalf("%s: what deviates: %+v", c.home, p.InternalOrders)
		}
	}
	place(io, resale, "L1", "20")
	want("a version waits", io, "cn bound v1; hk deviating v1 external_quantity L1 24/20")
	accept(io)
	want("the version is in force", io, "cn deviating v2 quantity L1 20/24 amount_minor L1 13686/16423 total_minor  13686/16423; "+
		"hk deviating v2 quantity L1 20/24 amount_minor L1 13686/16423 total_minor  13686/16423")
	cn.amended(sale, "amendment.cn", map[string]string{"M1": "20"})
	want("cn amended its order", io, "cn bound v2; hk deviating v2 quantity L1 20/24 amount_minor L1 13686/16423 total_minor  13686/16423")
	hk.changed(external, red, "change.hk1", 1, "20")
	want("hk changed its commitment", io, "cn bound v2; hk bound v2")

	// A cancelled internal order gives its documents back.
	cancel := func(c *icoCompany, who context.Context, id string) error {
		_, err := service.CancelOrder(who, icoapi.CancelOrder{IdempotencyKey: c.key(), InternalOrderID: id, Reason: "改由新内部订单执行", ExpectedVersion: c.order(id).RowVersion})
		return err
	}
	cn.must(cancel(cn, cn.reviewer, other))
	x.carry()
	hk.must(cancel(hk, hk.purchaser, other))
	x.carry()
	if v := cn.order(other); v.State != "cancelled" || v.SellerBinding != nil || v.BuyerBinding != nil {
		t.Fatalf("cancelled: %+v", v)
	}
	again := place("", stated, "L2", "36")
	accept(again)
	second := &s5scDeal{id: "cn2", consignee: "cons.de", freight: "10.00", lines: []s5scLine{{"M1", "ST01.red.M", "36", "4.85", "24.00"}}}
	cn.sells(second)
	hk.must2(service.BindCommitments(hk.purchaser, bindCommitments(again, medium.commitment)))
	cn.must2(service.BindOrder(cn.merchandiser, bindOrder(again, "L2", second)))
	want("bound to the next internal order", again, "cn bound v1; hk bound v1")

	// cn ships 10 of the 36: it takes no version below that and does not cancel. hk does not either once it received them.
	// What moved goods stays bound.
	shipped := func(quantity string) string {
		return "Line L2: 10 was shipped or delivered, the version orders " + quantity
	}
	cn.buys(second, second)
	cn.s.deliver(second, "delivery.cn2", [][2]string{{"M1", "36"}}, [][2]string{{"M1", "36"}})
	cn.s.ship(second, "shipment.cn2", [][2]string{{"M1", "10"}})
	place(again, stated, "L2", "8")
	_, err = service.AcceptOrder(cn.reviewer, acceptCmd(again))
	cn.refusal(err, icoapi.CodeQuantityBelowShipped, "/args/internal_order_id", shipped("8"))
	cn.refusal(cancel(cn, cn.reviewer, again), icoapi.CodeQuantityBelowShipped, "/args/internal_order_id", shipped("0"))
	v := cn.order(again)
	cn.must2(service.DeclineOrder(cn.reviewer, icoapi.DeclineOrder{IdempotencyKey: cn.key(), InternalOrderID: again, Version: v.WaitingVersion, Reason: "已出运 10 件",
		ExpectedVersion: v.RowVersion}))
	x.carry()
	hk.receives(&s5scDeal{id: "hk2", of: "hk", commitment: medium.commitment, lines: []s5scLine{{"L2", "ST01.red.M", "10", "8.00", "4.85"}}}, "shipment.cn2")
	_, err = service.PlaceOrder(hk.purchaser, icoapi.PlaceOrder{IdempotencyKey: hk.key(), InternalOrderID: again, AgreementID: stated, OrderID: external.order(),
		Lines: []icoapi.PlacedLine{{OrderLineID: "L2", Quantity: "9"}}, ExpectedVersion: hk.order(again).RowVersion})
	hk.refusal(err, icoapi.CodeQuantityBelowShipped, "/args/internal_order_id", shipped("9"))
	hk.refusal(cancel(hk, hk.purchaser, again), icoapi.CodeQuantityBelowShipped, "/args/internal_order_id", shipped("0"))
	_, err = service.BindCommitments(hk.purchaser, bindCommitments(again, "commitment.none"))
	hk.refusal(err, kernel.CodeReferenceInvalid, "/args/commitment_ids/0", "No such purchase commitment")
	_, err = service.BindCommitments(hk.purchaser, bindCommitments(again, red.commitment))
	hk.refusal(err, kernel.CodeInvalidState, "/args/commitment_ids", "Goods of the internal order were shipped or received on "+medium.commitment+": it stays bound")
	want("at the end", again, "cn bound v1; hk bound v1")
}
