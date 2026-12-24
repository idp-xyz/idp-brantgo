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
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	crmapi "go.idp.xyz/idp-brant/internal/contexts/crm/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// WBS S7-03, unit C (apparel plugin design chapter 9): industry.apparel as one product, from a style
// to a shipped and settled order, on PostgreSQL 16 through the composed process and over the HTTP
// API, every command by the human the step names with its own OIDC access token.
//
// The chain is BRC-001's (TestBRC001OrderToSettlementOverHTTP: ES-01 and the S5 acceptance chain D1,
// the four lines ST01 red/blue × S/M of 24 + 36 + 12 + 48 = 120 PCS at 8.00 USD, 960.00) as an
// apparel document, with what the plugin adds:
//
//   - EXT: admin enables industry.apparel for the company (design 7.1).
//   - INQ: rfq.1 is an apparel inquiry (design 5.1).
//   - CAT: sales drafts style ST01 with the four cells red/blue × S/M of the RFQ's SKUs, fabric width,
//     weight and shrinkage measured on the technical pack, dye lots same_lot_per_color, colour
//     fastness grade 4 or better; merchandiser confirms it (design 3.1). qc approves the pp_sample of each SKU's specification revision
//     (design 3.2; the default company policy requires it of every line, APP-D01); before that the
//     quote does not freeze (SAMPLE_APPROVAL_REQUIRED).
//   - CST: buyer drafts the cost BOM of the style — shell fabric by size (S 1.10 M, M 1.20 M a piece:
//     36 × 1.10 + 84 × 1.20 = 140.4 M), a label a piece, a dye lot minimum of 60 M a colour — and
//     cost.checker verifies it (design 4.1). Both cost scenarios cite it and state the sourcing mode;
//     cost.estimate.v1 reads the sizes from the style matrix (design 4.2).
//   - TRD: quote.1 is an apparel quote; quote.validate.v1 runs at freeze and at activation and its
//     findings are stored with the plugin's ID, version, contract version and manifest hash and the
//     sealed cost basis (design 5.2, 7.1).
//   - QLT: qc records each line's inspection with apparel checks (dye lot, colour fastness, measured
//     shrinkage, measurement tolerance) against the style cell; a release on an inspection without
//     them is refused, and so are the release of a size whose dye lot differs from its colour's other
//     size and that of a lot below the style's colour fastness (design 5.4, APP-D02, NB-09).
//   - FUL: merchandiser packs the shipment by size ratio — 12 cartons of 3 S and 7 M, 60 × 40 × 30 cm,
//     in a 40HQ of the company's container specification; a carton that breaks the ratio and a
//     volume with a slipped decimal point are PACKING_RATIO_MISMATCH (design 5.4).
//
// Everything else — customer, supply, acceptance, order, trade compliance, credit, purchase
// commitment, supplier delivery, commercial release, documents, export lot, declaration, statements,
// funds, invoice, tax case, bundle, close and the order result — is the BRC-001 chain's own step,
// unchanged, now on apparel documents.
//
// Both sourcing modes (owner decision 2026-11-26) run the same chain:
//
//	full_package   supplier.A delivers the garment at 5.00 USD: 120 × 5.00 + 60.00 freight = 660.00,
//	               the design's figure; the cost BOM informs (usage 140.4 M, both colours above the
//	               dye lot minimum) and costs nothing. Quote 960.00, profit 300.00 (31.25 %); purchase
//	               600.00; order result 300.00.
//	cut_make_trim  supplier.A sews for a fee of 3.00 USD (supplier.B 3.30) and the company supplies
//	               the materials of the BOM, priced by the mill's verified offer: 140.4 M of fabric at
//	               1.50 = 210.60 and 120 labels at 0.10 = 12.00. Cost 120 × 3.00 + 60.00 + 222.60 =
//	               642.60 (scenario B 678.60); quote 960.00, profit 317.40 (33.06 %); purchase 360.00.
//	               The garments are made under MFG subcontracts of the purchase commitment and
//	               inspected and released as subcontract operations (design 5.4; gap 1 of the
//	               reviews). The mill's bill of 222.60 is a direct charge of the order, so the order
//	               result is 960.00 − 360.00 − 60.00 − 222.60 = 317.40, the quote's profit.
//
// What is HTTP and what is not is as in the BRC-001 chains: every business command and read is an
// HTTP request with the acting human's token; tenant, grants, role templates, Inbox actors, tokens
// and the in-process event relay are fixtures.

// The apparel chain's objects and its humans besides BRC-001's.
const (
	apparelStyle = "item.st01"
	apparelBOM   = "bom.st01"

	brcFactoryAdmin = "mfg.admin" // 管理员 (administrator): switches manufacturing on (cut_make_trim)
	brcFactoryBuyer = "mfg.buyer" // 采购 (purchaser): issues the subcontract orders (cut_make_trim)
	brcCRMSales     = "sales.crm" // 销售 with CRM's permissions: opens an opportunity where CRM is composed
)

// apparelCells are the cells of style ST01 by RFQ line: colour, size and the dye lot the goods of
// the colour come from.
var apparelCells = map[string]struct{ color, size, lot string }{
	"L1": {"red", "S", "LOT-R01"}, "L2": {"red", "M", "LOT-R01"}, "L3": {"blue", "S", "LOT-B01"}, "L4": {"blue", "M", "LOT-B01"},
}

// apparelChain drives the chain: the S5 chain's driver in a sourcing mode.
type apparelChain struct {
	*brcS5
	mode     string
	manifest plugin.PluginManifest
	bomHash  string // the content hash of bom.st01's verified revision
	// drain makes the chain the lifecycle half of APP-T09: the plugin enters draining_readonly once
	// the order is active and is disabled when the order is finished.
	drain bool
}

func newApparelChain(t *testing.T, mode string, opt bootstrap.PlatformConfig) *apparelChain {
	t.Helper()
	c := newBRC001S5With(t, opt)
	a := &apparelChain{brcS5: c, mode: mode}
	c.report = "BRANT_APPAREL_CHAIN_REPORT"
	c.record.Scenario = "APP-T01 (" + mode + ")"
	c.record.WBS = "S7-03 unit C (apparel plugin design chapter 9)"
	c.record.Parity = "BRC-001 as an apparel document; Python V0.50 has no apparel"
	c.record.Actors[brcFactoryAdmin], c.record.Actors[brcFactoryBuyer] = "管理员（制造开关）", "采购（委外单）"
	// Granted before the first command, like every other grant of the chain.
	c.w.assign(brcFactoryAdmin, "administrator")
	c.w.assign(brcFactoryBuyer, "purchaser")
	e2eSales(c.w, brcCRMSales)
	reg, ok := c.w.c.Plugins.Get(plugin.ApparelPluginID)
	if !ok {
		t.Fatal("industry.apparel is not registered")
	}
	a.manifest = reg.Manifest
	c.rfqExtra = map[string]any{"document_profile": "apparel"}
	c.beforeRfq = a.style
	c.scenarioExtra = map[string]any{"cost_bom_ref": map[string]any{"bom_id": apparelBOM, "revision": 1}, "sourcing_mode": mode}
	c.quoteExtra = map[string]any{"document_profile": "apparel"}
	c.cargo = brcCargo{packages: 12, grossKg: "36", cbm: "0.864", cartonNumbers: "1-12"}
	if mode == cstapi.SourcingCutMakeTrim {
		c.fig = brcFigures{priceA: "3.00", priceB: "3.30", costA: "64260", costB: "67860", profit: "31740", margin: "33.06", purchase: "36000",
			linePurchase: []string{"7200", "10800", "3600", "14400"}, inputTax: "46.80"}
		// The mill's bill is a second charge allocated to the order.
		c.moreOutcomes = map[string]int{"idp-brant.stl.charge_allocated.v1": 1}
	}
	return a
}

// APP-T01, full_package: the design's 960.00 / 660.00 / 300.00 USD, to the cent, from the style to
// the settled order result.
func TestApparelChainFullPackageOverHTTPAPPT01(t *testing.T) {
	a := newApparelChain(t, cstapi.SourcingFullPackage, bootstrap.PlatformConfig{})
	a.bridges("apparel.crm.bridge")
	a.run()
	// With CRM composed the opportunity command is served (APP-T02 shows the same request without it).
	if r := a.cmd(brcCRMSales, "crm", crmapi.Contract, crmapi.CommandAdvanceOpportunity, a.opportunity()); r["object_id"] != "opp.apparel" {
		t.Fatalf("opportunity.advance %v", r)
	}
}

// APP-T01, cut_make_trim: the fee and the company's materials, 960.00 / 642.60 / 317.40 USD, with
// the garments made and inspected under MFG subcontracts.
func TestApparelChainCutMakeTrimOverHTTPAPPT01(t *testing.T) {
	newApparelChain(t, cstapi.SourcingCutMakeTrim, bootstrap.PlatformConfig{}).run()
}

// APP-T02 (baseline 18.3 #2, BC-AT24; design 1.3): the same chain in a process composed without
// CRM. apparel.crm.bridge is not loaded, the plugin is enabled and requires nothing of CRM, and the
// chain completes with the same figures.
func TestApparelChainWithoutCRMAPPT02(t *testing.T) {
	a := newApparelChain(t, cstapi.SourcingFullPackage, bootstrap.PlatformConfig{DisableCRM: true})
	if a.w.c.CRM != nil {
		t.Fatal("CRM was composed")
	}
	a.bridges()
	for _, r := range a.manifest.Requires {
		if strings.Contains(strings.ToLower(fmt.Sprint(r)), "crm") {
			t.Fatalf("the manifest requires %v", r)
		}
	}
	a.run()
	// What shows CRM is off, not merely empty: the command that opens an opportunity — which the same
	// actor carries out in the process with CRM (TestApparelChainFullPackageOverHTTPAPPT01) — is of a
	// contract this process does not serve, no row was ever written to CRM's schema, and an inquiry
	// that cites an opportunity is refused as a dependency that is not composed, not as an unknown
	// reference.
	status, out := a.post(brcCRMSales, "crm", crmapi.Contract, crmapi.CommandAdvanceOpportunity, a.opportunity())
	if status != http.StatusBadRequest || out["code"] != "UNSUPPORTED_CONTRACT" || !httpHasPath(out, "/contract") {
		t.Fatalf("opportunity.advance in a process without CRM: %d %v", status, out)
	}
	if n := a.w.count("company.A", "brant_crm.opportunity"); n != 0 {
		t.Fatalf("%d CRM opportunities in a process without CRM", n)
	}
	a.refused(brcSales, "inq", inqapi.Contract, "rfq.save_draft", map[string]any{"id": "rfq.crm", "expected_version": 0,
		"opportunity_id": "opp.apparel"}, http.StatusUnprocessableEntity, inqapi.CodeDependencyNotSupported)
}

// opportunity is the CRM opportunity the chains open, or try to.
func (a *apparelChain) opportunity() map[string]any {
	return map[string]any{"opportunity_id": "opp.apparel", "expected_version": 0, "title": "ST01 apparel order"}
}

// bridges requires the optional bridges the registered plugin loaded to be want.
func (a *apparelChain) bridges(want ...string) {
	a.t.Helper()
	reg, _ := a.w.c.Plugins.Get(plugin.ApparelPluginID)
	if !slices.Equal(reg.Bridges, want) && (len(reg.Bridges) != 0 || len(want) != 0) {
		a.t.Fatalf("the plugin loaded the bridges %v, want %v", reg.Bridges, want)
	}
}

func (a *apparelChain) cmt() bool { return a.mode == cstapi.SourcingCutMakeTrim }

func (a *apparelChain) run() {
	a.foundation()
	a.enablePlugin()
	a.front() // with the style, confirmed before the inquiry names its SKUs
	a.customerReady()
	a.sourcing()
	a.materials()
	a.costBOM()
	a.costing()
	a.estimate()
	a.samples()
	a.quote()
	a.pluginSnapshots()
	a.acceptance()
	a.order()
	a.draining()
	a.purchase()
	a.readBack()
	if !a.drain {
		// order.prepare of an apparel quote asks the plugin first while it drains; BRC-001's refusal
		// of a second order is the other chains'.
		a.uniqueness()
	}
	a.configurations()
	a.dispatch("after the activation")
	a.activationConsumed()
	a.receiptP1()
	a.commitment()
	a.subcontracts()
	a.quality()
	a.milestones()
	a.delivery()
	a.shipment()
	a.shipmentRelease()
	a.confirm()
	a.documents()
	a.documentsRelease()
	a.exportLot()
	a.declaration()
	a.salesStatement()
	a.collection()
	a.payable()
	a.invoice()
	a.taxCase()
	a.bundle()
	a.closeOrder()
	a.dispatch("after order.close")
	a.reservationReleased()
	a.charge()
	a.materialCharge()
	a.result()
	a.dispatch("at the end of the chain")
	a.finalAssertions()
	a.stored()
	a.disabled()
}

// enablePlugin is design 7.1: admin enables industry.apparel; the activation records the version
// and the manifest hash of the plugin this process registered.
func (a *apparelChain) enablePlugin() {
	a.phase = "EXT industry.apparel"
	r := a.cmd(brcAdmin, "ext", plugin.Contract, plugin.CommandEnable, map[string]any{"plugin_id": plugin.ApparelPluginID})
	if r["status"] != plugin.StatusActive {
		a.t.Fatalf("plugin.enable %v", r)
	}
	p := a.pluginState()
	if p["status"] != plugin.StatusActive || p["version"] != a.manifest.Version || p["contract_version"] != a.manifest.ContractVersion ||
		p["manifest_sha256"] != a.manifest.SHA256() || p["document_profile"] != "apparel" || p["cost_provider"] != true {
		a.t.Fatalf("plugin %v, manifest %s %s", p, a.manifest.Version, a.manifest.SHA256())
	}
	a.fact("status", p["status"], "version", p["version"], "contract_version", p["contract_version"], "manifest_sha256", p["manifest_sha256"])
}

// pluginState reads industry.apparel from the company's plugin catalogue.
func (a *apparelChain) pluginState() map[string]any {
	a.t.Helper()
	list := a.get(brcAdmin, "/api/brant/v1/ext/plugins")
	for _, p := range brcList(list["plugins"]) {
		if brcDig(p, "plugin_id") == plugin.ApparelPluginID {
			return brcMap(p)
		}
	}
	a.t.Fatalf("industry.apparel is not listed: %v", list)
	return nil
}

// style is design 3.1: style ST01 with the four cells of the RFQ's SKUs, confirmed.
func (a *apparelChain) style() {
	a.phase = "CAT style ST01"
	a.source(brcSales, "tech.pack", "合成技术资料 TECH-01-r1：ST01 棉针织 T 恤，幅宽 150 cm，克重 180 g/m²，经向缩水 3 %，纬向缩水 2 %，同色同缸，色牢度不低于 4 级。")
	measured := func(value, unit string) map[string]any {
		return map[string]any{"value": value, "unit": unit, "measured": true, "source_evidence_id": "tech.pack"}
	}
	var cells []any
	for _, l := range brcLines {
		cell := apparelCells[l.id]
		cells = append(cells, map[string]any{"color_code": cell.color, "size_code": cell.size, "sku_id": l.sku, "spec_revision": 1})
	}
	a.cmd(brcSales, "cat", catapi.Contract, "item.save_draft", map[string]any{"id": apparelStyle, "expected_version": 0,
		"document_profile": catapi.ProfileApparel, "style_code": "ST01", "fabric_composition": "100% cotton jersey",
		"fabric_width": measured("150", catapi.UnitCentimetre), "fabric_gsm": measured("180", catapi.UnitGSM),
		"warp_shrinkage": measured("3", catapi.UnitPercent), "weft_shrinkage": measured("2", catapi.UnitPercent),
		"dye_lot_policy": catapi.DyeLotSameColor, "color_fastness_grade_min": "4", "size_chart_evidence_id": "tech.pack", "variants": cells})
	r := a.cmd(brcMerchandiser, "cat", catapi.Contract, "item.confirm", map[string]any{"id": apparelStyle, "expected_version": 1, "revision": 1,
		"evidence_ids": []string{"tech.pack"}})
	if r["status"] != catapi.StatusConfirmed {
		a.t.Fatalf("item.confirm %v", r)
	}
	v := a.get(brcSales, "/api/brant/v1/cat/items/"+apparelStyle)
	if v["document_profile"] != catapi.ProfileApparel || v["current_revision"] != float64(1) || len(brcList(brcDig(v, "revisions", 0, "variants"))) != len(brcLines) ||
		brcDig(v, "revisions", 0, "color_fastness_grade_min") != "4" {
		a.t.Fatalf("style %v", v)
	}
	a.fact("style_code", v["style_code"], "current_revision", v["current_revision"], "cells", len(brcLines),
		"dye_lot_policy", brcDig(v, "revisions", 0, "dye_lot_policy"),
		"color_fastness_grade_min", brcDig(v, "revisions", 0, "color_fastness_grade_min"))
}

// materials is what cut_make_trim needs besides: the company buys the fabric and the labels itself,
// so each is a SKU priced by a verified supplier offer, which SUP holds in answer to an inquiry that
// asks for the SKU. A full package needs none of it.
func (a *apparelChain) materials() {
	if !a.cmt() {
		return
	}
	a.phase = "SUP material prices (cut_make_trim)"
	metre := a.config("unit", "M", map[string]any{"code": "M", "name": "米", "dimension": polapi.DimensionLength, "precision": 2})
	a.source(brcBuyer, "mill.quote", "合成面辅料报价：mill.1 棉针织布 1.50 USD/M，主唛 0.10 USD/PCS。")
	a.party(brcBuyer, "mill.1", []string{ptyapi.RoleSupplier}, "evidence")
	// CAT knows one base unit, PCS, and INQ asks in it: the fabric's unit is the offer's (metres).
	materials := []struct {
		id, sku, price string
		unit           map[string]any
	}{{"ML1", "fabric.jersey", "1.50", metre}, {"ML2", "label.main", "0.10", a.pcs}}
	var asked, offered []any
	for i, m := range materials {
		a.cmd(brcBuyer, "cat", catapi.Contract, "sku.save_draft", map[string]any{"id": m.sku, "expected_version": 0, "name": m.sku, "base_uom": "PCS"})
		a.cmd(brcBuyer, "cat", catapi.Contract, "sku.confirm", map[string]any{"id": m.sku, "expected_version": 1, "evidence_ids": []string{"mill.quote"}})
		tax := a.config("tax_application", "purchase."+m.sku, map[string]any{"name": "purchase " + m.sku, "side": polapi.TaxSidePurchase,
			"subject_kind": polapi.SubjectSKU, "subject_id": m.sku, "tax_profile": a.zero, "jurisdiction": "CN", "basis_note": "synthetic"})
		asked = append(asked, map[string]any{"line_id": m.id, "sku_id": m.sku, "quantity": "200", "uom": "PCS", "source_id": "mill.quote",
			"locator": fmt.Sprintf("第%d项", i+1)})
		offered = append(offered, map[string]any{"id": m.id, "sku": map[string]any{"sku_id": m.sku, "spec_revision": 1},
			"purchase_unit_ref": m.unit, "price_unit_ref": m.unit, "price_basis_quantity": "1", "tier_unit_ref": m.unit,
			"price_tier_scope": supapi.TierScopeSKU, "pricing_mode": supapi.PricingFlat,
			"tiers":        []any{map[string]any{"lower_inclusive": "0", "unit_price": m.price}},
			"moq":          map[string]any{"quantity": "1", "unit_ref": m.unit, "scope": supapi.MOQScopeSKU},
			"currency_ref": a.usd, "tax_profile_ref": a.zero, "tax_application_ref": tax, "trade_terms_ref": a.trade,
			"payment_terms_ref": a.payment, "delivery": map[string]any{"kind": supapi.DeliveryFixed, "date": "2026-12-15",
				"milestone": supapi.MilestoneHandover, "place": "CNNGB", "time_zone": "Asia/Shanghai"}})
	}
	// The material inquiry is a generic document: only the garment's are apparel.
	a.cmd(brcBuyer, "inq", inqapi.Contract, "rfq.save_draft", map[string]any{"id": "rfq.materials", "expected_version": 0,
		"customer_id": "customer.1", "contact_id": "contact.1", "source_ids": []string{"mill.quote"}, "lines": asked})
	ready := a.cmd(brcBuyer, "inq", inqapi.Contract, "rfq.confirm_scope", map[string]any{"id": "rfq.materials", "expected_version": 1,
		"evidence_ids": []string{"mill.quote"}})
	a.cmd(brcBuyer, "sup", supapi.Contract, "supplier_offer.save_draft", map[string]any{"id": "offer.materials", "expected_version": 0,
		"data": map[string]any{"supplier": map[string]any{"party_id": "mill.1", "row_version": 2},
			"rfq": map[string]any{"rfq_id": "rfq.materials", "row_version": ready["row_version"]}, "rfq_line_ids": []string{"ML1", "ML2"},
			"origin":     map[string]any{"kind": supapi.OriginUnsolicited},
			"valid_from": kernel.FormatTimestamp(a.from), "valid_until": kernel.FormatTimestamp(a.until), "lines": offered,
			"evidence": []any{map[string]any{"source_id": "mill.quote", "locator": "mill.1 报价"}}}})
	a.cmd(brcCostChecker, "sup", supapi.Contract, "supplier_offer.verify", map[string]any{"id": "offer.materials", "expected_version": 1,
		"working_revision": 1, "evidence": []any{map[string]any{"source_id": "evidence", "locator": "核实依据 offer.materials"}}})
	a.fact("fabric", "1.50 USD/M", "label", "0.10 USD/PCS")
}

// costBOM is design 4.1: the cost BOM of style ST01, drafted by the buyer and verified by
// cost.checker. Its lines cite the mill's offer only where the company buys the materials.
func (a *apparelChain) costBOM() {
	a.phase = "CST cost BOM"
	shell := map[string]any{"line_id": "shell", "material_kind": cstapi.MaterialShell, "material_code": "fabric.jersey", "unit": "M",
		"grading_mode": cstapi.GradingSized, "consumption_per_unit": "1.20", "wastage_ratio": "0", "shrinkage_factor": "1", "fabric_width_cm": "150",
		"measured": true, "formula_basis": cstapi.FormulaWidth, "grades": []any{map[string]any{"size_code": "S", "consumption_per_unit": "1.10"},
			map[string]any{"size_code": "M", "consumption_per_unit": "1.20"}}}
	label := map[string]any{"line_id": "label", "material_kind": cstapi.MaterialTrim, "material_code": "label.main", "unit": "PCS",
		"grading_mode": cstapi.GradingUniform, "consumption_per_unit": "1", "wastage_ratio": "0", "shrinkage_factor": "1", "measured": true,
		"formula_basis": cstapi.FormulaDirect}
	if a.cmt() {
		supply := map[string]any{"kind": supapi.KindSupplierOffer, "id": "offer.materials", "revision": 1}
		shell["supply"], label["supply"] = supply, supply
	}
	a.cmd(brcBuyer, "cst", cstapi.Contract, "cost_bom.save_draft", map[string]any{"id": apparelBOM, "expected_version": 0,
		"data": map[string]any{"document_profile": "apparel", "base_size_code": "M", "item_id": apparelStyle, "lines": []any{shell, label},
			"surcharges": []any{map[string]any{"surcharge_id": "dye", "kind": cstapi.SurchargeDyeLot, "scope": cstapi.SurchargePerColor,
				"material_code": "fabric.jersey", "mcq_threshold": "60", "mcq_unit": "M", "amount_minor": "5000", "currency": "USD", "minor_units": 2,
				"allocation": cstapi.AllocationQty}}}})
	r := a.cmd(brcCostChecker, "cst", cstapi.Contract, "cost_bom.verify", map[string]any{"id": apparelBOM, "expected_version": 1, "revision": 1})
	if r["status"] != cstapi.StatusVerifiedBOM {
		a.t.Fatalf("cost_bom.verify %v", r)
	}
	// cost.checker reads what it verified (design 8.2): the revision's content and frozen hash.
	v := a.get(brcCostChecker, "/api/brant/v1/cst/cost_boms/"+apparelBOM)
	rev := brcMap(brcDig(v, "revisions", 0))
	a.bomHash = brcStr(rev["content_sha256"])
	if v["document_profile"] != "apparel" || v["item_id"] != apparelStyle || v["status"] != cstapi.StatusVerifiedBOM || v["active_revision"] != float64(1) ||
		len(a.bomHash) != 64 || rev["status"] != cstapi.StatusVerifiedBOM || len(brcList(rev["lines"])) != 2 || len(brcList(rev["surcharges"])) != 1 ||
		brcDig(rev, "lines", 1, "line_id") != "shell" || len(brcList(brcDig(rev, "lines", 1, "grades"))) != 2 ||
		brcDig(rev, "verified_by", "id") != brcCostChecker || rev["sample_required_from"] != nil || v["substitutions"] != nil {
		a.t.Fatalf("cost BOM %v", v)
	}
	a.fact("content_sha256", a.bomHash, "status", v["status"], "lines", len(brcList(rev["lines"])))
	a.substitutionOverHTTP()
}

// substitutionOverHTTP is design 4.3 over the HTTP API, on a cost BOM of its own so that the chain's
// stays as verified: buyer drafts bom.alt, cost.checker verifies it; buyer requests the substitution
// of its label with sample impact; the requester's own decision is refused and cost.checker
// approves it; the read then shows the superseded revision, the revision the approval appended with
// the substitute and the instant from which a sample approval must date, and the decided
// substitution. It is also what makes the read's sample_required_from and substitutions members of
// bom.st01, absent above, mean "none": here they are present with their values.
func (a *apparelChain) substitutionOverHTTP() {
	a.cmd(brcBuyer, "cst", cstapi.Contract, "cost_bom.save_draft", map[string]any{"id": "bom.alt", "expected_version": 0,
		"data": map[string]any{"document_profile": "apparel", "base_size_code": "M", "item_id": apparelStyle, "lines": []any{map[string]any{
			"line_id": "label", "material_kind": cstapi.MaterialTrim, "material_code": "label.main", "unit": "PCS", "grading_mode": cstapi.GradingUniform,
			"consumption_per_unit": "1", "wastage_ratio": "0", "shrinkage_factor": "1", "measured": true, "formula_basis": cstapi.FormulaDirect}}}})
	a.cmd(brcCostChecker, "cst", cstapi.Contract, "cost_bom.verify", map[string]any{"id": "bom.alt", "expected_version": 1, "revision": 1})
	requested := a.cmd(brcBuyer, "cst", cstapi.Contract, cstapi.CommandRequestSubstitution, map[string]any{"id": "bom.alt", "expected_version": 2,
		"substitution_id": "sub.label", "original_line_id": "label", "original_material_code": "label.main", "substitute_material_code": "label.woven",
		"applicable_quantity": "120", "target_spec_revision": 1, "cost_delta_minor": "0", "currency": "USD", "minor_units": 2, "lead_days_delta": 3,
		"sample_impact": true, "substitute_measured": true, "substitute_evidence_id": "tech.pack", "reason": "印唛停产，改用织唛，须重新确认产前样"})
	if requested["status"] != "requested" {
		a.t.Fatalf("cost_bom.substitution.request %v", requested)
	}
	decide := map[string]any{"id": "bom.alt", "expected_version": requested["row_version"], "substitution_id": "sub.label", "decision": cstapi.DecisionApprove}
	// The requester does not decide.
	a.refused(brcBuyer, "cst", cstapi.Contract, cstapi.CommandDecideSubstitution, decide, http.StatusForbidden, kernel.CodePermissionDenied)
	if r := a.cmd(brcCostChecker, "cst", cstapi.Contract, cstapi.CommandDecideSubstitution, decide); r["status"] != "approved" {
		a.t.Fatalf("cost_bom.substitution.decide %v", r)
	}
	v := a.get(brcCostChecker, "/api/brant/v1/cst/cost_boms/bom.alt")
	first, second, sub := brcMap(brcDig(v, "revisions", 0)), brcMap(brcDig(v, "revisions", 1)), brcMap(brcDig(v, "substitutions", 0))
	instant, isInstant := second["sample_required_from"].(string)
	decidedAt, err := time.Parse(time.RFC3339Nano, instant)
	if !isInstant || err != nil || time.Since(decidedAt) < 0 || time.Since(decidedAt) > time.Minute {
		a.t.Fatalf("revision 2 of bom.alt states sample_required_from %v (%v)", second["sample_required_from"], err)
	}
	if v["active_revision"] != float64(2) || len(brcList(v["revisions"])) != 2 || first["status"] != "superseded" || first["sample_required_from"] != nil ||
		second["status"] != cstapi.StatusVerifiedBOM || brcDig(second, "lines", 0, "material_code") != "label.woven" ||
		brcDig(second, "verified_by", "id") != brcCostChecker || len(brcList(v["substitutions"])) != 1 || sub["substitution_id"] != "sub.label" ||
		sub["status"] != "approved" || sub["sample_impact"] != true || sub["decided_revision"] != float64(2) || sub["decided_at"] != instant ||
		brcDig(sub, "decided_by", "id") != brcCostChecker || brcDig(sub, "requested_by", "id") != brcBuyer ||
		sub["original_material_code"] != "label.main" || sub["substitute_material_code"] != "label.woven" || sub["target_spec_revision"] != float64(1) {
		a.t.Fatalf("bom.alt after the substitution %v", v)
	}
	a.fact("bom", "bom.alt", "sample_required_from", instant, "substitution", sub["status"], "decided_revision", sub["decided_revision"])
}

// estimate reads what cost.estimate.v1 gave scenario.A's evaluation (design 4.2): the sizes of the
// four lines from the style matrix, the usage 140.4 M and the dye lot minimum of each colour; in a
// full package no component of the BOM, in cut_make_trim the fabric and the labels.
func (a *apparelChain) estimate() {
	a.phase = "CST cost.estimate.v1"
	s := a.get(brcCostChecker, "/api/brant/v1/cst/cost_scenarios/scenario.A")
	evaluations := brcList(s["evaluations"])
	if len(evaluations) != 1 {
		a.t.Fatalf("scenario.A %v", s)
	}
	e := a.get(brcCostChecker, "/api/brant/v1/cst/cost_evaluations/"+brcStr(brcDig(evaluations, 0, "evaluation_id")))
	est := brcMap(brcDig(e, "result", "estimate"))
	if est["provider_id"] != plugin.ApparelPluginID || est["sourcing_mode"] != a.mode || brcDig(est, "cost_bom_ref", "bom_id") != apparelBOM ||
		est["cost_bom_content_sha256"] != a.bomHash || est["style_item_id"] != apparelStyle || est["style_revision"] != float64(1) ||
		len(brcList(est["lines"])) != len(brcLines) {
		a.t.Fatalf("estimate %v", est)
	}
	for i, l := range brcLines {
		cell := apparelCells[l.id]
		if line := brcMap(brcDig(est, "lines", i)); line["line_id"] != l.id || line["sku_id"] != l.sku || line["color_code"] != cell.color ||
			line["size_code"] != cell.size {
			a.t.Fatalf("estimated line %d %v", i, line)
		}
	}
	material := map[string]string{}
	for _, c := range brcList(brcDig(e, "result", "components")) {
		if brcDig(c, "source", "kind") == "cost_bom" {
			material[brcStr(brcDig(c, "id"))] = brcStr(brcDig(c, "amount_minor"))
		}
	}
	if a.cmt() {
		// 140.4 M at 1.50 and 120 labels at 0.10; both colours reach the dye lot minimum, so no surcharge.
		if len(material) != 2 || material["bom:shell"] != "21060" || material["bom:label"] != "1200" {
			a.t.Fatalf("the components of the cost BOM %v", material)
		}
	} else {
		usage := map[string]string{}
		for _, u := range brcList(est["usage"]) {
			usage[brcStr(brcDig(u, "cost_bom_line_id"))] = brcStr(brcDig(u, "usage")) + " " + brcStr(brcDig(u, "unit"))
		}
		minimums := map[string]string{}
		for _, m := range brcList(est["minimums"]) {
			minimums[brcStr(brcDig(m, "color_code"))] = fmt.Sprintf("%v of %v %v triggered=%v", brcDig(m, "usage"), brcDig(m, "threshold"),
				brcDig(m, "unit"), brcDig(m, "triggered"))
		}
		// Red 24 × 1.10 + 36 × 1.20 = 69.6 M, blue 12 × 1.10 + 48 × 1.20 = 70.8 M.
		if len(material) != 0 || usage["shell"] != "140.4 M" || usage["label"] != "120 PCS" || minimums["red"] != "69.6 of 60 M triggered=false" ||
			minimums["blue"] != "70.8 of 60 M triggered=false" {
			a.t.Fatalf("a full package: components %v, usage %v, minimums %v", material, usage, minimums)
		}
	}
	a.fact("provider_id", est["provider_id"], "sourcing_mode", est["sourcing_mode"], "cost_bom_content_sha256", a.bomHash,
		"style_content_hash", est["style_content_hash"], "bom_components_minor", material, "total_minor", brcDig(e, "result", "total_minor"))
	a.record.Amounts["cost_bom_components"] = fmt.Sprint(material)
}

// samples is design 3.2 with the default company policy (APP-D01): without an approved pp_sample of
// each line's SKU the quote does not freeze; sales registers the four samples and qc, who did not,
// approves them.
func (a *apparelChain) samples() {
	a.phase = "CAT sample approvals"
	data, proof := a.quoteData()
	a.cmd(brcSales, "trd", trdapi.Contract, "quote.save_draft", map[string]any{"quote_id": "quote.early", "expected_version": 0, "data": data})
	status, out := a.post(brcSales, "trd", trdapi.Contract, "quote.freeze", map[string]any{"quote_id": "quote.early", "expected_version": 1,
		"working_revision": 1})
	if status != http.StatusUnprocessableEntity || out["code"] != catapi.CodeSampleApprovalRequired || !httpHasPath(out, "/args/data/lines/0/sample_stage") {
		a.t.Fatalf("a freeze before the pp_sample is approved: %d %v", status, out)
	}
	a.fact("code", out["code"], "path", "/args/data/lines/0/sample_stage")
	a.cmd(brcSales, "trd", trdapi.Contract, "quote.discard_draft", map[string]any{"quote_id": "quote.early", "expected_version": 1,
		"working_revision": 1, "reason": "产前样未批准，报价作废重做", "evidence": proof})
	pack := sha256Hex("TECH-01-r1")
	for _, l := range brcLines {
		id := "sample.pp." + l.id
		a.cmd(brcSales, "cat", catapi.Contract, "sample.save_draft", map[string]any{"id": id, "expected_version": 0, "sku_id": l.sku,
			"spec_revision": 1, "sample_stage": plugin.SamplePP, "tech_pack_sha256": pack, "evidence_ids": []string{"tech.pack"}})
		// The one who registered the sample does not approve it.
		a.refused(brcSales, "cat", catapi.Contract, "sample.approve", map[string]any{"id": id, "expected_version": 1, "revision": 1,
			"evidence_ids": []string{"tech.pack"}}, http.StatusUnprocessableEntity, catapi.CodeIndependentReviewRequired)
		r := a.cmd(brcQC, "cat", catapi.Contract, "sample.approve", map[string]any{"id": id, "expected_version": 1, "revision": 1,
			"evidence_ids": []string{"tech.pack"}})
		if r["status"] != "approved" {
			a.t.Fatalf("sample.approve %v", r)
		}
	}
	v := a.get(brcQC, "/api/brant/v1/cat/sample_approvals/sample.pp.L1")
	if v["status"] != "approved" || brcDig(v, "revisions", 0, "spec_revision") != float64(1) {
		a.t.Fatalf("sample approval %v", v)
	}
	a.fact("approved", len(brcLines), "stage", plugin.SamplePP, "spec_revision", 1)
}

// pluginSnapshots is design 5.2 and 7.1 on quote.1: quote.validate.v1 ran at freeze and at
// activation; each run is stored with the plugin's ID, version, contract version and manifest hash,
// the business hash it judged, the cost basis sealed at the freeze and every finding.
func (a *apparelChain) pluginSnapshots() {
	a.phase = "TRD plugin snapshots"
	q := a.get(brcSales, "/api/brant/v1/trd/quotes/quote.1")
	stages := a.snapshotsOf(q)
	if q["document_profile"] != "apparel" || len(stages) != 2 {
		a.t.Fatalf("quote.1 is %v with the plugin snapshots %v", q["document_profile"], q["plugin_snapshots"])
	}
	a.fact("freeze_snapshot_sha256", stages[plugin.StageFreeze]["snapshot_sha256"], "activate_snapshot_sha256",
		stages[plugin.StageActivate]["snapshot_sha256"], "plugin_version", a.manifest.Version, "manifest_sha256", a.manifest.SHA256())
}

// snapshotsOf checks the plugin snapshots of quote.1's revision 1 in view q and returns them by stage.
func (a *apparelChain) snapshotsOf(q map[string]any) map[string]map[string]any {
	a.t.Helper()
	out := map[string]map[string]any{}
	for _, raw := range brcList(q["plugin_snapshots"]) {
		s := brcMap(raw)
		stage := brcStr(s["stage"])
		basis := brcMap(s["cost_basis"])
		if s["business_revision"] != float64(1) || s["plugin_id"] != plugin.ApparelPluginID || s["plugin_version"] != a.manifest.Version ||
			s["contract_version"] != a.manifest.ContractVersion || s["manifest_sha256"] != a.manifest.SHA256() || s["business_hash"] != a.quoteHash ||
			s["verdict"] != "pass" || len(brcStr(s["snapshot_sha256"])) != 64 || brcDig(s, "policy", "required_sample_stage") != plugin.SamplePP ||
			basis["sourcing_mode"] != a.mode || basis["bom_id"] != apparelBOM || basis["revision"] != float64(1) || basis["content_sha256"] != a.bomHash ||
			basis["style_item_id"] != apparelStyle || basis["style_revision"] != float64(1) {
			a.t.Fatalf("the %s plugin snapshot %v", stage, s)
		}
		rules := map[string]bool{}
		for _, f := range brcList(s["findings"]) {
			if brcDig(f, "verdict") != "pass" {
				a.t.Fatalf("the %s snapshot holds the finding %v", stage, f)
			}
			rules[brcStr(brcDig(f, "rule_id"))] = true
		}
		for _, rule := range []string{"APP-VAL-01", "APP-VAL-02", "APP-VAL-03", "APP-VAL-04", "APP-VAL-05"} {
			if !rules[rule] {
				a.t.Fatalf("the %s snapshot does not hold %s: %v", stage, rule, s["findings"])
			}
		}
		out[stage] = s
	}
	if out[plugin.StageFreeze] == nil || out[plugin.StageActivate] == nil {
		a.t.Fatalf("plugin snapshots %v", q["plugin_snapshots"])
	}
	return out
}

// subcontracts is the cut_make_trim route (S6-02 on an apparel order): manufacturing is switched on,
// merchandiser publishes the plan — an operation a cell, the fabric and the labels the company's
// supply — and the purchaser issues a subcontract of each operation to supplier.A on commitment.1,
// for the fee of the purchase.
func (a *apparelChain) subcontracts() {
	if !a.cmt() {
		return
	}
	a.step(8, "MFG subcontract orders (cut_make_trim)")
	a.cmd(brcFactoryAdmin, "mfg", mfgapi.Contract, mfgapi.CommandConfigure, map[string]any{"enabled": true, "expected_version": 0})
	var operations []any
	for i, l := range brcLines {
		operations = append(operations, map[string]any{"operation_id": "op." + l.id, "name": "cut, make and trim " + l.sku, "sequence": i + 1,
			"sku_id": l.sku, "spec_revision": 1, "quantity": l.qty, "unit_id": "PCS", "unit_revision": 1})
	}
	r := a.cmd(brcMerchandiser, "mfg", mfgapi.Contract, mfgapi.CommandPublish, map[string]any{"plan_id": "plan.st01", "expected_version": 0,
		"target": mfgapi.StatusPublished, "factory_party_id": "supplier.A", "operations": operations, "materials": []any{
			map[string]any{"material_id": "mat.fabric", "kind": mfgapi.MaterialOurSupply, "sku_id": "fabric.jersey", "quantity": "140.4",
				"unit_id": "M", "unit_revision": 1},
			map[string]any{"material_id": "mat.label", "kind": mfgapi.MaterialOurSupply, "sku_id": "label.main", "quantity": "120",
				"unit_id": "PCS", "unit_revision": 1}}})
	if r["status"] != mfgapi.StatusPublished {
		a.t.Fatalf("plan %v", r)
	}
	for i, l := range brcLines {
		r = a.cmd(brcFactoryBuyer, "mfg", mfgapi.Contract, mfgapi.CommandIssue, map[string]any{"subcontract_id": "sc." + l.id, "plan_id": "plan.st01",
			"operation_id": "op." + l.id, "quantity": l.qty, "unit_id": "PCS", "unit_revision": 1, "currency": "USD", "minor_units": 2,
			"processing_fee_minor": a.fig.linePurchase[i], "commitment_id": "commitment.1", "order_id": "order.1", "order_line_id": l.id})
		if r["status"] != mfgapi.StatusIssued {
			a.t.Fatalf("subcontract of %s %v", l.id, r)
		}
	}
	a.fact("subcontracts", len(brcLines), "factory", "supplier.A", "fee_minor", a.fig.purchase)
}

// subject is the QLT subject of order line id: the line of commitment.1 when supplier.A delivers the
// garment, the subcontract operation when it sews the company's materials.
func (a *apparelChain) subject(lineID string) map[string]any {
	if a.cmt() {
		return map[string]any{"kind": qltapi.SubjectSubcontractOperation, "id": "sc." + lineID, "line_id": "op." + lineID}
	}
	return map[string]any{"kind": qltapi.SubjectCommitmentLine, "id": "commitment.1", "line_id": lineID}
}

// quality is §5 step 9 as design 5.4 has it: each line's inspection states the apparel checks of
// its style cell, and the release is judged on them.
func (a *apparelChain) quality() {
	a.step(9, "QLT apparel inspection and quality release")
	a.party(brcBuyer, "agency.1", []string{ptyapi.RoleSupplier}, "evidence")
	a.cmd(brcBuyer, "pty", ptyapi.Contract, "service_role.verify", map[string]any{"id": "agency.1", "expected_version": 2,
		"service_role_id": "inspection.1", "role": ptyapi.ServiceInspection, "service_code": "final.inspection", "origin": "CNNGB", "destination": "CNNGB",
		"valid_from": kernel.FormatTimestamp(a.from), "valid_until": kernel.FormatTimestamp(a.until), "evidence_ids": []string{"evidence"}})
	a.source(brcQC, "standard", "合成检验标准：AQL 2.5，一般检验水平 II，ST01 规格书 TECH-01-r1。")
	a.source(brcQC, "wash.report", "合成水洗测试报告：ST01 红 LOT-R01、蓝 LOT-B01，经向缩水 2.5 %，纬向 1.8 %，色牢度 4-5 级，关键尺寸在公差内。")
	a.fileOf(brcQC, "report.final", "final-inspection-ST01.txt", "合成第三方终检报告（agency.1）：ST01 红/蓝 × S/M，24 + 36 + 12 + 48 = 120 PCS 全检，全部合格。")
	inspection := func(id string, l struct{ id, sku, qty, net, purchase string }, lot string) map[string]any {
		args := map[string]any{"inspection_id": id, "subject": a.subject(l.id), "inspected_quantity": l.qty, "conforming_quantity": l.qty,
			"nonconforming_quantity": "0", "sampling": map[string]any{"method": qltapi.SamplingFull}, "standard": map[string]any{"source_id": "standard"},
			"inspector": map[string]any{"kind": qltapi.InspectorAgency, "agency": map[string]any{"party_id": "agency.1",
				"service_role_id": "inspection.1", "revision": 1}}, "report_file_id": "report.final", "inspected_at": now()}
		if lot != "" {
			args["apparel_item_id"] = apparelStyle
			args["apparel_checks"] = []any{map[string]any{"dye_lot_no": lot, "color_fastness_grade": "4-5", "measured_warp_shrinkage_pct": "2.5",
				"measured_weft_shrinkage_pct": "1.8", "measurement_tolerance_pass": true, "evidence_ids": []string{"wash.report"}}}
		}
		return args
	}
	release := func(l struct{ id, sku, qty, net, purchase string }) map[string]any {
		return map[string]any{"release_id": "rel." + l.id, "subject": a.subject(l.id), "quantity": l.qty,
			"valid_until": kernel.FormatTimestamp(time.Now().Add(30 * 24 * time.Hour))}
	}
	// refusedRelease requires the release of l to be refused by the apparel rule that speaks at path
	// with words: QUALITY_RELEASE_EXCEEDS_CONFORMING is QLT-INV-001's code too, so the code alone would
	// not tell an apparel refusal from the generic one.
	refusedRelease := func(l struct{ id, sku, qty, net, purchase string }, why, path, words string) {
		a.t.Helper()
		status, out := a.post(brcQC, "qlt", qltapi.Contract, qltapi.CommandGrantRelease, release(l))
		reason := brcStr(brcDig(out, "field_errors", 0, "reason"))
		if status != http.StatusUnprocessableEntity || out["code"] != qltapi.CodeQualityReleaseExceedsConforming || !httpHasPath(out, path) ||
			!strings.Contains(reason, words) {
			a.t.Fatalf("%s: want 422 QUALITY_RELEASE_EXCEEDS_CONFORMING at %s saying %q, got %d %v", why, path, words, status, out)
		}
		a.fact("refused", why, "field_errors", out["field_errors"])
		a.read(brcQC, "/api/brant/v1/qlt/quality_releases/rel."+l.id, http.StatusNotFound)
	}
	var released int64
	for _, l := range brcLines {
		cell := apparelCells[l.id]
		supersede := func(args map[string]any, old, reason string) map[string]any {
			args["supersedes_inspection_id"], args["reason"] = old, reason
			return args
		}
		args := inspection("insp."+l.id, l, cell.lot)
		switch l.id {
		case "L1":
			// Apparel checks are optional on the recording and not at the release.
			a.cmd(brcQC, "qlt", qltapi.Contract, qltapi.CommandRecordInspection, inspection("insp.L1.plain", l, ""))
			// APP-INSP-CHECKS.
			refusedRelease(l, "a release on an inspection without apparel checks", "/inspections/insp.L1.plain/apparel_checks",
				"Inspection insp.L1.plain states no apparel checks")
			args = supersede(args, "insp.L1.plain", "补充水洗与色牢度测试")
		case "L2":
			// Red M from another dye lot than red S, whose release stands: same_lot_per_color.
			a.cmd(brcQC, "qlt", qltapi.Contract, qltapi.CommandRecordInspection, inspection("insp.L2.lot", l, "LOT-R02"))
			// APP-INSP-DYE-LOT, over the two subjects of the colour.
			refusedRelease(l, "red M of another dye lot than red S", "/inspections/insp.L2.lot/apparel_checks",
				"Colour red of style "+apparelStyle+" comes from the dye lots LOT-R01, LOT-R02")
			args = supersede(args, "insp.L2.lot", "缸号录入更正：与红色 S 码同缸")
		case "L3":
			// The style asks for colour fastness grade 4 or better.
			pale := inspection("insp.L3.pale", l, cell.lot)
			pale["apparel_checks"].([]any)[0].(map[string]any)["color_fastness_grade"] = "3-4"
			a.cmd(brcQC, "qlt", qltapi.Contract, qltapi.CommandRecordInspection, pale)
			// APP-INSP-COLOR-FASTNESS.
			refusedRelease(l, "a lot below the colour fastness the style asks for", "/inspections/insp.L3.pale/apparel_checks/0/color_fastness_grade",
				"is grade 3-4, below the style's 4")
			args = supersede(args, "insp.L3.pale", "色牢度复测：4-5 级")
		}
		a.cmd(brcQC, "qlt", qltapi.Contract, qltapi.CommandRecordInspection, args)
		r := a.cmd(brcQC, "qlt", qltapi.Contract, qltapi.CommandGrantRelease, release(l))
		if r["status"] != qltapi.StatusGranted {
			a.t.Fatalf("release of %s %v", l.id, r)
		}
		v := a.get(brcQC, "/api/brant/v1/qlt/inspections/insp."+l.id)
		item := brcMap(brcDig(v, "apparel", "item"))
		if item["item_id"] != apparelStyle || item["item_revision"] != float64(1) || item["color_code"] != cell.color || item["size_code"] != cell.size ||
			item["dye_lot_policy"] != catapi.DyeLotSameColor || item["spec_color_fastness_grade_min"] != "4" ||
			brcDig(v, "apparel", "checks", 0, "dye_lot_no") != cell.lot {
			a.t.Fatalf("inspection of %s binds %v", l.id, v["apparel"])
		}
		released += kernel.MustDecimal(l.qty).Floor().Int64()
	}
	if released != 120 {
		a.t.Fatalf("released %d", released)
	}
	a.fact("released", released, "subject_kind", a.subject("L1")["kind"])
}

// cartons are shipment.1's cartons by size ratio: every carton holds 3 S and 7 M. Cartons 1–8 hold
// red S with red M and blue M, cartons 9–12 blue S with red M and blue M: 8 × 3 = 24 red S, 12 × 3 =
// 36 red M, 4 × 3 = 12 blue S, 12 × 4 = 48 blue M.
func (a *apparelChain) cartons(actual bool) []any {
	group := func(from, n int, small string) map[string]any {
		p := map[string]any{"cartons": n, "contents": []any{map[string]any{"line_id": small, "quantity_per_carton": "3"},
			map[string]any{"line_id": "S2", "quantity_per_carton": "3"}, map[string]any{"line_id": "S4", "quantity_per_carton": "4"}}}
		if actual {
			p["carton_from"], p["gross_weight_kg"], p["net_weight_kg"], p["volume_cbm"] = from, "3", "2.5", "0.072"
		}
		return p
	}
	return []any{group(1, 8, "S1"), group(9, 4, "S3")}
}

// packing is the packing of shipment.1 at row version expected: the cartons, the size ratio of the
// style, the carton and the container.
func (a *apparelChain) packing(expected int, actual bool, evidence string) map[string]any {
	return map[string]any{"shipment_id": a.shipmentID, "expected_version": expected, "packages": a.cartons(actual),
		"evidence_ids": []string{evidence},
		"assortment": map[string]any{"item_id": apparelStyle, "mode": "ratio", "sizes": []any{
			map[string]any{"size_code": "S", "units_per_carton": "3"}, map[string]any{"size_code": "M", "units_per_carton": "7"}}},
		"carton_spec":    map[string]any{"length_cm": "60", "width_cm": "40", "height_cm": "30", "net_weight_kg": "2.5", "gross_weight_kg": "3"},
		"container_type": "40HQ", "container_spec_ref": map[string]any{"kind": polapi.KindContainerSpec, "id": "container.40hq", "revision": 1}}
}

// shipment is §5 step 12 as design 5.4 has it: shipment.1 packed by the style's size ratio in
// cartons of the stated specification, checked against the company's 40HQ.
func (a *apparelChain) shipment() {
	a.step(12, "FUL shipment, ratio packing and booking")
	a.shipmentID = "shipment.1"
	a.config(polapi.KindContainerSpec, "container.40hq", map[string]any{"name": "40HQ 68 CBM / 26,000 KG", "container_type": "40HQ",
		"net_volume_cbm": "68", "payload_kg": "26000"})
	var lines []any
	for i, l := range brcLines {
		lines = append(lines, map[string]any{"line_id": fmt.Sprintf("S%d", i+1), "order_line_id": l.id, "quantity": l.qty,
			"supplier_delivery": map[string]any{"delivery_id": "delivery.1", "line_id": l.id, "version": 1}, "quality_release_id": "rel." + l.id})
	}
	r := a.cmd(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandPrepareShipment, map[string]any{"shipment_id": a.shipmentID, "order_id": "order.1",
		"route": fulapi.RouteSupplierDirect, "lines": lines})
	if r["status"] != fulapi.StatusPrepared {
		a.t.Fatalf("prepare %v", r)
	}
	// A carton of 2 S and 8 M is not the ratio the packing states.
	broken := a.packing(1, false, "cargo.ready")
	broken["assortment"] = map[string]any{"item_id": apparelStyle, "mode": "ratio", "sizes": []any{
		map[string]any{"size_code": "S", "units_per_carton": "2"}, map[string]any{"size_code": "M", "units_per_carton": "8"}}}
	a.refused(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandPlanPacking, broken, http.StatusUnprocessableEntity, fulapi.CodePackingRatioMismatch)
	a.cmd(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandPlanPacking, a.packing(1, false, "cargo.ready"))
	// 0.72 CBM a carton where 60 × 40 × 30 cm is 0.072: a slipped decimal point.
	slipped := a.packing(2, true, "forwarder.receipt")
	brcMap(brcList(slipped["packages"])[0])["volume_cbm"] = "0.72"
	a.refused(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandRecordPacking, slipped, http.StatusUnprocessableEntity, fulapi.CodePackingRatioMismatch)
	r = a.cmd(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandRecordPacking, a.packing(2, true, "forwarder.receipt"))
	a.shipmentVersion = brcNum(r["row_version"])
	a.source(brcMerchandiser, "booking.confirmation", "合成订舱确认：买方指定货代 provider.1（FCA），SYNTHETIC STAR 026E，CNNGB→DEHAM，1×40HQ。")
	a.cmd(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandRecordBooking, map[string]any{"shipment_id": a.shipmentID, "expected_version": 0,
		"service_role": map[string]any{"party_id": "provider.1", "service_role_id": "role.1", "revision": 1}, "booking_number": "NGB2611001",
		"vessel": "SYNTHETIC STAR", "voyage": "026E", "etd": today(), "cut_off": kernel.FormatTimestamp(time.Now().UTC().Truncate(time.Hour)),
		"container_type": "40HQ", "container_count": 1,
		"port_of_loading": "CNNGB", "port_of_discharge": "DEHAM", "evidence_ids": []string{"booking.confirmation"}})
	v := a.get(brcMerchandiser, "/api/brant/v1/ful/shipments/"+a.shipmentID)
	if v["status"] != fulapi.StatusPrepared || len(brcList(v["lines"])) != len(brcLines) || v["document_profile"] != "apparel" {
		a.t.Fatalf("shipment %v", v)
	}
	for _, kind := range []string{"packing_plan", "actual_packing"} {
		kept := brcMap(brcDig(v, kind, "apparel"))
		if kept["plugin_id"] != plugin.ApparelPluginID || kept["item_revision"] != float64(1) || brcDig(kept, "assortment", "mode") != "ratio" ||
			kept["container_type"] != "40HQ" || brcDig(kept, "container_spec", "id") != "container.40hq" || len(brcList(kept["line_variants"])) != len(brcLines) {
			a.t.Fatalf("the %s keeps %v", kind, kept)
		}
	}
	a.fact("status", v["status"], "row_version", v["row_version"], "cartons", 12, "ratio", "S:M = 3:7", "cbm", "0.864", "gross_kg", "36")
}

// materialCharge is the cut_make_trim half of the order result: the mill's bill for the fabric and
// the labels the company supplied to supplier.A, 222.60 USD, is a direct charge of order.1, recorded
// by the credit officer, confirmed by treasury on the bill and allocated to the order. Before it, the
// result expects the cost by the costing and does not close.
func (a *apparelChain) materialCharge() {
	if !a.cmt() {
		return
	}
	a.step(26, "STL material charge (cut_make_trim)")
	// Nobody recorded the materials yet: the forecast and the executing result expect what the costing did, the
	// confirmed result says that their bill is missing, and that keeps the result open (NB-07).
	const missing = "company-supplied material, expected 222.60 USD by the costing, has no confirmed charge of cost component supplied_material"
	res := a.get(brcTreasury, "/api/brant/v1/stl/orders/order.1/result")
	material := brcMap(brcDig(res, "live", "supplied_material"))
	unmet := func(res map[string]any) bool {
		for _, c := range brcList(res["conditions"]) {
			if brcDig(c, "dimension") == stlapi.DimensionDirectCharges {
				return slices.Contains(brcList(brcDig(c, "items")), any(missing))
			}
		}
		return false
	}
	for _, view := range []string{"forecast", "executing"} {
		if got := brcDig(res, "live", view, "result_minor"); got != a.fig.profit {
			a.t.Fatalf("%s before the mill's bill: %v, want %s", view, got, a.fig.profit)
		}
	}
	if material["expected_minor"] != "22260" || material["recorded_minor"] != "0" || material["outstanding_minor"] != "22260" || !unmet(res) ||
		!slices.Contains(brcList(brcDig(res, "live", "confirmed", "gaps")), any(missing)) {
		a.t.Fatalf("the materials before their bill: %v, conditions %v", material, res["conditions"])
	}
	category := a.config("fee_category", "materials", map[string]any{"name": "面辅料", "category": "goods", "side": polapi.FeeSidePurchaseCost,
		"inclusion": polapi.InclusionSeparate, "allocation_basis": polapi.AllocationQuantity, "policy_basis": "synthetic"})
	a.cmd(brcCreditOfficer, "stl", stlapi.Contract, stlapi.CommandRecordCharge, map[string]any{"charge_id": "materials.st01", "expected_version": 0,
		"status": "estimated", "source": map[string]any{"kind": stlapi.ChargeSourceSupplierBill, "party_id": "mill.1", "reference": "MILL-INV-001"},
		"beneficiaries": []any{map[string]any{"kind": "order", "order_id": "order.1"}}, "fee_category": category, "currency": a.usd,
		"conversion": map[string]any{"kind": "same_currency"}, "cost_component": stlapi.ComponentSuppliedMaterial, "amount": "222.60", "occurred_on": today(),
		"analysis_on": today(), "basis": "mill.1 面辅料账单：棉针织布 140.4 M × 1.50 = 210.60，主唛 120 PCS × 0.10 = 12.00（来料加工，本司供料）"})
	a.source(brcTreasury, "mill.bill", "合成面辅料账单：mill.1，棉针织布 140.4 M 与主唛 120 PCS，合计 222.60 USD，order.1。")
	a.cmd(brcTreasury, "stl", stlapi.Contract, stlapi.CommandConfirmCharge, map[string]any{"charge_id": "materials.st01", "expected_version": 1,
		"evidence_ids": []string{"mill.bill"}})
	a.cmd(brcCreditOfficer, "stl", stlapi.Contract, stlapi.CommandAllocateCharge, map[string]any{"charge_id": "materials.st01", "expected_version": 2,
		"basis": "amount", "data_basis": "单一受益订单 order.1，全额", "lines": []any{map[string]any{"line_id": "A1",
			"target": map[string]any{"kind": "order", "order_id": "order.1"}, "weight": "1"}}})
	v := a.get(brcTreasury, "/api/brant/v1/stl/charges/materials.st01")
	if v["status"] != "confirmed" || v["amount_minor"] != "22260" {
		a.t.Fatalf("material charge %v", v)
	}
	res = a.get(brcTreasury, "/api/brant/v1/stl/orders/order.1/result")
	material = brcMap(brcDig(res, "live", "supplied_material"))
	if material["confirmed_minor"] != "22260" || material["outstanding_minor"] != "0" || brcDig(res, "live", "executing", "result_minor") != a.fig.profit || unmet(res) {
		a.t.Fatalf("the materials with their bill: %v, conditions %v", material, res["conditions"])
	}
	// The only process with materials of the company's own: their members in the two reads are what the response
	// structures say (the schema tests of these reads have no such order; every line here is priced by its cost BOM).
	probe := newSchemaProbe(a.t, nil)
	const resultRoute, snapshotRoute = "/api/brant/v1/stl/orders/{id}/result", "/api/brant/v1/trd/orders/{id}/snapshot"
	for route, out := range map[string]map[string]any{resultRoute: res, snapshotRoute: a.get(brcSales, "/api/brant/v1/trd/orders/order.1/snapshot")} {
		for _, problem := range probe.record(route, out) {
			a.t.Errorf("GET %s answers what its schema does not say: %s", route, problem)
		}
	}
	for route, members := range map[string][]string{snapshotRoute: {"lines[].supplied_minor"}, resultRoute: {"live.supplied_material.expected_minor",
		"live.supplied_material.recorded_minor", "live.supplied_material.confirmed_minor", "live.supplied_material.outstanding_minor"}} {
		for _, name := range members {
			if !probe.met[route][name] {
				a.t.Errorf("GET %s: no answer held %s", route, name)
			}
		}
	}
	a.fact("amount_minor", v["amount_minor"], "cost_component", stlapi.ComponentSuppliedMaterial, "expected_minor", material["expected_minor"])
	a.record.Amounts["material_charge"] = brcMajor(a.t, "22260") + " USD"
}

// stored reads, at the end of the chain, what the design says is kept (APP-T01: 插件版本与快照哈希完整
// 落库; design 7.1 point 3): the finished quote and order with their profile and plugin snapshots,
// and the figures of the mode.
func (a *apparelChain) stored() {
	a.phase = "what is stored"
	q := a.get(brcSales, "/api/brant/v1/trd/quotes/quote.1")
	stages := a.snapshotsOf(q)
	o := a.get(brcSales, "/api/brant/v1/trd/orders/order.1")
	if o["document_profile"] != "apparel" || o["status"] != trdapi.OrderClosed {
		a.t.Fatalf("order %v %v", o["document_profile"], o["status"])
	}
	rfq := a.get(brcSales, "/api/brant/v1/inq/rfqs/rfq.1")
	if rfq["document_profile"] != "apparel" {
		a.t.Fatalf("rfq %v", rfq)
	}
	// The stored snapshot documents hash to the hashes the quote shows.
	if n := a.w.scalar("company.A", `SELECT count(*)::text FROM brant_trd.quote_plugin_snapshot WHERE quote_id = 'quote.1' AND revision = 1
		AND snapshot_sha256 = encode(sha256(convert_to(document, 'UTF8')), 'hex') AND plugin_version = '`+a.manifest.Version+`'
		AND manifest_sha256 = '`+a.manifest.SHA256()+`'`); n != "2" {
		a.t.Fatalf("%s plugin snapshot rows hash to their documents", n)
	}
	a.fact("quote_profile", q["document_profile"], "order_profile", o["document_profile"], "freeze_snapshot_sha256",
		stages[plugin.StageFreeze]["snapshot_sha256"], "activate_snapshot_sha256", stages[plugin.StageActivate]["snapshot_sha256"],
		"sourcing_mode", a.mode, "payable", a.record.Amounts["quote_payable"], "cost", a.record.Amounts["cost_snapshot"],
		"result", a.record.Amounts["order_result"])
	want := map[string]string{"quote_payable": "960.00 USD", "cost_snapshot": brcMajor(a.t, a.fig.costA) + " USD",
		"quote_profit": brcMajor(a.t, a.fig.profit) + " USD", "order_result": brcMajor(a.t, a.fig.profit) + " USD (" + a.fig.margin + " %)"}
	for k, v := range want {
		if a.record.Amounts[k] != v {
			a.t.Fatalf("%s is %s, want %s", k, a.record.Amounts[k], v)
		}
	}
}

// APP-T09, the lifecycle half (baseline 18.3 #9, 5.5; design 7.1): the full-package chain with the
// plugin taken out of service around the order. With order.1 active, plugin.disable is INVALID_STATE
// (the plugin is active: enter_readonly first); plugin.enter_readonly drains it; plugin.disable is
// then PLUGIN_IN_USE, and no new apparel document starts — an inquiry, a costing — while the order
// in flight goes on to the end of the chain: purchase, apparel inspection, ratio packing, shipment,
// settlement and close. With the order closed and the inquiry closed, plugin.disable succeeds, and
// the finished quote and order still read with their profile and plugin snapshots.
//
// The style is retired at the same moment (CAT item.retire, NB-08): everything the order still needs
// of it — the matrix, the technical parameters and the dye lot policy of the revision it bound — is
// read to the end.
func TestApparelPluginDrainsAroundAnOrderInFlightAPPT09(t *testing.T) {
	a := newApparelChain(t, cstapi.SourcingFullPackage, bootstrap.PlatformConfig{})
	a.drain = true
	a.run()
}

// lifecycle posts a plugin lifecycle command as admin and returns the status and the answer.
func (a *apparelChain) lifecycle(command string) (int, map[string]any) {
	return a.post(brcAdmin, "ext", plugin.Contract, command, map[string]any{"plugin_id": plugin.ApparelPluginID})
}

// newApparelWork requires that no new apparel document starts: an apparel inquiry is refused and
// so is an evaluation of an apparel costing (PLUGIN_NOT_ENABLED).
func (a *apparelChain) newApparelWork(when string) {
	a.t.Helper()
	a.refused(brcSales, "inq", inqapi.Contract, "rfq.save_draft", map[string]any{"id": "rfq.late", "expected_version": 0,
		"document_profile": "apparel"}, http.StatusUnprocessableEntity, plugin.CodePluginNotEnabled)
	a.refused(brcCostChecker, "cst", cstapi.Contract, "cost_scenario.evaluate", map[string]any{"id": "scenario.B", "expected_version": 1},
		http.StatusUnprocessableEntity, plugin.CodePluginNotEnabled)
	a.fact("when", when)
}

// draining is APP-T09 with order.1 in flight; it does nothing unless the chain drains.
func (a *apparelChain) draining() {
	if !a.drain {
		return
	}
	a.phase = "EXT plugin lifecycle with an order in flight"
	status, out := a.lifecycle(plugin.CommandDisable)
	if status != http.StatusUnprocessableEntity || out["code"] != kernel.CodeInvalidState || !httpHasPath(out, "/args/plugin_id") {
		a.t.Fatalf("plugin.disable from active: %d %v", status, out)
	}
	a.fact("from", plugin.StatusActive, "code", out["code"], "field_errors", out["field_errors"])
	status, out = a.lifecycle(plugin.CommandEnterReadOnly)
	if status != http.StatusOK || out["status"] != plugin.StatusDraining {
		a.t.Fatalf("plugin.enter_readonly: %d %v", status, out)
	}
	if p := a.pluginState(); p["status"] != plugin.StatusDraining {
		a.t.Fatalf("plugin %v", p)
	}
	status, out = a.lifecycle(plugin.CommandDisable)
	if status != http.StatusConflict || out["code"] != plugin.CodePluginInUse {
		a.t.Fatalf("plugin.disable with order.1 active: %d %v", status, out)
	}
	a.fact("from", plugin.StatusDraining, "code", out["code"], "in_flight", "order.1 active")
	a.newApparelWork("draining, order.1 active")
	r := a.cmd(brcMerchandiser, "cat", catapi.Contract, catapi.CommandRetireItem, map[string]any{"id": apparelStyle, "expected_version": 2,
		"reason": "本季停产", "evidence_ids": []string{"tech.pack"}})
	if r["status"] != catapi.StatusRetired {
		a.t.Fatalf("item.retire %v", r)
	}
	a.fact("style", r["status"])
}

// disabled is the end of APP-T09: the order is closed; the inquiry is the last apparel document
// still open; once sales closes it the plugin is disabled, and what was finished stays readable.
func (a *apparelChain) disabled() {
	if !a.drain {
		return
	}
	a.phase = "EXT plugin disabled after the order finished"
	status, out := a.lifecycle(plugin.CommandDisable)
	if status != http.StatusConflict || out["code"] != plugin.CodePluginInUse {
		a.t.Fatalf("plugin.disable with rfq.1 still ready: %d %v", status, out)
	}
	a.fact("in_flight", "rfq.1 ready")
	rfq := a.get(brcSales, "/api/brant/v1/inq/rfqs/rfq.1")
	a.cmd(brcSales, "inq", inqapi.Contract, "rfq.close", map[string]any{"id": "rfq.1", "expected_version": rfq["row_version"],
		"reason": "询价已转订单并已结清"})
	status, out = a.lifecycle(plugin.CommandDisable)
	if status != http.StatusOK || out["status"] != plugin.StatusDisabled {
		a.t.Fatalf("plugin.disable after the order finished: %d %v", status, out)
	}
	if p := a.pluginState(); p["status"] != plugin.StatusDisabled {
		a.t.Fatalf("plugin %v", p)
	}
	a.newApparelWork("disabled")
	// The history reads as before: the quote with both plugin snapshots, the order, the inquiry, an
	// inspection with its apparel checks and the shipment with its ratio packing.
	a.stored()
	if v := a.get(brcSales, "/api/brant/v1/cat/items/"+apparelStyle); brcDig(v, "retirement", "retired_by", "id") != brcMerchandiser ||
		brcDig(v, "revisions", 0, "status") != catapi.StatusConfirmed {
		a.t.Fatalf("the retired style %v", v)
	}
	insp := a.get(brcQC, "/api/brant/v1/qlt/inspections/insp.L4")
	ship := a.get(brcMerchandiser, "/api/brant/v1/ful/shipments/"+a.shipmentID)
	if brcDig(insp, "apparel", "item", "item_id") != apparelStyle || brcDig(ship, "actual_packing", "apparel", "plugin_id") != plugin.ApparelPluginID ||
		ship["document_profile"] != "apparel" {
		a.t.Fatalf("after the plugin is disabled: inspection %v, shipment %v", insp["apparel"], ship["actual_packing"])
	}
	a.fact("plugin", plugin.StatusDisabled, "quote_snapshots", 2, "inspection_checks", "kept", "packing", "kept")
}

// APP-T04 (baseline 2.3, ADR-BR-EXT-003, design 5.1) on the chain's objects, over HTTP, with the
// apparel order active: documents of two profiles do not mix, and every refusal is 422
// DOCUMENT_PROFILE_MISMATCH with the instruction to split the documents by document profile.
//
//   - Rule 1, a line in a document of another profile. The chain's SKUs are cells of the apparel
//     style ST01; GEN01 is a cell of a generic style. An apparel inquiry that also asks for GEN01 and
//     a generic inquiry that also asks for ST01.red.S are refused at that line when they are saved,
//     and neither exists afterwards. A generic quote whose SKU became a cell of an apparel style
//     after its inquiry was confirmed is refused at that line when it is frozen.
//   - Rule 2, a document that answers one of another profile: an apparel quote on a generic inquiry,
//     a generic quote on the chain's apparel inquiry, a generic costing that cites the apparel cost
//     BOM and states a sourcing mode.
//   - Rule 3: one shipment of the chain's apparel order and a generic order of the same customer.
//   - The profile of an inquiry does not change after its first save (ADR-BR-EXT-003): a draft saved
//     as apparel is not saved again without a profile or as generic, nor a generic one as apparel.
func TestApparelAndGenericDocumentsDoNotMixOnTheChainAPPT04(t *testing.T) {
	a := newApparelChain(t, cstapi.SourcingFullPackage, bootstrap.PlatformConfig{})
	a.foundation()
	a.enablePlugin()
	a.front() // with the style
	a.customerReady()
	a.sourcing()
	a.costBOM()
	a.costing()
	a.estimate()
	a.samples()
	a.quote()
	a.acceptance()
	a.order()
	a.phase = "APP-T04: profiles do not mix"
	mismatch := func(actor, bc, contract, command string, args map[string]any, path string) {
		t.Helper()
		status, out := a.post(actor, bc, contract, command, args)
		if status != http.StatusUnprocessableEntity || out["code"] != plugin.CodeDocumentProfileMismatch || !httpHasPath(out, path) ||
			brcDig(out, "field_errors", 0, "reason") != "Split the documents by document profile" {
			t.Fatalf("%s %s: want 422 DOCUMENT_PROFILE_MISMATCH at %s, got %d %v", bc, command, path, status, out)
		}
		a.fact("code", out["code"], "field_errors", out["field_errors"])
	}
	inquiry := func(id, profile string, skus ...string) map[string]any {
		var lines []any
		for i, sku := range skus {
			lines = append(lines, map[string]any{"line_id": fmt.Sprintf("L%d", i+1), "sku_id": sku, "quantity": "10", "uom": "PCS",
				"source_id": "source.1", "locator": "补充询价"})
		}
		args := map[string]any{"id": id, "expected_version": 0, "customer_id": "customer.1", "contact_id": "contact.1",
			"source_ids": []string{"source.1"}, "lines": lines}
		if profile != "" {
			args["document_profile"] = profile
		}
		return args
	}

	// GEN01, a SKU of a generic style. (CAT asks the fabric parameters of every style.)
	a.cmd(brcSales, "cat", catapi.Contract, "sku.save_draft", map[string]any{"id": "GEN01", "expected_version": 0, "name": "GEN01", "base_uom": "PCS"})
	a.cmd(brcSales, "cat", catapi.Contract, "sku.confirm", map[string]any{"id": "GEN01", "expected_version": 1, "evidence_ids": []string{"source.1"}})
	value := func(v, unit string) map[string]any {
		return map[string]any{"value": v, "unit": unit, "measured": true, "source_evidence_id": "tech.pack"}
	}
	style := func(id, code, profile string) {
		a.cmd(brcSales, "cat", catapi.Contract, "item.save_draft", map[string]any{"id": id, "expected_version": 0,
			"document_profile": profile, "style_code": code, "fabric_composition": "polyester", "fabric_width": value("150", catapi.UnitCentimetre),
			"fabric_gsm": value("120", catapi.UnitGSM), "warp_shrinkage": value("1", catapi.UnitPercent), "weft_shrinkage": value("1", catapi.UnitPercent),
			"dye_lot_policy": catapi.DyeLotNone, "variants": []any{map[string]any{"color_code": "one", "size_code": "one", "sku_id": "GEN01",
				"spec_revision": 1}}})
		a.cmd(brcMerchandiser, "cat", catapi.Contract, "item.confirm", map[string]any{"id": id, "expected_version": 1, "revision": 1,
			"evidence_ids": []string{"source.1"}})
	}
	style("item.gen", "GEN", catapi.ProfileGeneric)

	// Rule 1 at the inquiry: the line that is of the other profile, in both directions.
	mismatch(brcSales, "inq", inqapi.Contract, "rfq.save_draft", inquiry("rfq.mix.a", "apparel", "ST01.red.S", "GEN01"), "/args/lines/1/sku_id")
	mismatch(brcSales, "inq", inqapi.Contract, "rfq.save_draft", inquiry("rfq.mix.g", "", "GEN01", "ST01.red.S"), "/args/lines/1/sku_id")
	for _, id := range []string{"rfq.mix.a", "rfq.mix.g"} {
		a.read(brcSales, "/api/brant/v1/inq/rfqs/"+id, http.StatusNotFound)
	}

	// A generic inquiry of the same customer for ten pieces of GEN01, and its costing.
	a.cmd(brcSales, "inq", inqapi.Contract, "rfq.save_draft", inquiry("rfq.g", "", "GEN01"))
	a.cmd(brcSales, "inq", inqapi.Contract, "rfq.confirm_scope", map[string]any{"id": "rfq.g", "expected_version": 1, "evidence_ids": []string{"source.1"}})
	generic := map[string]any{"rfq_id": "rfq.g", "row_version": 2}
	tax := func(side string) map[string]any {
		return a.config("tax_application", side+".GEN01", map[string]any{"name": side + " GEN01", "side": side, "subject_kind": polapi.SubjectSKU,
			"subject_id": "GEN01", "tax_profile": a.zero, "jurisdiction": "CN", "basis_note": "synthetic"})
	}
	line := brcMap(a.offerLines("5.00")[0])
	line["sku"], line["tax_application_ref"] = map[string]any{"sku_id": "GEN01", "spec_revision": 1}, tax(polapi.TaxSidePurchase)
	line["moq"] = map[string]any{"quantity": "1", "unit_ref": a.pcs, "scope": supapi.MOQScopeSKU}
	a.cmd(brcBuyer, "sup", supapi.Contract, "supplier_offer.save_draft", map[string]any{"id": "offer.G", "expected_version": 0,
		"data": map[string]any{"supplier": map[string]any{"party_id": "supplier.A", "row_version": 2}, "rfq": generic, "rfq_line_ids": []string{"L1"},
			"origin": map[string]any{"kind": supapi.OriginUnsolicited}, "valid_from": kernel.FormatTimestamp(a.from),
			"valid_until": kernel.FormatTimestamp(a.until), "lines": []any{line},
			"evidence": []any{map[string]any{"source_id": "supplier.quotes", "locator": "supplier.A 报价"}}}})
	a.cmd(brcCostChecker, "sup", supapi.Contract, "supplier_offer.verify", map[string]any{"id": "offer.G", "expected_version": 1,
		"working_revision": 1, "evidence": []any{map[string]any{"source_id": "evidence", "locator": "核实依据 offer.G"}}})
	a.cmd(brcBuyer, "cst", cstapi.Contract, "costing_context.save_draft", map[string]any{"id": "context.g", "expected_version": 0,
		"data": map[string]any{"rfq_ref": map[string]any{"id": "rfq.g", "row_version": 2}, "context_kind": cstapi.ContextActual,
			"lines":                    []any{map[string]any{"line_id": "L1", "sku_id": "GEN01", "sku_spec_revision": 1, "quantity": "10", "unit_ref": a.pcs}},
			"calculation_currency_ref": a.usd, "pricing_policy_ref": a.policy,
			"comparison_basis": map[string]any{"specification_basis": "GEN-01", "named_place_ref": a.place,
				"required_fee_type_refs": []any{}, "tax_basis": "synthetic_zero_nonrecoverable", "cost_basis": cstapi.CostBasisNominalDirect,
				"sales_trade_terms_ref": a.trade, "sales_payment_terms_ref": a.payment,
				"delivery": map[string]any{"kind": cstapi.DeliveryFixed, "date": "2027-01-31", "milestone": cstapi.MilestoneHandover,
					"place_ref": a.place, "time_zone": "Asia/Shanghai"}}}})
	a.cmd(brcCostChecker, "cst", cstapi.Contract, "costing_context.verify", map[string]any{"id": "context.g", "expected_version": 1,
		"working_revision": 1, "evidence": []any{map[string]any{"source_id": "source.1", "locator": "补充询价"}}})
	scenario := func() map[string]any {
		return map[string]any{"context_ref": map[string]any{"context_id": "context.g", "revision": 1},
			"allocations": []any{map[string]any{"rfq_line_id": "L1", "purchase_quantity": "10", "purchase_unit_ref": a.pcs,
				"source": map[string]any{"kind": cstapi.SupplySupplierOffer, "id": "offer.G", "revision": 1, "condition_line_id": "OL1"}}},
			"logistics_offer_refs": []any{}, "selection_reason": "补充询价：supplier.A 报价"}
	}
	// Rule 2: a generic costing that cites the apparel cost BOM.
	crossed := scenario()
	crossed["cost_bom_ref"], crossed["sourcing_mode"] = map[string]any{"bom_id": apparelBOM, "revision": 1}, cstapi.SourcingFullPackage
	a.cmd(brcBuyer, "cst", cstapi.Contract, "cost_scenario.save_draft", map[string]any{"id": "scenario.g", "expected_version": 0, "data": crossed})
	mismatch(brcCostChecker, "cst", cstapi.Contract, "cost_scenario.evaluate", map[string]any{"id": "scenario.g", "expected_version": 1}, "/args/data/cost_bom_ref")
	a.cmd(brcBuyer, "cst", cstapi.Contract, "cost_scenario.save_draft", map[string]any{"id": "scenario.g", "expected_version": 1, "data": scenario()})
	e := a.cmd(brcCostChecker, "cst", cstapi.Contract, "cost_scenario.evaluate", map[string]any{"id": "scenario.g", "expected_version": 2})
	evaluation := a.get(brcCostChecker, "/api/brant/v1/cst/cost_evaluations/"+brcStr(e["object_id"]))
	f := a.cmd(brcCostChecker, "cst", cstapi.Contract, "cost_snapshot.freeze", map[string]any{"scenario_id": "scenario.g", "expected_version": 2,
		"evaluation_id": evaluation["evaluation_id"], "result_hash": evaluation["result_hash"], "selection_reason": "补充询价成本已核实"})
	snapshot := map[string]any{"snapshot_id": f["object_id"], "result_hash": evaluation["result_hash"]}

	// Rule 2: the quotes. small is quote.1's draft on the generic inquiry: its one line, of GEN01.
	sale := tax(polapi.TaxSideSales)
	small := func(profile string) map[string]any {
		data, _ := a.quoteData()
		data["rfq_ref"], data["cost_snapshot_ref"] = generic, snapshot
		first := brcMap(brcList(data["lines"])[0])
		first["quantity"], first["sku_ref"], first["tax_application_ref"] = "10", map[string]any{"sku_id": "GEN01", "spec_revision": 1}, sale
		data["lines"] = []any{first}
		if profile == "" {
			delete(data, "document_profile")
		}
		return data
	}
	mismatch(brcSales, "trd", trdapi.Contract, "quote.save_draft", map[string]any{"quote_id": "quote.x1", "expected_version": 0, "data": small("apparel")},
		"/args/data/document_profile")
	onApparel, proof := a.quoteData()
	delete(onApparel, "document_profile")
	mismatch(brcSales, "trd", trdapi.Contract, "quote.save_draft", map[string]any{"quote_id": "quote.x2", "expected_version": 0, "data": onApparel},
		"/args/data/document_profile")
	for _, id := range []string{"quote.x1", "quote.x2"} {
		a.read(brcSales, "/api/brant/v1/trd/quotes/"+id, http.StatusNotFound)
	}

	// The generic quote, its acceptance and the generic order of the same customer.
	const trd = trdapi.Contract
	a.cmd(brcSales, "trd", trd, "quote.save_draft", map[string]any{"quote_id": "quote.g", "expected_version": 0, "data": small("")})
	a.cmd(brcSales, "trd", trd, "quote.freeze", map[string]any{"quote_id": "quote.g", "expected_version": 1, "working_revision": 1})
	q := a.get(brcSales, "/api/brant/v1/trd/quotes/quote.g")
	hash := brcStr(brcDig(q, "revisions", 0, "business_hash"))
	if q["document_profile"] != "generic" || len(brcList(q["plugin_snapshots"])) != 0 {
		t.Fatalf("the generic quote %v with the plugin snapshots %v", q["document_profile"], q["plugin_snapshots"])
	}
	a.cmd(brcSales, "trd", trd, "quote.submit_review", map[string]any{"quote_id": "quote.g", "expected_version": 2, "business_revision": 1,
		"review_request_id": "review.quote.g", "target_command": trdapi.TargetActivate})
	a.cmd(brcQuoteReviewer, "trd", trd, "quote.review.decide", map[string]any{"quote_id": "quote.g", "expected_version": 3,
		"review_request_id": "review.quote.g", "business_hash": hash, "decision": trdapi.DecisionApprove, "approval_id": "approval.quote.g",
		"expires_at": kernel.FormatTimestamp(time.Now().Add(24 * time.Hour)), "reason": "内容核对无误", "evidence": proof})
	a.cmd(brcSales, "trd", trd, "quote.activate", map[string]any{"quote_id": "quote.g", "expected_version": 4, "business_revision": 1,
		"approval_id": "approval.quote.g", "expected_approval_effectivity_version": 1})
	a.source(brcSales, "mail.g", "合成客户邮件：确认接受补充报价（GEN01，10 PCS）。")
	a.cmd(brcSales, "trd", trd, "quote.response.record", map[string]any{"response_id": "response.g", "quote_id": "quote.g",
		"business_revision": 1, "business_hash": hash, "classification": trdapi.ClassificationFullUnconditional, "summary": "客户回复：全部接受",
		"source_ref": map[string]any{"source_id": "mail.g", "locator": "response.g"}, "received_at": kernel.FormatTimestamp(time.Now()),
		"received_at_basis": trdapi.ArrivalChannelServer})
	a.cmd(brcVerifier, "trd", trd, "quote.response.verify", map[string]any{"response_id": "response.g", "acceptance_id": "acceptance.g",
		"business_revision": 1, "business_hash": hash, "customer_ref": map[string]any{"party_id": "customer.1", "revision": a.customerRevision},
		"contact_ref": map[string]any{"contact_id": "contact.1", "row_version": 2}, "line_ids": []string{"L1"}})
	a.cmd(brcSales, "trd", trd, "order.prepare", map[string]any{"order_id": "order.g", "quote_id": "quote.g", "business_revision": 1,
		"business_hash": hash, "acceptance_id": "acceptance.g"})
	if o := a.get(brcSales, "/api/brant/v1/trd/orders/order.g"); o["document_profile"] != "generic" {
		t.Fatalf("order.g is %v", o["document_profile"])
	}

	// Rule 3: one shipment of the apparel order and the generic order, refused before anything is prepared.
	mismatch(brcMerchandiser, "ful", fulapi.Contract, fulapi.CommandPrepareShipment, map[string]any{"shipment_id": "shipment.mix", "order_id": "order.1",
		"order_ids": []string{"order.1", "order.g"}, "route": fulapi.RouteSupplierDirect, "lines": []any{map[string]any{"line_id": "S1",
			"order_line_id": "L1", "quantity": "1", "supplier_delivery": map[string]any{"delivery_id": "delivery.1", "line_id": "L1", "version": 1},
			"quality_release_id": "rel.L1"}}}, "/args/order_id")
	a.read(brcMerchandiser, "/api/brant/v1/ful/shipments/shipment.mix", http.StatusNotFound)

	// Rule 1 at the quote: a second generic quote of GEN01 is drafted; GEN01 then becomes a cell of an
	// apparel style as well; the draft is not frozen, and no new generic inquiry asks for GEN01.
	a.cmd(brcSales, "trd", trd, "quote.save_draft", map[string]any{"quote_id": "quote.late", "expected_version": 0, "data": small("")})
	style("item.gen.apparel", "GENA", catapi.ProfileApparel)
	mismatch(brcSales, "trd", trd, "quote.freeze", map[string]any{"quote_id": "quote.late", "expected_version": 1, "working_revision": 1},
		"/args/data/lines/0/sku_ref")
	mismatch(brcSales, "inq", inqapi.Contract, "rfq.save_draft", inquiry("rfq.g2", "", "GEN01"), "/args/lines/0/sku_id")

	// The profile of an inquiry is set at its first save.
	fixed := func(args map[string]any, stored, stated string) {
		t.Helper()
		status, out := a.post(brcSales, "inq", inqapi.Contract, "rfq.save_draft", args)
		reason := brcStr(brcDig(out, "field_errors", 0, "reason"))
		if status != http.StatusUnprocessableEntity || out["code"] != plugin.CodeDocumentProfileMismatch || !httpHasPath(out, "/args/document_profile") ||
			!strings.Contains(reason, "set at its first save and does not change") || !strings.Contains(reason, "a new inquiry is needed") {
			t.Fatalf("a save of an inquiry first saved as %s that states %s: %d %v", stored, stated, status, out)
		}
		a.fact("code", out["code"], "field_errors", out["field_errors"])
	}
	a.cmd(brcSales, "inq", inqapi.Contract, "rfq.save_draft", map[string]any{"id": "rfq.draft.a", "expected_version": 0, "document_profile": "apparel"})
	fixed(map[string]any{"id": "rfq.draft.a", "expected_version": 1}, "apparel", "generic")
	fixed(map[string]any{"id": "rfq.draft.a", "expected_version": 1, "document_profile": "generic"}, "apparel", "generic")
	a.cmd(brcSales, "inq", inqapi.Contract, "rfq.save_draft", map[string]any{"id": "rfq.draft.g", "expected_version": 0})
	fixed(map[string]any{"id": "rfq.draft.g", "expected_version": 1, "document_profile": "apparel"}, "generic", "apparel")
	a.cmd(brcSales, "inq", inqapi.Contract, "rfq.save_draft", map[string]any{"id": "rfq.draft.g", "expected_version": 1})
	// The RFQ's read states the profile of an apparel inquiry and none of a generic one.
	if v := a.get(brcSales, "/api/brant/v1/inq/rfqs/rfq.draft.a"); v["document_profile"] != "apparel" || v["row_version"] != float64(1) {
		t.Fatalf("rfq.draft.a after the refused saves: %v at row version %v", v["document_profile"], v["row_version"])
	}
	if v := a.get(brcSales, "/api/brant/v1/inq/rfqs/rfq.draft.g"); v["document_profile"] != nil || v["row_version"] != float64(2) {
		t.Fatalf("rfq.draft.g: %v at row version %v", v["document_profile"], v["row_version"])
	}
}
