//go:build integration

package bootstrap_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Export credit insurance over HTTP (WBS S8-01; STL-INV-024, STL-INV-025; Context Map R45, R30) through the whole chain on
// the S5 deal builder: the credit officer records the policy and the insurer's limit of 700.00 USD for customer.1, sales
// requests the credit limit that rests on it, and an order of 1,000.00 (30 % on confirmation, 70 % 30 days after shipment)
// takes it from its reservation to two partial shipments of 600.00 and 400.00.

// insuredDeal is that tenant and its order order.ins, its goods delivered and its first stage paid.
func insuredDeal(t *testing.T) (*s5sc, *s5scDeal) {
	s := newS5SC(t, s5scMeta{ID: "S8-01-INSURANCE", Title: "短期出口信用保险: an order on an insured limit from request to shipment and declaration",
		Design: []string{"CN-M06", "STL-INV-024", "STL-INV-025", "SM-STL-INSURANCE-DECLARATION"}, RestsOn: []string{"S8-01"},
		UnitTests: []string{"TestCreditInsuranceGuardAnswersForEachOrder"}, Humans: map[string]string{"sales.clerk": "sales_clerk"}})
	s.dealFoundation(s5scUSDTenant("ST01.red.S"))
	s.phase = "the policy, the insurer's limit and the credit limit"
	s.insure("policy", stlapi.CommandRecordInsurancePolicy, brcCreditOfficer, map[string]any{"policy_id": "policy.1", "expected_version": 0,
		"policy_number": "SCH-2026-0001", "insurer": map[string]any{"name": "合成信用保险公司"}, "currency": s.usd,
		"valid_from": kernel.FormatTimestamp(s.from), "valid_until": kernel.FormatTimestamp(s.from.AddDate(1, 0, 0)), "commercial_percent": "90",
		"political_percent": "95", "maximum_liability": "5000000.00", "declare_within_days": 10, "report_within_days": 60,
		"evidence_ids": []string{"insurer.policy"}})
	s.insure("limit.1", stlapi.CommandRecordBuyerLimit, brcCreditOfficer, s.buyerLimitArgs(0, "700.00", "insurer.limit.1"))
	s.cmd("sales.clerk", "stl", stlapi.Contract, stlapi.CommandRequestLimit, map[string]any{"request_id": "limit.insured", "party_id": "customer.1",
		"currency": s.usd, "sources": []any{map[string]any{"source": "sinosure_buyer_limit", "amount": "700.00", "evidence_ids": []string{"insurer.limit.1"},
			"insured_limit_id": "buyer.1"}}, "valid_from": kernel.FormatTimestamp(s.from), "valid_until": kernel.FormatTimestamp(s.from.AddDate(1, 0, 0)),
		"credit_policy": s.creditPolicy, "reason": creditReason})
	s.cmd(brcCreditManager1, "stl", stlapi.Contract, stlapi.CommandPublishLimit, map[string]any{"request_id": "limit.insured", "expected_version": 1,
		"decision": stlapi.DecisionPublish, "credit_policy": s.creditPolicy, "reason": creditReason})

	d := &s5scDeal{id: "ins", lines: []s5scLine{{"L1", "ST01.red.S", "100", "10.00", "4.00"}}, consignee: "cons.de", freight: "50.00"}
	s.form(d)
	s.clear(d, false)
	if r := s.reserve(d, "res.ins"); r["status"] != stlapi.ReservationReserved {
		t.Fatalf("reserve %v", r)
	}
	s.activate(d)
	s.draft(d, nil)
	s.dispatch("after the activation of order.ins")
	s.fundOf("fund.ins.p1", "USD", s.bank, "300.00", "MT103-INS-P1")
	s.applyOn("app.ins.p1", "fund.ins.p1", s5scStage(d.order(), "P1"), "300.00", nil)
	s.commit(d, "purchase.ins")
	s.inspect(d, nil)
	s.deliver(d, "delivery.ins", [][2]string{{"L1", "100"}}, [][2]string{{"L1", "100"}})
	return s, d
}

func (s *s5sc) buyerLimitArgs(version int64, approved, evidence string) map[string]any {
	args := map[string]any{"insured_limit_id": "buyer.1", "expected_version": version, "policy_id": "policy.1", "party_id": "customer.1", "currency": s.usd,
		"approved_amount": approved, "max_term_days": 30, "payment_modes": []string{stlapi.ModeOpenAccount}, "valid_from": kernel.FormatTimestamp(s.from),
		"valid_until": kernel.FormatTimestamp(s.from.AddDate(1, 0, 0)), "approval_number": "BL-2026-0001", "evidence_ids": []string{evidence}}
	if version > 0 {
		args["reason"] = "保险人重新批复（合成）"
	}
	return args
}

// insure registers the insurer's paper named in args and has actor send command.
func (s *s5sc) insure(what, command, actor string, args map[string]any) map[string]any {
	s.t.Helper()
	s.source(actor, args["evidence_ids"].([]string)[0], "合成保险人文件："+what+"。")
	return s.cmd(actor, "stl", stlapi.Contract, command, args)
}

// insuranceEntry is what a release's evaluation holds of the credit insurance guard, "" when nothing.
func (s *s5sc) insuranceEntry(evaluation map[string]any) string {
	for _, g := range brcList(evaluation["guards"]) {
		if brcDig(g, "name") == fulapi.GuardCreditInsurance {
			return brcStr(brcDig(g, "value"))
		}
	}
	return ""
}

func (s *s5sc) confirmArgs(id string) map[string]any {
	return map[string]any{"shipment_id": id, "expected_version": 1, "evidence_ids": []string{"receipt.delivery.ins"}}
}

// An order on an insured limit from request to shipment. The insurer revokes the limit after the shipment was released: the
// confirmation is refused with the reason, the release evaluated again is blocked under the guard's own name, and the credit
// manager's payment exception cannot stand in; the insurer's new terms free it, once they are for the way the order is paid
// and not for another. The second shipment takes the limit exactly;
// a cent less approved, and it stays. What each leaves on credit is what its statement schedules. The relay opens one
// declaration for each, delivered twice; the officer declares it. An order on the company's own credit limit afterwards
// ships without a word of insurance.
func TestAnInsuredOrderFromItsLimitToTheDeclarationOverHTTP(t *testing.T) {
	s, d := insuredDeal(t)
	r := s.get("sales.clerk", "/api/brant/v1/stl/credit_reservations/res.ins")
	s.want("reservation", fmt.Sprint(r["portion_minor"], " ", r["status"]), "70000 consumed")

	s.phase = "revoked between release and shipment"
	if status, out := s.prepareOn(d, "shipment.ins.1", [][2]string{{"L1", "60"}}); status != http.StatusOK {
		t.Fatalf("prepare %d %v", status, out)
	}
	s.shipmentID = "shipment.ins.1"
	rel, e := s.evaluate(fulapi.ScopeShipment)
	s.want("released", fmt.Sprint(rel["status"], " ", s.insuranceEntry(e)),
		"granted within_limit/buyer.1@1/policy.1@1/modes=open_account/open=0/share=30000/approved=70000/USD")
	s.insure("revocation", stlapi.CommandEndBuyerLimit, brcCreditManager1, map[string]any{"insured_limit_id": "buyer.1", "expected_version": 1,
		"ended_from": now(), "reason": "保险人撤销限额（合成）", "evidence_ids": []string{"insurer.revocation"}})
	status, out := s.post(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandConfirmShipment, s.confirmArgs("shipment.ins.1"))
	reason := fmt.Sprint(out["field_errors"])
	if status != http.StatusConflict || out["code"] != fulapi.CodeCommercialReleaseBlocked || !strings.Contains(reason, "buyer.1 is ended") ||
		!strings.Contains(reason, "/args/shipment_id") {
		t.Fatalf("confirmed on a revoked limit: %d %v", status, out)
	}
	rel, e = s.evaluate(fulapi.ScopeShipment)
	s.want("blocked", fmt.Sprint(rel["status"], " ", e["guard"], " ", e["code"], " ", s.insuranceEntry(e)),
		"blocked "+fulapi.GuardCreditInsurance+" "+fulapi.CodeCommercialReleaseBlocked+" limit_not_in_force/buyer.1/ended")
	s.source(brcCreditManager2, "exception.ins", "合成说明：信用经理拟例外放行。")
	s.refused(brcCreditManager2, "ful", fulapi.Contract, fulapi.CommandGrantReleaseException, map[string]any{"shipment_id": "shipment.ins.1",
		"scope": fulapi.ScopeShipment, "expected_version": rel["row_version"], "stage_id": "P2", "currency": "USD", "shortfall_minor": "30000",
		"valid_until": kernel.FormatTimestamp(time.Now().Add(24 * time.Hour)), "reason": "拟例外放行（合成）", "evidence_ids": []string{"exception.ins"},
		"credit_policy": s.creditPolicy}, http.StatusConflict, fulapi.CodeCommercialReleaseBlocked)
	// The insurer's new terms are for payment against acceptance: they do not cover the order's open account.
	accepted := s.buyerLimitArgs(2, "700.00", "insurer.limit.2")
	accepted["payment_modes"] = []string{stlapi.ModeDocumentsAgainstAcceptance}
	s.insure("limit.2", stlapi.CommandRecordBuyerLimit, brcCreditOfficer, accepted)
	rel, e = s.evaluate(fulapi.ScopeShipment)
	s.want("another_way", fmt.Sprint(rel["status"], " ", e["guard"], " ", e["code"], " ", s.insuranceEntry(e)), "blocked "+fulapi.GuardCreditInsurance+" "+
		fulapi.CodeCommercialReleaseBlocked+" mode_not_approved/buyer.1@3/P2/mode=open_account/approved=documents_against_acceptance")
	s.want("another_way_reason", e["reason"], "Payment stage P2 is on open account; Insured buyer limit buyer.1 covers documents against acceptance: "+
		"record its new terms, or another credit limit for the customer")
	s.insure("limit.3", stlapi.CommandRecordBuyerLimit, brcCreditOfficer, s.buyerLimitArgs(3, "700.00", "insurer.limit.3"))
	rel, e = s.evaluate(fulapi.ScopeShipment)
	s.want("freed", fmt.Sprint(rel["status"], " ", s.insuranceEntry(e)),
		"granted within_limit/buyer.1@4/policy.1@1/modes=open_account/open=0/share=30000/approved=70000/USD")
	s.cmd(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandConfirmShipment, s.confirmArgs("shipment.ins.1"))

	s.phase = "the last of the limit"
	if status, out = s.prepareOn(d, "shipment.ins.2", [][2]string{{"L1", "40"}}); status != http.StatusOK {
		t.Fatalf("prepare %d %v", status, out)
	}
	s.shipmentID = "shipment.ins.2"
	s.insure("limit.4", stlapi.CommandRecordBuyerLimit, brcCreditOfficer, s.buyerLimitArgs(4, "699.99", "insurer.limit.4"))
	rel, e = s.evaluate(fulapi.ScopeShipment)
	s.want("a_cent_short", fmt.Sprint(rel["status"], " ", s.insuranceEntry(e)),
		"blocked limit_used_up/buyer.1@5/policy.1@1/open=30000/share=40000/approved=69999/USD")
	if reason = brcStr(e["reason"]); !strings.Contains(reason, "699.99 USD") || !strings.Contains(reason, "300.00 USD is open") {
		t.Fatalf("the reason names no figures: %s", reason)
	}
	s.insure("limit.5", stlapi.CommandRecordBuyerLimit, brcCreditOfficer, s.buyerLimitArgs(5, "700.00", "insurer.limit.5"))
	if rel, e = s.evaluate(fulapi.ScopeShipment); rel["status"] != fulapi.ReleaseGranted {
		t.Fatalf("exactly the approved amount %v", e)
	}
	s.cmd(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandConfirmShipment, s.confirmArgs("shipment.ins.2"))
	s.dispatch("after both shipments of order.ins") // delivers every event twice and requires that nothing changed

	s.phase = "settlement, declarations and payment"
	s.settle("stmt.ins.1", "shipment.ins.1", 1)
	s.settle("stmt.ins.2", "shipment.ins.2", 1)
	s.want("installments", s.installments("stmt.ins.1")+" | "+s.installments("stmt.ins.2"),
		"P1 30000/30000/0 P2 30000/0/30000 | P2 40000/0/40000")
	const reads = "/api/brant/v1/stl/"
	declarations := s.get(brcCreditOfficer, reads+"insurance_declarations?order_id=order.ins")
	onCredit := map[string]string{}
	for _, x := range brcList(declarations["declarations"]) {
		onCredit[brcStr(brcDig(x, "shipment_id"))] = fmt.Sprint(brcDig(x, "on_credit_minor"), " ", brcDig(x, "state"))
	}
	s.want("declarations", onCredit, "map[shipment.ins.1:30000 open shipment.ins.2:40000 open]")
	v := s.get(brcCreditOfficer, reads+"insured_buyer_limits/buyer.1")
	s.want("used_up", fmt.Sprint(v["state"], " open ", v["open_minor"], " remaining ", v["remaining_minor"], " shipments ", len(brcList(v["shipments"]))),
		"in_force open 70000 remaining 0 shipments 2")
	s.fundOf("fund.ins.p2", "USD", s.bank, "300.00", "MT103-INS-P2")
	s.applyOn("app.ins.p2", "fund.ins.p2", s5scInstallment("stmt.ins.1", "P2"), "300.00", nil)
	v = s.get("sales.clerk", reads+"customers/customer.1/credit")
	s.want("paid", fmt.Sprint(brcDig(v, "insured_limit", "insured_limit_id"), " open ", brcDig(v, "insured_limit", "open_minor"), " remaining ",
		brcDig(v, "insured_limit", "remaining_minor")), "buyer.1 open 40000 remaining 30000")

	shanghai := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600)).Format(time.DateOnly)
	s.source(brcCreditOfficer, "insurer.receipt.1", "合成保险人回执：出运申报已受理。")
	declared := map[string]any{"contract": stlapi.Contract, "command": stlapi.CommandRecordDeclaration, "idempotency_key": "insurance.http.declare",
		"args": map[string]any{"shipment_id": "shipment.ins.1", "expected_version": 1, "declared_on": shanghai, "declaration_number": "DEC-2026-0001",
			"amount": "300.00", "evidence_ids": []string{"insurer.receipt.1"}}}
	const commands = "/api/brant/v1/stl/commands/"
	s.w.provision(bootstrap.Grant{Scope: s.w.scope("company.A"), Actor: actorRef("ai", "agent.insurance"), DataScope: "company", Permissions: []string{
		stlapi.CommandRecordInsurancePolicy, stlapi.CommandEndInsurancePolicy, stlapi.CommandRecordBuyerLimit, stlapi.CommandEndBuyerLimit,
		stlapi.CommandRecordDeclaration, stlapi.CommandCorrectDeclaration, stlapi.CommandDismissDeclaration, stlapi.PermissionRead}})
	officer := s.client(brcCreditOfficer)
	agent := &client{t: t, base: officer.base, token: s.is.token(s.w.tenant, "company.A", "agent.insurance", "ai")}
	for _, command := range []string{stlapi.CommandRecordInsurancePolicy, stlapi.CommandEndInsurancePolicy, stlapi.CommandRecordBuyerLimit,
		stlapi.CommandEndBuyerLimit, stlapi.CommandRecordDeclaration, stlapi.CommandCorrectDeclaration, stlapi.CommandDismissDeclaration} {
		if status, out := agent.do("POST", commands+command, map[string]any{"command": command}); status != http.StatusForbidden ||
			out["code"] != kernel.CodePermissionDenied {
			t.Errorf("an agent's %s: %d %v", command, status, out)
		}
	}
	s.refused(brcCreditOfficer, "stl", stlapi.Contract, stlapi.CommandOpenDeclaration, map[string]any{"shipment_id": "shipment.ins.1"},
		http.StatusForbidden, kernel.CodePermissionDenied) // the consumer's own
	status, first := officer.do("POST", commands+stlapi.CommandRecordDeclaration, declared)
	if status != http.StatusOK || first["object_id"] != "shipment.ins.1" || first["status"] != stlapi.DeclarationDeclared {
		t.Fatalf("declare %d %v", status, first)
	}
	if status, again := officer.do("POST", commands+stlapi.CommandRecordDeclaration, declared); status != http.StatusOK || again["replayed"] != true ||
		again["action_id"] != first["action_id"] {
		t.Errorf("the same request again %d %v", status, again)
	}
	if status, rec := officer.do("POST", commands+stlapi.CommandRecordDeclaration+"/reconcile", declared); status != http.StatusOK ||
		rec["state"] != "committed" || rec["action_id"] != first["action_id"] {
		t.Errorf("reconcile %d %v", status, rec)
	}
	v = s.get(brcCreditOfficer, reads+"insurance_declarations/shipment.ins.1")
	s.want("declared", fmt.Sprint(v["state"], " ", v["declaration_number"], " ", v["declared_minor"], " open ", v["open_minor"]),
		"declared DEC-2026-0001 30000 open 0")

	// Each read answers in the structure the OpenAPI document states, and every member it names was met but those named here,
	// of a second page, an end in force, a dismissal, an overdue receivable and what this policy and this limit do not state.
	p := newSchemaProbe(t, officer)
	for _, x := range []struct {
		route, path string
		unmet       []string
	}{
		{"credit_insurance_policies", "credit_insurance_policies?state=in_force&q=SCH-2026&limit=10", []string{"next", "policies[].ended_from",
			"policies[].insurer_party_id"}},
		{"credit_insurance_policies/{id}", "credit_insurance_policies/policy.1", []string{"buyer_limits[].ended_from", "buyer_limits[].terms.conditions",
			"ended_from", "insurer_party_id", "versions[].reason"}},
		{"insured_buyer_limits", "insured_buyer_limits?policy_id=policy.1&party_id=customer.1&state=in_force&q=BL-2026", []string{"buyer_limits[].ended_from",
			"buyer_limits[].terms.conditions", "next"}},
		{"insured_buyer_limits/{id}", "insured_buyer_limits/buyer.1", []string{"ended_from", "terms.conditions", "versions[].terms.conditions"}},
		{"insurance_declarations", "insurance_declarations?state=declared&party_id=customer.1&order_id=order.ins&q=DEC-2026", []string{"next"}},
		{"insurance_declarations/{id}", "insurance_declarations/shipment.ins.1", []string{"dismiss_evidence_ids", "dismiss_reason", "dismissed_at",
			"dismissed_by", "dismissed_by.id", "dismissed_by.kind", "overdue", "overdue[].amount_minor", "overdue[].due_at", "overdue[].open_minor",
			"overdue[].report_by", "overdue[].stage_id", "overdue[].statement_id", "versions[].reason"}},
	} {
		p.get(reads+x.route, reads+x.path)
		if got := p.unmet(reads + x.route); !slices.Equal(got, x.unmet) {
			t.Errorf("%s never held %q, want %q", x.route, got, x.unmet)
		}
	}
	// So do the reads of the customer's credit, and each names the buyer limit it rests on.
	for _, x := range [][3]string{
		{"customers/{id}/credit", "customers/customer.1/credit", "insured_limit.insured_limit_id"},
		{"customers/{id}/credit", "customers/customer.1/credit", "limit_in_force.insured_limit_id"},
		{"customer_credits", "customer_credits?party_id=customer.1", "customer_credits[].limit_in_force.insured_limit_id"},
		{"credit_limit_requests", "credit_limit_requests?party_id=customer.1", "limit_requests[].sources[].insured_limit_id"},
		{"credit_limit_requests/{id}", "credit_limit_requests/limit.insured", "sources[].insured_limit_id"},
		{"credit_reservations", "credit_reservations?order_id=order.ins", "reservations[].insured_limit_id"},
		{"credit_reservations/{id}", "credit_reservations/res.ins", "insured_limit_id"},
	} {
		p.get(reads+x[0], reads+x[1])
		if slices.Contains(p.unmet(reads+x[0]), x[2]) {
			t.Errorf("%s does not state %s", x[1], x[2])
		}
	}

	// The company takes the next order on its own credit limit: nothing of it speaks of insurance.
	s.phase = "an order on the company's own limit"
	s.cmd("sales.clerk", "stl", stlapi.Contract, stlapi.CommandRequestLimit, map[string]any{"request_id": "limit.own", "party_id": "customer.1",
		"currency": s.usd, "sources": []any{map[string]any{"source": "internal_assessment", "amount": "5000.00", "evidence_ids": []string{"evidence"}}},
		"valid_from": kernel.FormatTimestamp(s.from), "valid_until": kernel.FormatTimestamp(s.from.AddDate(1, 0, 0)), "credit_policy": s.creditPolicy,
		"reason": creditReason})
	s.cmd(brcCreditManager1, "stl", stlapi.Contract, stlapi.CommandPublishLimit, map[string]any{"request_id": "limit.own", "expected_version": 1,
		"decision": stlapi.DecisionPublish, "credit_policy": s.creditPolicy, "reason": creditReason})
	own := &s5scDeal{id: "own", lines: []s5scLine{{"L1", "ST01.red.S", "100", "10.00", "4.00"}}, consignee: "cons.de", freight: "50.00"}
	s.toShippedDeal(own, "300.00")
	rel, e = s.lastEvaluation("shipment.own")
	if s.insuranceEntry(e) != "" {
		t.Fatalf("an uninsured order's release %v names the insurance: %v", rel, e["guards"])
	}
	for _, g := range brcList(s.get(brcMerchandiser, "/api/brant/v1/ful/shipments/shipment.own")["guards"]) {
		if brcDig(g, "name") == fulapi.GuardCreditInsurance {
			t.Fatalf("an uninsured shipment's confirmation names the insurance: %v", g)
		}
	}
	s.dispatch("after the shipment of order.own")
	if x := s.get(brcCreditOfficer, reads+"insurance_declarations?order_id=order.own"); len(brcList(x["declarations"])) != 0 {
		t.Fatalf("a declaration of an uninsured shipment %v", x)
	}
}

// lastEvaluation reads the release of shipment id's goods and its last evaluation.
func (s *s5sc) lastEvaluation(id string) (map[string]any, map[string]any) {
	s.t.Helper()
	releases := brcList(s.get(brcMerchandiser, "/api/brant/v1/ful/shipments/"+id+"/commercial_releases")["releases"])
	if len(releases) != 1 {
		s.t.Fatalf("releases of %s %v", id, releases)
	}
	evaluations := brcList(brcDig(releases[0], "evaluations"))
	return brcMap(releases[0]), brcMap(evaluations[len(evaluations)-1])
}
