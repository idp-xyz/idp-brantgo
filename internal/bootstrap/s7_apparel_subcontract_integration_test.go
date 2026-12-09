//go:build integration

package bootstrap_test

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	mfgapi "go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// WBS S7-03 unit C, gap 1 of the reviews (apparel plugin design 5.4: apparel checks are taken "仅当
// 所检采购承诺／委外单归属 apparel 订单时", a purchase commitment or a subcontract order): garments
// a subcontractor made for an apparel order are inspected and released like those a supplier
// delivered. On the composed process MFG's InspectionSubject v1 states the document profile of the
// order a subcontract operation serves, read from TRD's OrderProfile v1 with MFG's executor; QLT
// takes apparel checks on the operation of the apparel order and refuses its release without them.
//
// Before this unit the subject stated no profile: apparel checks on a subcontract operation were
// DEPENDENCY_NOT_SUPPORTED and quality_release.grant did not judge it, so such garments were
// released on QLT-INV-001 alone. The test shows that state by unbinding MFG's port to TRD.
//
// A subcontract issued without a demand commitment may name an order TRD does not have (S6): no
// release is granted on it, see TestNoReleaseBeforeTheOrderASubcontractNamesExists.
func TestApparelChecksOnASubcontractOperation(t *testing.T) {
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
	lines, err := q.c.PUR.ResolveCommitmentLines(q.author, []purapi.CommitmentLineRef{{CommitmentID: "commitment.apparel", OrderLineID: "L1"},
		{CommitmentID: "commitment.generic", OrderLineID: "L1"}})
	q.must(err)
	sku := lines[purapi.CommitmentLineRef{CommitmentID: "commitment.apparel", OrderLineID: "L1"}]
	// The generic order sells another SKU than the apparel one (design 5.1 rule 1).
	plain := lines[purapi.CommitmentLineRef{CommitmentID: "commitment.generic", OrderLineID: "L1"}]

	// MFG: one plan with an operation per subcontract, each sewing the order line's SKU (a demand caps
	// what its operation issues): for the generic order and for the apparel order, each on its purchase
	// commitment, and one that cites no commitment and names an order TRD does not have (S6 admits that).
	maker := q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "maker.1"},
		// number.issue: POL issues the subcontract's number as its issuer (S7-12), as the purchaser's job has it.
		Permissions: []string{mfgapi.CommandConfigure, mfgapi.CommandPublish, mfgapi.CommandIssue, mfgapi.PermissionRead, "number.issue"}, DataScope: "company"})
	_, err = q.c.MFG.ConfigureModule(maker, mfgapi.ConfigureModule{IdempotencyKey: q.key(), Enabled: true})
	q.must(err)
	var operations []mfgapi.OperationInput
	for i, id := range []string{"sc.generic", "sc.apparel", "sc.none"} {
		of := sku
		if id == "sc.generic" {
			of = plain
		}
		operations = append(operations, mfgapi.OperationInput{OperationID: "op." + id, Name: "sew", Sequence: int64(i + 1), SkuID: of.SkuID,
			SpecRevision: of.SpecRevision, Quantity: "120", UnitID: of.UnitID, UnitRevision: of.UnitRevision})
	}
	_, err = q.c.MFG.PublishPlan(maker, mfgapi.PublishPlan{IdempotencyKey: q.key(), PlanID: "plan.1", Target: mfgapi.StatusPublished,
		FactoryPartyID: "supplier.1", Operations: operations,
		Materials: []mfgapi.MaterialInput{{MaterialID: "mat.1", Kind: mfgapi.MaterialOurSupply, SkuID: "sku.cloth", Quantity: "360",
			UnitID: sku.UnitID, UnitRevision: sku.UnitRevision}}})
	q.must(err)
	issue := func(id, commitment, orderID string) {
		t.Helper()
		_, err := q.c.MFG.IssueSubcontract(maker, mfgapi.IssueSubcontract{IdempotencyKey: q.key(), SubcontractID: id, PlanID: "plan.1",
			OperationID: "op." + id, Quantity: "120", UnitID: sku.UnitID, UnitRevision: sku.UnitRevision, Currency: "USD", MinorUnits: 2,
			ProcessingFeeMinor: "0", CommitmentID: commitment, OrderID: orderID, OrderLineID: "L1"})
		q.must(err)
	}
	issue("sc.generic", "commitment.generic", generic.ObjectID)
	issue("sc.apparel", "commitment.apparel", order.ObjectID)
	issue("sc.none", "", "order.none")

	// What MFG states: the order's profile, whoever asks; an order TRD does not have is said so.
	for id, want := range map[string]mfgapi.InspectionSubject{"sc.generic": {DocumentProfile: "generic"}, "sc.apparel": {DocumentProfile: "apparel"},
		"sc.none": {ProfileCode: kernel.CodeReferenceInvalid, ProfileReason: "TRD has no order order.none"}} {
		got, err := q.c.MFG.ResolveInspectionSubject(maker, id, "op."+id)
		q.must(err)
		if got.Code != "" || got.DocumentProfile != want.DocumentProfile || got.ProfileCode != want.ProfileCode || got.ProfileReason != want.ProfileReason {
			t.Fatalf("%s: MFG states %q (%s: %s)", id, got.DocumentProfile, got.ProfileCode, got.ProfileReason)
		}
	}

	style := styleTech("RED", "M", sku.SkuID)
	style.StyleCode = "ST01Q"
	style.IdempotencyKey, style.ItemID = q.key(), "style.st01"
	style.Variants[0].SpecRevision = sku.SpecRevision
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
	subject := func(id string) qltapi.SubjectRef {
		return qltapi.SubjectRef{Kind: qltapi.SubjectSubcontractOperation, ID: id, LineID: "op." + id}
	}
	record := func(id, subcontract string, edit ...func(*qltapi.RecordInspection)) (qltapi.InspectionReceipt, error) {
		cmd := qltapi.RecordInspection{IdempotencyKey: q.key(), InspectionID: id, Subject: subject(subcontract),
			InspectedQuantity: "120", ConformingQuantity: "120", NonconformingQuantity: "0", Sampling: qltapi.Sampling{Method: qltapi.SamplingFull},
			Standard: qltapi.StandardRef{SourceID: "standard"}, Inspector: qltapi.Inspector{Kind: qltapi.InspectorInternal}, ReportFileID: "report",
			InspectedAt: kernel.FormatTimestamp(q.win.from)}
		for _, e := range edit {
			e(&cmd)
		}
		return q.c.QLT.RecordInspection(qc, cmd)
	}
	grant := func(id, subcontract string) (qltapi.ReleaseReceipt, error) {
		return q.c.QLT.GrantRelease(qc, qltapi.GrantRelease{IdempotencyKey: q.key(), ReleaseID: id, Subject: subject(subcontract), Quantity: "120",
			ValidUntil: kernel.FormatTimestamp(q.win.from.AddDate(1, 0, 0))})
	}
	st01 := func(cs ...qltapi.ApparelCheck) func(*qltapi.RecordInspection) {
		return func(c *qltapi.RecordInspection) { c.ApparelItemID, c.ApparelChecks = "style.st01", cs }
	}

	// The generic order's operation takes no apparel checks and releases as before.
	_, err = record("insp.generic", "sc.generic", st01(washed("LOT-A")))
	if code(err) != plugin.CodeDocumentProfileMismatch || path(err) != "/args/apparel_checks" {
		t.Fatalf("generic subcontract: %s at %s", code(err), path(err))
	}
	_, err = record("insp.generic", "sc.generic")
	q.must(err)
	_, err = grant("rel.generic", "sc.generic")
	q.must(err)
	// The operation that names an order TRD does not have: nobody can say whether it is apparel, so it
	// takes no apparel checks and no release is granted on it (as for a PUR line), though an
	// inspection of it may be recorded.
	_, err = record("insp.none", "sc.none", st01(washed("LOT-A")))
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/apparel_checks" || !strings.Contains(reason(err), "TRD has no order order.none") {
		t.Fatalf("apparel checks on a subcontract of an order TRD does not have: %s at %s (%s)", code(err), path(err), reason(err))
	}
	_, err = record("insp.none", "sc.none")
	q.must(err)
	_, err = grant("rel.none", "sc.none")
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/subject" || !strings.Contains(reason(err), "TRD has no order order.none") {
		t.Fatalf("a release on a subcontract of an order TRD does not have: %s at %s (%s)", code(err), path(err), reason(err))
	}
	if n := q.world.scalar("company.A", `SELECT count(*)::text FROM brant_qlt.quality_release WHERE subject_id = 'sc.none'`); n != "0" {
		t.Fatalf("%s releases of sc.none", n)
	}

	// The gap as it was: an MFG that states no profile. Apparel checks are refused and nothing would
	// judge the release.
	bound := q.c.MFG.Profiles
	q.c.MFG.UseOrderProfiles(nil)
	_, err = record("insp.apparel", "sc.apparel", st01(washed("LOT-A")))
	if code(err) != qltapi.CodeDependencyNotSupported || path(err) != "/args/apparel_checks" {
		t.Fatalf("an MFG without TRD's OrderProfile v1: %s at %s", code(err), path(err))
	}
	q.c.MFG.UseOrderProfiles(bound)

	// The apparel order's operation. An inspection may be recorded without the checks; a release
	// that rests on it is refused, as on a purchase commitment line.
	_, err = record("insp.apparel", "sc.apparel")
	q.must(err)
	_, err = grant("rel.apparel", "sc.apparel")
	if code(err) != qltapi.CodeQualityReleaseExceedsConforming || !strings.HasPrefix(path(err), "/inspections/insp.apparel") {
		t.Fatalf("a release on an inspection without apparel checks: %s at %s", code(err), path(err))
	}
	// The checks, with the warp shrinkage beyond the style's 3.25 %: recorded as evidence, not released.
	shrunk := washed("LOT-A")
	shrunk.MeasuredWarpShrinkagePct = "3.26"
	_, err = record("insp.apparel.2", "sc.apparel", func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.apparel", "补充水洗测试"
	}, st01(shrunk))
	q.must(err)
	v, err := q.c.QLT.GetInspection(qc, "insp.apparel.2")
	q.must(err)
	if v.Apparel == nil || v.Apparel.Item != (qltapi.ApparelItemBinding{ItemID: "style.st01", ItemRevision: 1, ColorCode: "RED", SizeCode: "M",
		DyeLotPolicy: catapi.DyeLotSameColor, SpecWarpShrinkagePct: "3.25", SpecWeftShrinkagePct: "2"}) || len(v.Apparel.Checks) != 1 {
		t.Fatalf("bound %+v", v.Apparel)
	}
	_, err = grant("rel.apparel", "sc.apparel")
	if code(err) != qltapi.CodeQualityReleaseExceedsConforming || path(err) != "/inspections/insp.apparel.2/apparel_checks/0/measured_warp_shrinkage_pct" {
		t.Fatalf("shrunk lot: %s at %s", code(err), path(err))
	}
	// Measured within the specification: released.
	_, err = record("insp.apparel.3", "sc.apparel", func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.apparel.2", "复测后更正"
	}, st01(washed("LOT-A")))
	q.must(err)
	rel, err := grant("rel.apparel", "sc.apparel")
	q.must(err)
	if rel.Status != qltapi.StatusGranted {
		t.Fatalf("%+v", rel)
	}
}

// The review of unit C, point 1. Order IDs are the client's to choose and a subcontract issued
// without a demand commitment names its order unverified. So this was possible: issue a subcontract
// naming order.late line L1 before any such order exists; record an inspection without apparel
// checks; have the release granted, unjudged, because nobody could say the order is apparel; prepare
// and activate order.late as an apparel order; ship it on that release — FUL matches the order
// line, the specification, the unit and the supplier, not how the release was judged.
//
// It stops at the release: quality_release.grant on a subject that names an order TRD does not have
// is REFERENCE_INVALID ("TRD has no order order.late"), and nothing is released. Once the order
// exists as an apparel order the same subject is judged as apparel: the release is refused without
// apparel checks and granted with them.
func TestNoReleaseBeforeTheOrderASubcontractNamesExists(t *testing.T) {
	q := newOrderWorld(t)
	_, err := q.c.EXT.Enable(q.author, plugin.EnablePlugin{IdempotencyKey: q.key(), PluginID: plugin.ApparelPluginID})
	q.must(err)
	d := q.apparelData() // makes the apparel inquiry, costing, style and sample; no order yet
	line := d.Lines[0]
	maker := q.provision(bootstrap.Grant{Scope: q.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "maker.1"},
		// number.issue: POL issues the subcontract's number as its issuer (S7-12), as the purchaser's job has it.
		Permissions: []string{mfgapi.CommandConfigure, mfgapi.CommandPublish, mfgapi.CommandIssue, mfgapi.PermissionRead, "number.issue"}, DataScope: "company"})
	_, err = q.c.MFG.ConfigureModule(maker, mfgapi.ConfigureModule{IdempotencyKey: q.key(), Enabled: true})
	q.must(err)
	_, err = q.c.MFG.PublishPlan(maker, mfgapi.PublishPlan{IdempotencyKey: q.key(), PlanID: "plan.early", Target: mfgapi.StatusPublished,
		FactoryPartyID: "supplier.1", Operations: []mfgapi.OperationInput{{OperationID: "op.1", Name: "sew", Sequence: 1, SkuID: line.Sku.SkuID,
			SpecRevision: line.Sku.SpecRevision, Quantity: "120", UnitID: line.UnitRef.ID, UnitRevision: line.UnitRef.Revision}},
		Materials: []mfgapi.MaterialInput{{MaterialID: "mat.1", Kind: mfgapi.MaterialOurSupply, SkuID: "sku.cloth", Quantity: "120",
			UnitID: line.UnitRef.ID, UnitRevision: line.UnitRef.Revision}}})
	q.must(err)
	_, err = q.c.MFG.IssueSubcontract(maker, mfgapi.IssueSubcontract{IdempotencyKey: q.key(), SubcontractID: "sc.early", PlanID: "plan.early",
		OperationID: "op.1", Quantity: "120", UnitID: line.UnitRef.ID, UnitRevision: line.UnitRef.Revision, Currency: "USD", MinorUnits: 2,
		ProcessingFeeMinor: "0", OrderID: "order.late", OrderLineID: "L1"})
	q.must(err)

	qc := q.assign("qc.1", "quality_inspector")
	q.source(qc, "standard", "合成检验标准：AQL 2.5，一般检验水平 II")
	q.source(qc, "wash", "合成水洗测试报告")
	_, err = q.file(qc, "report", "final-inspection.txt", evdapi.MimeText, "合成验货报告", "")
	q.must(err)
	subject := qltapi.SubjectRef{Kind: qltapi.SubjectSubcontractOperation, ID: "sc.early", LineID: "op.1"}
	record := func(id string, edit ...func(*qltapi.RecordInspection)) error {
		cmd := qltapi.RecordInspection{IdempotencyKey: q.key(), InspectionID: id, Subject: subject, InspectedQuantity: "120",
			ConformingQuantity: "120", NonconformingQuantity: "0", Sampling: qltapi.Sampling{Method: qltapi.SamplingFull},
			Standard: qltapi.StandardRef{SourceID: "standard"}, Inspector: qltapi.Inspector{Kind: qltapi.InspectorInternal}, ReportFileID: "report",
			InspectedAt: kernel.FormatTimestamp(q.win.from)}
		for _, e := range edit {
			e(&cmd)
		}
		_, err := q.c.QLT.RecordInspection(qc, cmd)
		return err
	}
	grant := func() error {
		_, err := q.c.QLT.GrantRelease(qc, qltapi.GrantRelease{IdempotencyKey: q.key(), ReleaseID: "rel.early", Subject: subject, Quantity: "120",
			ValidUntil: kernel.FormatTimestamp(q.win.from.AddDate(1, 0, 0))})
		return err
	}
	releases := func() string {
		return q.world.scalar("company.A", `SELECT count(*)::text FROM brant_qlt.quality_release WHERE subject_id = 'sc.early'`)
	}

	// Before the order exists: an inspection without apparel checks is recorded; no release.
	q.must(record("insp.early"))
	err = grant()
	if code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/subject" || !strings.Contains(reason(err), "TRD has no order order.late") {
		t.Fatalf("a release before the order exists: %s at %s (%s)", code(err), path(err), reason(err))
	}
	if releases() != "0" {
		t.Fatal("a release was stored before the order exists")
	}

	// The order is prepared and activated under that ID, as an apparel order.
	order := q.activeOrderFrom("late", d)
	if order.ObjectID != "order.late" {
		t.Fatalf("order %+v", order)
	}
	got, err := q.c.MFG.ResolveInspectionSubject(maker, "sc.early", "op.1")
	q.must(err)
	if got.DocumentProfile != "apparel" || got.ProfileCode != "" {
		t.Fatalf("MFG states %q (%s) once the order exists", got.DocumentProfile, got.ProfileCode)
	}
	// The inspection recorded before is still without apparel checks: judged as apparel, not released.
	err = grant()
	if code(err) != qltapi.CodeQualityReleaseExceedsConforming || !strings.HasPrefix(path(err), "/inspections/insp.early") || releases() != "0" {
		t.Fatalf("a release of the apparel order's operation on an inspection without apparel checks: %s at %s", code(err), path(err))
	}
	q.must(record("insp.early.2", func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.early", "补充水洗测试"
		c.ApparelItemID, c.ApparelChecks = "item.st01", []qltapi.ApparelCheck{washed("LOT-A")}
	}))
	q.must(grant())
	if releases() != "1" {
		t.Fatalf("%s releases after the apparel checks", releases())
	}
}
