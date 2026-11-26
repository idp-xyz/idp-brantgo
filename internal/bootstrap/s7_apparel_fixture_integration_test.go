//go:build integration

package bootstrap_test

import (
	"strings"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
)

// What an apparel costing and an apparel quote need since S7-03, as the fixtures of this suite make
// it: a confirmed apparel style whose matrix holds the quoted SKU, a material priced by verified
// purchase terms, a verified cost BOM bound to the style, and an approved pp_sample (the default
// company policy, APP-D01). The tests of the plugin itself build their own in
// s7_apparel_plugin_integration_test.go.

// metre returns the POL unit M (length, two decimals), published once.
func (w *scenWorld) metre() polapi.ConfigRef {
	w.t.Helper()
	if w.m.ConfigID == "" {
		w.m = w.configure(w.author, w.reviewer, polapi.KindUnit, "M", 0, w.win.from, time.Time{},
			polapi.ConfigData{Unit: &polapi.Unit{Code: "M", Name: "米", Dimension: polapi.DimensionLength, Precision: 2}}, true)
	}
	return w.m
}

// materialOffer verifies supplier offer id that prices SKU material flat at price USD per unit. SUP
// holds a supplier offer only in answer to an RFQ that asks for the SKU, so the material is asked for
// by an inquiry of its own, rfq.<id>.
func (w *scenWorld) materialOffer(id, material, price string, unit polapi.ConfigRef) supapi.SupplyConditionRef {
	w.t.Helper()
	rfq := "rfq." + id
	saved, err := w.c.INQ.SaveRfq(w.author, inqapi.SaveRfq{IdempotencyKey: w.key(), RfqID: rfq, CustomerID: "customer.1", ContactID: "contact.1",
		SourceIDs: []string{"src.1"}, UnresolvedFields: []string{},
		Lines: []inqapi.RfqLine{{LineID: "L1", SkuID: material, Quantity: "1000", UOM: "PCS", SourceID: "src.1", Locator: "第1段"}}})
	w.must(err)
	ready, err := w.c.INQ.ConfirmRfqScope(w.author, inqapi.ConfirmRfqScope{IdempotencyKey: w.key(), RfqID: rfq, ExpectedVersion: saved.RowVersion,
		EvidenceIDs: []string{"src.1"}})
	w.must(err)
	l := w.line()
	l.ID, l.Sku = "ML1", &supapi.SkuRef{SkuID: material, SpecRevision: 1}
	l.PurchaseUnitRef, l.PriceUnitRef, l.TierUnitRef = cref(unit), cref(unit), cref(unit)
	l.Tiers = []supapi.Tier{{LowerInclusive: "0", UnitPrice: price}}
	l.MOQ = &supapi.MOQ{Quantity: "1", UnitRef: cref(unit), Scope: supapi.MOQScopeSKU}
	l.TaxApplicationRef = cref(w.configure(w.author, w.reviewer, polapi.KindTaxApplication, "tax."+material, 0, w.win.from, time.Time{},
		polapi.ConfigData{TaxApplication: &polapi.TaxApplication{Name: material, Side: polapi.TaxSidePurchase, SubjectKind: polapi.SubjectSKU,
			SubjectID: material, PartyID: "supplier.1", TaxProfile: w.tax, Jurisdiction: "CN", BasisNote: "synthetic"}}, true))
	o := w.offer()
	o.Rfq, o.Lines = &supapi.RfqRef{RfqID: rfq, RowVersion: ready.RowVersion}, []supapi.ConditionLine{l}
	return w.verified(supapi.KindSupplierOffer, id, o)
}

// style confirms apparel style id with code and cells; its fabric width is measured.
func (w *scenWorld) style(id, code, width string, cells ...catapi.ItemVariant) {
	w.t.Helper()
	param := func(value, unit string) catapi.MeasuredValue {
		return catapi.MeasuredValue{Value: value, Unit: unit, Measured: true, SourceEvidenceID: "src.1"}
	}
	saved, err := w.c.CAT.SaveItem(w.author, catapi.SaveItem{IdempotencyKey: w.key(), ItemID: id, DocumentProfile: catapi.ProfileApparel,
		StyleCode: code, FabricComposition: "棉针织", FabricWidth: catapi.MeasuredValue{Value: width, Unit: catapi.UnitCentimetre,
			Measured: !w.estimatedWidth, SourceEvidenceID: "src.1"}, FabricGSM: param("180", catapi.UnitGSM),
		WarpShrinkage: param("3", catapi.UnitPercent), WeftShrinkage: param("2", catapi.UnitPercent), DyeLotPolicy: catapi.DyeLotNone,
		SizeChartEvidenceID: "src.1", Variants: cells})
	w.must(err)
	_, err = w.c.CAT.ConfirmItem(w.reviewer, catapi.ConfirmItem{IdempotencyKey: w.key(), ItemID: id, ExpectedVersion: saved.RowVersion,
		Revision: 1, EvidenceIDs: []string{"src.1"}})
	w.must(err)
}

// verifiedBOM saves d as cost BOM id and has the reviewer verify it; it returns the root version.
func (w *scenWorld) verifiedBOM(id string, d cstapi.CostBOMData) int64 {
	w.t.Helper()
	saved, err := w.c.CST.SaveCostBOM(w.author, cstapi.SaveCostBOM{IdempotencyKey: w.key(), BomID: id, Data: d})
	w.must(err)
	verified, err := w.c.CST.VerifyCostBOM(w.reviewer, cstapi.VerifyCostBOM{IdempotencyKey: w.key(), BomID: id, ExpectedVersion: saved.RowVersion, Revision: 1})
	w.must(err)
	return verified.RowVersion
}

// approvedSample approves stage for SKU sku at its specification revision spec.
func (w *scenWorld) approvedSample(id, sku string, spec int64, stage string) catapi.Receipt {
	w.t.Helper()
	saved, err := w.c.CAT.SaveSample(w.author, catapi.SaveSample{IdempotencyKey: w.key(), SampleApprovalID: id, SkuID: sku, SpecRevision: spec,
		SampleStage: stage, TechPackSHA256: strings.Repeat("cd", 32), EvidenceIDs: []string{"evidence"}})
	w.must(err)
	approved, err := w.c.CAT.ApproveSample(w.reviewer, catapi.ApproveSample{IdempotencyKey: w.key(), SampleApprovalID: id,
		ExpectedVersion: saved.RowVersion, Revision: 1, EvidenceIDs: []string{"evidence"}})
	w.must(err)
	return approved
}

// apparelSKU is the SKU of the fixture's apparel documents: the red M cell of style ST01. The
// generic documents of the worlds sell sku.1, which is a cell of no apparel style: a document has
// one profile, and a SKU of an apparel style is sold on apparel documents only (design 5.1 rule 1).
const apparelSKU = "sku.apparel"

// apparelBasis makes, once, what the fixture's apparel costing rests on: the SKU apparelSKU
// (specification revision 1), style ST01 with it as its red M cell, the purchase and sales tax
// applications of the SKU, a trim priced at 2.00 USD per metre, and the verified cost BOM
// bom.apparel of the style (0.05 M per piece: 6 M on 120 pieces, 12.00 USD when the scenario is
// cut_make_trim; the fixture's own scenario is a full package and takes no cost from it).
func (w *scenWorld) apparelBasis() cstapi.ScenarioBOMRef {
	w.t.Helper()
	if w.apparelBOM != nil {
		return *w.apparelBOM
	}
	w.sku(w.author, "trim.1", true, "src.1")
	terms := w.materialOffer("offer.trim", "trim.1", "2", w.metre())
	w.sku(w.author, apparelSKU, true, "src.1")
	w.style("item.st01", "ST01", "150", catapi.ItemVariant{ColorCode: "red", SizeCode: "M", SkuID: apparelSKU, SpecRevision: 1})
	for side, id := range map[string]string{polapi.TaxSidePurchase: "tax.goods.apparel", polapi.TaxSideSales: "tax.sale.apparel"} {
		app := polapi.TaxApplication{Name: side + " " + apparelSKU, Side: side, SubjectKind: polapi.SubjectSKU, SubjectID: apparelSKU,
			TaxProfile: w.tax, Jurisdiction: "CN", BasisNote: "synthetic"}
		if side == polapi.TaxSidePurchase {
			app.PartyID = "supplier.1"
		}
		ref := w.configure(w.author, w.reviewer, polapi.KindTaxApplication, id, 0, w.win.from, time.Time{}, polapi.ConfigData{TaxApplication: &app}, true)
		if side == polapi.TaxSidePurchase {
			w.apparelGoods = ref
		} else {
			w.apparelSale = ref
		}
	}
	w.verifiedBOM("bom.apparel", cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item.st01",
		Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M",
			GradingMode: cstapi.GradingUniform, ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1", Measured: true,
			FormulaBasis: cstapi.FormulaDirect, Supply: &cstapi.SupplyRef{Kind: terms.Kind, ID: terms.ID, Revision: terms.Revision}}}})
	w.apparelBOM = &cstapi.ScenarioBOMRef{BomID: "bom.apparel", Revision: 1}
	return *w.apparelBOM
}
