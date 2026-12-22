//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	icoapi "go.idp.xyz/idp-brant/internal/contexts/ico/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// lists proves ICO's lists over HTTP (ICO-INV-009) in hk, on what TestOneTradeOfTwoCompaniesOverHTTP left and on what it adds:
// a third company of the group that sells to hk, for which hk's commitment no longer fits the internal order; a fourth that
// did not register hk; an agreement under which hk sells to cn. A list shows its reader every row of the company, page by
// page, and another scope none.
func (x *icoTrade) lists(t *testing.T) {
	hk, cn := x.hk, x.cn
	service := hk.c.ICO
	third := newIcoCompany(hk.in("company.C"), "company.A", "customer.1", icoapi.SideSells)
	x.others = append(x.others, third)
	_, err := third.platform.ProvisionInbox(context.Background(), third.scope(third.home), third.c.Subscriptions())
	third.must(err)
	third.ground()
	third.letIn()
	third.register(0)
	registers := func(company, party, side string, expected int64) {
		t.Helper()
		hk.must2(service.RegisterCounterpart(hk.admin, icoapi.RegisterCounterpart{IdempotencyKey: hk.key(), CounterpartCompanyID: company, PartyID: party, Side: side,
			EvidenceIDs: []string{"evidence"}, ExpectedVersion: expected}))
	}
	editor := hk.with("party.editor", ptyapi.CommandSaveParty, ptyapi.CommandConfirmParty)
	hk.stands(editor, "group.B")
	hk.stands(editor, "group.C")
	cn.stands(cn.with("party.editor", ptyapi.CommandSaveParty, ptyapi.CommandConfirmParty), "group.A")
	registers("company.C", "group.C", icoapi.SideBuys, 0)
	registers("company.D", "group.C", icoapi.SideBuys, 0)
	registers("company.B", "group.B", icoapi.SideBoth, 1)
	hk.must2(service.CloseCounterpart(hk.admin, icoapi.CloseCounterpart{IdempotencyKey: hk.key(), CounterpartCompanyID: "company.D", Reason: "尚未建立关联交易", ExpectedVersion: 1}))
	again := cn.registerCmd(1)
	again.Side, again.PartyID = icoapi.SideBoth, "group.A"
	cn.must2(service.RegisterCounterpart(cn.admin, again))
	x.carry()

	// The third company sells 6 of hk's next export order inside; hk buys them, and then takes 5.
	external := &s5scDeal{id: "hk4", consignee: "cons.de", freight: "10.00", supplier: "group.C", lines: []s5scLine{{"L1", "ST01.red.S", "10", "8.05", "5.00"}}}
	purchase := &s5scDeal{id: "hk5", of: "hk4", supplier: "group.C", lines: []s5scLine{{"L1", "ST01.red.S", "6", "8.05", "5.00"}}}
	hk.sells(external)
	agree := func(seller, buyer *icoCompany, number string) string {
		t.Helper()
		r, err := service.ProposeAgreement(seller.costing, seller.terms(func(c *icoapi.ProposeAgreement) {
			c.Number, c.CounterpartCompanyID, c.Side, c.SkuIDs = number, buyer.home, icoapi.SideSells, []string{"ST01.red.S"}
			c.Price = icoapi.PriceRule{Rule: icoapi.RuleStated, Digits: 2, Items: []icoapi.PriceItem{{SkuID: "ST01.red.S", UnitID: "PCS", Amount: "5.00"}}}
		}))
		seller.must(err)
		id := r.ObjectID
		x.carry()
		seller.sign(id)
		buyer.sign(id)
		x.carry()
		return id
	}
	of := func(c *icoCompany, id string, version int64) icoapi.AcceptOrder {
		return icoapi.AcceptOrder{IdempotencyKey: c.key(), InternalOrderID: id, Version: version, ExpectedVersion: c.order(id).RowVersion}
	}
	withThird, reverse := agree(third, hk, "ICA-C"), agree(hk, cn, "ICA-HK")
	place := func(id, quantity string, expected int64) icoapi.PlaceOrder {
		return icoapi.PlaceOrder{IdempotencyKey: hk.key(), InternalOrderID: id, AgreementID: withThird, OrderID: external.order(),
			Lines: []icoapi.PlacedLine{{OrderLineID: "L1", Quantity: quantity}}, ExpectedVersion: expected}
	}
	r, err := service.PlaceOrder(hk.purchaser, place("", "6", 0))
	hk.must(err)
	deviating := r.ObjectID
	x.carry()
	third.must2(service.AcceptOrder(third.reviewer, of(third, deviating, 1)))
	x.carry()
	hk.buys(external, purchase)
	hk.must2(service.BindCommitments(hk.purchaser, icoapi.BindCommitments{IdempotencyKey: hk.key(), InternalOrderID: deviating, CommitmentIDs: []string{purchase.commitment},
		ExpectedVersion: hk.order(deviating).RowVersion}))
	hk.must2(service.PlaceOrder(hk.purchaser, place(deviating, "5", hk.order(deviating).RowVersion)))
	x.carry()
	third.must2(service.AcceptOrder(third.reviewer, of(third, deviating, 2)))
	hk.must2(service.EndAgreement(hk.approver, icoapi.EndAgreement{IdempotencyKey: hk.key(), AgreementID: withThird, EndsAt: kernel.FormatTimestamp(kernel.Instant(hk.s.until)),
		Reason: "年度到期不再续签", ExpectedVersion: hk.agreement(withThird).RowVersion}))
	// cn buys 5 of what its own export order sells from hk, which has not answered.
	r, err = service.PlaceOrder(cn.purchaser, icoapi.PlaceOrder{IdempotencyKey: cn.key(), AgreementID: reverse, OrderID: "order.cn1",
		Lines: []icoapi.PlacedLine{{OrderLineID: "M1", Quantity: "5"}}})
	cn.must(err)
	selling := r.ObjectID
	x.carry()

	l := newListProof(t, hk.world, "trade", "ico.own", "ico.mate", icoapi.PermissionRead, icoapi.PermissionGroupMargin, icoapi.PermissionAudit)
	// company.B and company.C hold their own copies of what they share with hk; the fourth holds nothing.
	l.others["another company"] = l.caller(hk.scope("company.D"), "proof.reader", "company", "", []string{icoapi.PermissionRead, icoapi.PermissionGroupMargin})
	const root = apiRoot + "/ico/"
	list := func(name, id, command string, filters map[string]func(row) bool, unmet ...string) {
		t.Helper()
		route := root + name
		rows := name
		switch name {
		case "internal_agreements":
			rows = "agreements"
		case "internal_settlements":
			rows = "settlements"
		case "channel_messages":
			rows = "messages"
		case "group_margins":
			rows = "margins"
		}
		slices.Sort(unmet)
		l.prove(t, provedList{route: route, rows: rows, id: by(id), at: "updated_at", command: "ico/" + command, get: under(route, id), filters: filters, unmet: unmet})
	}
	withC := is("counterpart_company_id", "company.C")
	list("counterparts", "counterpart_company_id", icoapi.CommandListCounterparts, map[string]func(row) bool{"state=closed": is("counterpart_company_id", "company.D")})
	list("internal_agreements", "agreement_id", icoapi.CommandListAgreements, map[string]func(row) bool{"state=ended": is("agreement_id", withThird),
		"counterpart_company_id=company.C": withC, "side=sells": is("agreement_id", reverse), "q=ica-c": func(r row) bool {
			return strings.HasPrefix(r["number"].(string), "ICA-C")
		}})
	list("internal_orders", "internal_order_id", icoapi.CommandListOrders, map[string]func(row) bool{"state=placed": is("internal_order_id", selling),
		"counterpart_company_id=company.C": withC, "side=sells": is("internal_order_id", selling), "order_id=order.hk4": is("internal_order_id", deviating),
		"deviating=true": is("internal_order_id", deviating), "q=" + strings.ToUpper(deviating): is("internal_order_id", deviating)})
	list("internal_settlements", "internal_order_id", icoapi.CommandListSettlements, map[string]func(row) bool{"state=awaiting": is("internal_order_id", deviating),
		"counterpart_company_id=company.C": withC}, "settlements[].accepted_until") // TestSettlementsAreCompared…
	list("channel_messages", "message_id", icoapi.CommandListMessages, map[string]func(row) bool{"state=refused": is("state", "refused"),
		"kind=internal_agreement.ended": is("kind", "internal_agreement.ended"), "direction=in": is("direction", "in"), "counterpart_company_id=company.C": withC,
		"object_id=" + deviating: is("object_id", deviating)})
	at := oneOf(l.reader, root+"group_margins", "margins", withC)["accepted_at"].(string)
	list("group_margins", "internal_order_id", icoapi.CommandListGroupMargins, map[string]func(row) bool{"counterpart_company_id=company.C": withC,
		"from=" + at: since("accepted_at", at), "until=" + at: before("accepted_at", at)})

	// The group's margin has its own permission: who reads all the rest of ICO is refused it.
	ordinary := l.caller(hk.scope("company.A"), "proof.ordinary", "company", "", []string{icoapi.PermissionRead})
	for path, want := range map[string]int{"internal_orders/" + deviating: http.StatusOK, "group_margins": http.StatusForbidden,
		"group_margins/" + deviating: http.StatusForbidden, "orders/" + external.order() + "/group_margin": http.StatusForbidden} {
		if status, body := ordinary.do(http.MethodGet, root+path, nil); status != want {
			t.Errorf("GET %s without ico.group_margin: %d %v", path, status, body)
		}
	}
}
