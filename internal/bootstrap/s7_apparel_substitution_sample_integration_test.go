//go:build integration

package bootstrap_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	supapi "go.idp.xyz/idp-brant/internal/contexts/sup/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// WBS S7-03 unit C, gap 2 of the reviews (apparel plugin design 4.3: "若 sample_impact = true，批准后
// 自动要求目标 spec_revision 具备新的 SampleApproval"; APP-VAL-03) on PostgreSQL 16.
//
// A substitution of a cost BOM material that affects the sample is approved, which appends a
// verified revision of the BOM. A quote costed from that revision is made of a material the
// approved sample was not made of. Before this unit CAT's SampleGuard v1 accepted the approval
// given before the substitution and the quote froze and activated; now CostBOMGuard v1 answers the
// instant of the decision, SampleGuard v1 the instant of the approval, and quote.validate.v1
// compares them at freeze and at activation.

// substitutedChain makes apparel chain s of one red M cell of 120 PCS whose cost BOM bom.<s> was
// revised by an approved substitution of its trim with sample impact (revision 2), costs it as a
// full package from that revision and returns the quote on the frozen snapshot with the receipt of
// the pp_sample approved BEFORE the substitution and the BOM's root version.
func (q *trdWorld) substitutedChain(s string) (trdapi.QuoteData, catapi.Receipt, int64) {
	q.t.Helper()
	cells := []apparelCell{{sku: "sku." + s, color: "red", size: "M", qty: "120"}}
	scenario, rfq := q.apparelChain(s, cells)
	q.apparelBasis() // the trim, its offer and the metre
	version := q.verifiedBOM("bom."+s, cstapi.CostBOMData{DocumentProfile: "apparel", BaseSizeCode: "M", ItemID: "item." + s,
		Lines: []cstapi.CostBOMLine{{LineID: "T1", MaterialKind: cstapi.MaterialTrim, MaterialCode: "trim.1", Unit: "M", GradingMode: cstapi.GradingUniform,
			ConsumptionPerUnit: "0.05", WastageRatio: "0", ShrinkageFactor: "1", Measured: true, FormulaBasis: cstapi.FormulaDirect,
			Supply: &cstapi.SupplyRef{Kind: supapi.KindSupplierOffer, ID: "offer.trim", Revision: 1}}}})
	sample := q.approvedSample("sample."+s, "sku."+s, 1, catapi.StagePPSample)
	if v := q.costBOMGuard("company.A", cstapi.CostBOMRef{BomID: "bom." + s, Revision: 1}); !v.Adoptable() || !v.SampleRequiredFrom.IsZero() {
		q.t.Fatalf("revision 1, which no substitution made: %+v", v)
	}
	_, err := q.c.CST.RequestSubstitution(q.author, cstapi.RequestSubstitution{IdempotencyKey: q.key(), BomID: "bom." + s, ExpectedVersion: version,
		SubstitutionID: "sub." + s, OriginalLineID: "T1", OriginalMaterialCode: "trim.1", SubstituteMaterialCode: "trim.2", ApplicableQuantity: "6",
		TargetSpecRevision: 1, CostDeltaMinor: "0", Currency: "USD", MinorUnits: 2, SampleImpact: true, SubstituteMeasured: true,
		SubstituteEvidenceID: "src.1", Reason: "辅料停产，替代辅料手感不同，须重新确认产前样"})
	q.must(err)
	before := time.Now()
	decided, err := q.c.CST.DecideSubstitution(q.reviewer, cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom." + s, ExpectedVersion: version + 1,
		SubstitutionID: "sub." + s, Decision: cstapi.DecisionApprove})
	q.must(err)
	v := q.costBOMGuard("company.A", cstapi.CostBOMRef{BomID: "bom." + s, Revision: 2})
	if !v.Adoptable() || v.SampleRequiredFrom.Before(before.Add(-time.Second)) || v.SampleRequiredFrom.After(time.Now().Add(time.Second)) {
		q.t.Fatalf("revision 2 after the substitution with sample impact: %+v (decided between %s and now)", v, before)
	}
	// The read shows it (design 8.2): the superseded revision, the revision the approval appended with
	// the instant from which a sample approval must date, and the substitution with its decision.
	read, err := q.c.CST.GetCostBOM(q.author, "bom."+s)
	q.must(err)
	if len(read.Revisions) != 2 || read.ActiveRevision != 2 || read.Revisions[0].Status != "superseded" || !read.Revisions[0].SampleRequiredFrom.IsZero() ||
		read.Revisions[1].Status != cstapi.StatusVerifiedBOM || !read.Revisions[1].SampleRequiredFrom.Equal(v.SampleRequiredFrom) ||
		read.Revisions[1].ContentSHA256 != v.ContentSHA256 || read.Revisions[1].Lines[0].MaterialCode != "trim.2" || len(read.Substitutions) != 1 {
		q.t.Fatalf("the read of bom.%s: %+v", s, read)
	}
	if x := read.Substitutions[0]; x.SubstitutionID != "sub."+s || x.Status != "approved" || !x.SampleImpact || x.DecidedRevision != 2 ||
		x.DecidedBy == nil || x.DecidedBy.ID != "reviewer" || !x.DecidedAt.Equal(v.SampleRequiredFrom) || x.RequestedBy.ID != "editor" ||
		x.OriginalMaterialCode != "trim.1" || x.SubstituteMaterialCode != "trim.2" || !x.SubstituteMeasured {
		q.t.Fatalf("the substitution as the read shows it: %+v", x)
	}
	if _, err = q.c.CST.GetCostBOM(q.companyHuman("company.B", "other."+s), "bom."+s); code(err) != kernel.CodeNotFound {
		q.t.Fatalf("another company reads the cost BOM: %s", code(err))
	}
	scenario.CostBOMRef, scenario.SourcingMode = &cstapi.ScenarioBOMRef{BomID: "bom." + s, Revision: 2}, cstapi.SourcingFullPackage
	ev, err := q.evaluated(scenario)
	q.must(err)
	snap, err := q.freeze(q.reviewer, ev, 1)
	q.must(err)
	return q.quoteOn(s, rfq, snap, cells), sample, decided.RowVersion
}

// newSample has the author register and the reviewer approve a new revision of sample approval id
// (root version expected) for the same specification revision: an approval given now.
func (q *trdWorld) newSample(id, sku string, expected int64) catapi.Receipt {
	q.t.Helper()
	saved, err := q.c.CAT.SaveSample(q.author, catapi.SaveSample{IdempotencyKey: q.key(), SampleApprovalID: id, ExpectedVersion: expected, SkuID: sku,
		SpecRevision: 1, SampleStage: catapi.StagePPSample, TechPackSHA256: strings.Repeat("ef", 32), EvidenceIDs: []string{"evidence"}})
	q.must(err)
	approved, err := q.c.CAT.ApproveSample(q.reviewer, catapi.ApproveSample{IdempotencyKey: q.key(), SampleApprovalID: id,
		ExpectedVersion: saved.RowVersion, Revision: 2, EvidenceIDs: []string{"evidence"}})
	q.must(err)
	return approved
}

// The default company policy (a missing sample approval blocks): the quote on the substituted
// revision does not freeze on the sample approved before the substitution; with a sample approved
// after it, it freezes and activates, and both plugin snapshots pass. A substitution without sample
// impact asks for nothing.
func TestASubstitutionWithSampleImpactRequiresANewSampleApproval(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	d, sample, _ := q.substitutedChain("g2")
	saved, err := q.saveQuote(q.author, "quote.g2", 0, d)
	q.must(err)
	_, err = q.freezeQuote(q.author, "quote.g2", saved.RowVersion, 1)
	if code(err) != catapi.CodeSampleApprovalRequired || path(err) != "/args/data/lines/0/sample_stage" ||
		!strings.Contains(reason(err), "before the substitution with sample impact") {
		t.Fatalf("a freeze on the sample approved before the substitution: %s at %s (%s)", code(err), path(err), reason(err))
	}
	// The same approval still answers SampleGuard v1 as approved for the specification: only its
	// instant makes it insufficient.
	if v := q.sampleGuard("company.A", catapi.SampleRef{SkuID: "sku.g2", SpecRevision: 1, Stage: catapi.StagePPSample}); !v.Approved || v.ApprovedAt.IsZero() {
		t.Fatalf("SampleGuard v1 %+v", v)
	}
	q.newSample("sample.g2", "sku.g2", sample.RowVersion)
	f, err := q.freezeQuote(q.author, "quote.g2", saved.RowVersion, 1)
	q.must(err)
	if s := snapshotOf(t, q.getQuote("quote.g2"), 1, "freeze"); s.Verdict != "pass" || s.CostBasis == nil || s.CostBasis.Revision != 2 {
		t.Fatalf("freeze snapshot %+v", s)
	}
	_, err = q.submit(q.author, "quote.g2", f.RowVersion, 1, "review.g2")
	q.must(err)
	decided, err := q.c.TRD.DecideReview(q.reviewer, q.approval("quote.g2", f.RowVersion+1, "review.g2", f.BusinessHash, "approval.g2"))
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.g2", decided.RowVersion, 1, "approval.g2"))
	q.must(err)
	if s := snapshotOf(t, q.getQuote("quote.g2"), 1, "activate"); s.Verdict != "pass" {
		t.Fatalf("activation snapshot %+v", s)
	}

	// A substitution without sample impact: the revision it makes requires no new approval.
	version := q.verifiedBOM("bom.plain", bomDraft("bom.plain", "apparel", true, cstapi.GradingUniform, nil).Data)
	request := substitution("bom.plain", "sub.plain", version)
	request.IdempotencyKey, request.SampleImpact, request.CostDeltaMinor = q.key(), false, "0"
	_, err = q.c.CST.RequestSubstitution(q.author, request)
	q.must(err)
	_, err = q.c.CST.DecideSubstitution(q.reviewer, cstapi.DecideSubstitution{IdempotencyKey: q.key(), BomID: "bom.plain", ExpectedVersion: version + 1,
		SubstitutionID: "sub.plain", Decision: cstapi.DecisionApprove})
	q.must(err)
	if v := q.costBOMGuard("company.A", cstapi.CostBOMRef{BomID: "bom.plain", Revision: 2}); !v.Known || !v.SampleRequiredFrom.IsZero() {
		t.Fatalf("a substitution without sample impact: %+v", v)
	}
}

// The policy that lets a reviewer accept a missing sample approval (APP-VAL-03, APP-D01): the
// sample approved before the substitution is a finding that requires approval, with a subject of
// its own; the reviewer's approval restates it; the activation compares the instants again and
// finds the same, covered finding. That the comparison runs at activation is what its snapshot
// shows.
func TestAReviewerAcceptsASampleOfTheReplacedMaterialOnlyExplicitly(t *testing.T) {
	q := newTrdWorld(t)
	q.enableApparel()
	q.policy = q.configure(q.author, q.reviewer, polapi.KindPricingPolicy, "policy.lenient", 0, q.win.from, time.Time{}, polapi.ConfigData{
		PricingPolicy: &polapi.PricingPolicy{Name: "lenient apparel policy", CalculationCurrency: "USD", MinimumMargin: "0.1", QuoteValidDays: 7,
			MaxFXAgeSeconds: 3600, TaxProfile: q.tax, Apparel: &polapi.ApparelPolicy{RequiredSampleStage: "pp_sample",
				SampleMissing: polapi.ApparelRequiresApproval, Unmeasured: polapi.ApparelBlock}}}, true)
	d, _, _ := q.substitutedChain("g3")
	saved, err := q.saveQuote(q.author, "quote.g3", 0, d)
	q.must(err)
	f, err := q.freezeQuote(q.author, "quote.g3", saved.RowVersion, 1)
	q.must(err)
	needs := func(stage string) (trdapi.PluginSnapshotView, []string) {
		s := snapshotOf(t, q.getQuote("quote.g3"), 1, stage)
		var out []string
		for _, x := range s.Findings {
			if x.Verdict == "requires_approval" {
				out = append(out, x.RuleID+"/"+x.Subject+"/"+x.Code)
			}
		}
		return s, out
	}
	s, found := needs("freeze")
	if s.Verdict != "requires_approval" || fmt.Sprint(found) != "[APP-VAL-03/pp_sample:after_substitution/SAMPLE_APPROVAL_REQUIRED]" {
		t.Fatalf("freeze snapshot %s, findings %v", s.Verdict, found)
	}
	_, err = q.submit(q.author, "quote.g3", f.RowVersion, 1, "review.g3")
	q.must(err)
	approve := q.approval("quote.g3", f.RowVersion+1, "review.g3", f.BusinessHash, "approval.g3")
	_, err = q.c.TRD.DecideReview(q.reviewer, approve)
	q.want(err, trdapi.CodeApprovalRequired) // not approved by silence
	approve.IdempotencyKey = q.key()
	approve.PluginApproval = &trdapi.PluginApproval{SnapshotSHA256: s.SnapshotSHA256, RuleIDs: []string{"APP-VAL-03"}}
	decided, err := q.c.TRD.DecideReview(q.reviewer, approve)
	q.must(err)
	_, err = q.c.TRD.Activate(q.author, q.activateCmd("quote.g3", decided.RowVersion, 1, "approval.g3"))
	q.must(err)
	if s, found = needs("activate"); s.Verdict != "requires_approval" ||
		fmt.Sprint(found) != "[APP-VAL-03/pp_sample:after_substitution/SAMPLE_APPROVAL_REQUIRED]" {
		t.Fatalf("activation snapshot %s, findings %v", s.Verdict, found)
	}
}
