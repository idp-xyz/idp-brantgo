package quote

import (
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

var (
	apparelRun    = PluginRun{PluginID: "industry.apparel", PluginVersion: "0.1.0", ContractVersion: "trade-extension.v1", ManifestSHA256: strings.Repeat("ab", 32)}
	apparelPolicy = PluginPolicy{RequiredSampleStage: "pp_sample", SampleMissing: "block", Unmeasured: "block"}
)

func found(rule, verdict, code, path string) PluginFinding {
	return PluginFinding{RuleID: rule, Verdict: verdict, Code: code, Path: path, Waivable: verdict == PluginRequiresApproval}
}

func pluginCode(err error) string {
	if rej, ok := kernel.AsRejection(err); ok {
		return rej.Code
	}
	if err != nil {
		return "ERROR: " + err.Error()
	}
	return "OK"
}

// Baseline 5.3 and design 5.2: every finding is kept, the merge is reject > requires_approval > pass
// whatever the order, and the snapshot's hash is a function of what ran, of the content and of the
// findings alone.
func TestPluginSnapshotKeepsEveryFindingAndMergesStrictly(t *testing.T) {
	hash := strings.Repeat("cd", 32)
	findings := []PluginFinding{found("APP-VAL-05", PluginRequiresApproval, "APPROVAL_REQUIRED", "/data/apparel_waivers/0"),
		found("APP-VAL-01", PluginPass, "", "/data/lines"), found("APP-VAL-03", PluginPass, "", "/data/lines")}
	a, err := NewPluginSnapshot("quote.1", 1, StageFreeze, hash, apparelRun, apparelPolicy, nil, findings)
	if err != nil {
		t.Fatal(err)
	}
	reversed := slices.Clone(findings)
	slices.Reverse(reversed)
	b, err := NewPluginSnapshot("quote.1", 1, StageFreeze, hash, apparelRun, apparelPolicy, nil, reversed)
	if err != nil {
		t.Fatal(err)
	}
	if a.SHA256 != b.SHA256 || a.Verdict != PluginRequiresApproval || len(a.Findings) != 3 || a.Findings[0].RuleID != "APP-VAL-01" ||
		a.SHA256 != Hash(a.Document) || a.Rejection() != nil || !slices.Equal(a.ApprovalRules(), []string{"APP-VAL-05"}) {
		t.Fatalf("snapshot %+v against %+v", a, b)
	}
	upgraded := apparelRun
	upgraded.PluginVersion = "0.2.0"
	for name, other := range map[string]func() (*PluginSnapshot, error){
		"another plugin version": func() (*PluginSnapshot, error) {
			return NewPluginSnapshot("quote.1", 1, StageFreeze, hash, upgraded, apparelPolicy, nil, findings)
		},
		"another business hash": func() (*PluginSnapshot, error) {
			return NewPluginSnapshot("quote.1", 1, StageFreeze, strings.Repeat("ef", 32), apparelRun, apparelPolicy, nil, findings)
		},
		"another stage": func() (*PluginSnapshot, error) {
			return NewPluginSnapshot("quote.1", 1, StageActivate, hash, apparelRun, apparelPolicy, nil, findings)
		},
	} {
		s, err := other()
		if err != nil || s.SHA256 == a.SHA256 {
			t.Fatalf("%s hashes as the first snapshot (%v)", name, err)
		}
	}
	rejecting, err := NewPluginSnapshot("quote.1", 1, StageFreeze, hash, apparelRun, apparelPolicy, nil,
		append(slices.Clone(findings), found("APP-VAL-03", PluginReject, "SAMPLE_SPEC_MISMATCH", "/data/lines/0/sample_stage")))
	if err != nil || rejecting.Verdict != PluginReject || rejecting.Rejection() == nil || rejecting.Rejection().Code != "SAMPLE_SPEC_MISMATCH" ||
		len(rejecting.Findings) != 4 {
		t.Fatalf("rejecting snapshot %+v (%v)", rejecting, err)
	}
	q := New("quote.1", "author", "trade")
	if err = q.RecordPlugin(rejecting, human("freezer"), 1, issuedAt); err == nil {
		t.Fatal("a rejecting snapshot was recorded: its command is refused instead")
	}
	if err = q.RecordPlugin(a, human("freezer"), 1, issuedAt); err != nil || q.PluginSnapshot(1, StageFreeze) != a {
		t.Fatalf("record: %v", err)
	}
	if err = q.RecordPlugin(b, human("freezer"), 1, issuedAt); err == nil {
		t.Fatal("a revision took a second freeze snapshot")
	}
}

// Design 5.2 (APP-VAL-05: 须显式内容绑定审批，注明规则 ID、快照哈希与插件版本): a finding that
// requires approval is covered only by an approval that restates the freeze snapshot's hash and
// exactly its rule IDs; at activation the approval covers the same finding and no other.
func TestApprovalCoversOnlyThePluginSnapshotItRestates(t *testing.T) {
	q := frozen(t, "8.0000", "0.10")
	hash := q.Revision(1).Seal.BusinessHash
	waiver := found("APP-VAL-05", PluginRequiresApproval, "APPROVAL_REQUIRED", "/data/apparel_waivers/0")
	snap, err := NewPluginSnapshot(q.ID, 1, StageFreeze, hash, apparelRun, apparelPolicy, nil, []PluginFinding{found("APP-VAL-01", PluginPass, "", "/data/lines"), waiver})
	if err != nil {
		t.Fatal(err)
	}
	if err = q.RecordPlugin(snap, human("freezer"), 1, issuedAt); err != nil {
		t.Fatal(err)
	}
	submitted(t, q, "review.1", 1)
	decide := func(claim *PluginAck) (*Approval, error) {
		_, a, err := q.Decide(ReviewDecision{ReviewID: "review.1", BusinessHash: hash, Decision: DecisionApprove, ApprovalID: "approval.1",
			ExpiresAt: issuedAt.Add(25 * time.Hour), Plugin: claim}, reviewer("reviewer", false), issuedAt.Add(time.Hour))
		return a, err
	}
	if _, err = decide(nil); pluginCode(err) != CodeApprovalRequired {
		t.Fatalf("an approval without the claim: %v", err)
	}
	if _, err = decide(&PluginAck{SnapshotSHA256: strings.Repeat("00", 32), RuleIDs: []string{"APP-VAL-05"}}); pluginCode(err) != CodeApprovalReferenceMismatch {
		t.Fatalf("another snapshot hash: %v", err)
	}
	if _, err = decide(&PluginAck{SnapshotSHA256: snap.SHA256, RuleIDs: []string{"APP-VAL-04", "APP-VAL-05"}}); pluginCode(err) != CodeApprovalReferenceMismatch {
		t.Fatalf("other rules: %v", err)
	}
	a, err := decide(&PluginAck{SnapshotSHA256: snap.SHA256, RuleIDs: []string{"APP-VAL-05", "APP-VAL-05"}})
	if err != nil || a.Plugin == nil || a.Plugin.SnapshotSHA256 != snap.SHA256 || !slices.Equal(a.Plugin.RuleIDs, []string{"APP-VAL-05"}) || !a.Plugin.Fresh {
		t.Fatalf("approval %+v: %v", a, err)
	}

	at := func(findings ...PluginFinding) *PluginSnapshot {
		s, err := NewPluginSnapshot(q.ID, 1, StageActivate, hash, apparelRun, apparelPolicy, nil, findings)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if err = q.CoversPlugin(a, at(found("APP-VAL-01", PluginPass, "", "/data/lines"), waiver), "/args/approval_id"); err != nil {
		t.Fatalf("the finding the approval restated: %v", err)
	}
	// A finding the freeze did not hold, the same rule at another path, and the same rule with
	// another code are not what the reviewer approved.
	for name, f := range map[string]PluginFinding{
		"a new rule":   found("APP-VAL-04", PluginRequiresApproval, "BOM_UNVERIFIED", "/data/cost_bom_ref"),
		"another path": found("APP-VAL-05", PluginRequiresApproval, "APPROVAL_REQUIRED", "/data/apparel_waivers/1"),
		"another code": found("APP-VAL-05", PluginRequiresApproval, "BOM_UNVERIFIED", "/data/apparel_waivers/0"),
	} {
		if err = q.CoversPlugin(a, at(waiver, f), "/args/approval_id"); pluginCode(err) != CodeApprovalStale {
			t.Fatalf("%s at activation: %v", name, err)
		}
	}
	bare := *a
	bare.Plugin = nil
	if err = q.CoversPlugin(&bare, at(waiver), "/args/approval_id"); pluginCode(err) != CodeApprovalStale {
		t.Fatalf("an approval that restated nothing: %v", err)
	}

	// A revision whose snapshot passes takes no claim.
	plain := frozen(t, "8.0000", "0.10")
	submitted(t, plain, "review.1", 1)
	_, _, err = plain.Decide(ReviewDecision{ReviewID: "review.1", BusinessHash: plain.Revision(1).Seal.BusinessHash, Decision: DecisionApprove,
		ApprovalID: "approval.1", ExpiresAt: issuedAt.Add(25 * time.Hour), Plugin: &PluginAck{SnapshotSHA256: snap.SHA256, RuleIDs: []string{"APP-VAL-05"}}},
		reviewer("reviewer", false), issuedAt.Add(time.Hour))
	if pluginCode(err) != kernel.CodeInvalidState {
		t.Fatalf("a claim on a revision without findings: %v", err)
	}
}

// Review finding 2: every sample finding of a line has the same path, so the stage is part of a
// finding's identity. An approval of "no approved fit sample" on line 0 does not cover "no approved
// pp_sample" on line 0 at activation. And the order of findings is total: two findings that differ
// only in their subject or message never trade places in the document.
func TestApprovalOfOneSampleStageDoesNotCoverAnother(t *testing.T) {
	q := frozen(t, "8.0000", "0.10")
	hash := q.Revision(1).Seal.BusinessHash
	missing := func(stage string) PluginFinding {
		f := found("APP-VAL-03", PluginRequiresApproval, "SAMPLE_APPROVAL_REQUIRED", "/data/lines/0/sample_stage")
		f.Subject, f.Message = stage, "No approved "+stage+" sample"
		return f
	}
	basis := &PluginBasis{BomID: "bom.1", Revision: 1, ContentSHA256: strings.Repeat("12", 32), Path: "/cost_snapshot_ref", Lines: []PluginBasisLine{}, Unmeasured: []string{}}
	snap, err := NewPluginSnapshot(q.ID, 1, StageFreeze, hash, apparelRun, apparelPolicy, basis, []PluginFinding{missing("fit")})
	if err != nil {
		t.Fatal(err)
	}
	if err = q.RecordPlugin(snap, human("freezer"), 1, issuedAt); err != nil {
		t.Fatal(err)
	}
	submitted(t, q, "review.1", 1)
	_, a, err := q.Decide(ReviewDecision{ReviewID: "review.1", BusinessHash: hash, Decision: DecisionApprove, ApprovalID: "approval.1",
		ExpiresAt: issuedAt.Add(25 * time.Hour), Plugin: &PluginAck{SnapshotSHA256: snap.SHA256, RuleIDs: []string{"APP-VAL-03"}}},
		reviewer("reviewer", false), issuedAt.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	at := func(findings ...PluginFinding) *PluginSnapshot {
		s, err := NewPluginSnapshot(q.ID, 1, StageActivate, hash, apparelRun, apparelPolicy, basis, findings)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if err = q.CoversPlugin(a, at(missing("fit")), "/args/approval_id"); err != nil {
		t.Fatalf("the stage the reviewer approved: %v", err)
	}
	if err = q.CoversPlugin(a, at(missing("pp_sample")), "/args/approval_id"); pluginCode(err) != CodeApprovalStale {
		t.Fatalf("another stage at the same path: %v", err)
	}

	// A total order: the same findings in any order give one document.
	both := []PluginFinding{missing("pp_sample"), missing("fit")}
	x, _ := NewPluginSnapshot(q.ID, 1, StageActivate, hash, apparelRun, apparelPolicy, basis, both)
	slices.Reverse(both)
	y, _ := NewPluginSnapshot(q.ID, 1, StageActivate, hash, apparelRun, apparelPolicy, basis, both)
	if x.SHA256 != y.SHA256 || x.Findings[0].Subject != "fit" {
		t.Fatalf("the findings' order is not total: %+v against %+v", x.Findings, y.Findings)
	}
	// The cost basis is part of what the snapshot seals.
	moved := *basis
	moved.ContentSHA256 = strings.Repeat("34", 32)
	if z, _ := NewPluginSnapshot(q.ID, 1, StageActivate, hash, apparelRun, apparelPolicy, &moved, both); z.SHA256 == x.SHA256 {
		t.Fatal("another cost BOM hash seals as the same snapshot")
	}
	// So are the cost BOMs of further styles; a quote of one style has no member for them, and its
	// snapshot is the one it was before a quote could have several.
	several := *basis
	several.Further = []PluginBasis{{BomID: "bom.2", Revision: 1, Path: "/cost_snapshot_ref", Lines: []PluginBasisLine{}, Unmeasured: []string{}}}
	z, _ := NewPluginSnapshot(q.ID, 1, StageActivate, hash, apparelRun, apparelPolicy, &several, both)
	if z.SHA256 == x.SHA256 || !strings.Contains(string(z.Document), `"further_styles":[{`) || strings.Contains(string(x.Document), "further_styles") {
		t.Fatalf("documents %s and %s", x.Document, z.Document)
	}
}

// The basis of an RFQ line is the only one the quote has, or of several the one that estimated it.
func TestTheBasisOfALineIsThatOfItsStyle(t *testing.T) {
	line := func(id string) []PluginBasisLine { return []PluginBasisLine{{RfqLineID: id, SkuID: "sku." + id}} }
	one := &PluginBasis{BomID: "bom.1", Lines: line("L1")}
	if one.Of("L1") != one || one.Of("L9") != one || len(one.Styles()) != 1 {
		t.Fatal("the only basis is not every line's")
	}
	two := &PluginBasis{BomID: "bom.1", Lines: line("L1"), Further: []PluginBasis{{BomID: "bom.2", Lines: line("L2")}}}
	if two.Of("L1") != two || two.Of("L2").BomID != "bom.2" || two.Of("L9") != nil || len(two.Styles()) != 2 {
		t.Fatal("a line's basis is not that of its style")
	}
	var none *PluginBasis
	if none.Of("L1") != nil || none.Styles() != nil {
		t.Fatal("no basis has a style")
	}
}
