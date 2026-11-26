package quote

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The plugin snapshot of a revision (WBS S7-03; design 5.2, 7.1; baseline 5.3). A quote of an
// industry document profile is validated by the profile's plugin when it is frozen and when it is
// activated, after TRD's own checks. Every finding is kept with the revision, with what ran (the
// plugin's ID, version, contract version and manifest hash), the business hash the findings are of
// and the company policy they were judged under. The findings merge as reject > requires_approval
// > pass; a rejecting finding refuses the command, so a stored snapshot is a pass or requires
// approval.
//
// A finding that requires approval is covered by the revision's approval, explicitly and bound to
// the content: quote.review.decide restates the hash of the freeze snapshot and the rule IDs it
// approves (PluginAck), as a margin exception restates the shortfall. An approval without it never
// covers a finding. At activation the validator runs again on the facts as they are then: every
// finding that requires approval must be one the approved freeze snapshot holds (same rule, code
// and path), or the approval is stale for it.

// Stages and merged verdicts of a snapshot.
const (
	StageFreeze   = "freeze"
	StageActivate = "activate"

	PluginPass             = "pass"
	PluginRequiresApproval = "requires_approval"
	PluginReject           = "reject"
)

// PluginFinding is one finding as stored. Path is relative to the commercial document ("/data/...").
type PluginFinding struct {
	RuleID        string   `json:"rule_id"`
	Verdict       string   `json:"verdict"`
	Code          string   `json:"code,omitempty"`
	Path          string   `json:"path"`
	Message       string   `json:"message,omitempty"`
	Waivable      bool     `json:"waivable"`
	ApprovalScope string   `json:"approval_scope,omitempty"`
	EvidenceIDs   []string `json:"evidence_ids,omitempty"`
}

// PluginPolicy is the company policy the findings were judged under.
type PluginPolicy struct {
	RequiredSampleStage string `json:"required_sample_stage"`
	SampleMissing       string `json:"sample_missing"`
	Unmeasured          string `json:"unmeasured"`
}

// pluginDocument is the canonical content of a snapshot; its SHA-256 identifies the snapshot.
type pluginDocument struct {
	PluginID         string          `json:"plugin_id"`
	PluginVersion    string          `json:"plugin_version"`
	ContractVersion  string          `json:"contract_version"`
	ManifestSHA256   string          `json:"manifest_sha256"`
	Stage            string          `json:"stage"`
	QuoteID          string          `json:"quote_id"`
	BusinessRevision int64           `json:"business_revision"`
	BusinessHash     string          `json:"business_hash"`
	Policy           PluginPolicy    `json:"policy"`
	Verdict          string          `json:"verdict"`
	Findings         []PluginFinding `json:"findings"`
}

// PluginSnapshot is the stored result of one validation of one revision.
type PluginSnapshot struct {
	Revision        int64
	Stage           string
	PluginID        string
	PluginVersion   string
	ContractVersion string
	ManifestSHA256  string
	BusinessHash    string
	Policy          PluginPolicy
	Verdict         string
	Findings        []PluginFinding
	Document        []byte
	SHA256          string
	Recorded        Act
	RootVersion     int64
	Fresh           bool
}

// PluginRun names what ran: the plugin and its exact version and manifest.
type PluginRun struct {
	PluginID        string
	PluginVersion   string
	ContractVersion string
	ManifestSHA256  string
}

// MergeVerdict is baseline 5.3's merge: reject over requires_approval over pass, whatever the order.
func MergeVerdict(findings []PluginFinding) string {
	out := PluginPass
	for _, f := range findings {
		switch f.Verdict {
		case PluginReject:
			return PluginReject
		case PluginRequiresApproval:
			out = PluginRequiresApproval
		}
	}
	return out
}

func compareFinding(a, b PluginFinding) int {
	return cmp.Or(cmp.Compare(a.RuleID, b.RuleID), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Code, b.Code), cmp.Compare(a.Verdict, b.Verdict))
}

// NewPluginSnapshot builds the snapshot of revision rev of quote id at stage: the findings in
// rule, path and code order, their merged verdict, and the canonical document with its hash.
func NewPluginSnapshot(id string, rev int64, stage, businessHash string, run PluginRun, policy PluginPolicy, findings []PluginFinding) (*PluginSnapshot, error) {
	sorted := slices.SortedFunc(slices.Values(findings), compareFinding)
	if sorted == nil {
		sorted = []PluginFinding{}
	}
	s := &PluginSnapshot{Revision: rev, Stage: stage, PluginID: run.PluginID, PluginVersion: run.PluginVersion, ContractVersion: run.ContractVersion,
		ManifestSHA256: run.ManifestSHA256, BusinessHash: businessHash, Policy: policy, Verdict: MergeVerdict(sorted), Findings: sorted, Fresh: true}
	tree, err := TreeOf(pluginDocument{PluginID: s.PluginID, PluginVersion: s.PluginVersion, ContractVersion: s.ContractVersion,
		ManifestSHA256: s.ManifestSHA256, Stage: stage, QuoteID: id, BusinessRevision: rev, BusinessHash: businessHash, Policy: policy,
		Verdict: s.Verdict, Findings: sorted})
	if err != nil {
		return nil, err
	}
	if s.Document, err = Canonical(tree); err != nil {
		return nil, err
	}
	s.SHA256 = Hash(s.Document)
	return s, nil
}

// Rejection returns the first rejecting finding in the snapshot's order, or nil.
func (s *PluginSnapshot) Rejection() *PluginFinding {
	for i := range s.Findings {
		if s.Findings[i].Verdict == PluginReject {
			return &s.Findings[i]
		}
	}
	return nil
}

// ApprovalRules returns the rule IDs of the findings that require approval, each once, sorted.
func (s *PluginSnapshot) ApprovalRules() []string {
	var out []string
	if s == nil {
		return out
	}
	for _, f := range s.Findings {
		if f.Verdict == PluginRequiresApproval {
			out = append(out, f.RuleID)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// PluginAck is the explicit approval of a freeze snapshot's findings: the snapshot's hash and the
// rule IDs approved.
type PluginAck struct {
	SnapshotSHA256 string
	RuleIDs        []string
	Fresh          bool
}

// PluginSnapshot returns the snapshot of revision rev at stage, or nil.
func (q *Quote) PluginSnapshot(rev int64, stage string) *PluginSnapshot {
	for _, s := range q.Plugins {
		if s.Revision == rev && s.Stage == stage {
			return s
		}
	}
	return nil
}

// RecordPlugin keeps snapshot s, recorded by by at now, with the root as the command leaves it. A
// rejecting snapshot is never kept: its command is refused.
func (q *Quote) RecordPlugin(s *PluginSnapshot, by kernel.ActorRef, epoch int64, now time.Time) error {
	if s.Verdict == PluginReject || q.PluginSnapshot(s.Revision, s.Stage) != nil {
		return fmt.Errorf("quote: plugin snapshot of revision %d at %s is not recorded", s.Revision, s.Stage)
	}
	s.Recorded, s.RootVersion = Act{By: by, Epoch: epoch, At: kernel.Instant(now)}, q.RootVersion
	q.Plugins = append(q.Plugins, s)
	return nil
}

// ackPlugin judges the plugin approval claim of an approving decision on review's revision and
// returns what the approval keeps: the freeze snapshot requires approval and the claim restates its
// hash and exactly its rule IDs (APPROVAL_REQUIRED without a claim, APPROVAL_REFERENCE_MISMATCH for
// another hash or other rules); a revision whose snapshot passes takes no claim (INVALID_STATE).
func (q *Quote) ackPlugin(claim *PluginAck, review *Review) (*PluginAck, error) {
	const p = "/args/plugin_approval"
	rules := q.PluginSnapshot(review.Revision, StageFreeze).ApprovalRules()
	switch {
	case len(rules) == 0 && claim == nil:
		return nil, nil
	case len(rules) == 0:
		return nil, kernel.Reject(kernel.CodeInvalidState, p, "The revision has no industry finding that needs approval")
	case claim == nil:
		return nil, fail(CodeApprovalRequired, p, "The revision's industry findings need an explicit approval: restate the snapshot hash and the rule IDs")
	}
	snap := q.PluginSnapshot(review.Revision, StageFreeze)
	stated := slices.Compact(slices.Sorted(slices.Values(claim.RuleIDs)))
	switch {
	case claim.SnapshotSHA256 != snap.SHA256:
		return nil, fail(CodeApprovalReferenceMismatch, p+"/snapshot_sha256", "The approval is of another plugin snapshot")
	case !slices.Equal(stated, rules):
		return nil, fail(CodeApprovalReferenceMismatch, p+"/rule_ids", "The approval names other rules than the findings that need approval")
	}
	return &PluginAck{SnapshotSHA256: snap.SHA256, RuleIDs: rules, Fresh: true}, nil
}

// CoversPlugin decides whether approval a covers what the validator found when revision rev is
// activated (now): every finding that requires approval is one the freeze snapshot a approved
// holds, with the same rule, code and path (APPROVAL_STALE otherwise, at path). A rejecting
// finding is the caller's refusal, not judged here.
func (q *Quote) CoversPlugin(a *Approval, now *PluginSnapshot, path string) error {
	frozen := q.PluginSnapshot(now.Revision, StageFreeze)
	for _, f := range now.Findings {
		if f.Verdict != PluginRequiresApproval {
			continue
		}
		covered := frozen != nil && a != nil && a.Plugin != nil && a.Plugin.SnapshotSHA256 == frozen.SHA256 &&
			slices.Contains(a.Plugin.RuleIDs, f.RuleID) && slices.ContainsFunc(frozen.Findings, func(o PluginFinding) bool {
			return o.Verdict == PluginRequiresApproval && o.RuleID == f.RuleID && o.Code == f.Code && o.Path == f.Path
		})
		if !covered {
			return fail(CodeApprovalStale, path, "The approval does not cover the industry finding "+f.RuleID+" at "+f.Path+" raised at activation")
		}
	}
	return nil
}
