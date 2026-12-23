//go:build integration

package bootstrap_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Letters of credit and collections over the composed process and its HTTP routes (WBS S8-01), each on a real order from its RFQ
// to its settled result (the deal builder, s5sc_deal_integration_test.go): 100 PCS at 10.00 USD CFR Hamburg, bought at 4.00 with
// 50.00 of freight, P1 30 % remitted on confirmation and P2 70 % after shipment by the instrument under test. NOT VERIFIED: no
// bank, no SWIFT message and no expert on UCP 600 or URC 522 has checked this; the banks' messages are synthetic.

// newPaperDeal is a tenant whose orders are paid by stage p2 after shipment, and its one deal: formed, clear and activated on a
// reservation of credit, whose portion and what counts as secured by documents it requires to be credit and secured (minor units).
func newPaperDeal(t *testing.T, meta s5scMeta, terms string, p2 map[string]any, credit, secured string) (*s5sc, *s5scDeal) {
	s := newS5SC(t, meta)
	p2["stage_id"], p2["percent"], p2["trigger"] = "P2", "70", polapi.TriggerAfterShipment
	s.dealFoundation(s5scTenant{terms: terms, stages: []any{map[string]any{"stage_id": "P1", "percent": "30", "trigger": polapi.TriggerOrderConfirmed, "days": 0}, p2},
		incoterm: "CFR", place: "HAMBURG", calc: "USD", purchase: "USD", skus: []string{"ST01.red.S"}, limit: "10000.00"})
	d := &s5scDeal{id: "deal", lines: []s5scLine{{"L1", "ST01.red.S", "100", "10.00", "4.00"}}, consignee: "cons.de", freight: "50.00"}
	s.form(d)
	s.clear(d, false)
	s.refused(brcSales, "trd", trdapi.Contract, "order.activate", map[string]any{"order_id": d.order(), "expected_version": 3, "review_id": "review." + d.order()},
		http.StatusConflict, stlapi.CodeCreditReservationRequired)
	s.reserve(d, "res.deal")
	v := s.get(brcSales, "/api/brant/v1/stl/credit_reservations/res.deal")
	s.want("credit_reserved", fmt.Sprint(v["status"], ": credit ", v["portion_minor"], ", secured by documents ", v["secured_minor"]),
		"reserved: credit "+credit+", secured by documents "+secured)
	s.activate(d)
	return s, d
}

// packed takes the activated deal d to shipment.deal, prepared and packed 10 PCS to a carton, with P1 paid.
func (s *s5sc) packed(d *s5scDeal) {
	s.t.Helper()
	s.draft(d, nil)
	s.dispatch("after the activation of " + d.order())
	s.fundOf("fund.p1", "USD", s.bank, "300.00", "MT103-P1")
	s.applyOn("app.p1", "fund.p1", s5scStage(d.order(), "P1"), "300.00", nil)
	s.commit(d, "purchase."+d.id)
	s.inspect(d, nil)
	all := [][2]string{{"L1", "100"}}
	s.deliver(d, "delivery."+d.id, all, all)
	s.phase, s.shipmentID = "shipment", "shipment."+d.id
	if status, out := s.prepareOn(d, s.shipmentID, all); status != http.StatusOK {
		s.t.Fatalf("prepare %d %v", status, out)
	}
	carton := map[string]any{"cartons": 10, "contents": []any{map[string]any{"line_id": "S1", "quantity_per_carton": "10"}}}
	pack := func(command string, version int) map[string]any {
		return s.cmd(brcMerchandiser, "ful", fulapi.Contract, command, map[string]any{"shipment_id": s.shipmentID, "expected_version": version,
			"packages": []any{carton}, "evidence_ids": []string{"receipt." + d.delivery}})
	}
	pack(fulapi.CommandPlanPacking, 1)
	carton["carton_from"], carton["gross_weight_kg"], carton["net_weight_kg"], carton["volume_cbm"] = 1, "6.5", "6", "0.05"
	s.shipmentVersion = brcNum(pack(fulapi.CommandRecordPacking, 2)["row_version"])
}

// sailed has the merchandiser confirm the shipment and doc.1 issue its commercial invoice, packing list and bill of lading,
// on board today. It returns the document set's version.
func (s *s5sc) sailed(d *s5scDeal) int64 {
	s.t.Helper()
	s.phase = "shipment confirmed, documents issued"
	s.cmd(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandConfirmShipment, map[string]any{"shipment_id": s.shipmentID,
		"expected_version": s.shipmentVersion, "evidence_ids": []string{"receipt." + d.delivery}})
	consignee := map[string]any{"name": "customer.1", "address": "合成收货地址\n汉堡港"}
	printed := map[string]any{"consignee": consignee, "marks": "C/NO. 1-10", "port_of_loading": "CNNGB", "port_of_discharge": "DEHAM",
		"descriptions": []any{map[string]any{"sku_id": "ST01.red.S", "language": fulapi.LanguageEn, "text": "Cotton knitted T-shirt"}}}
	s.prepareDocument(0, fulapi.DocumentCommercialInvoice, map[string]any{"templates": []any{s.ciEn}, "sequence_ref": s.ciSeq,
		"seller_ref": s.company, "particulars": printed})
	s.prepareDocument(1, fulapi.DocumentPackingList, map[string]any{"templates": []any{s.plEn}, "sequence_ref": s.plSeq,
		"seller_ref": s.company, "particulars": printed})
	s.source(brcDocumentation, "bl.release", "合成正本提单交接记录：三份正本提单随单据交银行。")
	return s.lading(2, "SYN-BL-1")
}

// lading has doc.1 record bill of lading number, on board today, in the document set at version expected, and issue the set's
// drafts. It returns the set's version.
func (s *s5sc) lading(expected int64, number string) int64 {
	s.t.Helper()
	s.fileOf(brcDocumentation, number+".scan", "bl.txt", "合成提单扫描件 "+number+"：CNNGB→DEHAM，10 CTNS，65 KGS，0.5 CBM。")
	r := s.prepareDocument(expected, fulapi.DocumentBillOfLading, map[string]any{"bill_of_lading": map[string]any{"number": number, "file_id": number + ".scan",
		"vessel": "SYNTHETIC STAR", "voyage": "026E", "port_of_loading": "CNNGB", "port_of_discharge": "DEHAM", "shipped_on_board": today(),
		"consignee": map[string]any{"name": "customer.1", "address": "合成收货地址\n汉堡港"}, "marks": "C/NO. 1-10", "packages": 10, "gross_weight_kg": "65",
		"volume_cbm": "0.5", "container_numbers": []string{"SYNU1234565"}}})
	r = s.cmd(brcDocumentation, "ful", fulapi.Contract, fulapi.CommandIssueShipmentDocuments, map[string]any{"document_set_id": s.documentSet,
		"expected_version": r["row_version"]})
	return brcNum(r["row_version"])
}

// judged has doc.1 evaluate the shipment's release for scope and writes what it says of the payment.
func (s *s5sc) judged(scope string) string {
	s.t.Helper()
	r, e := s.evaluate(scope)
	p := brcMap(brcDig(e, "bindings", "payment_condition"))
	out := fmt.Sprintf("%v: applied %v and secured %v of %v", r["status"], p["applied_minor"], p["secured_minor"], p["required_minor"])
	if p["reason"] != nil {
		out += fmt.Sprintf(", %v, %v short", p["reason"], p["shortfall_minor"])
	}
	for _, m := range []string{"letter_of_credit_ids", "presentation_ids"} {
		if p[m] != nil {
			out += fmt.Sprint(" ", p[m])
		}
	}
	return out
}

// stl has actor run an STL command that must succeed.
func (s *s5sc) stl(actor, command string, args map[string]any) map[string]any {
	s.t.Helper()
	return s.cmd(actor, "stl", stlapi.Contract, command, args)
}

// presented are the documents of the shipment as doc.1 presents them, with version lading of its bill of lading: three originals
// of each.
func presented(lading int) []any {
	document := func(kind string, version int) any {
		return map[string]any{"kind": kind, "document_version": version, "originals": 3, "copies": 0}
	}
	return []any{document(fulapi.DocumentCommercialInvoice, 1), document(fulapi.DocumentPackingList, 1), document(fulapi.DocumentBillOfLading, lading)}
}

// originals records on the documents release that the original bill of lading went to the bank.
func (s *s5sc) originals() {
	s.t.Helper()
	r := s.cmd(brcDocumentation, "ful", fulapi.Contract, fulapi.CommandRecordDocumentRelease, s.releaseOf(fulapi.ReleaseOriginalBL))
	s.want("documents_release", r["status"], fulapi.ReleaseConsumed)
}

// releaseOf is document_release.record of the shipment by kind, at the version its documents release has.
func (s *s5sc) releaseOf(kind string) map[string]any {
	version := any(nil)
	for _, r := range brcList(s.get(brcDocumentation, "/api/brant/v1/ful/shipments/"+s.shipmentID+"/commercial_releases")["releases"]) {
		if brcDig(r, "scope") == fulapi.ScopeDocuments {
			version = brcDig(r, "row_version")
		}
	}
	return map[string]any{"shipment_id": s.shipmentID, "expected_version": version, "release_kind": kind, "evidence_ids": []string{"bl.release"}}
}

// settled confirms the sales statement, has received of the 700.00 the customer's bank paid arrive (the rest kept by the banks and
// recorded as a charge of the order), applies the 700.00 to P2 and takes the deal to its settled result, which it writes.
func (s *s5sc) settled(d *s5scDeal, received, kept string) string {
	s.t.Helper()
	s.phase = "the money, applied as it is today"
	s.settle("stmt.deal", s.shipmentID, 1)
	s.source(brcTreasury, "bank.p2", "合成银行入账通知：付款 700.00 USD，扣费 "+kept+" USD。")
	fund := map[string]any{"fund_record_id": "fund.p2", "kind": stlapi.FundReceipt, "counterparty_id": "customer.1", "currency": s.usd,
		"bank_account": s.bank, "received_amount": received, "value_date": now(), "bank_reference": "ADV-P2", "evidence_ids": []string{"bank.p2"}}
	if kept != "" {
		fund["remitted_amount"], fund["bank_charges"] = "700.00", kept
	}
	s.stl(brcTreasury, stlapi.CommandRecordFund, fund)
	if kept != "" {
		s.stl(brcCreditManager1, stlapi.CommandResolveDifference, map[string]any{"fund_record_id": "fund.p2", "expected_version": 1, "resolution": "bank_charge",
			"amount": kept, "evidence_ids": []string{"bank.p2"}, "reason": "议付行与开证行扣费，由我方承担（合成）"})
		fees := s.config("fee_category", "bank", map[string]any{"name": "银行费用", "category": "bank", "side": polapi.FeeSidePurchaseCost,
			"inclusion": polapi.InclusionSeparate, "allocation_basis": polapi.AllocationValue, "policy_basis": "synthetic"})
		order := map[string]any{"kind": "order", "order_id": d.order()}
		s.stl(brcCreditOfficer, stlapi.CommandRecordCharge, map[string]any{"charge_id": "charge.bank", "expected_version": 0, "status": "pending",
			"source": map[string]any{"kind": "internal", "reference": "ADV-P2"}, "beneficiaries": []any{order}, "fee_category": fees, "currency": s.usd,
			"conversion": map[string]any{"kind": "same_currency"}, "cost_component": "other", "amount": kept, "occurred_on": today(), "analysis_on": today(),
			"basis": "入账通知所列银行扣费", "evidence_ids": []string{"bank.p2"}})
		s.stl(brcTreasury, stlapi.CommandConfirmCharge, map[string]any{"charge_id": "charge.bank", "expected_version": 1, "evidence_ids": []string{"bank.p2"}})
		s.stl(brcCreditOfficer, stlapi.CommandAllocateCharge, map[string]any{"charge_id": "charge.bank", "expected_version": 2, "basis": "amount",
			"data_basis": "单一受益订单，全额", "lines": []any{map[string]any{"line_id": "A1", "target": order, "weight": "1"}}})
	}
	s.applyOn("app.p2", "fund.p2", s5scInstallment("stmt.deal", "P2"), "700.00", nil)
	got, _ := s.receivable("stmt.deal")
	s.want("receivable", got, "100000 applied 100000 open 0")
	s.payPurchase(d, "USD", s.bank, "400.00")
	s.freightOf(d, "USD", "50.00")
	s.closeDeal(d, "receipt."+d.delivery)
	s.dispatch("after the close of " + d.order())
	v := s.settleResult(d)
	c := brcMap(brcDig(v, "live", "confirmed"))
	return fmt.Sprint(v["status"], ": net sales ", c["net_sales_minor"], ", cost ", brcDig(c, "batches", 0, "cost_of_sales_minor"), ", charges ",
		c["direct_charges_minor"], ", result ", c["result_minor"])
}

// The life of a letter of credit over a real order. The order takes no credit for P2, which the documents secure, and its shipment
// is blocked while no letter of credit covers P2. The customer's letter of credit is recorded and reviewed: it is 10.00 short,
// its shipment and expiry are too early, it names another port and asks for an insurance document under CFR, and doc.2 misses
// the sales contract in its goods. One amendment settles what data show; who recorded it holds no permission to accept, and
// credit.manager.1 accepts, waiving what doc.2 found. The shipment is then released on the 700.00 that stand. Once it sailed, its
// documents are blocked until they are presented under the letter of credit; a presentation an original short stays with us and is
// cancelled. The bank names a discrepancy after the release was granted: the recording of the document release is refused all the
// same, the next evaluation is blocked and no exception covers it (信用证不符点阻断自动放单), until the applicant accepts it. A telex
// release is refused before the payment, the original bills of lading go to the bank unpaid. The bank honours and 14.00 less than
// drawn arrive: the receipt, the bank's charge and the application are recorded as for a remittance, and the result is exact:
// 1,000.00 − 400.00 − 50.00 − 14.00 = 536.00. Every answer read on the way is what the contract says of it.
func TestAnOrderPaidByLetterOfCreditOverHTTP(t *testing.T) {
	s, d := newPaperDeal(t, s5scMeta{ID: "S8-01-LC", Title: "信用证: review, amendment, acceptance, shipment, presentation, discrepancy, payment, result 536.00",
		Design:    []string{"S8-01", "STL-AGG-LetterOfCredit", "STL-AGG-Presentation", "STL-INV-019", "STL-INV-020", "STL-INV-021", "STL-INV-022", "FUL-INV-002", "D-5"},
		RestsOn:   []string{"S5 D2b"},
		UnitTests: []string{"TestALetterOfCreditIsReviewedAmendedAndAccepted", "TestTheShipmentOfAnOrderPaidByLetterOfCreditIsBlockedUntilItIsCovered"},
		Humans:    map[string]string{"doc.2": "documentation"},
		Omitted:   []string{"the banks: their messages are synthetic and nobody at a bank or with knowledge of UCP 600 has checked the rules"}},
		"30% on order confirmation, 70% by letter of credit at sight",
		map[string]any{"days": 0, "release_control": "documents", "instrument": stlapi.InstrumentLetterOfCredit}, "0", "70000")
	s.packed(d)
	const api, letters, presentations = "/api/brant/v1", "/api/brant/v1/stl/letters_of_credit", "/api/brant/v1/stl/presentations"
	p := newSchemaProbe(t, s.client(brcTreasury))
	read := func(route, id string) map[string]any { return p.get(route, strings.Replace(route, "{id}", id, 1)) }
	const snapshot = api + "/trd/orders/{id}/snapshot"
	s.want("order_snapshot_stage", brcDig(newSchemaProbe(t, s.client(brcSales)).get(snapshot, strings.Replace(snapshot, "{id}", d.order(), 1)), "stages", 1, "instrument"),
		stlapi.InstrumentLetterOfCredit)
	stage := brcDig(read(api+"/stl/order_accounts/{id}", d.order()), "stages", 1)
	s.want("order_account_stage", fmt.Sprint(brcDig(stage, "stage_id"), " ", brcDig(stage, "amount_minor"), " ", brcDig(stage, "instrument"), " ",
		brcDig(stage, "release_control")), "P2 70000 letter_of_credit documents")
	s.want("shipment_without", s.judged(fulapi.ScopeShipment), "blocked: applied 30000 and secured 0 of 100000, letter_of_credit_missing, 70000 short")

	s.phase = "the letter of credit"
	latest, expires := max("2027-02-10", day(10)), max("2027-03-10", day(38))
	bank := func(name, bic string) map[string]any { return map[string]any{"name": name, "bic": bic} }
	required := func(kind string, originals int, wording ...string) map[string]any {
		m := map[string]any{"kind": kind, "originals": originals, "copies": 0}
		if len(wording) > 0 {
			m["wording"] = wording[0]
		}
		return m
	}
	covers := func(minor string) []any { return []any{map[string]any{"order_id": d.order(), "amount_minor": minor}} }
	documents := []any{required("commercial_invoice", 3, "SIGNED"), required("packing_list", 1), required("bill_of_lading", 3, "FULL SET CLEAN ON BOARD"),
		required("inspection_certificate", 1)}
	terms := map[string]any{"number": "LC-2026-7788", "form": "irrevocable", "issuing_bank": bank("Synthetic Issuing Bank AG", "SYNTDEFFXXX"),
		"advising_bank": bank("Synthetic Advising Bank", "SYNTCNBJ"), "applicant_id": "customer.1", "currency": "USD", "amount_minor": "69000",
		"tolerance_plus_percent": 0, "tolerance_minus_percent": 0, "available_by": "sight_payment", "issued_on": "2026-12-01", "latest_shipment_on": "2027-01-20",
		"expires_on": "2027-01-25", "expiry_place": "NINGBO, CHINA", "partial_shipments": "prohibited", "transhipment": "allowed",
		"port_of_loading": "CNNGB", "port_of_discharge": "NLRTM", "incoterm": "CFR", "goods_description": "100 PCS COTTON KNITTED T-SHIRTS",
		"documents": append(slices.Clone(documents), required("insurance_policy", 1)), "additional_conditions": []string{"ALL DOCUMENTS TO SHOW THE CREDIT NUMBER"},
		"orders": covers("69000")}
	letter := func(version int, more map[string]any) map[string]any {
		more["letter_of_credit_id"], more["expected_version"] = "lc.1", version
		return more
	}
	s.source(brcDocumentation, "mt700", "合成 MT700：LC-2026-7788，USD 690.00。")
	s.stl(brcDocumentation, stlapi.CommandRecordLetterOfCredit, letter(0, map[string]any{"received_on": today(), "terms": terms, "evidence_ids": []string{"mt700"}}))
	s.want("shipment_before_acceptance", s.judged(fulapi.ScopeShipment),
		"blocked: applied 30000 and secured 0 of 100000, letter_of_credit_not_accepted, 70000 short [lc.1]")
	s.stl("doc.2", stlapi.CommandReviewLetterOfCredit, letter(1, map[string]any{"findings": []any{map[string]any{"order_id": d.order(), "severity": "must_amend",
		"text": "货物描述未引用销售合同号"}}}))
	// open are the findings that stand open: their codes with both values, and their numbers.
	open := func() (string, []any) {
		var texts []string
		var numbers []any
		for _, f := range brcList(read(letters+"/{id}", "lc.1")["findings"]) {
			if brcDig(f, "status") == "open" {
				texts = append(texts, fmt.Sprint(brcDig(f, "code"), " ", brcDig(f, "severity"), " ", brcDig(f, "stated"), "/", brcDig(f, "expected")))
				numbers = append(numbers, brcDig(f, "finding"))
			}
		}
		slices.Sort(texts)
		return strings.Join(texts, "; "), numbers
	}
	texts, numbers := open()
	s.want("findings", texts, "amount_short must_amend 690.00 USD/700.00 USD; expiry must_amend 2027-01-25/2027-01-31; insurance_document must_amend insurance_policy/CFR; "+
		"latest_shipment must_amend 2027-01-20/2027-01-31; other must_amend <nil>/<nil>; port_of_discharge must_amend NLRTM/DEHAM; presentation_days note 5/21")
	s.refused(brcCreditManager1, "stl", stlapi.Contract, stlapi.CommandAcceptLetterOfCredit, letter(2, map[string]any{}), http.StatusConflict, stlapi.CodeLetterFindingsOpen)
	s.stl(brcDocumentation, stlapi.CommandRequestLetterAmendment, letter(2, map[string]any{"findings": numbers,
		"text": "PLEASE AMEND: AMOUNT USD 700.00; LATEST SHIPMENT " + latest + "; EXPIRY " + expires + "; PORT OF DISCHARGE HAMBURG; DELETE INSURANCE POLICY"}))
	s.want("amendment_requested", read(letters+"/{id}", "lc.1")["amendment"], "requested")
	terms["amount_minor"], terms["latest_shipment_on"], terms["expires_on"], terms["port_of_discharge"] = "70000", latest, expires, "DEHAM"
	terms["documents"], terms["orders"] = documents, covers("70000")
	s.source(brcDocumentation, "mt707", "合成 MT707：LC-2026-7788 第 1 次修改。")
	s.stl(brcDocumentation, stlapi.CommandRecordLetterAmendment, letter(3, map[string]any{"amendment_no": 1, "received_on": today(), "terms": terms,
		"evidence_ids": []string{"mt707"}}))
	s.stl("doc.2", stlapi.CommandReviewLetterOfCredit, letter(4, map[string]any{}))
	texts, numbers = open()
	s.want("findings_after_the_amendment", texts, "other must_amend <nil>/<nil>")
	accept := letter(5, map[string]any{"waivers": []any{map[string]any{"finding": numbers[0], "reason": "客户确认：货描按合同执行，不影响交单"}}})
	s.refused(brcDocumentation, "stl", stlapi.Contract, stlapi.CommandAcceptLetterOfCredit, accept, http.StatusForbidden, kernel.CodePermissionDenied)
	s.want("accepted", s.stl(brcCreditManager1, stlapi.CommandAcceptLetterOfCredit, accept)["status"], stlapi.LetterAccepted)
	s.want("shipment_under_it", s.judged(fulapi.ScopeShipment), "granted: applied 30000 and secured 70000 of 100000 [lc.1]")
	read(api+"/stl/order_accounts/{id}", d.order())
	s.sailed(d)

	s.phase = "the presentation"
	s.want("documents_without", s.judged(fulapi.ScopeDocuments), "blocked: applied 30000 and secured 0 of 100000, presentation_missing, 70000 short")
	s.source(brcDocumentation, "inspection", "合成检验证书正本。")
	prepare := func(id string, invoices int) string {
		papers := append(presented(1), map[string]any{"kind": "inspection_certificate", "source_id": "inspection", "originals": 1, "copies": 0})
		brcMap(papers[0])["originals"] = invoices
		r := s.stl(brcDocumentation, stlapi.CommandPreparePresentation, map[string]any{"presentation_id": id, "under": map[string]any{"letter_of_credit_id": "lc.1"},
			"shipment_id": s.shipmentID, "documents": papers, "amount_minor": "70000"})
		v := read(presentations+"/{id}", id)
		var checks []string
		for _, c := range brcList(v["checks"]) {
			checks = append(checks, brcStr(brcDig(c, "code")))
		}
		return fmt.Sprint(r["status"], ", 21 days ", v["last_day"] == day(21), ", open ", v["open_discrepancies"], " ", brcDig(v, "discrepancies", 0, "code"), ", for a person ", checks)
	}
	s.want("an_original_short", prepare("pres.0", 2), "prepared, 21 days true, open 1 originals_short, for a person [document_wording document_wording goods condition]")
	s.source(brcDocumentation, "schedule", "合成交单面函：议付行收单，编号 NEGO-1。")
	presenting := func(id string) map[string]any {
		return map[string]any{"presentation_id": id, "expected_version": 1, "presented_on": today(), "bank_reference": "NEGO-1", "evidence_ids": []string{"schedule"}}
	}
	s.refused(brcDocumentation, "stl", stlapi.Contract, stlapi.CommandPresent, presenting("pres.0"), http.StatusConflict, stlapi.CodeDiscrepancyOpen)
	s.stl(brcDocumentation, stlapi.CommandCancelPresentation, map[string]any{"presentation_id": "pres.0", "expected_version": 1, "reason": "发票少一份正本，补齐后重新交单"})
	read(presentations+"/{id}", "pres.0")
	s.want("prepared", prepare("pres.1", 3), "prepared, 21 days true, open 0 <nil>, for a person [document_wording document_wording goods condition]")
	s.want("documents_prepared", s.judged(fulapi.ScopeDocuments), "granted: applied 30000 and secured 70000 of 100000 [lc.1] [pres.1]")
	s.stl(brcDocumentation, stlapi.CommandPresent, presenting("pres.1"))
	s.source(brcTreasury, "mt734", "合成 MT734：B/L DOES NOT SHOW FREIGHT PREPAID。")
	s.stl(brcTreasury, stlapi.CommandRecordResponse, map[string]any{"presentation_id": "pres.1", "expected_version": 2, "received_on": today(), "outcome": "discrepant",
		"discrepancies": []string{"B/L DOES NOT SHOW FREIGHT PREPAID"}, "evidence_ids": []string{"mt734"}})
	s.refused(brcDocumentation, "ful", fulapi.Contract, fulapi.CommandRecordDocumentRelease, s.releaseOf(fulapi.ReleaseOriginalBL), http.StatusConflict,
		fulapi.CodeCommercialReleaseBlocked)
	s.want("documents_with_a_discrepancy", s.judged(fulapi.ScopeDocuments),
		"blocked: applied 30000 and secured 0 of 100000, discrepancy_open, 70000 short [lc.1] [pres.1]")
	// The queue of open discrepancies holds this presentation and not pres.0, which was cancelled with one.
	var disputed []string
	for _, x := range brcList(p.get(presentations, presentations+"?discrepancy=open")["presentations"]) {
		disputed = append(disputed, brcStr(brcDig(x, "presentation_id")))
	}
	s.want("listed_with_a_discrepancy", disputed, "[pres.1]")
	s.refused(brcCreditManager1, "ful", fulapi.Contract, fulapi.CommandGrantReleaseException, map[string]any{"shipment_id": s.shipmentID,
		"scope": fulapi.ScopeDocuments, "expected_version": s.releaseOf("")["expected_version"], "stage_id": "P2", "currency": "USD", "shortfall_minor": "70000",
		"valid_until": kernel.FormatTimestamp(time.Now().Add(24 * time.Hour)), "reason": "放单例外（合成）", "evidence_ids": []string{"mt734"},
		"credit_policy": s.creditPolicy}, http.StatusConflict, fulapi.CodeCommercialReleaseBlocked)
	s.source(brcCreditManager1, "waiver", "合成客户书面确认：接受提单未注明 FREIGHT PREPAID。")
	s.stl(brcCreditManager1, stlapi.CommandResolveDiscrepancy, map[string]any{"presentation_id": "pres.1", "expected_version": 3, "discrepancy": 1,
		"resolution": "accepted_by_applicant", "reason": "申请人接受不符点，开证行同意付款", "evidence_ids": []string{"waiver"}})
	s.want("documents_after_the_waiver", s.judged(fulapi.ScopeDocuments), "granted: applied 30000 and secured 70000 of 100000 [lc.1] [pres.1]")
	s.refused(brcDocumentation, "ful", fulapi.Contract, fulapi.CommandRecordDocumentRelease, s.releaseOf(fulapi.ReleaseTelexRelease), http.StatusConflict,
		fulapi.CodeCommercialReleaseBlocked)
	s.originals()
	s.source(brcTreasury, "mt754", "合成 MT754：议付行已付款。")
	s.want("honoured", s.stl(brcTreasury, stlapi.CommandRecordUndertaking, map[string]any{"presentation_id": "pres.1", "expected_version": 4, "outcome": "honoured",
		"answered_on": today(), "evidence_ids": []string{"mt754"}})["status"], stlapi.PresentationHonoured)

	s.want("order_result", s.settled(d, "686.00", "14.00"), "settled: net sales 100000, cost 40000, charges 6400, result 53600")
	s.want("closed", s.stl(brcCreditManager1, stlapi.CommandCloseLetterOfCredit, letter(6, map[string]any{"outcome": "used_up", "reason": "全额支用"}))["status"],
		stlapi.LetterClosed)
	position := read(api+"/stl/orders/{id}/settlement", d.order())
	var named []string
	for _, x := range brcList(position["presentations"]) {
		named = append(named, fmt.Sprint(brcDig(x, "presentation_id"), " ", brcDig(x, "status"), " ", brcDig(x, "amount_minor")))
	}
	slices.Sort(named)
	s.want("settlement_names", fmt.Sprint(brcDig(position, "letters_of_credit", 0, "letter_of_credit_id"), " drawn ", brcDig(position, "letters_of_credit", 0, "drawn_minor"),
		"; ", strings.Join(named, "; ")), "lc.1 drawn 70000; pres.0 cancelled 70000; pres.1 honoured 70000")
	stage = brcDig(read(presentations+"/{id}", "pres.1"), "stages", 0)
	s.want("presentation_paid", fmt.Sprint(brcDig(stage, "stage_id"), " applied ", brcDig(stage, "applied_minor"), " open ", brcDig(stage, "open_minor")),
		"P2 applied 70000 open 0")
	entries := func(route, query, member string) int { return len(brcList(p.get(route, route+query)[member])) }
	s.want("listed", fmt.Sprint(entries(letters, "?status=closed&order_id="+d.order(), "letters_of_credit"), entries(letters, "?expires_before="+expires, "letters_of_credit"),
		entries(presentations, "?letter_of_credit_id=lc.1&status=honoured", "presentations"), entries(presentations, "?discrepancy=open", "presentations")), "1 0 1 0")
	events := map[string]int{}
	for _, e := range s.delivered {
		events[string(e.Type)]++
	}
	s.want("events", fmt.Sprint(events[stlapi.EventLetterOfCreditAccepted], events[stlapi.EventPresentationPrepared], events[stlapi.EventPresentationCancelled],
		events[stlapi.EventUndertakingRecorded]), "1 2 1 1")

	// What the two reads name and this order does not reach: usance, a refusal, a correction, a letter of credit cancelled, a collection.
	readsAnswerBut(t, p, map[string][]string{letters + "/{id}": {letters + "/lc.1"}, presentations + "/{id}": {presentations + "/pres.1"}}, map[string][]string{
		letters + "/{id}":       {"close_evidence_ids", "presentations[].matures_on", "revisions[].decision_reason", "revisions[].terms.tenor_from"},
		presentations + "/{id}": {"collection*", "discrepancies[].corrected_on", "matures_on", "undertaking.matures_on", "undertaking.reason"}})
	releases := api + "/ful/shipments/{id}/commercial_releases"
	read(releases, s.shipmentID)
	const seen, letterOf, presentationOf = "releases[].evaluations[].bindings.payment_condition.", "letters_of_credit[].", "presentations[]."
	for route, members := range map[string][]string{api + "/stl/order_accounts/{id}": {"stages[].instrument", "conditions[].secured_minor", "conditions[].letter_of_credit_ids"},
		api + "/stl/orders/{id}/settlement": {"stages[].instrument", letterOf + "covered_minor", letterOf + "drawn_minor", letterOf + "status",
			presentationOf + "last_day", presentationOf + "presented_on", presentationOf + "status"},
		releases: {seen + "secured_minor", seen + "letter_of_credit_ids", seen + "presentation_ids"}} {
		for _, m := range members {
			if !p.met[route][m] {
				t.Errorf("GET %s: no answer held %s", route, m)
			}
		}
	}
}

// A collection (托收) over a real order each: documents against payment (D/P) and against acceptance (D/A). D/P is secured by the
// documents: the order takes no credit, its shipment waits for P1 only, and its documents go to the bank unpaid once they are
// prepared for the collection; when the carrier issues the bill of lading again after that, the new one stays with us until it is
// presented. D/A is open account: the order takes credit for the 700.00, its documents are released as for a
// remittance, and the customer's acceptance states when the draft falls due. Both are paid by a fund record applied to the
// receivable and close with the same result, 1,000.00 − 400.00 − 50.00 = 550.00.
func TestCollectionsOverHTTP(t *testing.T) {
	collection := func(instrument string, days int) map[string]any {
		c := map[string]any{"instrument": instrument, "remitting_bank": map[string]any{"name": "Synthetic Remitting Bank", "bic": "SYNTCNBJ"},
			"collecting_bank": map[string]any{"name": "Synthetic Collecting Bank", "bic": "SYNTDEHH"}, "tenor_days": days}
		if days > 0 {
			c["tenor_from"] = "sight"
		}
		return map[string]any{"collection": c}
	}
	meta := func(id, title string) s5scMeta {
		return s5scMeta{ID: id, Title: title, Design: []string{"S8-01", "STL-AGG-Presentation", "STL-INV-021", "STL-INV-022", "FUL-INV-002", "D-5"},
			RestsOn: []string{"S5 D2b"}, UnitTests: []string{"TestCollectionsArePresentedAndPaid"},
			Omitted: []string{"the banks: their messages are synthetic and nobody at a bank or with knowledge of URC 522 has checked the rules"}}
	}
	prepared := func(s *s5sc, id string, under map[string]any, lading int) {
		s.stl(brcDocumentation, stlapi.CommandPreparePresentation, map[string]any{"presentation_id": id, "under": under, "shipment_id": s.shipmentID,
			"documents": presented(lading), "amount_minor": "70000"})
	}
	// collected prepares the presentation of the shipment's documents, has them taken by our bank and records the answer.
	collected := func(s *s5sc, under, answer map[string]any, lading int) {
		s.phase = "the collection"
		prepared(s, "pres.1", under, lading)
		if under["collection"].(map[string]any)["instrument"] == stlapi.InstrumentDocumentsAgainstPayment {
			s.want("documents_prepared", s.judged(fulapi.ScopeDocuments), "granted: applied 30000 and secured 70000 of 100000 [pres.1]")
		}
		s.originals()
		s.source(brcDocumentation, "schedule", "合成托收委托书回执：托收行收单 COLL-1。")
		s.stl(brcDocumentation, stlapi.CommandPresent, map[string]any{"presentation_id": "pres.1", "expected_version": 1, "presented_on": today(),
			"bank_reference": "COLL-1", "evidence_ids": []string{"schedule"}})
		s.source(brcTreasury, "advice", "合成代收行通知。")
		answer["presentation_id"], answer["expected_version"], answer["answered_on"], answer["evidence_ids"] = "pres.1", 2, today(), []string{"advice"}
		s.want("answered", s.stl(brcTreasury, stlapi.CommandRecordUndertaking, answer)["status"], brcStr(answer["outcome"]))
	}
	t.Run("documents against payment", func(t *testing.T) {
		s, d := newPaperDeal(t, meta("S8-01-DP", "付款交单 D/P: documents to the bank unpaid, result 550.00"), "30% on order confirmation, 70% D/P at sight",
			map[string]any{"days": 0, "release_control": "documents", "instrument": stlapi.InstrumentDocumentsAgainstPayment}, "0", "70000")
		s.packed(d)
		s.want("shipment", s.judged(fulapi.ScopeShipment), "granted: applied 30000 and secured <nil> of 30000")
		set := s.sailed(d)
		s.want("documents_without", s.judged(fulapi.ScopeDocuments), "blocked: applied 30000 and secured 0 of 100000, presentation_missing, 70000 short")
		under := collection(stlapi.InstrumentDocumentsAgainstPayment, 0)
		prepared(s, "pres.0", under, 1)
		s.want("documents_with_the_first_bill_of_lading", s.judged(fulapi.ScopeDocuments), "granted: applied 30000 and secured 70000 of 100000 [pres.0]")
		s.lading(set, "SYN-BL-2")
		s.refused(brcDocumentation, "ful", fulapi.Contract, fulapi.CommandRecordDocumentRelease, s.releaseOf(fulapi.ReleaseOriginalBL), http.StatusConflict,
			fulapi.CodeCommercialReleaseBlocked)
		s.stl(brcDocumentation, stlapi.CommandCancelPresentation, map[string]any{"presentation_id": "pres.0", "expected_version": 1, "reason": "船公司换发提单，重新制单"})
		collected(s, under, map[string]any{"outcome": "honoured"}, 2)
		s.want("order_result", s.settled(d, "700.00", ""), "settled: net sales 100000, cost 40000, charges 5000, result 55000")
	})
	t.Run("documents against acceptance", func(t *testing.T) {
		s, d := newPaperDeal(t, meta("S8-01-DA", "承兑交单 D/A: credit reserved, documents against acceptance, result 550.00"),
			"30% on order confirmation, 70% D/A 60 days sight", map[string]any{"days": 60, "instrument": stlapi.InstrumentDocumentsAgainstAcceptance},
			"70000", "0")
		s.packed(d)
		s.want("shipment", s.judged(fulapi.ScopeShipment), "granted: applied 30000 and secured <nil> of 30000")
		s.sailed(d)
		s.want("documents", s.judged(fulapi.ScopeDocuments), "granted: applied 30000 and secured <nil> of 30000")
		collected(s, collection(stlapi.InstrumentDocumentsAgainstAcceptance, 60), map[string]any{"outcome": "accepted", "matures_on": day(60)}, 1)
		v := newSchemaProbe(t, s.client(brcTreasury)).get("/api/brant/v1/stl/presentations/{id}", "/api/brant/v1/stl/presentations/pres.1")
		s.want("draft", fmt.Sprint(brcDig(v, "collection", "tenor_days"), " days ", brcDig(v, "collection", "tenor_from"), ", due ", v["matures_on"] == day(60)),
			"60 days sight, due true")
		s.want("order_result", s.settled(d, "700.00", ""), "settled: net sales 100000, cost 40000, charges 5000, result 55000")
	})
}
