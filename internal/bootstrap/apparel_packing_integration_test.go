//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/plugins/apparel"
)

// WBS S7-03 on PostgreSQL 16: packing an apparel shipment by size ratio, carton specification and
// container capacity (apparel design 5.4, APP-D04, APP-D06; APP-T10 packing half, APP-T13 container
// half), and a generic shipment that packs as before.
//
// The world is the FUL suite's (ful_integration_test.go): TRD's order world with QLT on an in-memory
// port to PUR and FUL on an in-memory Deliveries port. Its order is the S7-01 fixture's apparel
// order (order.apparel: 120 PCS of sku.1 on line L1) or, for the generic tests, order.quote.1. FUL
// is built with the apparel plugin's packing validator and the composition root's read of CAT's
// style matrix; CAT holds the style ST01 whose confirmed matrix maps sku.1 to RED / M, and POL the
// container_spec container.40hq at the design's example of 68 CBM and 26,000 KG. The fixture has one
// SKU, so a ratio here names one size; ratios over several sizes and colours are the validator's
// unit vectors (internal/plugins/apparel).

type packingWorld struct {
	*fulWorld
	hq polapi.ConfigRef
}

// fulWith builds a FUL module on the world with validator and styles as its two S7-03 ports.
func (w *fulWorld) fulWith(validator plugin.PackingValidator, styles ful.Styles) *ful.Module {
	w.t.Helper()
	db, err := bentopg.NewDB(pgtest.AppPool(w.t))
	w.must(err)
	q := w.trdWorld
	m, err := ful.New(db, ful.Upstream{Orders: ful.TRDOrders(q.c.TRD), Releases: ful.QLTReleases(w.qlt), Deliveries: w.deliveries,
		Screening: ful.PTYScreening(), Sources: q.c.EVD, Compliance: ful.CNXCompliance(), Payments: ful.STLPayments(),
		Documents: ful.DocumentPorts(q.c.POL, q.c.PTY, q.c.TRD).WithCertificates(q.c.CNX), Costs: q.c.CST, Packing: validator, Styles: styles})
	w.must(err)
	return m
}

func newPackingWorld(t *testing.T, profile string) *packingWorld {
	t.Helper()
	q := newOrderWorld(t)
	w := &fulWorld{trdWorld: q, subjects: &fakeSubjects{lines: map[qltapi.SubjectRef]qlt.Subject{}},
		deliveries: &fakeDeliveries{lines: map[fulapi.DeliveryLineRef]ful.DeliveryLine{}}, hold: &fulHold{}}
	if profile == "apparel" {
		_, err := q.c.EXT.Enable(q.author, plugin.EnablePlugin{IdempotencyKey: q.key(), PluginID: plugin.ApparelPluginID})
		q.must(err)
		w.order = q.activeOrderFrom("apparel", q.apparelData())
	} else {
		w.order = q.activeOrder("quote.1")
	}
	facts, err := q.c.TRD.ResolveActiveOrders(q.author, []string{w.order.ObjectID})
	w.must(err)
	if f := facts[w.order.ObjectID]; f.Code != "" || len(f.Lines) != 1 || (profile == "apparel") != (f.DocumentProfile == "apparel") {
		t.Fatalf("order %+v", f)
	} else {
		w.line = f.Lines[0]
	}
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	w.qlt, err = qlt.New(db, qlt.Upstream{Subjects: w.subjects, Sources: q.c.EVD, Agencies: qlt.PTYAgencies(q.c.PTY),
		Consumption: qlt.FULReleaseConsumption(), Numbers: q.c.POL})
	w.must(err)
	w.ful = w.fulWith(apparel.NewPackingValidator(), bootstrap.FULStyles(q.c.CAT))
	w.qc, w.merch = q.assign("qc.1", "quality_inspector"), q.assign("merch.1", "merchandiser")
	q.source(w.qc, "standard", "合成检验标准：AQL 2.5，一般检验水平 II")
	_, err = q.file(w.qc, "report", "final-inspection.txt", evdapi.MimeText, "合成验货报告", "")
	w.must(err)

	// The style the packing names: the apparel order's SKU is its RED / M cell, confirmed (S7-02). The
	// apparel quote of this world already has the style ST01 its cost BOM is of (item.st01); a style
	// code is a business key, so this one has its own. In the generic world the style holds a SKU of
	// its own: a generic order does not sell the SKU of an apparel style (design 5.1 rule 1).
	cell, spec := w.line.Sku.SkuID, w.line.Sku.SpecRevision
	if profile != "apparel" {
		cell, spec = "sku.styled", 1
		q.sku(q.author, cell, true, "src.1")
	}
	style := styleTech("RED", "M", cell)
	style.StyleCode = "ST01P"
	style.IdempotencyKey, style.ItemID, style.Variants[0].SpecRevision = q.key(), "style.st01", spec
	saved, err := q.c.CAT.SaveItem(q.author, style)
	w.must(err)
	_, err = q.c.CAT.ConfirmItem(q.author, catapi.ConfirmItem{IdempotencyKey: q.key(), ItemID: "style.st01", ExpectedVersion: saved.RowVersion,
		Revision: 1, EvidenceIDs: []string{"src.1"}})
	w.must(err)
	// APP-D06: the capacity of a 40HQ is company configuration.
	hq := q.configure(q.author, q.reviewer, polapi.KindContainerSpec, "container.40hq", 0, q.win.from, time.Time{}, polapi.ConfigData{
		ContainerSpec: &polapi.ContainerSpec{Name: "40HQ planning", ContainerType: polapi.Container40HQ, NetVolumeCbm: "68", PayloadKg: "26000"}}, true)
	return &packingWorld{fulWorld: w, hq: hq}
}

// shipmentOf prepares shipment id of quantity PCS of the order's line L1 as line S1, from a
// commitment of its own.
func (w *packingWorld) shipmentOf(id, quantity string) {
	w.t.Helper()
	commitment := "commitment." + id
	_, err := w.prepare(w.merch, id, quantity, w.delivered(commitment, quantity), w.released(commitment, quantity))
	w.must(err)
}

func ratioM(units string, allowRemainder bool) *fulapi.Assortment {
	return &fulapi.Assortment{ItemID: "style.st01", Mode: fulapi.AssortmentRatio, AllowRemainderCarton: allowRemainder,
		Sizes: []fulapi.AssortmentSize{{SizeCode: "M", UnitsPerCarton: units}}}
}

func cartonsOf(cartons int64, perCarton string) fulapi.Package {
	return fulapi.Package{Cartons: cartons, Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: perCarton}}}
}

func (w *packingWorld) hqRef() *fulapi.ConfigRef {
	return &fulapi.ConfigRef{Kind: w.hq.Kind, ID: w.hq.ConfigID, Revision: w.hq.Revision}
}

// apparelRules counts the rows of brant_ful.packing_assortment_rule company.A sees.
func (w *packingWorld) apparelRules() int {
	return w.count("company.A", "brant_ful.packing_assortment_rule")
}

// APP-T10 (packing half) and design 5.4 check 1, APP-D04: an apparel shipment of 50 PCS RED / M
// under the ratio M = 12 per carton. A carton that breaks the ratio is PACKING_RATIO_MISMATCH, so are
// cartons that do not add up to the pieces shipped and a short carton that is not a declared
// remainder; four full cartons and a declared remainder carton of 2 pass, and the record keeps the
// rule, the style revision read, each line's colour and size and the plugin that judged it. Nothing
// refused is stored.
func TestApparelPackingFollowsTheSizeRatioAPPT10(t *testing.T) {
	w := newPackingWorld(t, "apparel")
	w.shipmentOf("shipment.1", "50")
	if v := w.shipment("shipment.1"); v.Status != fulapi.StatusPrepared || len(v.Lines) != 1 || v.Lines[0].SkuID != w.line.Sku.SkuID {
		t.Fatalf("shipment %+v", v)
	}
	plan := func(a *fulapi.Assortment, ps ...fulapi.Package) fulapi.PlanPacking {
		return fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 1, Assortment: a, Packages: ps}
	}
	// A lot number alone has nothing to stand on: the contract refuses it at the member, where the
	// record's CHECK used to answer with a database error.
	only := plan(nil, cartonsOf(5, "10"))
	only.Packages[0].Contents[0].DyeLotNo = "LOT 42/A"
	_, err := w.ful.PlanPacking(w.merch, only)
	refusedAt(t, "a dye lot without an assortment on an apparel shipment", err, kernel.CodeSchemaInvalid, "/args/packages/0/contents/0/dye_lot_no")
	// 5 cartons of 10: every piece is packed, no carton holds the 12 of the ratio.
	_, err = w.ful.PlanPacking(w.merch, plan(ratioM("12", false), cartonsOf(5, "10")))
	refusedAt(t, "a carton that breaks the ratio (APP-T10)", err, fulapi.CodePackingRatioMismatch, "/args/packages/0/contents")
	// 4 cartons of 12 are 48 of the 50 shipped.
	_, err = w.ful.PlanPacking(w.merch, plan(ratioM("12", false), cartonsOf(4, "12")))
	refusedAt(t, "cartons × pieces are not the pieces shipped", err, fulapi.CodePackingRatioMismatch, "/args/packages")
	// The last 2 in a carton of their own: strict without a declared remainder (APP-D04).
	_, err = w.ful.PlanPacking(w.merch, plan(ratioM("12", true), cartonsOf(4, "12"), cartonsOf(1, "2")))
	refusedAt(t, "an undeclared short carton", err, fulapi.CodePackingRatioMismatch, "/args/packages/1/contents")
	tail := cartonsOf(1, "2")
	tail.Remainder = true
	_, err = w.ful.PlanPacking(w.merch, plan(ratioM("12", false), cartonsOf(4, "12"), tail))
	refusedAt(t, "a remainder the rule does not allow", err, fulapi.CodePackingRatioMismatch, "/args/packages/1/remainder")
	// The style: one the packer reads, apparel, holding the line's SKU.
	unknown := ratioM("12", true)
	unknown.ItemID = "style.none"
	_, err = w.ful.PlanPacking(w.merch, plan(unknown, cartonsOf(4, "12"), tail))
	refusedAt(t, "an unknown style", err, kernel.CodeReferenceInvalid, "/args/assortment/item_id")
	w.sku(w.author, "sku.other", true, "src.1")
	other := styleTech("BLUE", "S", "sku.other")
	other.IdempotencyKey, other.ItemID, other.StyleCode = w.key(), "style.other", "ST02"
	saved, err := w.c.CAT.SaveItem(w.author, other)
	w.must(err)
	_, err = w.c.CAT.ConfirmItem(w.author, catapi.ConfirmItem{IdempotencyKey: w.key(), ItemID: "style.other", ExpectedVersion: saved.RowVersion,
		Revision: 1, EvidenceIDs: []string{"src.1"}})
	w.must(err)
	wrong := ratioM("12", true)
	wrong.ItemID = "style.other"
	_, err = w.ful.PlanPacking(w.merch, plan(wrong, cartonsOf(4, "12"), tail))
	refusedAt(t, "a style whose matrix does not hold the line's SKU", err, fulapi.CodePackingRatioMismatch, "/args/assortment/item_id")
	if v := w.shipment("shipment.1"); v.RowVersion != 1 || v.PackingPlan != nil || w.apparelRules() != 0 {
		t.Fatalf("a refused packing stores nothing: %+v, %d rules", v, w.apparelRules())
	}

	// Four full cartons and the declared remainder carton.
	ok := plan(ratioM("12", true), cartonsOf(4, "12"), tail)
	r, err := w.ful.PlanPacking(w.merch, ok)
	if err != nil || r.RowVersion != 2 || r.Status != fulapi.StatusPrepared {
		t.Fatalf("the conforming plan %+v %v", r, err)
	}
	if again, err := w.ful.PlanPacking(w.merch, ok); err != nil || !again.Replayed || again.ActionID != r.ActionID {
		t.Fatalf("the same key %+v %v", again, err)
	}
	p := w.shipment("shipment.1").PackingPlan
	if p == nil || p.CartonCount != 5 || len(p.Packages) != 2 || p.Packages[0].Remainder || !p.Packages[1].Remainder || p.Apparel == nil {
		t.Fatalf("plan %+v", p)
	}
	a := p.Apparel
	if a.PluginID != plugin.ApparelPluginID || a.Assortment == nil || a.Assortment.ItemID != "style.st01" || a.Assortment.Mode != fulapi.AssortmentRatio ||
		!a.Assortment.AllowRemainderCarton || a.Assortment.SameDyeLotPerCarton || len(a.Assortment.Sizes) != 1 ||
		a.Assortment.Sizes[0] != (fulapi.AssortmentSize{SizeCode: "M", UnitsPerCarton: "12"}) || a.ItemRevision != 1 ||
		len(a.LineVariants) != 1 || a.LineVariants[0] != (fulapi.LineVariant{LineID: "S1", ColorCode: "RED", SizeCode: "M"}) ||
		a.CartonSpec != nil || a.ContainerType != "" || a.ContainerSpec != nil {
		t.Fatalf("what the record keeps %+v", a)
	}

	// The actual packing: the carton is 60 × 40 × 30 cm (0.072 CBM), 12.5 KG gross and 11 KG net when
	// full, one dye lot per carton.
	lots := ratioM("12", true)
	lots.SameDyeLotPerCarton = true
	carton := &fulapi.CartonSpec{LengthCm: "60", WidthCm: "40", HeightCm: "30", NetWeightKg: "11", GrossWeightKg: "12.5"}
	full := fulapi.Package{Cartons: 4, CartonFrom: 1, Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "12", DyeLotNo: "LOT 42/A"}},
		GrossWeightKg: "12.5", NetWeightKg: "11", VolumeCbm: "0.072"}
	rest := fulapi.Package{Cartons: 1, CartonFrom: 5, Remainder: true, Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "2", DyeLotNo: "LOT-B"}},
		GrossWeightKg: "3.4", NetWeightKg: "1.9", VolumeCbm: "0.072"}
	actual := func(ps ...fulapi.Package) fulapi.RecordPacking {
		return fulapi.RecordPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 2, EvidenceIDs: []string{"evidence"},
			Assortment: lots, CartonSpec: carton, Packages: ps}
	}
	slipped := full
	slipped.VolumeCbm = "0.72"
	_, err = w.ful.RecordPacking(w.merch, actual(slipped, rest))
	refusedAt(t, "a decimal point too far in the volume", err, fulapi.CodePackingRatioMismatch, "/args/packages/0/volume_cbm")
	heavy := full
	heavy.GrossWeightKg = "13.5"
	_, err = w.ful.RecordPacking(w.merch, actual(heavy, rest))
	refusedAt(t, "a gross weight the carton specification does not give", err, fulapi.CodePackingRatioMismatch, "/args/packages/0/gross_weight_kg")
	unlabelled := full
	unlabelled.Contents = []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "12"}}
	_, err = w.ful.RecordPacking(w.merch, actual(unlabelled, rest))
	refusedAt(t, "a carton without its dye lot", err, fulapi.CodePackingRatioMismatch, "/args/packages/0/contents")
	if r, err = w.ful.RecordPacking(w.merch, actual(full, rest)); err != nil || r.RowVersion != 3 {
		t.Fatalf("the actual packing %+v %v", r, err)
	}
	v := w.shipment("shipment.1")
	got := v.ActualPacking
	if got == nil || got.CartonCount != 5 || got.VolumeCbm != "0.36" || got.GrossWeightKg != "53.4" || got.NetWeightKg != "45.9" ||
		got.Packages[0].Contents[0].DyeLotNo != "LOT 42/A" || got.Packages[1].Contents[0].DyeLotNo != "LOT-B" || got.Apparel == nil ||
		got.Apparel.CartonSpec == nil || *got.Apparel.CartonSpec != *carton || !got.Apparel.Assortment.SameDyeLotPerCarton {
		t.Fatalf("actual packing %+v", got)
	}
	if v.PackingPlan == nil || v.PackingPlan.Apparel == nil || v.PackingPlan.Apparel.CartonSpec != nil || w.apparelRules() != 2 {
		t.Fatalf("each record keeps its own members: %+v, %d rules", v.PackingPlan, w.apparelRules())
	}
	if w.count("company.B", "brant_ful.packing_assortment_rule") != 0 {
		t.Fatal("another company sees the rule (FORCE RLS)")
	}
	// The rule row never changes and is never deleted.
	db, done := w.helperDB()
	defer done()
	err = bento.ScopeTransactor{DB: db, Scope: w.scope("company.A")}.WithinTransaction(context.Background(), func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		_, err = exec.Exec(ctx, `DELETE FROM brant_ful.packing_assortment_rule`)
		return err
	})
	if err == nil {
		t.Fatal("the application role deleted a rule row")
	}
}

// APP-T13 (container half) and design 5.4 check 3, APP-D06: 120 PCS in cartons of 120 × 100 × 100 cm
// (1.2 CBM). 60 cartons are 72 CBM: a 40HQ takes the 68 CBM POL's container_spec states, so the load
// is CONTAINER_CAPACITY_EXCEEDED with the utilisation; 40 cartons are 48 CBM and fit; over the
// payload is refused as well; LCL has no capacity to check. The capacity is the POL revision's: a
// revision that states 75 CBM takes the 72, the revision it superseded no longer serves, and a
// specification of another container type is refused.
func TestApparelContainerCapacityAPPT13(t *testing.T) {
	w := newPackingWorld(t, "apparel")
	w.shipmentOf("shipment.1", "120")
	carton := &fulapi.CartonSpec{LengthCm: "120", WidthCm: "100", HeightCm: "100", NetWeightKg: "18", GrossWeightKg: "20"}
	plan := func(container string, ref *fulapi.ConfigRef, spec *fulapi.CartonSpec, ps ...fulapi.Package) fulapi.PlanPacking {
		return fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 1, CartonSpec: spec, ContainerType: container,
			ContainerSpecRef: ref, Packages: ps}
	}
	_, err := w.ful.PlanPacking(w.merch, plan(fulapi.Container40HQ, w.hqRef(), carton, cartonsOf(60, "2")))
	refusedAt(t, "72 CBM in a 40HQ of 68 CBM (APP-T13)", err, fulapi.CodeContainerCapacityExceeded, "/args/container_type")
	rej, _ := kernel.AsRejection(err)
	for _, part := range []string{"60 cartons", "72 CBM", "105.88 %", "68 CBM", "40HQ", "1200 KG", "4.62 %", "26000 KG"} {
		if !strings.Contains(rej.Fields[0].Reason, part) {
			t.Errorf("the refusal states %q: %s", part, rej.Fields[0].Reason)
		}
	}
	if rej.Category != kernel.CategoryInvalid {
		t.Fatalf("CONTAINER_CAPACITY_EXCEEDED is 422: %s", rej.Category)
	}
	// Within the volume, over the payload: 40 cartons of 700 KG are 28,000 KG.
	lead := &fulapi.CartonSpec{LengthCm: "120", WidthCm: "100", HeightCm: "100", NetWeightKg: "690", GrossWeightKg: "700"}
	_, err = w.ful.PlanPacking(w.merch, plan(fulapi.Container40HQ, w.hqRef(), lead, cartonsOf(40, "3")))
	refusedAt(t, "28,000 KG in a 40HQ of 26,000 KG", err, fulapi.CodeContainerCapacityExceeded, "/args/container_type")
	// The specification is a POL container_spec revision in force, of the container type stated.
	_, err = w.ful.PlanPacking(w.merch, plan(fulapi.Container40HQ, &fulapi.ConfigRef{Kind: polapi.KindContainerSpec, ID: "container.none", Revision: 1},
		carton, cartonsOf(40, "3")))
	refusedAt(t, "an unknown container specification", err, kernel.CodeReferenceInvalid, "/args/container_spec_ref")
	_, err = w.ful.PlanPacking(w.merch, plan(fulapi.Container40GP, w.hqRef(), carton, cartonsOf(40, "3")))
	refusedAt(t, "a 40HQ specification for a 40GP", err, kernel.CodeReferenceInvalid, "/args/container_spec_ref")
	if v := w.shipment("shipment.1"); v.RowVersion != 1 || v.PackingPlan != nil || w.apparelRules() != 0 {
		t.Fatalf("a refused packing stores nothing: %+v", v)
	}

	// 40 cartons of 3 are 48 CBM: within the 68.
	r, err := w.ful.PlanPacking(w.merch, plan(fulapi.Container40HQ, w.hqRef(), carton, cartonsOf(40, "3")))
	if err != nil || r.RowVersion != 2 {
		t.Fatalf("48 CBM in a 40HQ %+v %v", r, err)
	}
	a := w.shipment("shipment.1").PackingPlan.Apparel
	if a == nil || a.ContainerType != fulapi.Container40HQ || a.ContainerSpec == nil || *a.ContainerSpec != *w.hqRef() || len(a.ContainerSpecHash) != 64 ||
		a.CartonSpec == nil || *a.CartonSpec != *carton || a.Assortment != nil || a.PluginID != plugin.ApparelPluginID {
		t.Fatalf("what the record keeps %+v", a)
	}
	// LCL: the same 72 CBM, no container to fill.
	lcl := plan(fulapi.ContainerLCL, nil, carton, cartonsOf(60, "2"))
	lcl.ExpectedVersion = 2
	if r, err = w.ful.PlanPacking(w.merch, lcl); err != nil || r.RowVersion != 3 {
		t.Fatalf("LCL %+v %v", r, err)
	}
	if a = w.shipment("shipment.1").PackingPlan.Apparel; a == nil || a.ContainerType != fulapi.ContainerLCL || a.ContainerSpec != nil {
		t.Fatalf("an LCL record names no specification %+v", a)
	}

	// The company revises its 40HQ to 75 CBM (APP-D06: configuration, not a constant): the 72 CBM fit
	// on the new revision, and the superseded one no longer serves.
	saved, err := w.saveConfig(w.author, polapi.KindContainerSpec, "container.40hq", 2, w.win.from, time.Time{}, polapi.ConfigData{
		ContainerSpec: &polapi.ContainerSpec{Name: "40HQ planning", ContainerType: polapi.Container40HQ, NetVolumeCbm: "75", PayloadKg: "26000"}})
	w.must(err)
	_, err = w.publish(w.reviewer, polapi.KindContainerSpec, "container.40hq", saved.RowVersion, 2)
	w.must(err)
	old := plan(fulapi.Container40HQ, w.hqRef(), carton, cartonsOf(40, "3"))
	old.ExpectedVersion = 3
	_, err = w.ful.PlanPacking(w.merch, old)
	if code(err) == "" || path(err) != "/args/container_spec_ref" {
		t.Fatalf("the superseded revision still serves: %v", err)
	}
	next := plan(fulapi.Container40HQ, &fulapi.ConfigRef{Kind: polapi.KindContainerSpec, ID: "container.40hq", Revision: 2}, carton, cartonsOf(60, "2"))
	next.ExpectedVersion = 3
	if r, err = w.ful.PlanPacking(w.merch, next); err != nil || r.RowVersion != 4 {
		t.Fatalf("72 CBM in a 40HQ of 75 CBM %+v %v", r, err)
	}
}

// Unit file point 6 and the common rule "generic documents behave exactly as before": a generic
// shipment states none of the apparel members (DOCUMENT_PROFILE_MISMATCH at the first one it
// states) and packs as before — the same refusal for cartons that do not add up, the same record,
// no rule row.
func TestGenericShipmentRefusesApparelPackingMembers(t *testing.T) {
	w := newPackingWorld(t, "generic")
	w.shipmentOf("shipment.1", "50")
	plain := func() fulapi.PlanPacking {
		return fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 1, Packages: []fulapi.Package{cartonsOf(5, "10")}}
	}
	carton := &fulapi.CartonSpec{LengthCm: "60", WidthCm: "40", HeightCm: "30", NetWeightKg: "11", GrossWeightKg: "12.5"}
	for _, c := range []struct {
		name string
		edit func(*fulapi.PlanPacking)
		path string
	}{
		{"an assortment", func(p *fulapi.PlanPacking) { p.Assortment = ratioM("10", false) }, "/args/assortment"},
		{"a carton specification", func(p *fulapi.PlanPacking) { p.CartonSpec = carton }, "/args/carton_spec"},
		{"a container", func(p *fulapi.PlanPacking) { p.ContainerType = fulapi.ContainerLCL }, "/args/container_type"},
		{"a full container", func(p *fulapi.PlanPacking) {
			p.CartonSpec, p.ContainerType, p.ContainerSpecRef = carton, fulapi.Container40HQ, w.hqRef()
		}, "/args/carton_spec"},
	} {
		p := plain()
		c.edit(&p)
		_, err := w.ful.PlanPacking(w.merch, p)
		refusedAt(t, c.name+" on a generic shipment", err, plugin.CodeDocumentProfileMismatch, c.path)
	}
	// A dye lot stands on an assortment (design 5.4): alone it is refused by the contract, on any
	// shipment, and with an assortment a generic shipment refuses the assortment first.
	lot := plain()
	lot.Packages[0].Contents[0].DyeLotNo = "LOT-A"
	_, err := w.ful.PlanPacking(w.merch, lot)
	refusedAt(t, "a dye lot without an assortment", err, kernel.CodeSchemaInvalid, "/args/packages/0/contents/0/dye_lot_no")
	lot.IdempotencyKey, lot.Assortment = w.key(), ratioM("10", false)
	_, err = w.ful.PlanPacking(w.merch, lot)
	refusedAt(t, "a dye lot under an assortment on a generic shipment", err, plugin.CodeDocumentProfileMismatch, "/args/assortment")
	// As before: BT11's count, the plan, the actual packing.
	short := plain()
	short.Packages = []fulapi.Package{cartonsOf(4, "12")}
	_, err = w.ful.PlanPacking(w.merch, short)
	refusedAt(t, "48 of 50 on a generic shipment", err, kernel.CodeInvalidKnownValue, "/args/packages")
	r, err := w.ful.PlanPacking(w.merch, plain())
	if err != nil || r.RowVersion != 2 {
		t.Fatalf("plan %+v %v", r, err)
	}
	r, err = w.ful.RecordPacking(w.merch, fulapi.RecordPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 2,
		EvidenceIDs: []string{"evidence"}, Packages: []fulapi.Package{{Cartons: 5, CartonFrom: 1,
			Contents: []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: "10"}}, GrossWeightKg: "8.5", NetWeightKg: "7.5", VolumeCbm: "0.04"}}})
	if err != nil || r.RowVersion != 3 {
		t.Fatalf("actual %+v %v", r, err)
	}
	v := w.shipment("shipment.1")
	if v.PackingPlan == nil || v.PackingPlan.Apparel != nil || v.ActualPacking == nil || v.ActualPacking.Apparel != nil ||
		v.ActualPacking.GrossWeightKg != "42.5" || v.ActualPacking.VolumeCbm != "0.2" || v.ActualPacking.Packages[0].Remainder ||
		v.ActualPacking.Packages[0].Contents[0].DyeLotNo != "" || w.apparelRules() != 0 {
		t.Fatalf("a generic shipment packs as before: %+v", v)
	}
	// A generic shipment needs no plugin: the same on a FUL without a validator.
	bare := w.fulWith(nil, nil)
	w.shipmentOf("shipment.2", "20")
	if r, err = bare.PlanPacking(w.merch, fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.2", ExpectedVersion: 1,
		Packages: []fulapi.Package{cartonsOf(2, "10")}}); err != nil || r.RowVersion != 2 {
		t.Fatalf("a generic plan without a validator %+v %v", r, err)
	}
}

// Unit file point 7: when the shipment is apparel and no validator is registered, the command is
// refused, never accepted unchecked — with or without apparel members —, and an assortment needs
// the read of CAT's styles.
func TestApparelPackingIsNeverAcceptedUnchecked(t *testing.T) {
	w := newPackingWorld(t, "apparel")
	w.shipmentOf("shipment.1", "50")
	plain := fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 1, Packages: []fulapi.Package{cartonsOf(5, "10")}}
	bare := w.fulWith(nil, bootstrap.FULStyles(w.c.CAT))
	_, err := bare.PlanPacking(w.merch, plain)
	refusedAt(t, "an apparel shipment without a validator", err, plugin.CodePluginNotEnabled, "/args/shipment_id")
	withRule := plain
	withRule.IdempotencyKey, withRule.Assortment = w.key(), ratioM("10", false)
	_, err = bare.PlanPacking(w.merch, withRule)
	refusedAt(t, "an assortment without a validator", err, plugin.CodePluginNotEnabled, "/args/shipment_id")
	noStyles := w.fulWith(apparel.NewPackingValidator(), nil)
	withRule.IdempotencyKey = w.key()
	_, err = noStyles.PlanPacking(w.merch, withRule)
	refusedAt(t, "an assortment without CAT's styles", err, fulapi.CodeDependencyNotSupported, "/args/assortment/item_id")
	if v := w.shipment("shipment.1"); v.RowVersion != 1 || v.PackingPlan != nil {
		t.Fatalf("nothing is stored unchecked: %+v", v)
	}
	// With the validator the plain record of an apparel shipment is judged on its pieces, and one
	// that does not add up is the validator's refusal.
	short := plain
	short.IdempotencyKey, short.Packages = w.key(), []fulapi.Package{cartonsOf(4, "12")}
	_, err = w.ful.PlanPacking(w.merch, short)
	refusedAt(t, "48 of 50 on an apparel shipment", err, fulapi.CodePackingRatioMismatch, "/args/packages")
	plain.IdempotencyKey = w.key()
	if r, err := w.ful.PlanPacking(w.merch, plain); err != nil || r.RowVersion != 2 {
		t.Fatalf("a plain record of an apparel shipment %+v %v", r, err)
	}
	if v := w.shipment("shipment.1"); v.PackingPlan == nil || v.PackingPlan.Apparel != nil || w.apparelRules() != 0 {
		t.Fatalf("a record without apparel members keeps none: %+v", v.PackingPlan)
	}
	// A draining plugin lets a shipment in flight finish (design 7.1): packing does not ask whether
	// the plugin is active.
	_, err = w.c.EXT.EnterReadOnly(w.author, plugin.EnterReadOnlyPlugin{IdempotencyKey: w.key(), PluginID: plugin.ApparelPluginID})
	w.must(err)
	tail := cartonsOf(1, "2")
	tail.Remainder = true
	if r, err := w.ful.PlanPacking(w.merch, fulapi.PlanPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 2,
		Assortment: ratioM("12", true), Packages: []fulapi.Package{cartonsOf(4, "12"), tail}}); err != nil || r.RowVersion != 3 {
		t.Fatalf("packing while the plugin drains %+v %v", r, err)
	}
}

// The same over HTTP on the composed process (bootstrap's Contexts wires FUL to the apparel plugin's
// validator and to CAT's style matrix): the transport takes the apparel members in snake_case, the
// refusals are 422 with their codes, and the shipment reads back what the record keeps.
func TestApparelPackingOverHTTP(t *testing.T) {
	w := newPackingWorld(t, "apparel")
	w.shipmentOf("shipment.1", "120")
	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	merch := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "merch.1", "human")}
	args := func(cartons int, perCarton, ratio string) map[string]any {
		return map[string]any{"shipment_id": "shipment.1", "expected_version": 1,
			"packages":       []any{map[string]any{"cartons": cartons, "contents": []any{map[string]any{"line_id": "S1", "quantity_per_carton": perCarton}}}},
			"assortment":     map[string]any{"item_id": "style.st01", "mode": "ratio", "sizes": []any{map[string]any{"size_code": "M", "units_per_carton": ratio}}},
			"carton_spec":    map[string]any{"length_cm": "120", "width_cm": "100", "height_cm": "100", "net_weight_kg": "18", "gross_weight_kg": "20"},
			"container_type": "40HQ", "container_spec_ref": map[string]any{"kind": "container_spec", "id": w.hq.ConfigID, "revision": w.hq.Revision}}
	}
	status, out := merch.try("ful", fulapi.Contract, fulapi.CommandPlanPacking, args(60, "2", "3"))
	if status != http.StatusUnprocessableEntity || out["code"] != fulapi.CodePackingRatioMismatch {
		t.Fatalf("a carton that breaks the ratio (APP-T10) %d %v", status, out)
	}
	status, out = merch.try("ful", fulapi.Contract, fulapi.CommandPlanPacking, args(60, "2", "2"))
	if status != http.StatusUnprocessableEntity || out["code"] != fulapi.CodeContainerCapacityExceeded {
		t.Fatalf("72 CBM in a 40HQ (APP-T13) %d %v", status, out)
	}
	unknown := args(40, "3", "3")
	unknown["pallets"] = 4
	if status, out = merch.try("ful", fulapi.Contract, fulapi.CommandPlanPacking, unknown); out["code"] != kernel.CodeSchemaInvalid {
		t.Fatalf("a member the contract does not name %d %v", status, out)
	}
	p := merch.command("ful", fulapi.Contract, fulapi.CommandPlanPacking, args(40, "3", "3"))
	if p["row_version"] != float64(2) || p["status"] != fulapi.StatusPrepared {
		t.Fatalf("plan %v", p)
	}
	status, v := merch.do("GET", "/api/brant/v1/ful/shipments/shipment.1", nil)
	plan, _ := v["packing_plan"].(map[string]any)
	kept, _ := plan["apparel"].(map[string]any)
	if status != http.StatusOK || kept == nil {
		t.Fatalf("shipment %d %v", status, v)
	}
	assortment, _ := kept["assortment"].(map[string]any)
	carton, _ := kept["carton_spec"].(map[string]any)
	spec, _ := kept["container_spec"].(map[string]any)
	variants, _ := kept["line_variants"].([]any)
	if kept["plugin_id"] != plugin.ApparelPluginID || kept["container_type"] != "40HQ" || kept["item_revision"] != float64(1) ||
		assortment["item_id"] != "style.st01" || assortment["mode"] != "ratio" || carton["length_cm"] != "120" || carton["gross_weight_kg"] != "20" ||
		spec["kind"] != "container_spec" || spec["id"] != w.hq.ConfigID || spec["revision"] != float64(w.hq.Revision) || len(variants) != 1 ||
		variants[0].(map[string]any)["color_code"] != "RED" || variants[0].(map[string]any)["size_code"] != "M" {
		t.Fatalf("wire form of what the record keeps %v", kept)
	}
}

// Apparel design 5.4 point 4 (NB-06) over HTTP: what a confirmed shipment says of its cartons becomes a
// costing's measurement without anybody typing it again. FUL's shipment read states the measurement of
// each carton once the shipment is confirmed — before, the packing may be recorded again — and CST
// takes it as it is, with the carton as the reference of the package. CST reads nothing of FUL; the
// volume it derives is the one the shipping documents state.
func TestACostingMeasuresACartonThatShipped(t *testing.T) {
	w := newPackingWorld(t, "apparel")
	w.releasable()
	w.shipmentOf("shipment.1", "50")
	contents := func(q string) []fulapi.PackageContent {
		return []fulapi.PackageContent{{LineID: "S1", QuantityPerCarton: q}}
	}
	_, err := w.ful.RecordPacking(w.merch, fulapi.RecordPacking{IdempotencyKey: w.key(), ShipmentID: "shipment.1", ExpectedVersion: 1, EvidenceIDs: []string{"evidence"},
		Assortment: ratioM("12", true), CartonSpec: &fulapi.CartonSpec{LengthCm: "60.5", WidthCm: "40", HeightCm: "30", NetWeightKg: "11.05", GrossWeightKg: "12.5"},
		Packages: []fulapi.Package{
			{Cartons: 4, CartonFrom: 1, Contents: contents("12"), GrossWeightKg: "12.5", NetWeightKg: "11.05", VolumeCbm: "0.0726"},
			{Cartons: 1, CartonFrom: 5, Remainder: true, Contents: contents("2"), GrossWeightKg: "3.4", NetWeightKg: "1.9", VolumeCbm: "0.0726"}}})
	w.must(err)
	if v := w.shipment("shipment.1"); v.ActualPacking == nil || v.CartonMeasurements != nil {
		t.Fatalf("a packing that may still change states measurements: %+v", v.CartonMeasurements)
	}
	w.granted("shipment.1")
	_, err = w.confirm(w.merch, "shipment.1", 2)
	w.must(err)

	is := newIssuer(t)
	handler, err := w.platform.API(bootstrap.APIConfig{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	w.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	costing := w.assign("costing.1", "costing") // the role template reads shipments and records measurements
	person := &client{t: t, base: srv.URL, token: is.token(w.tenant, "company.A", "costing.1", "human")}
	status, shipped := person.do("GET", "/api/brant/v1/ful/shipments/shipment.1", nil)
	measured, _ := shipped["carton_measurements"].([]any)
	if status != http.StatusOK || len(measured) != 2 {
		t.Fatalf("the cartons of the shipment %d %v", status, shipped)
	}
	packages := []any{}
	for i, m := range measured {
		c := m.(map[string]any)
		packages = append(packages, map[string]any{"id": "K" + string(rune('1'+i)), "count": c["cartons"], "line_ids": []string{"L1"}, "packed_carton": c["packed_carton"],
			"length_m": c["length_m"], "width_m": c["width_m"], "height_m": c["height_m"], "net_kg": c["net_kg"], "gross_kg": c["gross_kg"]})
	}
	packing := shipped["actual_packing"].(map[string]any)
	person.command("cst", cstapi.Contract, cstapi.CommandRecordMeasurement, map[string]any{"id": "measurement.carton", "expected_version": 0,
		"data": map[string]any{"kind": "measured", "observed_at": packing["recorded_at"], "packages": packages, "declared_volume_m3": packing["volume_cbm"],
			"evidence": []any{map[string]any{"source_id": packing["evidence_ids"].([]any)[0], "locator": "cartons 1 to 5"}}}})

	v, err := w.c.CST.GetMeasurement(costing, "measurement.carton")
	w.must(err)
	want := []cstapi.Package{
		{PackageID: "K1", Count: 4, LengthM: "0.605", WidthM: "0.4", HeightM: "0.3", NetKG: "11.05", GrossKG: "12.5", LineIDs: []string{"L1"},
			PackedCarton: &cstapi.PackedCarton{ShipmentID: "shipment.1", PackingVersion: 1, CartonFrom: 1}},
		{PackageID: "K2", Count: 1, LengthM: "0.605", WidthM: "0.4", HeightM: "0.3", NetKG: "1.9", GrossKG: "3.4", LineIDs: []string{"L1"},
			PackedCarton: &cstapi.PackedCarton{ShipmentID: "shipment.1", PackingVersion: 1, CartonFrom: 5}},
	}
	if d := v.Revisions[0].Data; !reflect.DeepEqual(d.Packages, want) || d.DeclaredVolumeM3 != "0.363" {
		t.Fatalf("the measurement %+v", d)
	}
}
