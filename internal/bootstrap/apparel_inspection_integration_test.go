//go:build integration

package bootstrap_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/foundation/identity/oidc"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/plugins/apparel"
	"go.idp.xyz/idp-brant/internal/transport/httpapi"
)

// WBS S7-03 unit B on PostgreSQL 16: the apparel checks of an inspection and inspection.validate.v1
// at the quality release (apparel plugin design 5.4, ADR-BR-EXT-004, APP-D02, APP-T10). QLT runs on
// its own transaction owner with the in-memory port to PUR of qlt_integration_test.go — a subject
// states the document profile of its order — an in-memory port for CAT's style cells, and the
// apparel plugin's real validator. TestApparelInspectionOnTheComposedProcess runs the composed
// process: PUR states the profile TRD gives the order, and CAT's style read answers the cell.

// styleCells answers QLT's port ApparelItems from memory, by style, SKU and specification revision.
type styleCells struct {
	cells map[string]qlt.ApparelItem
}

func cellKey(item, sku string) string { return item + "\x00" + sku }

func (s *styleCells) ResolveApparelItem(_ context.Context, itemID, skuID string, specRevision int64) (qlt.ApparelItem, error) {
	if c, ok := s.cells[cellKey(itemID, skuID)]; ok && specRevision == 1 {
		return c, nil
	}
	if c, ok := s.cells[cellKey(itemID, "")]; ok {
		return c, nil // the style, which does not hold the SKU
	}
	return qlt.ApparelItem{}, nil
}

// put adds colour and size of style item for sku: warp shrinkage at most 3 %, weft at most 2.5 %.
func (s *styleCells) put(item, sku, color, size, policy string) {
	style := qlt.ApparelItem{Found: true, Apparel: true, Confirmed: true, ItemID: item, Revision: 2, DyeLotPolicy: policy,
		WarpShrinkagePct: "3", WeftShrinkagePct: "2.5"}
	s.cells[cellKey(item, "")] = style
	style.Holds, style.ColorCode, style.SizeCode = true, color, size
	s.cells[cellKey(item, sku)] = style
}

// asks makes every cell of style item ask for colour fastness grade least or better ("" for none).
func (s *styleCells) asks(item, least string) {
	for k, c := range s.cells {
		if c.ItemID == item {
			c.ColorFastnessGradeMin = least
			s.cells[k] = c
		}
	}
}

type apparelQlt struct {
	*qltWorld
	cells *styleCells
	bare  *qlt.Module // QLT of a process without the apparel plugin's validator
}

// newApparelQlt is newQltWorld with the style cells and the validator wired, the wash test report
// "wash" (an EVD source) and style.1 under same_lot_per_color: RED M is sku.1, RED L is sku.2.
func newApparelQlt(t *testing.T) *apparelQlt {
	t.Helper()
	x := newQltWorld(t)
	a := &apparelQlt{qltWorld: x, cells: &styleCells{cells: map[string]qlt.ApparelItem{}}}
	up := qlt.Upstream{Subjects: x.subjects, Sources: x.c.EVD, Agencies: qlt.PTYAgencies(x.c.PTY), Consumption: x.shipped.consumed, Items: a.cells,
		Numbers: x.c.POL}
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	x.must(err)
	a.bare, err = qlt.New(db, up)
	x.must(err)
	up.Inspection = apparel.NewInspectionValidator()
	db, err = bentopg.NewDB(pgtest.AppPool(t))
	x.must(err)
	x.q, err = qlt.New(db, up)
	x.must(err)
	x.source(x.qc, "wash", "合成水洗测试报告：经向 2.5%，纬向 2.0%，尺寸在公差内")
	a.cells.put("style.1", "sku.1", "RED", "M", catapi.DyeLotSameColor)
	a.cells.put("style.1", "sku.2", "RED", "L", catapi.DyeLotSameColor)
	return a
}

// apparelLine is commitmentLine of an apparel order: line L1 of commitment id for quantity of sku.
func apparelLine(id, quantity, sku string) qlt.Subject {
	s := commitmentLine(id, quantity)
	s.SkuID, s.OrderLineID, s.DocumentProfile = sku, "OL."+sku, "apparel"
	return s
}

func yes(b bool) *bool { return &b }

// washed is a dye lot measured within style.1's specification.
func washed(lot string) qltapi.ApparelCheck {
	return qltapi.ApparelCheck{DyeLotNo: lot, ColorFastnessGrade: "4-5", MeasuredWarpShrinkagePct: "2.5", MeasuredWeftShrinkagePct: "2",
		MeasurementTolerancePass: yes(true), EvidenceIDs: []string{"wash"}}
}

// checks states the apparel checks of an inspection against style.1.
func checks(cs ...qltapi.ApparelCheck) func(*qltapi.RecordInspection) {
	return func(c *qltapi.RecordInspection) {
		c.ApparelItemID, c.ApparelChecks = "style.1", cs
	}
}

func (w *world) scalar(company, sql string) string {
	w.t.Helper()
	db, done := w.helperDB()
	defer done()
	var out string
	err := bento.ScopeTransactor{DB: db, Scope: w.scope(company)}.WithinTransaction(context.Background(), func(ctx context.Context) error {
		exec, err := db.RequireExecutor(ctx)
		if err != nil {
			return err
		}
		return exec.QueryRow(ctx, sql).Scan(&out)
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (a *apparelQlt) concede(inspection, quantity string) {
	a.t.Helper()
	a.source(a.qc, "consent."+inspection, "合成客户邮件：同意让步接收。")
	_, err := a.q.DecideDisposition(a.qc, qltapi.DecideDisposition{IdempotencyKey: a.key(), InspectionID: inspection, ExpectedVersion: 1,
		Reason: "客户同意让步接收", Items: []qltapi.DispositionItem{{Action: qltapi.DispositionConcession, Quantity: quantity}},
		EvidenceIDs: []string{"consent." + inspection}})
	a.must(err)
}

func (a *apparelQlt) refused(err error, wantCode, wantPath string) {
	a.t.Helper()
	if code(err) != wantCode || path(err) != wantPath {
		a.t.Fatalf("want %s at %s, got %s at %s (%s)", wantCode, wantPath, code(err), path(err), reasonOf(err))
	}
}

// Design 5.4 "仅当所检采购承诺／委外单归属 apparel 订单时接受，否则拒 DOCUMENT_PROFILE_MISMATCH": apparel checks
// on a subject of a generic order and of an order whose profile the port does not state are refused
// (422) and nothing is recorded. A profile the port could not learn is refused for what happened,
// not as a mismatch (review points 5 and 8): REFERENCE_INVALID with the port's reason when TRD
// shows the recorder no such order, DEPENDENCY_NOT_SUPPORTED on an MFG subcontract operation, whose
// owner states no profile. On an apparel subject the checks are refused without the validator
// (PLUGIN_NOT_ENABLED, never accepted unchecked), for a style that does not hold the SKU
// specification and for evidence the recorder does not read. A generic inspection records and
// releases as before. The checks stay optional on the recording of an apparel subject, and are not
// optional at its release (review point 1): TestApparelReleaseIsJudgedOnEveryInspection.
func TestApparelChecksNeedAnApparelSubject(t *testing.T) {
	a := newApparelQlt(t)
	generic := commitmentLine("commitment.generic", "120")
	generic.DocumentProfile = "generic"
	a.subjects.put(generic)
	a.subjects.put(commitmentLine("commitment.unknown", "120"))
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	for _, id := range []string{"commitment.generic", "commitment.unknown"} {
		_, err := a.inspect(a.qc, "insp.x", subjectOf(id), "120", "120", checks(washed("A")))
		a.refused(err, plugin.CodeDocumentProfileMismatch, "/args/apparel_checks")
		if rej, _ := kernel.AsRejection(err); rej.Category != kernel.CategoryInvalid {
			t.Fatalf("%s: category %s", id, rej.Category)
		}
	}
	// An MFG subcontract operation, as QLT's MFG adapter answers it: no profile, and why.
	operation := qltapi.SubjectRef{Kind: qltapi.SubjectSubcontractOperation, ID: "subcontract.1", LineID: "OP1"}
	op := commitmentLine("subcontract.1", "120")
	op.Ref, op.ProfileCode = operation, qltapi.CodeDependencyNotSupported
	op.ProfileReason = "MFG's InspectionSubject v1 does not state the document profile of the order a subcontract operation serves"
	a.subjects.put(op)
	_, err := a.inspect(a.qc, "insp.x", operation, "120", "120", checks(washed("A")))
	a.refused(err, qltapi.CodeDependencyNotSupported, "/args/apparel_checks")
	if got := reasonOf(err); got != "Apparel checks are not recorded on this subject: "+op.ProfileReason {
		t.Fatalf("reason %q", got)
	}
	// A commitment line whose order TRD does not show the recorder, as PUR answers it.
	hiddenOrder := commitmentLine("commitment.hidden", "120")
	hiddenOrder.ProfileCode, hiddenOrder.ProfileReason = kernel.CodeReferenceInvalid, "TRD shows the caller no order "+hiddenOrder.OrderID
	a.subjects.put(hiddenOrder)
	_, err = a.inspect(a.qc, "insp.x", subjectOf("commitment.hidden"), "120", "120", checks(washed("A")))
	a.refused(err, kernel.CodeReferenceInvalid, "/args/apparel_checks")
	if got := reasonOf(err); got != "The document profile of the subject's order is not known: "+hiddenOrder.ProfileReason {
		t.Fatalf("reason %q", got)
	}

	// No validator in the process: refused, never stored unchecked.
	_, err = a.bare.RecordInspection(a.qc, a.inspection("insp.x", subjectOf("commitment.1"), "120", "120", checks(washed("A"))))
	a.refused(err, plugin.CodePluginNotEnabled, "/args/apparel_checks")
	// The style: unknown, or without the subject's SKU specification.
	_, err = a.inspect(a.qc, "insp.x", subjectOf("commitment.1"), "120", "120", func(c *qltapi.RecordInspection) {
		c.ApparelItemID, c.ApparelChecks = "style.none", []qltapi.ApparelCheck{washed("A")}
	})
	a.refused(err, kernel.CodeReferenceInvalid, "/args/apparel_item_id")
	a.subjects.put(apparelLine("commitment.other", "120", "sku.9"))
	_, err = a.inspect(a.qc, "insp.x", subjectOf("commitment.other"), "120", "120", checks(washed("A")))
	a.refused(err, kernel.CodeReferenceInvalid, "/args/apparel_item_id")
	hidden := washed("A")
	hidden.EvidenceIDs = []string{"wash", "wash.none"}
	_, err = a.inspect(a.qc, "insp.x", subjectOf("commitment.1"), "120", "120", checks(hidden))
	a.refused(err, kernel.CodeReferenceInvalid, "/args/apparel_checks/0/evidence_ids/1")
	if n := a.count("company.A", "brant_qlt.inspection") + a.count("company.A", "brant_qlt.inspection_apparel_check"); n != 0 {
		t.Fatalf("%d rows after refusals", n)
	}
	audit, err := a.q.Audit(a.actor("auditor", "qlt.audit"))
	a.must(err)
	var codes []string
	for _, e := range audit {
		if e.Outcome == "rejected" {
			codes = append(codes, e.Code)
		}
	}
	if got := strings.Join(codes, ","); !strings.Contains(got, plugin.CodeDocumentProfileMismatch) || !strings.Contains(got, plugin.CodePluginNotEnabled) {
		t.Fatalf("audited refusals %s", got)
	}

	// A generic subject, a subject whose port states no profile and an MFG subcontract operation
	// record and release as before S7-03.
	for _, ref := range []qltapi.SubjectRef{subjectOf("commitment.generic"), subjectOf("commitment.unknown"), operation} {
		id := ref.ID
		_, err = a.inspect(a.qc, "insp."+id, ref, "120", "120")
		a.must(err)
		r, err := a.grant(a.qc, "rel."+id, ref, "120")
		a.must(err)
		if r.Status != qltapi.StatusGranted || r.Quantity != "120" || r.Concession {
			t.Fatalf("%s: %+v", id, r)
		}
		v, err := a.q.GetInspection(a.qc, "insp."+id)
		a.must(err)
		if v.Apparel != nil {
			t.Fatalf("%s binds %+v", id, v.Apparel)
		}
	}
	// A subject whose profile was not readable records an inspection without apparel checks as
	// before, and is not released on the assumption that its order is generic.
	_, err = a.inspect(a.qc, "insp.hidden", subjectOf("commitment.hidden"), "120", "120")
	a.must(err)
	_, err = a.grant(a.qc, "rel.hidden", subjectOf("commitment.hidden"), "120")
	a.refused(err, kernel.CodeReferenceInvalid, "/args/subject")
	if got := reasonOf(err); !strings.Contains(got, hiddenOrder.ProfileReason) || !strings.Contains(got, "not granted on it unchecked") {
		t.Fatalf("reason %q", got)
	}
	if n := a.count("company.A", "brant_qlt.inspection_apparel_check"); n != 0 {
		t.Fatalf("%d apparel checks of inspections that stated none", n)
	}
}

// Review point 1 (design 5.4, "no silent zero"): stating apparel checks is optional on
// inspection.record and is not a way around the rules at quality_release.grant. The release of an
// apparel subject is judged on every valid inspection it rests on: one that states no apparel
// checks measured nothing and names no dye lot, and refuses the release — alone, and beside a
// re-inspection of part of the goods that states them. A process without the validator records the
// inspection and releases nothing of an apparel subject (PLUGIN_NOT_ENABLED). Once every valid
// inspection states checks within the specification, the release is granted.
func TestApparelReleaseIsJudgedOnEveryInspection(t *testing.T) {
	a := newApparelQlt(t)
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	r, err := a.inspect(a.qc, "insp.1", subjectOf("commitment.1"), "120", "120")
	a.must(err)
	if r.Status != qltapi.StatusRecorded {
		t.Fatalf("an inspection of an apparel subject without apparel checks: %+v", r)
	}
	if v, err := a.q.GetInspection(a.qc, "insp.1"); err != nil || v.Apparel != nil {
		t.Fatalf("%+v %v", v.Apparel, err)
	}
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "120")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.1/apparel_checks")
	if got := reasonOf(err); !strings.Contains(got, "states no apparel checks") || !strings.Contains(got, "dye lot is unknown") {
		t.Fatalf("reason %q", got)
	}
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "1")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.1/apparel_checks")
	// Without the validator nothing of an apparel subject is released, checks or no checks.
	_, err = a.bare.GrantRelease(a.qc, a.grantCmd("rel.1", subjectOf("commitment.1"), "120"))
	a.refused(err, plugin.CodePluginNotEnabled, "/args/subject")
	a.subjects.put(apparelLine("commitment.bare", "120", "sku.1"))
	_, err = a.bare.RecordInspection(a.qc, a.inspection("insp.bare", subjectOf("commitment.bare"), "120", "120"))
	a.must(err)
	_, err = a.bare.GrantRelease(a.qc, a.grantCmd("rel.bare", subjectOf("commitment.bare"), "120"))
	a.refused(err, plugin.CodePluginNotEnabled, "/args/subject")
	if a.count("company.A", "brant_qlt.quality_release") != 0 {
		t.Fatal("released on an inspection that states nothing")
	}
	// The re-inspection states the checks: the release rests on it alone.
	_, err = a.inspect(a.qc, "insp.2", subjectOf("commitment.1"), "120", "120", supersedes("insp.1"), checks(washed("LOT-A")))
	a.must(err)
	rel, err := a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "120")
	a.must(err)
	if rel.Status != qltapi.StatusGranted || rel.Concession {
		t.Fatalf("%+v", rel)
	}

	// Two valid inspections of one subject, one with checks and one without: the one without refuses.
	a.subjects.put(apparelLine("commitment.2", "120", "sku.1"))
	two := apparelLine("commitment.2", "120", "sku.1")
	two.OrderID = "order.two"
	a.subjects.put(two)
	_, err = a.inspect(a.qc, "insp.a", subjectOf("commitment.2"), "60", "60", checks(washed("LOT-A")))
	a.must(err)
	_, err = a.inspect(a.qc, "insp.b", subjectOf("commitment.2"), "60", "60")
	a.must(err)
	_, err = a.grant(a.qc, "rel.2", subjectOf("commitment.2"), "60")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.b/apparel_checks")
}

// APP-T10 "未测缩水率冒充实测值 → 未测数据拦截" and design 5.4 (migration qlt/000004 "未测标记 measured=false
// 不冒充实测"): a recording stores what it measured and marks the rest not measured — no zero, no
// default — binds the style cell, and shows both in the read. A release that rests on an unmeasured
// shrinkage is refused; the re-inspection that measured it releases.
func TestUnmeasuredValuesAreStoredAsNotMeasuredAndNeverRelease(t *testing.T) {
	a := newApparelQlt(t)
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	part := qltapi.ApparelCheck{DyeLotNo: "LOT-A", MeasuredWarpShrinkagePct: "2.5", MeasurementTolerancePass: yes(true), EvidenceIDs: []string{"wash"}}
	r, err := a.inspect(a.qc, "insp.1", subjectOf("commitment.1"), "120", "120", checks(part))
	a.must(err)
	if r.Status != qltapi.StatusRecorded || r.RowVersion != 1 {
		t.Fatalf("%+v", r)
	}
	if got := a.scalar("company.A", `SELECT concat_ws(' ', item_id, item_revision, color_code, size_code, dye_lot_policy,
		trim_scale(spec_warp_shrinkage_pct), trim_scale(spec_weft_shrinkage_pct), dye_lot_no, color_fastness_measured,
		coalesce(color_fastness_grade, 'NULL'), warp_shrinkage_measured, trim_scale(warp_shrinkage_pct), weft_shrinkage_measured,
		coalesce(weft_shrinkage_pct::text, 'NULL'), measurement_tolerance_measured, measurement_tolerance_pass, evidence_ids::text)
		FROM brant_qlt.inspection_apparel_check WHERE inspection_id = 'insp.1'`); got !=
		"style.1 2 RED M same_lot_per_color 3 2.5 LOT-A f NULL t 2.5 f NULL t t {wash}" {
		t.Fatalf("stored %s", got)
	}
	v, err := a.q.GetInspection(a.qc, "insp.1")
	a.must(err)
	if v.Apparel == nil || v.Apparel.Item != (qltapi.ApparelItemBinding{ItemID: "style.1", ItemRevision: 2, ColorCode: "RED", SizeCode: "M",
		DyeLotPolicy: "same_lot_per_color", SpecWarpShrinkagePct: "3", SpecWeftShrinkagePct: "2.5"}) || len(v.Apparel.Checks) != 1 {
		t.Fatalf("view %+v", v.Apparel)
	}
	if c := v.Apparel.Checks[0]; c.DyeLotNo != "LOT-A" || c.ColorFastnessMeasured || c.ColorFastnessGrade != "" || !c.WarpShrinkageMeasured ||
		c.MeasuredWarpShrinkagePct != "2.5" || c.WeftShrinkageMeasured || c.MeasuredWeftShrinkagePct != "" || !c.MeasurementToleranceMeasured ||
		c.MeasurementTolerancePass == nil || !*c.MeasurementTolerancePass || len(c.EvidenceIDs) != 1 {
		t.Fatalf("check %+v", c)
	}
	// The same request under another key is answered from the stored inspection; another content is not.
	again := a.inspection("insp.1", subjectOf("commitment.1"), "120", "120", checks(part))
	replay, err := a.q.RecordInspection(a.qc, again)
	a.must(err)
	if !replay.Replayed {
		t.Fatalf("%+v", replay)
	}
	_, err = a.inspect(a.qc, "insp.1", subjectOf("commitment.1"), "120", "120", checks(washed("LOT-A")))
	a.want(err, qltapi.CodeBusinessKeyConflict)

	// The weft shrinkage was not measured: nothing is released on it.
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "120")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.1/apparel_checks/0/measured_weft_shrinkage_pct")
	if !strings.Contains(reasonOf(err), "not measured") {
		t.Fatalf("reason %q", reasonOf(err))
	}
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "1")
	a.want(err, qltapi.CodeQualityReleaseExceedsConforming)
	if a.count("company.A", "brant_qlt.quality_release") != 0 {
		t.Fatal("released on an unmeasured value")
	}
	// Without the validator the checks are not judged, so the release is refused, not waved through.
	_, err = a.bare.GrantRelease(a.qc, a.grantCmd("rel.1", subjectOf("commitment.1"), "120"))
	a.refused(err, plugin.CodePluginNotEnabled, "/args/subject")
	// The re-inspection measured it.
	_, err = a.inspect(a.qc, "insp.2", subjectOf("commitment.1"), "120", "120", supersedes("insp.1"), checks(washed("LOT-A")))
	a.must(err)
	rel, err := a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "120")
	a.must(err)
	if rel.Status != qltapi.StatusGranted || rel.Concession {
		t.Fatalf("%+v", rel)
	}
}

// Design 5.4 "InspectionValidator 校验实测值是否在规格公差内": a dye lot washed above the style's warp
// shrinkage of 3 %, or outside the measurement tolerance, releases nothing — also not the quantity
// the inspection reports conforming. A concession does not change that (review point 2): the
// customer's consent covers mixed dye lots, not a value outside the specification or one that was
// not measured. The re-inspection that measures within the specification releases.
func TestShrinkageOutsideTheSpecificationRefusesTheRelease(t *testing.T) {
	a := newApparelQlt(t)
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	shrunk := washed("LOT-A")
	shrunk.MeasuredWarpShrinkagePct = "3.5"
	_, err := a.inspect(a.qc, "insp.1", subjectOf("commitment.1"), "120", "100", checks(shrunk))
	a.must(err)
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "100")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.1/apparel_checks/0/measured_warp_shrinkage_pct")
	if !strings.Contains(reasonOf(err), "3.5") || !strings.Contains(reasonOf(err), "above the style's 3 %") {
		t.Fatalf("reason %q", reasonOf(err))
	}
	// QLT-INV-001 keeps its place: the validator only adds refusals.
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "101")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/args/quantity")
	// Twenty pieces conceded: the shrinkage of the lot is still above the specification.
	a.concede("insp.1", "20")
	for _, quantity := range []string{"120", "100", "1"} {
		_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), quantity)
		a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.1/apparel_checks/0/measured_warp_shrinkage_pct")
	}
	if a.count("company.A", "brant_qlt.quality_release") != 0 {
		t.Fatal("a concession released a lot above the specification")
	}

	// A failed measurement tolerance and an unmeasured shrinkage: refused, with the concession too.
	a.subjects.put(apparelLine("commitment.2", "120", "sku.1"))
	failed := washed("LOT-B")
	failed.MeasurementTolerancePass = yes(false)
	_, err = a.inspect(a.qc, "insp.2", subjectOf("commitment.2"), "120", "120", checks(failed))
	a.must(err)
	_, err = a.grant(a.qc, "rel.2", subjectOf("commitment.2"), "120")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.2/apparel_checks/0/measurement_tolerance_pass")
	a.subjects.put(apparelLine("commitment.3", "1000", "sku.1"))
	unmeasured := washed("LOT-C")
	unmeasured.MeasuredWeftShrinkagePct = ""
	_, err = a.inspect(a.qc, "insp.3", subjectOf("commitment.3"), "1000", "990", checks(unmeasured))
	a.must(err)
	a.concede("insp.3", "10") // ten stained pieces
	_, err = a.grant(a.qc, "rel.3", subjectOf("commitment.3"), "1000")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.3/apparel_checks/0/measured_weft_shrinkage_pct")
	// The re-inspection of commitment.2 measured within the tolerance: released.
	_, err = a.inspect(a.qc, "insp.2b", subjectOf("commitment.2"), "120", "120", supersedes("insp.2"), checks(washed("LOT-B")))
	a.must(err)
	rel, err := a.grant(a.qc, "rel.2", subjectOf("commitment.2"), "120")
	a.must(err)
	if rel.Status != qltapi.StatusGranted || rel.Concession {
		t.Fatalf("%+v", rel)
	}
}

// NB-09: a style that states the lowest colour fastness grade it accepts has it bound with the style
// cell when the inspection is recorded, and a quality release is refused for a dye lot below it or
// not measured, with a concession as without one. A style that asked for none when the inspection was
// recorded is judged as before, whatever it asks for later; the re-inspection binds what it asks for
// then.
func TestColourFastnessBelowWhatTheStyleAsksForRefusesTheRelease(t *testing.T) {
	a := newApparelQlt(t)
	graded := func(lot, grade string) qltapi.ApparelCheck {
		c := washed(lot)
		c.ColorFastnessGrade = grade
		return c
	}
	bound := func(inspection string) string {
		return a.scalar("company.A", `SELECT coalesce(string_agg(coalesce(spec_color_fastness_grade_min, 'NULL'), ' ' ORDER BY check_seq), '')
			FROM brant_qlt.inspection_apparel_check WHERE inspection_id = '`+inspection+`'`)
	}
	// Recorded while the style asks for none: the worst grade, and no grade, release.
	a.subjects.put(apparelLine("commitment.before", "120", "sku.1"))
	_, err := a.inspect(a.qc, "insp.before", subjectOf("commitment.before"), "120", "120", checks(graded("LOT-A", "1")))
	a.must(err)

	a.cells.asks("style.1", "4")
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	_, err = a.inspect(a.qc, "insp.1", subjectOf("commitment.1"), "120", "100", checks(graded("LOT-A", "3-4")))
	a.must(err)
	if got := bound("insp.1"); got != "4" {
		t.Fatalf("bound %s", got)
	}
	v, err := a.q.GetInspection(a.qc, "insp.1")
	a.must(err)
	if v.Apparel == nil || v.Apparel.Item.SpecColorFastnessGradeMin != "4" || v.Apparel.Checks[0].ColorFastnessGrade != "3-4" {
		t.Fatalf("view %+v", v.Apparel)
	}
	const below = "/inspections/insp.1/apparel_checks/0/color_fastness_grade"
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "100")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, below)
	if reasonOf(err) != "The colour fastness of dye lot LOT-A of inspection insp.1 is grade 3-4, below the style's 4" {
		t.Fatalf("reason %q", reasonOf(err))
	}
	// Twenty pieces conceded: the customer's consent waives no value (design 5.4).
	a.concede("insp.1", "20")
	for _, quantity := range []string{"120", "100", "1"} {
		_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), quantity)
		a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, below)
	}
	// Not measured is no pass. (Two lots, on another order: one colour of an order comes from one lot.)
	two := apparelLine("commitment.2", "120", "sku.1")
	two.OrderID = "order.two"
	a.subjects.put(two)
	_, err = a.inspect(a.qc, "insp.2", subjectOf("commitment.2"), "120", "120", checks(graded("LOT-A", "4-5"), graded("LOT-B", "")))
	a.must(err)
	_, err = a.grant(a.qc, "rel.2", subjectOf("commitment.2"), "120")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.2/apparel_checks/1/color_fastness_grade")
	if !strings.Contains(reasonOf(err), "was not measured; the style asks for grade 4 or better") {
		t.Fatalf("reason %q", reasonOf(err))
	}
	if n := a.count("company.A", "brant_qlt.quality_release"); n != 0 {
		t.Fatalf("%d releases", n)
	}
	// The inspection recorded before the style asked for a grade is judged on what it bound.
	if got := bound("insp.before"); got != "NULL" {
		t.Fatalf("bound before %s", got)
	}
	_, err = a.grant(a.qc, "rel.before", subjectOf("commitment.before"), "120")
	a.must(err)

	// The style asks for less from now on: what insp.1 bound still decides, the re-inspection binds
	// the new grade and releases.
	a.cells.asks("style.1", "3-4")
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "120")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, below)
	_, err = a.inspect(a.qc, "insp.1b", subjectOf("commitment.1"), "120", "120", supersedes("insp.1"), checks(graded("LOT-A", "3-4")))
	a.must(err)
	rel, err := a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "120")
	a.must(err)
	if rel.Status != qltapi.StatusGranted || rel.Concession || bound("insp.1b") != "3-4" {
		t.Fatalf("%+v, bound %s", rel, bound("insp.1b"))
	}

	// Every grade of the scale is stored as asked for and as measured, and no other.
	for n, grade := range qltapi.ColorFastnessGrades() {
		id := "grade." + string(rune('a'+n))
		a.cells.asks("style.1", grade)
		a.subjects.put(apparelLine("commitment."+id, "120", "sku.1"))
		_, err = a.inspect(a.qc, "insp."+id, subjectOf("commitment."+id), "120", "120", checks(graded("LOT-A", grade)))
		a.must(err)
		if got := bound("insp." + id); got != grade {
			t.Errorf("grade %s bound as %s", grade, got)
		}
		_, err = a.grant(a.qc, "rel."+id, subjectOf("commitment."+id), "120")
		a.must(err)
	}
	a.cells.asks("style.1", "4.5") // CAT states none of these; a grade QLT cannot read is no style cell
	a.subjects.put(apparelLine("commitment.odd", "120", "sku.1"))
	_, err = a.inspect(a.qc, "insp.odd", subjectOf("commitment.odd"), "120", "120", checks(washed("LOT-A")))
	a.refused(err, kernel.CodeReferenceInvalid, "/args/apparel_item_id")
}

// APP-D02 and design 5.4 "若 dye_lot_policy = same_lot_per_color 且同色出现混缸且无让步处置，拒绝放行": two
// dye lots of colour RED refuse the release — within one inspection, and over another size of the
// colour on another commitment line of the order — unless a concession disposition covers the
// other lot. A style without a dye lot policy asks nothing.
func TestMixedDyeLotsOfOneColourNeedAConcession(t *testing.T) {
	a := newApparelQlt(t)
	const mixed = "/inspections/insp.1/apparel_checks"
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	_, err := a.inspect(a.qc, "insp.1", subjectOf("commitment.1"), "120", "100", checks(washed("LOT-A"), washed("LOT-B")))
	a.must(err)
	_, err = a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "100")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, mixed)
	if !strings.Contains(reasonOf(err), "LOT-A, LOT-B") {
		t.Fatalf("reason %q", reasonOf(err))
	}
	if rej, _ := kernel.AsRejection(err); rej.Category != kernel.CategoryInvalid {
		t.Fatalf("category %s", rej.Category)
	}
	// With the customer's concession on the inspection that found the two lots, it passes.
	a.concede("insp.1", "20")
	rel, err := a.grant(a.qc, "rel.1", subjectOf("commitment.1"), "120")
	a.must(err)
	if !rel.Concession {
		t.Fatalf("%+v", rel)
	}

	// Another order: size M from LOT-A, size L from LOT-B, each on its own commitment line.
	m, l := apparelLine("commitment.m", "60", "sku.1"), apparelLine("commitment.l", "60", "sku.2")
	m.OrderID, l.OrderID = "order.2", "order.2"
	a.subjects.put(m)
	a.subjects.put(l)
	_, err = a.inspect(a.qc, "insp.m", subjectOf("commitment.m"), "60", "60", checks(washed("LOT-A")))
	a.must(err)
	_, err = a.grant(a.qc, "rel.m.1", subjectOf("commitment.m"), "30")
	a.must(err) // one lot so far
	_, err = a.inspect(a.qc, "insp.l", subjectOf("commitment.l"), "60", "50", checks(washed("LOT-B")))
	a.must(err)
	_, err = a.grant(a.qc, "rel.m.2", subjectOf("commitment.m"), "30")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.m/apparel_checks")
	_, err = a.grant(a.qc, "rel.l", subjectOf("commitment.l"), "50")
	a.refused(err, qltapi.CodeQualityReleaseExceedsConforming, "/inspections/insp.l/apparel_checks")
	// The concession on size L's inspection covers LOT-B for the colour.
	a.concede("insp.l", "10")
	_, err = a.grant(a.qc, "rel.m.2", subjectOf("commitment.m"), "30")
	a.must(err)
	_, err = a.grant(a.qc, "rel.l", subjectOf("commitment.l"), "60")
	a.must(err)
	// A superseded inspection no longer states its lot: order.3 has LOT-B corrected to LOT-A.
	m3, l3 := apparelLine("commitment.m3", "60", "sku.1"), apparelLine("commitment.l3", "60", "sku.2")
	m3.OrderID, l3.OrderID = "order.3", "order.3"
	a.subjects.put(m3)
	a.subjects.put(l3)
	_, err = a.inspect(a.qc, "insp.m3", subjectOf("commitment.m3"), "60", "60", checks(washed("LOT-A")))
	a.must(err)
	_, err = a.inspect(a.qc, "insp.l3", subjectOf("commitment.l3"), "60", "60", checks(washed("LOT-B")))
	a.must(err)
	_, err = a.grant(a.qc, "rel.m3", subjectOf("commitment.m3"), "60")
	a.want(err, qltapi.CodeQualityReleaseExceedsConforming)
	_, err = a.inspect(a.qc, "insp.l3.2", subjectOf("commitment.l3"), "60", "60", supersedes("insp.l3"), checks(washed("LOT-A")))
	a.must(err)
	_, err = a.grant(a.qc, "rel.m3", subjectOf("commitment.m3"), "60")
	a.must(err)

	// Policy none: two lots of a colour are no matter of the release.
	a.cells.put("style.free", "sku.1", "RED", "M", catapi.DyeLotNone)
	free := apparelLine("commitment.free", "120", "sku.1")
	free.OrderID = "order.4"
	a.subjects.put(free)
	_, err = a.inspect(a.qc, "insp.free", subjectOf("commitment.free"), "120", "120", func(c *qltapi.RecordInspection) {
		c.ApparelItemID, c.ApparelChecks = "style.free", []qltapi.ApparelCheck{washed("LOT-A"), washed("LOT-B")}
	})
	a.must(err)
	_, err = a.grant(a.qc, "rel.free", subjectOf("commitment.free"), "120")
	a.must(err)
}

// Migration qlt/000004: the apparel checks are written with their inspection and never change;
// "not measured" cannot carry a value; another company sees none (FORCE RLS on app.tenant_id and
// app.company_id).
func TestApparelChecksAreImmutableAndScoped(t *testing.T) {
	a := newApparelQlt(t)
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	_, err := a.inspect(a.qc, "insp.1", subjectOf("commitment.1"), "120", "100", checks(washed("LOT-A")))
	a.must(err)
	if n, other := a.count("company.A", "brant_qlt.inspection_apparel_check"), a.count("company.B", "brant_qlt.inspection_apparel_check"); n != 1 || other != 0 {
		t.Fatalf("company.A sees %d, company.B sees %d", n, other)
	}
	if got := a.scalar("company.A", `SELECT concat_ws(' ', relrowsecurity, relforcerowsecurity) FROM pg_class
		WHERE oid = 'brant_qlt.inspection_apparel_check'::regclass`); got != "t t" {
		t.Fatalf("row security %s", got)
	}
	const copyRow = `INSERT INTO brant_qlt.inspection_apparel_check SELECT tenant_id, company_id, inspection_id, 2, item_id, item_revision, color_code,
		size_code, dye_lot_policy, spec_warp_shrinkage_pct, spec_weft_shrinkage_pct, 'LOT-Z', %s FROM brant_qlt.inspection_apparel_check
		WHERE inspection_id = 'insp.1'`
	measured := `color_fastness_measured, color_fastness_grade, warp_shrinkage_measured, warp_shrinkage_pct, weft_shrinkage_measured,
		weft_shrinkage_pct, measurement_tolerance_measured, measurement_tolerance_pass, evidence_ids`
	for _, sql := range []string{
		`UPDATE brant_qlt.inspection_apparel_check SET warp_shrinkage_pct = 1 WHERE inspection_id = 'insp.1'`,
		`UPDATE brant_qlt.inspection_apparel_check SET dye_lot_no = 'LOT-B' WHERE inspection_id = 'insp.1'`,
		`DELETE FROM brant_qlt.inspection_apparel_check WHERE inspection_id = 'insp.1'`,
	} {
		if err := a.exec("company.A", sql); err == nil || !strings.Contains(err.Error(), "brant_qlt") && !strings.Contains(err.Error(), "42501") {
			t.Errorf("as brant_app %s: %v", sql, err)
		}
		if err := a.asOwner("company.A", sql); err == nil || !strings.Contains(err.Error(), "brant_qlt") {
			t.Errorf("as the owner %s: %v", sql, err)
		}
	}
	// A value without its measured flag, and a flag without its value (the owner bypasses nothing).
	for _, columns := range []string{
		strings.Replace(measured, "warp_shrinkage_measured", "false", 1),
		strings.Replace(measured, "weft_shrinkage_pct,", "NULL,", 1),
		strings.Replace(measured, "measurement_tolerance_measured", "false", 1),
		strings.Replace(measured, "color_fastness_grade", "NULL", 1),
	} {
		if err := a.exec("company.A", strings.Replace(copyRow, "%s", columns, 1)); sqlCode(err) != "23514" {
			t.Errorf("%s: %v", columns, err)
		}
	}
	// A dye lot number with a leading blank, a control character or more than 64 characters (review
	// point 6: the table holds the format the contract states).
	for _, lot := range []string{`' LOT-Z'`, `'LOT-Z '`, `E'LOT\tZ'`, `repeat('9', 65)`, `''`} {
		if err := a.exec("company.A", strings.Replace(strings.Replace(copyRow, "'LOT-Z'", lot, 1), "%s", measured, 1)); sqlCode(err) != "23514" {
			t.Errorf("dye lot number %s: %v", lot, err)
		}
	}
	// A check of another style cell on the same inspection, and a check added once the inspection
	// was disposed.
	other := strings.Replace(strings.Replace(copyRow, "color_code,\n", "'BLUE',\n", 1), "%s", measured, 1)
	if err := a.exec("company.A", other); err == nil || !strings.Contains(err.Error(), "one style cell") {
		t.Errorf("another cell: %v", err)
	}
	// The colour fastness grade the style asks for is part of the cell (qlt/000008), and a grade of the scale.
	if err := a.exec("company.A", strings.Replace(copyRow, "%s", measured+", '4'", 1)); err == nil || !strings.Contains(err.Error(), "one style cell") {
		t.Errorf("another grade asked for: %v", err)
	}
	if err := a.exec("company.A", strings.Replace(copyRow, "%s", measured+", '4.5'", 1)); err == nil || sqlCode(err) != "23514" && !strings.Contains(err.Error(), "one style cell") {
		t.Errorf("a grade off the scale: %v", err)
	}
	_, err = a.q.DecideDisposition(a.qc, qltapi.DecideDisposition{IdempotencyKey: a.key(), InspectionID: "insp.1", ExpectedVersion: 1,
		Reason: "返工", Items: []qltapi.DispositionItem{{Action: qltapi.DispositionRework, Quantity: "20"}}})
	a.must(err)
	late := strings.Replace(copyRow, "%s", measured, 1)
	if err := a.exec("company.A", late); err == nil || !strings.Contains(err.Error(), "not being recorded") {
		t.Errorf("a late check: %v", err)
	}
	if n := a.count("company.A", "brant_qlt.inspection_apparel_check"); n != 1 {
		t.Fatalf("%d rows", n)
	}
}

// The composed process (bootstrap.Contexts): PUR's InspectionSubject v1 states the document profile
// TRD gives the order (design 5.1, 5.4), CAT's style read answers the cell through the composition
// root's adapter, and the apparel plugin's validator is injected. The apparel order's commitment
// line takes apparel checks and its release is judged on them; the generic order's line is refused
// DOCUMENT_PROFILE_MISMATCH and inspects and releases as before.
func TestApparelInspectionOnTheComposedProcess(t *testing.T) {
	q := newOrderWorld(t)
	_, err := q.c.EXT.Enable(q.author, plugin.EnablePlugin{IdempotencyKey: q.key(), PluginID: plugin.ApparelPluginID})
	q.must(err)
	generic := q.activeOrder("quote.1")
	order := q.activeOrderFrom("apparel", q.apparelData())
	px := newPurDeliver(q.scenWorld, func() *pur.Module { return q.c.PUR })
	for id, o := range map[string]string{"generic": generic.ObjectID, "apparel": order.ObjectID} {
		offer := "offer.1"
		if id == "apparel" {
			offer = "offer.apparel"
		}
		d, err := q.c.PUR.PrepareDraft(q.author, purapi.PrepareDraft{IdempotencyKey: q.key(), DraftID: "purchase." + id, OrderID: o,
			Lines: []purapi.DraftLine{purLine("120", purSource(offer))}, SelectionReason: purReason})
		q.must(err)
		px.issued("commitment."+id, d)
	}
	lines, err := q.c.PUR.ResolveCommitmentLines(q.author, []purapi.CommitmentLineRef{{CommitmentID: "commitment.generic", OrderLineID: "L1"},
		{CommitmentID: "commitment.apparel", OrderLineID: "L1"}})
	q.must(err)
	sku := lines[purapi.CommitmentLineRef{CommitmentID: "commitment.apparel", OrderLineID: "L1"}]
	if g := lines[purapi.CommitmentLineRef{CommitmentID: "commitment.generic", OrderLineID: "L1"}]; g.DocumentProfile != "generic" ||
		sku.DocumentProfile != "apparel" || sku.Code != "" || g.ProfileCode != "" || sku.ProfileCode != "" {
		t.Fatalf("PUR states %q and %q (%q, %q)", g.DocumentProfile, sku.DocumentProfile, g.ProfileCode, sku.ProfileCode)
	}

	// CAT: the style the inspection names holds the order line's SKU specification as RED M, warp
	// shrinkage 3.25 %. The apparel quote of this world already has the style ST01 its cost BOM is
	// of (item.st01); a style code is a business key, so this one has its own.
	style := styleTech("RED", "M", sku.SkuID)
	style.StyleCode = "ST01Q"
	style.IdempotencyKey, style.ItemID = q.key(), "style.st01"
	style.Variants[0].SpecRevision = sku.SpecRevision
	style.ColorFastnessGradeMin = "4"
	saved, err := q.c.CAT.SaveItem(q.author, style)
	q.must(err)
	_, err = q.c.CAT.ConfirmItem(q.author, catapi.ConfirmItem{IdempotencyKey: q.key(), ItemID: "style.st01", ExpectedVersion: saved.RowVersion,
		Revision: 1, EvidenceIDs: []string{"src.1"}})
	q.must(err)

	qc := q.assign("qc.1", "quality_inspector")
	q.source(qc, "standard", "合成检验标准：AQL 2.5，一般检验水平 II")
	q.source(qc, "wash", "合成水洗测试报告")
	_, err = q.file(qc, "report", "final-inspection.txt", evdapi.MimeText, "合成验货报告", "")
	q.must(err)
	record := func(id, commitment string, edit ...func(*qltapi.RecordInspection)) (qltapi.InspectionReceipt, error) {
		cmd := qltapi.RecordInspection{IdempotencyKey: q.key(), InspectionID: id,
			Subject:           qltapi.SubjectRef{Kind: qltapi.SubjectCommitmentLine, ID: commitment, LineID: "L1"},
			InspectedQuantity: "120", ConformingQuantity: "120", NonconformingQuantity: "0", Sampling: qltapi.Sampling{Method: qltapi.SamplingFull},
			Standard: qltapi.StandardRef{SourceID: "standard"}, Inspector: qltapi.Inspector{Kind: qltapi.InspectorInternal}, ReportFileID: "report",
			InspectedAt: kernel.FormatTimestamp(q.win.from)}
		for _, e := range edit {
			e(&cmd)
		}
		return q.c.QLT.RecordInspection(qc, cmd)
	}
	grant := func(id, commitment string) (qltapi.ReleaseReceipt, error) {
		return q.c.QLT.GrantRelease(qc, qltapi.GrantRelease{IdempotencyKey: q.key(), ReleaseID: id,
			Subject: qltapi.SubjectRef{Kind: qltapi.SubjectCommitmentLine, ID: commitment, LineID: "L1"}, Quantity: "120",
			ValidUntil: kernel.FormatTimestamp(q.win.from.AddDate(1, 0, 0))})
	}
	st01 := func(cs ...qltapi.ApparelCheck) func(*qltapi.RecordInspection) {
		return func(c *qltapi.RecordInspection) { c.ApparelItemID, c.ApparelChecks = "style.st01", cs }
	}
	// The generic order's line.
	_, err = record("insp.generic", "commitment.generic", st01(washed("LOT-A")))
	if code(err) != plugin.CodeDocumentProfileMismatch || path(err) != "/args/apparel_checks" {
		t.Fatalf("generic subject: %s at %s", code(err), path(err))
	}
	_, err = record("insp.generic", "commitment.generic")
	q.must(err)
	_, err = grant("rel.generic", "commitment.generic")
	q.must(err)
	// The apparel order's line: a style CAT does not have, then ST01.
	_, err = record("insp.apparel", "commitment.apparel", func(c *qltapi.RecordInspection) {
		c.ApparelItemID, c.ApparelChecks = "style.none", []qltapi.ApparelCheck{washed("LOT-A")}
	})
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/apparel_item_id" {
		t.Fatalf("unknown style: %s at %s", code(err), path(err))
	}
	shrunk := washed("LOT-A")
	shrunk.MeasuredWarpShrinkagePct = "3.26"
	_, err = record("insp.apparel", "commitment.apparel", st01(shrunk, washed("LOT-B")))
	q.must(err)
	v, err := q.c.QLT.GetInspection(qc, "insp.apparel")
	q.must(err)
	if v.Apparel == nil || v.Apparel.Item != (qltapi.ApparelItemBinding{ItemID: "style.st01", ItemRevision: 1, ColorCode: "RED", SizeCode: "M",
		DyeLotPolicy: catapi.DyeLotSameColor, SpecWarpShrinkagePct: "3.25", SpecWeftShrinkagePct: "2", SpecColorFastnessGradeMin: "4"}) ||
		len(v.Apparel.Checks) != 2 {
		t.Fatalf("bound %+v", v.Apparel)
	}
	_, err = grant("rel.apparel", "commitment.apparel")
	if code(err) != qltapi.CodeQualityReleaseExceedsConforming || path(err) != "/inspections/insp.apparel/apparel_checks/0/measured_warp_shrinkage_pct" {
		t.Fatalf("shrunk lot: %s at %s", code(err), path(err))
	}
	// The correction measures 3.25 % (at the specification) on one lot, whose colour fastness is below
	// the grade 4 the CAT style asks for; the next one measured grade 4, and the release is granted.
	at := washed("LOT-A")
	at.MeasuredWarpShrinkagePct, at.ColorFastnessGrade = "3.25", "3-4"
	_, err = record("insp.apparel.2", "commitment.apparel", func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.apparel", "复测后更正"
	}, st01(at))
	q.must(err)
	_, err = grant("rel.apparel", "commitment.apparel")
	if code(err) != qltapi.CodeQualityReleaseExceedsConforming || path(err) != "/inspections/insp.apparel.2/apparel_checks/0/color_fastness_grade" {
		t.Fatalf("pale lot: %s at %s", code(err), path(err))
	}
	at.ColorFastnessGrade = "4"
	_, err = record("insp.apparel.3", "commitment.apparel", func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.apparel.2", "复测后更正"
	}, st01(at))
	q.must(err)
	rel, err := grant("rel.apparel", "commitment.apparel")
	q.must(err)
	if rel.Status != qltapi.StatusGranted {
		t.Fatalf("%+v", rel)
	}
}

// The wire form (design 5.4; APP-T10): inspection.record takes apparel_item_id and apparel_checks in
// snake_case; a value that was not measured is left out — null is no way to say it, strict JSON
// refuses it — and the read shows each value with its measured flag. The transport is the composed
// one with QLT on the in-memory ports.
func TestApparelChecksOverHTTP(t *testing.T) {
	a := newApparelQlt(t)
	a.cells.asks("style.1", "3-4")
	a.subjects.put(apparelLine("commitment.1", "120", "sku.1"))
	is := newIssuer(t)
	verifier, err := oidc.New(oidc.Config{Issuer: is.srv.URL, Audience: "brant-api", AllowInsecureHTTP: true})
	a.must(err)
	c := a.c
	handler, err := httpapi.New(httpapi.Config{EVD: c.EVD, PTY: c.PTY, CAT: c.CAT, INQ: c.INQ, POL: c.POL, REF: c.REF, SUP: c.SUP, CST: c.CST,
		TRD: c.TRD, PUR: c.PUR, QLT: a.q, Verifier: oidc.HeaderVerifier{Tokens: verifier}, Clock: bento.SystemClock{}})
	a.must(err)
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	qc := &client{t: t, base: srv.URL, token: is.token(a.tenant, "company.A", "qc.1", "human")}
	args := func(id string, check map[string]any) map[string]any {
		return map[string]any{"inspection_id": id, "subject": map[string]any{"kind": qltapi.SubjectCommitmentLine, "id": "commitment.1", "line_id": "L1"},
			"inspected_quantity": "120", "conforming_quantity": "120", "nonconforming_quantity": "0",
			"sampling": map[string]any{"method": qltapi.SamplingFull}, "standard": map[string]any{"source_id": "standard"},
			"inspector": map[string]any{"kind": qltapi.InspectorInternal}, "report_file_id": "report",
			"inspected_at":    kernel.FormatTimestamp(a.now.Add(-time.Hour)),
			"apparel_item_id": "style.1", "apparel_checks": []any{check}}
	}
	if status, out := qc.try("qlt", qltapi.Contract, qltapi.CommandRecordInspection, args("insp.null", map[string]any{"dye_lot_no": "LOT-A",
		"measured_weft_shrinkage_pct": nil, "evidence_ids": []any{"wash"}})); status != http.StatusUnprocessableEntity ||
		out["code"] != kernel.CodeSchemaInvalid {
		t.Fatalf("null for not measured: %d %v", status, out)
	}
	if status, out := qc.try("qlt", qltapi.Contract, qltapi.CommandRecordInspection, args("insp.float", map[string]any{"dye_lot_no": "LOT-A",
		"measured_weft_shrinkage_pct": 2.5, "evidence_ids": []any{"wash"}})); status != http.StatusUnprocessableEntity ||
		out["code"] != kernel.CodeSchemaInvalid {
		t.Fatalf("a float: %d %v", status, out)
	}
	r := qc.command("qlt", qltapi.Contract, qltapi.CommandRecordInspection, args("insp.http", map[string]any{"dye_lot_no": "LOT-A",
		"color_fastness_grade": "4", "measured_warp_shrinkage_pct": "2.5", "measurement_tolerance_pass": false, "evidence_ids": []any{"wash"}}))
	if r["object_id"] != "insp.http" || r["status"] != qltapi.StatusRecorded {
		t.Fatalf("record %v", r)
	}
	status, insp := qc.do("GET", "/api/brant/v1/qlt/inspections/insp.http", nil)
	apparel, _ := insp["apparel"].(map[string]any)
	item, _ := apparel["item"].(map[string]any)
	list, _ := apparel["checks"].([]any)
	if status != http.StatusOK || item["item_id"] != "style.1" || item["color_code"] != "RED" || item["dye_lot_policy"] != "same_lot_per_color" ||
		item["spec_warp_shrinkage_pct"] != "3" || item["spec_color_fastness_grade_min"] != "3-4" || len(list) != 1 {
		t.Fatalf("inspection %d %v", status, insp)
	}
	check := list[0].(map[string]any)
	_, weft := check["measured_weft_shrinkage_pct"]
	if check["dye_lot_no"] != "LOT-A" || check["color_fastness_measured"] != true || check["color_fastness_grade"] != "4" ||
		check["warp_shrinkage_measured"] != true || check["measured_warp_shrinkage_pct"] != "2.5" || check["weft_shrinkage_measured"] != false || weft ||
		check["measurement_tolerance_measured"] != true || check["measurement_tolerance_pass"] != false {
		t.Fatalf("check %v", check)
	}
	// The release is refused over HTTP as 422 with the rule's member.
	status, out := qc.try("qlt", qltapi.Contract, qltapi.CommandGrantRelease, map[string]any{"release_id": "rel.http",
		"subject": map[string]any{"kind": qltapi.SubjectCommitmentLine, "id": "commitment.1", "line_id": "L1"}, "quantity": "120",
		"valid_until": kernel.FormatTimestamp(a.now.Add(30 * 24 * time.Hour))})
	if status != http.StatusUnprocessableEntity || out["code"] != qltapi.CodeQualityReleaseExceedsConforming {
		t.Fatalf("release %d %v", status, out)
	}
}
