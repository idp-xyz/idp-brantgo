package application

import (
	"context"
	"slices"
	"testing"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func refusalCode(f industryFacts) string {
	if f.refusal == nil {
		return "OK"
	}
	rej, ok := kernel.AsRejection(f.refusal("/args/data"))
	if !ok {
		return "ERROR"
	}
	return rej.Code + " " + rej.Fields[0].Path
}

// Review finding 1 (ADR-BR-EXT-005): an industry quote without a cost basis is refused at both
// stages, never validated with no BOM. At a freeze the basis is the estimate of the cost snapshot
// the freezer read: a snapshot without an estimate (frozen before cost.estimate.v1, or one the
// freezer does not read) has none. At an activation it is the basis the freeze sealed: a revision
// frozen without one has none, and CST is not asked.
func TestAnIndustryQuoteWithoutACostBasisIsRefused(t *testing.T) {
	d := quote.Data{Lines: []quote.Line{{LineID: "L1", RfqLineID: "L1", Sku: quote.SkuRef{SkuID: "sku.1", SpecRevision: 1}}}}
	policy, rfq := &polapi.PricingPolicy{}, &inqapi.RfqRef{RfqID: "rfq.1"}
	// The zero Service has no upstream: a read of CST, CAT, POL or INQ here would panic.
	facts := func(snapshot *cstapi.ResolvedSnapshot, sealed *quote.PluginBasis, stage string) industryFacts {
		t.Helper()
		f, err := Service{}.industryFacts(context.Background(), d, policy, rfq, snapshot, sealed, stage, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	const ineligible = cstapi.CodeCostSnapshotIneligible + " /args/data/cost_snapshot_ref"
	if got := refusalCode(facts(nil, nil, quote.StageFreeze)); got != ineligible {
		t.Fatalf("a freeze without a readable snapshot: %s", got)
	}
	if got := refusalCode(facts(&cstapi.ResolvedSnapshot{}, nil, quote.StageFreeze)); got != ineligible {
		t.Fatalf("a freeze on a snapshot without an estimate: %s", got)
	}
	if got := refusalCode(facts(&cstapi.ResolvedSnapshot{Estimate: &cstapi.EvaluatedEstimate{}}, nil, quote.StageActivate)); got != ineligible {
		t.Fatalf("an activation of a revision frozen without a sealed basis reads CST's estimate instead: %s", got)
	}

	// A sealed basis is what the activation guards; nothing else is consulted for it.
	sealed := &quote.PluginBasis{BomID: "bom.1", Revision: 1, ContentSHA256: "h", Path: "/cost_snapshot_ref",
		Lines: []quote.PluginBasisLine{{RfqLineID: "L1", SkuID: "sku.1"}}}
	f := facts(nil, sealed, quote.StageActivate)
	if f.refusal != nil || f.basis != sealed {
		t.Fatalf("an activation on its sealed basis: %s", refusalCode(f))
	}
	var g guarded
	g.bindCostBOMs(f, d)
	if len(g.boms) != 1 || g.boms[0].ref.BomID != "bom.1" || g.boms[0].ref.ContentSHA256 != "h" || g.judged == nil || g.boms[0].path != "/cost_snapshot_ref" {
		t.Fatalf("the sealed BOM is not what the guard is bound to: %+v", g.boms)
	}
}

// Review finding 3: the cost is stale when the style it was estimated from moved: another confirmed
// revision, another content hash, another size or colour for the SKU, a line that was not
// estimated, or a style the caller does not read.
func TestACostEstimatedFromAnotherStyleRevisionIsStale(t *testing.T) {
	d := quote.Data{Lines: []quote.Line{{LineID: "Q1", RfqLineID: "L1", Sku: quote.SkuRef{SkuID: "sku.1", SpecRevision: 1}}}}
	basis := &quote.PluginBasis{BomID: "bom.1", Revision: 1, StyleID: "item.1", StyleRevision: 1, StyleHash: "s1",
		Lines: []quote.PluginBasisLine{{RfqLineID: "L1", SkuID: "sku.1", ColorCode: "red", SizeCode: "M"}}}
	cell := catapi.StyleCell{SkuID: "sku.1", ItemID: "item.1", Revision: 1, ContentHash: "s1", ColorCode: "red", SizeCode: "M"}
	with := func(edit func(*catapi.StyleCell)) string {
		c := cell
		edit(&c)
		f := industryFacts{basis: basis, cells: map[string][]catapi.StyleCell{"sku.1": {c}}}
		f.refusal = f.staleStyle(d)
		return refusalCode(f)
	}
	const stale = api.CodeReferenceStale + " /args/data/cost_snapshot_ref"
	if got := with(func(*catapi.StyleCell) {}); got != "OK" {
		t.Fatalf("the style as estimated: %s", got)
	}
	for name, edit := range map[string]func(*catapi.StyleCell){
		"another revision": func(c *catapi.StyleCell) { c.Revision = 2 },
		"another content":  func(c *catapi.StyleCell) { c.ContentHash = "s2" }, // the fabric width, say
		"another size":     func(c *catapi.StyleCell) { c.SizeCode = "3XL" },
		"another colour":   func(c *catapi.StyleCell) { c.ColorCode = "blue" },
		"another style":    func(c *catapi.StyleCell) { c.ItemID = "item.2" },
	} {
		if got := with(edit); got != stale {
			t.Fatalf("%s: %s", name, got)
		}
	}
	unread := industryFacts{basis: basis, cells: map[string][]catapi.StyleCell{}}
	unread.refusal = unread.staleStyle(d)
	if got := refusalCode(unread); got != stale {
		t.Fatalf("a style the caller does not read: %s", got)
	}
	other := d
	other.Lines = []quote.Line{{LineID: "Q1", RfqLineID: "L9", Sku: quote.SkuRef{SkuID: "sku.1", SpecRevision: 1}}}
	lone := industryFacts{basis: basis, cells: map[string][]catapi.StyleCell{"sku.1": {cell}}}
	lone.refusal = lone.staleStyle(other)
	if got := refusalCode(lone); got != stale {
		t.Fatalf("a line that was not estimated: %s", got)
	}
}

// A quote whose cost was estimated from one cost BOM for each of two styles (NB-03) is guarded
// against both, each with the sizes of its own lines; the quote may cite either; and a style that
// moved makes the lines of that style stale, not the other's.
func TestAQuoteOfTwoStylesIsHeldToTheCostBOMOfEach(t *testing.T) {
	line := func(id string) quote.Line {
		return quote.Line{LineID: "Q" + id, RfqLineID: "L" + id, Sku: quote.SkuRef{SkuID: "sku." + id, SpecRevision: 1}}
	}
	estimate := func(bom, item string, lines ...cstapi.EstimatedLine) cstapi.EvaluatedEstimate {
		return cstapi.EvaluatedEstimate{SourcingMode: "cut_make_trim", BOM: cstapi.EvaluatedBOM{BomID: bom, Revision: 1}, BOMHash: "h." + bom, StyleID: item,
			StyleRev: 1, StyleHash: "s." + item, Lines: lines}
	}
	first := estimate("bom.b", "item.b", cstapi.EstimatedLine{LineID: "L1", SkuID: "sku.1", ColorCode: "red", SizeCode: "M"},
		cstapi.EstimatedLine{LineID: "L3", SkuID: "sku.3", ColorCode: "red", SizeCode: "XL"})
	snapshot := &cstapi.ResolvedSnapshot{Estimate: &first, FurtherEstimates: []cstapi.EvaluatedEstimate{
		estimate("bom.a", "item.a", cstapi.EstimatedLine{LineID: "L2", SkuID: "sku.2", ColorCode: "blue", SizeCode: "S"})}}
	d := quote.Data{Lines: []quote.Line{line("1"), line("2"), line("3")}}
	read := func(d quote.Data) industryFacts {
		t.Helper()
		f, err := Service{}.industryFacts(context.Background(), d, &polapi.PricingPolicy{}, &inqapi.RfqRef{RfqID: "rfq.1"}, snapshot, nil, quote.StageFreeze, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	f := read(d)
	var g guarded
	g.bindCostBOMs(f, d)
	if len(g.boms) != 2 || g.boms[0].ref.BomID != "bom.b" || !slices.Equal(g.boms[0].sizes, []string{"M", "XL"}) || g.boms[0].path != "/cost_snapshot_ref" ||
		g.boms[1].ref != (quote.CostBOMRef{BomID: "bom.a", Revision: 1, ContentSHA256: "h.bom.a"}) || !slices.Equal(g.boms[1].sizes, []string{"S"}) {
		t.Fatalf("guarded %+v", g.boms)
	}
	// The citation is of either style's cost BOM, and of no other.
	cites := d
	cites.CostBOM = &quote.CostBOMRef{BomID: "bom.a", Revision: 1}
	if b := read(cites).basis; b.Path != "/cost_snapshot_ref" || b.Further[0].Path != "/cost_bom_ref" {
		t.Fatalf("paths %s and %s", b.Path, b.Further[0].Path)
	}
	cites.CostBOM = &quote.CostBOMRef{BomID: "bom.c", Revision: 1}
	if got := refusalCode(read(cites)); got != kernel.CodeReferenceInvalid+" /args/data/cost_bom_ref" {
		t.Fatalf("another cost BOM cited: %s", got)
	}

	cells := func() map[string][]catapi.StyleCell {
		return map[string][]catapi.StyleCell{
			"sku.1": {{SkuID: "sku.1", ItemID: "item.b", Revision: 1, ContentHash: "s.item.b", ColorCode: "red", SizeCode: "M"}},
			"sku.2": {{SkuID: "sku.2", ItemID: "item.a", Revision: 1, ContentHash: "s.item.a", ColorCode: "blue", SizeCode: "S"}},
			"sku.3": {{SkuID: "sku.3", ItemID: "item.b", Revision: 1, ContentHash: "s.item.b", ColorCode: "red", SizeCode: "XL"}}}
	}
	stale := func(edit func(map[string][]catapi.StyleCell)) string {
		c := cells()
		edit(c)
		facts := industryFacts{basis: f.basis, cells: c}
		if refusal := facts.staleStyle(d); refusal != nil {
			rej, _ := kernel.AsRejection(refusal("/args/data"))
			return rej.Code + " " + rej.Fields[0].Reason[:7]
		}
		return "OK"
	}
	if got := stale(func(map[string][]catapi.StyleCell) {}); got != "OK" {
		t.Fatalf("both styles as estimated: %s", got)
	}
	if got := stale(func(c map[string][]catapi.StyleCell) { c["sku.2"][0].Revision = 2 }); got != api.CodeReferenceStale+" Line 1:" {
		t.Fatalf("the second style moved: %s", got)
	}
	if got := stale(func(c map[string][]catapi.StyleCell) { c["sku.2"][0].ItemID = "item.b" }); got != api.CodeReferenceStale+" Line 1:" {
		t.Fatalf("a line now of the other style: %s", got)
	}
}
