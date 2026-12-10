//go:build integration

package bootstrap_test

import (
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The numbers of STL's documents over HTTP with OIDC access tokens (S7-12 batch 4): the five commands that take them
// name no rule — a sequence_ref is refused like any unknown member (SCHEMA_INVALID at /args/sequence_ref); the reads of
// a statement, a receivable, a payable with its adjustments, the order's settlement position, a fund record, a credit
// note and a charge show number; and fund.record without the company's rule of receipt vouchers is 422
// CONFIG_NOT_ACTIVE at /args/fund_record_id with POL's reason. The documents are written by the world's STL module on
// the database the API's composed STL reads.
func TestTheSettlementNumbersOverHTTP(t *testing.T) {
	w := newStlNumberWorld(t)
	w.settle("st.60", "shipment.60")
	_, err := w.stl.ConfirmSettlement(w.treasury, w.purchaseCmd("st.p"))
	w.must(err)
	w.usdReceipt("fund.r", "10.00")
	_, err = w.requestCredit(w.sales, "cn.1", "st.60", "order.sa", stlapi.CreditReturn, "10.00")
	w.must(err)
	_, err = w.decideCredit(w.manager, "cn.1", 1, stlapi.DecisionConfirm)
	w.must(err)
	w.saEstimate()
	_, err = w.confirmCharge(w.treasury, "freight.sa", 1)
	w.must(err)
	w.redInvoice()
	w.requestAdjustment("adj.1", "st.p", "10.00")
	w.must(w.decideAdjustment(w.manager, "adj.1", 1, stlapi.DecisionConfirm))

	base, is := e2eListen(t, w.platform, false)
	treasurer := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "treasury.1", "human")}
	manager := &client{t: t, base: base, token: is.token(w.tenant, "company.A", "manager.1", "human"), n: 100}
	for _, x := range []struct {
		cl      *client
		command string
		args    map[string]any
	}{
		{treasurer, stlapi.CommandConfirmSettlement, map[string]any{"statement_id": "st.http"}},
		{treasurer, stlapi.CommandRecordFund, map[string]any{"fund_record_id": "fund.http"}},
		{manager, stlapi.CommandConfirmCredit, map[string]any{"credit_note_id": "cn.http"}},
		{treasurer, stlapi.CommandConfirmCharge, map[string]any{"charge_id": "charge.http"}},
		{manager, stlapi.CommandConfirmPayableAdjustment, map[string]any{"adjustment_id": "adj.http"}},
	} {
		x.args["sequence_ref"] = map[string]any{"kind": "number_sequence", "id": "any.seq", "revision": 1}
		if status, out := x.cl.try("stl", stlapi.Contract, x.command, x.args); status != 422 || out["code"] != kernel.CodeSchemaInvalid ||
			brcDig(out, "field_errors", 0, "path") != "/args/sequence_ref" {
			t.Fatalf("%s with a sequence_ref: %d %v", x.command, status, out)
		}
	}
	const api = "/api/brant/v1/stl"
	for _, x := range []struct {
		path string
		dig  []any
		want string
	}{
		{api + "/settlement_statements/st.60", []any{"number"}, numberOf("ARS-", 1)},
		{api + "/settlement_statements/st.60", []any{"credit_notes", 0, "number"}, numberOf("CN-", 1)},
		{api + "/receivables/st.60", []any{"number"}, numberOf("ARS-", 1)},
		{api + "/payables/st.p", []any{"number"}, numberOf("APS-", 1)},
		{api + "/payables/st.p", []any{"adjustments", 0, "number"}, numberOf("APA-", 1)},
		{api + "/orders/order.sa/settlement", []any{"receivables", 0, "number"}, numberOf("ARS-", 1)},
		{api + "/orders/order.sa/settlement", []any{"payables", 0, "number"}, numberOf("APS-", 1)},
		{api + "/fund_records/fund.r", []any{"number"}, numberOf("RV-", 1)},
		{api + "/credit_notes/cn.1", []any{"number"}, numberOf("CN-", 1)},
		{api + "/charges/freight.sa", []any{"number"}, numberOf("CHG-", 1)},
	} {
		status, out := treasurer.do("GET", x.path, nil)
		if got := brcDig(out, x.dig...); status != 200 || got != x.want {
			t.Fatalf("GET %s %v: %d %v, want %q (%v)", x.path, x.dig, status, got, x.want, out)
		}
	}
	reviewer := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "rule.keeper"), Permissions: allPermissions,
		DataScope: "company", Team: "trade"})
	w.retireRule(reviewer, "fund_receipt.seq", 2)
	ref := func(r polapi.ConfigRef) map[string]any {
		return map[string]any{"kind": r.Kind, "id": r.ConfigID, "revision": r.Revision}
	}
	status, out := treasurer.try("stl", stlapi.Contract, stlapi.CommandRecordFund, map[string]any{"fund_record_id": "fund.none", "kind": "receipt",
		"counterparty_id": "customer.1", "currency": ref(w.usd), "bank_account": ref(w.bankUSD), "received_amount": "1.00",
		"value_date": kernel.FormatTimestamp(time.Now()), "bank_reference": "MT103-NONE", "evidence_ids": []any{w.advice}})
	if status != 422 || out["code"] != polapi.CodeConfigNotActive || brcDig(out, "field_errors", 0, "path") != "/args/fund_record_id" ||
		!strings.Contains(brcDig(out, "field_errors", 0, "reason").(string), "publish one in 设置 › 单据编号") {
		t.Fatalf("a receipt without the rule over HTTP: %d %v", status, out)
	}
}
