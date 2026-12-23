//go:build integration

package bootstrap_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The whole life of orders brought in from an old system, over HTTP (F11, baseline 11.2; TRD-INV-027), on
// the drivers of the S5 chain and its scenarios: what every other context does with an opening order is
// what it does with any order. The data are synthetic.

// openingLine is a line of order.opening.record: qty of its SKU contracted at price, shipped of them before the cutoff.
func (b *brc001) openingLine(id, sku, qty, shipped, price string) map[string]any {
	return map[string]any{"line_id": id, "sku_ref": map[string]any{"sku_id": sku, "spec_revision": 1}, "contract_quantity": qty, "shipped_quantity": shipped,
		"unit_ref": b.pcs, "unit_price": price, "price_basis_quantity": "1", "discount_ratio": "0", "tax_application_ref": b.sale[sku]}
}

// openingArgs are the args of order.opening.record of order with review.<order>, the old system's number.
func (b *brc001) openingArgs(order, number string, lines []any, addresses ...string) map[string]any {
	var at []any
	for _, a := range addresses {
		at = append(at, map[string]any{"party_id": "customer.1", "party_revision": b.customerRevision, "address_id": a})
	}
	return map[string]any{"order_id": order, "review_id": "review." + order, "old_number": number, "contract_date": "2026-09-01",
		"cutoff_at": kernel.FormatTimestamp(time.Now().Add(-2 * time.Hour)), "evidence": []any{map[string]any{"source_id": "old." + order, "locator": "合同全文"}},
		"issuer_ref": b.company, "customer_ref": map[string]any{"party_id": "customer.1", "revision": b.customerRevision},
		"contact_ref":           map[string]any{"contact_id": "contact.1", "row_version": 2},
		"customer_address_refs": at,
		"currency_ref":          b.usd, "terms": map[string]any{"trade_terms_ref": b.trade, "named_place_ref": b.place, "payment_terms_ref": b.payment,
			"delivery": map[string]any{"kind": trdapi.DeliveryFixed, "date": "2027-01-31", "milestone": trdapi.MilestoneHandover, "place_ref": b.place,
				"time_zone": "Asia/Shanghai"}}, "lines": lines}
}

// openingRecord has sales register the signed contract, ask the check, record the order and read it.
func (b *brc001) openingRecord(args map[string]any) map[string]any {
	b.t.Helper()
	order := brcStr(args["order_id"])
	b.source(brcSales, "old."+order, "合成旧系统外销合同 "+brcStr(args["old_number"])+"：双方签字盖章的全文（测试数据）。")
	path := "/api/brant/v1/trd/commands/" + trdapi.CommandRecordOpeningOrder + "/check"
	status, check := b.client(brcSales).do(http.MethodPost, path, map[string]any{"contract": trdapi.Contract, "command": trdapi.CommandRecordOpeningOrder,
		"idempotency_key": "opening.check." + order, "args": args})
	if status != http.StatusOK || check["ok"] != true || check["recordable"] != true || len(brcList(check["problems"])) != 0 {
		b.t.Fatalf("check of %s: %d %v", order, status, check)
	}
	r := b.cmd(brcSales, "trd", trdapi.Contract, trdapi.CommandRecordOpeningOrder, args)
	if r["status"] != trdapi.OrderDraft || r["row_version"] != float64(1) {
		b.t.Fatalf("%s %v", trdapi.CommandRecordOpeningOrder, r)
	}
	return b.get(brcSales, "/api/brant/v1/trd/orders/"+order)
}

// openingDecide has the order reviewer approve the order, after its recorder was refused, and reads it.
func (b *brc001) openingDecide(order, hash string) map[string]any {
	b.t.Helper()
	args := map[string]any{"order_id": order, "expected_version": 1, "review_id": "review." + order, "order_hash": hash, "decision": trdapi.DecisionApprove,
		"reason": "与旧系统合同和截止日出运记录核对一致（合成）"}
	b.refused(brcSales, "trd", trdapi.Contract, trdapi.CommandDecideOpeningOrder, args, http.StatusUnprocessableEntity, trdapi.CodeReviewerNotIndependent)
	if r := b.cmd(brcOrderReviewer, "trd", trdapi.Contract, trdapi.CommandDecideOpeningOrder, args); r["status"] != trdapi.OrderActive ||
		r["row_version"] != float64(2) {
		b.t.Fatalf("%s %v", trdapi.CommandDecideOpeningOrder, r)
	}
	return b.get(brcSales, "/api/brant/v1/trd/orders/"+order)
}

// agreement publishes purchase terms id: the agreement the company has with supplier.A on the goods, without an
// inquiry or an offer (sup/000006), each line at its cost.
func (b *brc001) agreement(id string, lines []s5scLine) {
	b.t.Helper()
	b.source(brcBuyer, "agreement."+id, "合成供应商供货协议：supplier.A 按旧订单继续供货的价格与交期（测试数据）。")
	var out []any
	for i, l := range lines {
		out = append(out, map[string]any{"id": fmt.Sprintf("OL%d", i+1), "sku": map[string]any{"sku_id": l.sku, "spec_revision": 1},
			"purchase_unit_ref": b.pcs, "price_unit_ref": b.pcs, "price_basis_quantity": "1", "tier_unit_ref": b.pcs,
			"price_tier_scope": supapi.TierScopeSKU, "pricing_mode": supapi.PricingFlat,
			"tiers":        []any{map[string]any{"lower_inclusive": "0", "unit_price": l.cost}},
			"moq":          map[string]any{"quantity": "1", "unit_ref": b.pcs, "scope": supapi.MOQScopeSKU},
			"currency_ref": b.usd, "tax_profile_ref": b.zero, "tax_application_ref": b.goods[l.sku], "trade_terms_ref": b.trade,
			"payment_terms_ref": b.payment, "delivery": map[string]any{"kind": supapi.DeliveryFixed, "date": "2027-01-15",
				"milestone": supapi.MilestoneHandover, "place": "DEHAM", "time_zone": "Asia/Shanghai"}})
	}
	b.cmd(brcBuyer, "sup", supapi.Contract, supapi.CommandSavePurchaseTerms, map[string]any{"id": id, "expected_version": 0,
		"data": map[string]any{"supplier": map[string]any{"party_id": "supplier.A", "row_version": 2}, "validity_mode": supapi.ValidityIndependent,
			"valid_from": kernel.FormatTimestamp(b.from), "valid_until": kernel.FormatTimestamp(b.until), "lines": out,
			"evidence": []any{map[string]any{"source_id": "agreement." + id, "locator": "协议全文"}}}})
	b.cmd(brcCostChecker, "sup", supapi.Contract, supapi.CommandPublishPurchaseTerms, map[string]any{"id": id, "expected_version": 1,
		"working_revision": 1, "evidence": []any{map[string]any{"source_id": "agreement." + id, "locator": "协议签字页"}}})
}

// buyUnder has the purchaser prepare draft of order from purchase terms id.
func (b *brc001) buyUnder(draft, order, id string, lines []s5scLine) {
	b.t.Helper()
	var out []any
	for i, l := range lines {
		out = append(out, map[string]any{"order_line_id": l.id, "quantity": l.qty,
			"source": map[string]any{"kind": purapi.KindPurchaseTerms, "id": id, "revision": 1, "condition_line_id": fmt.Sprintf("OL%d", i+1)}})
	}
	b.cmd(brcPurchaser, "pur", purapi.Contract, purapi.CommandPrepareDraft, map[string]any{"draft_id": draft, "order_id": order,
		"selection_reason": "按与 supplier.A 的供货协议继续采购旧订单的未完数量（合成）", "lines": out})
}

// openingPrepayment has treasury record what customer.1 paid the old system in advance and is not offset yet as opening
// balance id, whose fund record of that ID application.apply applies to stage of order, as any receipt.
func (c *brcS5) openingPrepayment(id, amount, order, stage, application string) {
	c.t.Helper()
	cutoff := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	c.source(brcTreasury, "ledger."+id, "合成旧系统预收账款明细：customer.1 预付 "+amount+" USD，截止日未核销（测试数据）。")
	c.cmd(brcTreasury, "stl", stlapi.Contract, stlapi.CommandRecordOpening, map[string]any{"opening_id": id, "kind": stlapi.OpeningCustomerPrepayment,
		"cutoff_at": kernel.FormatTimestamp(cutoff), "source": map[string]any{"document": "RCV-" + id, "issued_at": kernel.FormatTimestamp(cutoff.AddDate(0, 0, -30)),
			"amount": amount}, "currency": cfgRef("currency", "USD", 1), "amount": amount, "counterparty_id": "customer.1", "bank_account": c.bank,
		"bank_reference": "MT103-OLD-" + id, "value_date": kernel.FormatTimestamp(cutoff.AddDate(0, 0, -30)), "evidence_ids": []string{"ledger." + id}})
	r := c.cmd(brcTreasury, "stl", stlapi.Contract, stlapi.CommandApply, map[string]any{"application_id": application, "fund_record_id": id,
		"target": s5scStage(order, stage), "amount": amount})
	if r["status"] != "applied" {
		c.t.Fatalf("application.apply %v", r)
	}
}

// TestOpeningOrderToSettlementOverHTTP is BRC-001's S5 chain on an order of the old system in the place of the
// quote: the four lines of ST01 at 8.00, 960.00 USD, nothing shipped before the cutoff and the deposit of 288.00
// paid to the old system. No inquiry, no costing, no quote and no acceptance is recorded for it. Sales
// records it, compliance clears it and 672.00 of credit is reserved, the order reviewer approves it;
// treasury brings the deposit in as an opening customer prepayment and applies it to P1; the purchaser buys
// under the agreement with the supplier. From the commitment on every step is the S5 chain's own, unchanged:
// inspection, delivery, shipment, documents, declaration, statement, collection, payable, invoice, tax case,
// bundle, close, and the result of 300.00, whose sources say that the order was brought in.
func TestOpeningOrderToSettlementOverHTTP(t *testing.T) {
	c := newBRC001S5(t)
	c.report = "BRANT_OPENING_ORDER_UNUSED" // the record is BRC-001's
	c.foundation()
	c.front()
	c.customerReady()

	c.phase = "opening order"
	var lines []any
	var bought []s5scLine
	for _, l := range brcLines {
		lines = append(lines, c.openingLine(l.id, l.sku, l.qty, "0", "8.00"))
		bought = append(bought, s5scLine{l.id, l.sku, l.qty, "8.00", "5.00"})
		c.uncosted = append(c.uncosted, l.id)
	}
	o := c.openingRecord(c.openingArgs("order.1", "SO-2025-0117", lines, "hq"))
	c.orderHash, c.orderRevision = brcStr(o["order_hash"]), brcNum(o["order_revision"])
	c.tradeCompliance()
	c.creditReserved()
	o = c.openingDecide("order.1", c.orderHash)
	if o["origin"] != trdapi.OriginOpening || brcDig(o, "opening", "old_number") != "SO-2025-0117" || !strings.HasPrefix(brcStr(o["order_number"]), "SC-") ||
		brcDig(o, "opening", "evidence", 0, "source_id") != "old.order.1" {
		t.Fatalf("order %v", o)
	}
	for _, absent := range []string{"quote_id", "business_revision", "business_hash", "acceptance_id", "arrival_at", "quote_expires_at"} {
		if v, ok := o[absent]; ok {
			t.Errorf("the order states %s: %v", absent, v)
		}
	}

	c.party(brcBuyer, "supplier.A", []string{ptyapi.RoleSupplier}, "evidence")
	c.party(brcBuyer, "provider.1", []string{ptyapi.RoleSupplier}, "evidence")
	c.cmd(brcBuyer, "pty", ptyapi.Contract, "service_role.verify", map[string]any{"id": "provider.1", "expected_version": 2,
		"service_role_id": "role.1", "role": ptyapi.ServiceForwarder, "service_code": "sea.fcl", "origin": "CNSHA", "destination": "DEHAM",
		"valid_from": kernel.FormatTimestamp(c.from), "valid_until": kernel.FormatTimestamp(c.until), "evidence_ids": []string{"evidence"}})
	c.agreement("terms.old", bought)
	c.buyUnder("purchase.1", "order.1", "terms.old", bought)
	draft := c.get(brcPurchaser, "/api/brant/v1/pur/purchase_drafts/purchase.1")
	if document := brcStr(draft["document"]); !strings.Contains(document, `"old_number":"SO-2025-0117"`) || strings.Contains(document, "quote_id") {
		t.Fatalf("purchase draft %v", draft)
	}

	c.configurations()
	c.dispatch("after the approval of the opening order")
	c.activationConsumed()
	c.openingPrepayment("fund.p1", "288.00", "order.1", "P1", "app.p1")
	account := c.get(brcTreasury, "/api/brant/v1/stl/order_accounts/order.1")
	if brcDig(account, "stages", 0, "applied_minor") != "28800" || brcDig(account, "conditions", 0, "status") != "satisfied" {
		t.Fatalf("the deposit paid to the old system does not satisfy P1: %v", account)
	}
	// The decision on the purchase says that there is no costing to compare with.
	uncosted := c.uncosted
	c.uncosted = nil
	hash := draft["draft_hash"]
	c.cmd(brcPurchaser, "pur", purapi.Contract, purapi.CommandRequestCommitment, map[string]any{"commitment_id": "commitment.0", "draft_id": "purchase.1",
		"draft_hash": hash})
	silent := map[string]any{"commitment_id": "commitment.0", "expected_version": 1, "draft_hash": hash, "decision": purapi.DecisionApprove,
		"valid_until": kernel.FormatTimestamp(c.until)}
	c.refused(brcOrderReviewer, "pur", purapi.Contract, purapi.CommandDecideCommitment, silent, http.StatusUnprocessableEntity, purapi.CodePurchaseDeviationUnacknowledged)
	silent["decision"], silent["reason"] = purapi.DecisionReject, "补充说明后重新申请（合成）"
	delete(silent, "valid_until")
	c.cmd(brcOrderReviewer, "pur", purapi.Contract, purapi.CommandDecideCommitment, silent)
	c.uncosted = uncosted

	c.commitment()
	c.quality()
	c.milestones()
	c.delivery()
	c.shipment()
	c.shipmentRelease()
	c.confirm()
	c.documents()
	c.documentsRelease()
	c.exportLot()
	c.declaration()
	c.salesStatement()
	c.collection()
	c.payable()
	c.invoice()
	c.taxCase()
	c.bundle()
	c.closeOrder()
	c.dispatch("after order.close")
	c.reservationReleased()
	c.charge()
	c.record.Amounts["quote_profit"] = "300.00 USD" // 960.00 − 600.00 − 60.00: no quote calculated it
	c.result()
	c.dispatch("at the end of the chain")
	c.finalAssertions()
	result := c.get(brcTreasury, "/api/brant/v1/stl/orders/order.1/result")
	if s := fmt.Sprint(result); !strings.Contains(s, "brought in from an old system as SO-2025-0117") {
		t.Fatalf("the result does not say that the order was brought in: %v", result)
	}
}

// TestPartlyShippedOpeningOrderOverHTTP: of an old order of 100 PCS at 10.00, 40 were shipped before the cutoff and
// their 400.00 took the whole deposit up, so P1 is stated settled and the 600.00 of the 60 PCS still open
// are due after shipment. Everybody here deals with 60: the credit reserved is 600.00, more than 60 cannot be
// bought or shipped, the shipment waits for no deposit, the statement is 600.00, and the order closes with
// 60 of 60 shipped; only the order itself tells the 100 and the 40.
func TestPartlyShippedOpeningOrderOverHTTP(t *testing.T) {
	s := newS5SC(t, s5scMeta{ID: "F11-PARTLY-SHIPPED", Title: "an opening order partly shipped before the cutoff", Design: []string{"baseline 11.2", "TRD-INV-027"}})
	s.dealFoundation(s5scUSDTenant("ST01.red.S"))
	d := &s5scDeal{id: "old", lines: []s5scLine{{"L1", "ST01.red.S", "60", "10.00", "4.00"}}, orderRevision: 1}
	s.uncosted = []string{"L1"}
	args := s.openingArgs(d.order(), "2025-EXP-88", []any{s.openingLine("L1", "ST01.red.S", "100", "40", "10.00")}, "hq", "cons.de")
	args["payment_plan"] = []any{map[string]any{"stage_id": "P1", "amount_minor": "0"}, map[string]any{"stage_id": "P2", "amount_minor": "60000"}}
	o := s.openingRecord(args)
	d.orderHash = brcStr(o["order_hash"])
	s.clear(d, false)
	if r := s.reserve(d, "res.old"); r["status"] != stlapi.ReservationReserved {
		t.Fatalf("reserve %v", r)
	}
	v := s.get(brcSales, "/api/brant/v1/stl/credit_reservations/res.old")
	s.want("reserved", v["portion_minor"], "60000")
	o = s.openingDecide(d.order(), d.orderHash)
	s.want("contracted, shipped before the cutoff", fmt.Sprint(brcDig(o, "opening", "lines", 0, "contract_quantity"), " ", brcDig(o, "opening", "lines", 0, "shipped_quantity")),
		"100 40")
	s.dispatch("after the approval of " + d.order())

	s.agreement("terms.old", d.lines)
	s.refused(brcPurchaser, "pur", purapi.Contract, purapi.CommandPrepareDraft, map[string]any{"draft_id": "purchase.over", "order_id": d.order(),
		"selection_reason": "多买一件（合成）", "lines": []any{map[string]any{"order_line_id": "L1", "quantity": "61", "source": map[string]any{
			"kind": purapi.KindPurchaseTerms, "id": "terms.old", "revision": 1, "condition_line_id": "OL1"}}}}, http.StatusConflict,
		purapi.CodePurchaseAllocationExceeded)
	s.buyUnder("purchase.old", d.order(), "terms.old", d.lines)
	s.want("demand", s.allocationsOf(d), "L1 60/60")
	s.commit(d, "purchase.old")
	s.inspect(d, nil)
	all := [][2]string{{"L1", "60"}}
	s.deliver(d, "delivery.old", all, all)
	s.ship(d, "shipment.old", all) // granted: the settled stage asks for nothing
	s.settle("stmt.old", "shipment.old", 1)
	s.want("installments", s.installments("stmt.old"), "P2 60000/0/60000")
	s.fundOf("fund.old.p2", "USD", s.bank, "600.00", "MT103-OLD-P2")
	s.applyOn("app.old.p2", "fund.old.p2", s5scInstallment("stmt.old", "P2"), "600.00", nil)
	s.payPurchase(d, "USD", s.bank, "240.00")
	s.freightOf(d, "USD", "50.00")
	if r := s.closeDeal(d, "receipt."+d.delivery); r["status"] != trdapi.OrderClosed {
		t.Fatalf("close %v", r)
	}
	s.dispatch("after the close of " + d.order())
	r := s.settleResult(d)
	s.want("result", fmt.Sprint(r["status"], " ", brcDig(r, "live", "confirmed", "net_sales_minor"), " ", brcDig(r, "live", "confirmed", "result_minor")),
		"settled 60000 31000")
	o = s.get(brcMerchandiser, "/api/brant/v1/trd/orders/"+d.order())
	s.want("end", fmt.Sprint(brcDig(o, "end", "lines", 0, "ordered"), " ", brcDig(o, "end", "lines", 0, "shipped"), " ", brcDig(o, "end", "lines", 0, "remainder")),
		"60 60 0")
	page := s.get(brcSales, "/api/brant/v1/trd/orders?old_number=2025-exp-88")
	if rows := brcList(page["orders"]); len(rows) != 1 || brcDig(rows, 0, "order_id") != d.order() || brcDig(rows, 0, "origin") != trdapi.OriginOpening ||
		slices.Contains(s5scSortedKeys(brcMap(rows[0])), "quote_id") {
		t.Fatalf("orders by the old number: %v", page)
	}
}
