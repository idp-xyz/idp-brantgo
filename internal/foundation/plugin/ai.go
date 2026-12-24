package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The five AI industry contracts (baseline 8.8, 18.1 and appendix B; apparel design 7.2; WBS
// S7-04). A plugin implements them as pure values and functions, like its other extension points:
// no database, no network, no clock. The platform reads what a function needs, as the actor it
// serves, and hands it over typed; what the plugin answers never grants a permission, never
// widens a delegation and never completes a task.
//
//	industry.semantics.v1  Semantics      the industry's terms, aliases, sources and mappings to core members
//	context.provider.v1    ContextResult  what the agent was shown of the industry's records, with its freshness
//	task.profile.v1        TaskProfile    goals, allowed actions, required checks, instruction hash, step limit
//	action.provider.v1     ActionSpec     the industry's draft actions; the platform binds and executes them
//	outcome.check.v1       CheckResult    the industry's required checks of a goal
const (
	CapabilitySemantics   = "industry.semantics.v1"
	CapabilityContext     = "context.provider.v1"
	CapabilityTaskProfile = "task.profile.v1"
	CapabilityAction      = "action.provider.v1"
	CapabilityOutcome     = "outcome.check.v1"
)

// ContractVersionAI is the version of the appendix B shapes the five contracts follow.
const ContractVersionAI = "0.1.0"

// TaskBundleBase is the ID of the ExecutionBundle of the Q01 task profile, which the bundle IDs of
// the industry task profiles extend. The AI layer's execution.Q01BundleID is this value.
const TaskBundleBase = "q01.agent"

// TaskBundleID is the ID of the ExecutionBundle of profile's task profile over the bundle base:
// "<base>.<profile>" (q01.agent.apparel). The generic profile runs under base itself.
func TaskBundleID(base string, profile DocumentProfile) string {
	if profile == "" || profile == ProfileGeneric {
		return base
	}
	return base + "." + string(profile)
}

// ProfileOfBundle is the document profile whose task profile a bundle of this ID serves: apparel
// for an ID TaskBundleID gives the apparel profile, generic for every other ID.
func ProfileOfBundle(bundleID string) DocumentProfile {
	if strings.HasSuffix(bundleID, "."+string(ProfileApparel)) {
		return ProfileApparel
	}
	return ProfileGeneric
}

// --- industry.semantics.v1 ---------------------------------------------------------------------

// Concepts a term stands for (appendix B Semantics.terms.concept).
const (
	ConceptStyle         = "style"
	ConceptColor         = "color"
	ConceptSize          = "size"
	ConceptSku           = "sku"
	ConceptQuantity      = "quantity"
	ConceptUOM           = "uom"
	ConceptCost          = "cost"
	ConceptSample        = "sample"
	ConceptSpecification = "specification"
)

var concepts = []string{ConceptStyle, ConceptColor, ConceptSize, ConceptSku, ConceptQuantity, ConceptUOM, ConceptCost, ConceptSample,
	ConceptSpecification}

// SourceRef says where a term comes from: the kind of record and its ID (a design section, a
// contract member, a standard). A term without a source is not published.
type SourceRef struct {
	Kind string
	ID   string
}

// Term is one industry term: its label, the words people use for it, the concept it stands for and
// where it comes from.
type Term struct {
	TermID  string
	Label   string
	Aliases []string
	Concept string
	Source  SourceRef
}

// Mapping maps an industry member to a core member through a conversion function of the platform's
// whitelist (Transform). It carries a name, never code: no script and no expression.
type Mapping struct {
	IndustryPath string
	CorePath     string
	Transform    string
}

// Semantics is industry.semantics.v1: the vocabulary an agent of the profile works with.
type Semantics struct {
	SemanticsID    string
	Version        string
	Terms          []Term
	Mappings       []Mapping
	RequiredFields []string
}

// Conversion functions a mapping may name. The whitelist is the platform's: a plugin cannot add to
// it, and a mapping that names anything else is refused when the plugin registers.
const (
	TransformIdentity      = "identity"
	TransformDozenToPieces = "uom.convert_dozen_to_pcs"
)

var transforms = map[string]func(kernel.Decimal) (kernel.Decimal, error){
	TransformIdentity:      func(d kernel.Decimal) (kernel.Decimal, error) { return d, nil },
	TransformDozenToPieces: func(d kernel.Decimal) (kernel.Decimal, error) { return d.Mul(kernel.DecimalFromInt(12)), nil },
}

// Transform returns the conversion function ref names, or false when the whitelist has none.
func Transform(ref string) (func(kernel.Decimal) (kernel.Decimal, error), bool) {
	f, ok := transforms[ref]
	return f, ok
}

// Transforms returns the names of the whitelist, sorted.
func Transforms() []string {
	out := make([]string, 0, len(transforms))
	for name := range transforms {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// word is the form of an identifier of the AI contracts: 1 to 64 characters without white space.
func word(s string) bool { return versionText(s) }

// Validate checks the closed shape: identified terms with a known concept and a source, mappings
// that name only whitelisted conversion functions, and at least one of each.
func (s Semantics) Validate() error {
	bad := func(what string) error { return fmt.Errorf("plugin: semantics %s: %s", s.SemanticsID, what) }
	if !word(s.SemanticsID) || s.Version != ContractVersionAI {
		return bad("id and version")
	}
	if len(s.Terms) == 0 || len(s.Mappings) == 0 || len(s.RequiredFields) == 0 {
		return bad("terms, mappings and required fields are required")
	}
	seen := map[string]bool{}
	for _, t := range s.Terms {
		switch {
		case !word(t.TermID) || seen[t.TermID]:
			return bad("term " + t.TermID)
		case t.Label == "" || len(t.Label) > 120 || !slices.Contains(concepts, t.Concept):
			return bad("term " + t.TermID + " label or concept")
		case !word(t.Source.Kind) || !word(t.Source.ID):
			return bad("term " + t.TermID + " has no source")
		}
		for _, a := range t.Aliases {
			if a == "" || len(a) > 120 {
				return bad("term " + t.TermID + " alias")
			}
		}
		seen[t.TermID] = true
	}
	for _, m := range s.Mappings {
		if !word(m.IndustryPath) || !word(m.CorePath) {
			return bad("mapping " + m.IndustryPath)
		}
		if _, ok := transforms[m.Transform]; !ok {
			return bad("mapping " + m.IndustryPath + " names " + m.Transform + ", which is not a conversion function of the platform")
		}
	}
	for _, f := range s.RequiredFields {
		if !word(f) {
			return bad("required field " + f)
		}
	}
	return nil
}

// SemanticsProvider is industry.semantics.v1 bound to one document profile.
type SemanticsProvider interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	Semantics() Semantics
}

// --- context.provider.v1 -----------------------------------------------------------------------

// Freshness of what the agent is shown (appendix B ContextResult.freshness). Nothing found is
// unconfirmed: it is never the same as a condition that holds.
const (
	FreshCurrent     = "current"
	FreshStale       = "stale"
	FreshConflict    = "conflict"
	FreshUnconfirmed = "unconfirmed"
)

// Subjects of the apparel context.
const (
	SubjectStyleMatrix    = "style_matrix"
	SubjectCostBOM        = "cost_bom"
	SubjectSampleApproval = "sample_approval"
)

// ContextStyle is a confirmed style cell the platform read for a SKU, as the agent.
type ContextStyle struct {
	ItemID          string
	Revision        int64
	ContentHash     string
	DocumentProfile string
	StyleCode       string
	ColorCode       string
	SizeCode        string
	SpecRevision    int64
}

// ContextSample is a sample approval the platform read for a SKU, as the agent: its Revision and the
// specification revision that binds, of the approved revision while one is approved, else of the
// latest. ApprovedAt is when it was approved (zero when the read does not say): an approval given at or
// before a substitution with sample impact of the cost BOM does not count (design 4.3), and a zero
// instant is never taken as "after".
type ContextSample struct {
	ApprovalID   string
	Stage        string
	Status       string // approved, draft, superseded or revoked
	Revision     int64
	SpecRevision int64
	ApprovedAt   time.Time
}

// ContextLine is one line of the inquiry: its SKU, the SKU's confirmed specification revision now
// (0 when the platform could not read it), and what it read of the style matrix and the samples.
// SamplesRead says whether the platform could read sample approvals for the SKU at all: false
// leaves them unconfirmed, whatever Samples holds.
type ContextLine struct {
	LineID       string
	SkuID        string
	SpecRevision int64
	Styles       []ContextStyle
	SamplesRead  bool
	Samples      []ContextSample
}

// ContextCostBasis is the cost BOM revision a cost snapshot of the inquiry was estimated from.
type ContextCostBasis struct {
	SnapshotID    string
	Adoptable     bool
	BomID         string
	Revision      int64
	ContentSHA256 string
	StyleID       string
	StyleRevision int64
	StyleHash     string
	SourcingMode  string
	Unmeasured    []string
	// SampleRequiredFrom is the instant of the approved substitution with sample impact that made
	// this cost BOM revision: a sample approval counts only when it was given after it. Zero when no
	// such substitution made the revision.
	SampleRequiredFrom time.Time
	// Further are the cost BOMs of the further styles of a snapshot estimated from one for each of
	// several: each names its cost BOM, its style, its unmeasured inputs and its SampleRequiredFrom.
	Further []ContextCostBasis
}

// Styles returns the basis of every style of b, its own first.
func (b ContextCostBasis) Styles() []ContextCostBasis {
	return append([]ContextCostBasis{b}, b.Further...)
}

// ContextInput is what context.provider.v1 judges: the inquiry's lines, the sample stage the
// company's policy requires, and the cost bases of the inquiry's cost snapshots, newest last.
type ContextInput struct {
	Lines               []ContextLine
	RequiredSampleStage string
	CostBases           []ContextCostBasis
}

// ContextRef names a record a context result rests on.
type ContextRef struct {
	Kind    string
	ID      string
	Version int64
	Hash    string
}

// ContextResult is one thing the agent is told about the industry's records: its subject, what it
// is about (a line, a SKU and stage, the inquiry), its freshness with a one-word reason, the
// records it rests on and a few named values.
type ContextResult struct {
	Subject   string
	Key       string
	Freshness string
	Reason    string
	Refs      []ContextRef
	Values    map[string]string
}

// ContextProvider is context.provider.v1 bound to one document profile.
type ContextProvider interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	Context(in ContextInput) ([]ContextResult, error)
}

// ValidFreshness reports whether f is one of the four freshness values.
func ValidFreshness(f string) bool {
	return f == FreshCurrent || f == FreshStale || f == FreshConflict || f == FreshUnconfirmed
}

// --- task.profile.v1 ---------------------------------------------------------------------------

// TaskProfile is task.profile.v1: the goals an agent of the profile pursues, the actions it may
// take (the platform still decides each one by capability, delegation and approval), the checks
// the industry requires of a goal, the instruction with its hash, and the step limit of a turn.
type TaskProfile struct {
	ProfileID         string
	ProfileVersion    string
	Goals             []string
	AllowedActions    []string
	RequiredChecks    []string
	InstructionRef    string
	Instruction       string
	InstructionSHA256 string
	MaxSteps          int
}

// Ref is "<profile id>@<version>", what a manifest's task_profile_ref names.
func (p TaskProfile) Ref() string { return p.ProfileID + "@" + p.ProfileVersion }

// InstructionHash returns the SHA-256 of an instruction text in lower-case hex.
func InstructionHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// Validate checks the closed shape. The instruction's hash must be the text's.
func (p TaskProfile) Validate() error {
	bad := func(what string) error { return fmt.Errorf("plugin: task profile %s: %s", p.ProfileID, what) }
	switch {
	case !word(p.ProfileID) || p.ProfileVersion != ContractVersionAI:
		return bad("id and version")
	case len(p.Goals) == 0 || len(p.AllowedActions) == 0 || len(p.AllowedActions) > 30 || len(p.RequiredChecks) == 0 || len(p.RequiredChecks) > 50:
		return bad("goals, allowed actions and required checks are required")
	case !word(p.InstructionRef) || p.Instruction == "" || p.InstructionSHA256 != InstructionHash(p.Instruction):
		return bad("the instruction hash is not the instruction's")
	case p.MaxSteps < 1 || p.MaxSteps > 100:
		return bad("max steps")
	}
	for _, list := range [][]string{p.Goals, p.AllowedActions, p.RequiredChecks} {
		seen := map[string]bool{}
		for _, x := range list {
			if !word(x) || seen[x] {
				return bad("entry " + x)
			}
			seen[x] = true
		}
	}
	for _, g := range p.Goals {
		if g != "quote_ready" && g != "order_active" {
			return bad("goal " + g)
		}
	}
	return nil
}

// TaskProfiler is task.profile.v1 bound to one document profile.
type TaskProfiler interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	TaskProfile() TaskProfile
}

// --- action.provider.v1 ------------------------------------------------------------------------

// ActionDraft is the only side-effect class an industry action may declare: a plugin never
// declares a step towards an effective quote or order.
const ActionDraft = "draft"

// ActionSpec is action.provider.v1: one draft an agent of the profile may write. Command is the
// owning context's command and Context its code. Members, when set, are the industry members the
// action adds to a command the platform already offers (cost_scenario.save_draft's cost_bom_ref and
// sourcing_mode); a spec without them is a command of its own. Declaring an action gives nobody a
// permission: the platform binds it to a capability or does not, and every call goes through the
// gateway, the task's action ledger, the delegation, the budget and the idempotency key like any
// other.
type ActionSpec struct {
	Command    string
	Context    string
	SideEffect string
	Members    []string
}

// ActionProvider is action.provider.v1 bound to one document profile.
type ActionProvider interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	Actions() []ActionSpec
}

func validActions(specs []ActionSpec) error {
	seen := map[string]bool{}
	for _, s := range specs {
		if !word(s.Command) || !word(s.Context) || seen[s.Command] {
			return fmt.Errorf("plugin: action %s", s.Command)
		}
		if s.SideEffect != ActionDraft {
			return fmt.Errorf("plugin: action %s declares %s; an industry action is a draft", s.Command, s.SideEffect)
		}
		for _, m := range s.Members {
			if !word(m) {
				return fmt.Errorf("plugin: action %s member %s", s.Command, m)
			}
		}
		seen[s.Command] = true
	}
	return nil
}

// --- outcome.check.v1 --------------------------------------------------------------------------

// Results of a check (appendix B CheckResult.result).
const (
	ResultSatisfied   = "satisfied"
	ResultUnsatisfied = "unsatisfied"
	ResultUnknown     = "unknown"
	ResultError       = "error"
)

// CodeCheckUnknown is the code of a required check nobody answered (error catalog
// REQUIRED_CHECK_UNKNOWN): never a pass.
const CodeCheckUnknown = "REQUIRED_CHECK_UNKNOWN"

// OutcomeInput is what outcome.check.v1 judges for goal Goal: the facts quote.validate.v1 reads,
// as the platform read them under its guards at the activation stage. A nil BOM means no cost BOM
// was guarded; a line without the sample fact of the stage the policy requires means the stage was
// not checked. Neither is ever read as a condition that holds.
type OutcomeInput struct {
	Goal  string
	Quote QuoteValidationInput
}

// CheckResult is one answer of outcome.check.v1. Required is what the plugin says; the platform
// does not read it: whether a check is required is what the plugin registered (Registry.
// RequiredChecks), and an answer of required false removes nothing (baseline 18.1). NeedsApproval
// marks an answer that holds only under an approval that covers it; the platform looks for that
// approval.
type CheckResult struct {
	CheckID       string
	Required      bool
	Result        string
	Code          string
	Path          string
	Subject       string
	RuleID        string
	NeedsApproval bool
}

// OutcomeChecker is outcome.check.v1 bound to one document profile.
type OutcomeChecker interface {
	PluginID() string
	DocumentProfile() DocumentProfile
	CheckOutcome(in OutcomeInput) ([]CheckResult, error)
}

// MergeOutcome is the platform's reading of a plugin's answers against the checks the plugin
// registered as required (baseline 18.1: the public and the industry's required checks are a
// union; registration decides what is required). It returns, in the order of required and then of
// the answers:
//
//   - every answer to a registered check, whatever its Required flag says, marked required;
//   - an unknown result with REQUIRED_CHECK_UNKNOWN for a registered check without an answer, and
//     for an answer whose result is not one of the four;
//   - an answer to a check that is not registered only when it says it is required (the union);
//     one that says it is not is a display item and is left out.
func MergeOutcome(required []string, answers []CheckResult) []CheckResult {
	var out []CheckResult
	valid := func(r string) bool {
		return r == ResultSatisfied || r == ResultUnsatisfied || r == ResultUnknown || r == ResultError
	}
	for _, id := range required {
		found := false
		for _, a := range answers {
			if a.CheckID != id {
				continue
			}
			found = true
			a.Required = true
			if !valid(a.Result) {
				a.Result, a.Code = ResultUnknown, CodeCheckUnknown
			}
			out = append(out, a)
		}
		if !found {
			out = append(out, CheckResult{CheckID: id, Required: true, Result: ResultUnknown, Code: CodeCheckUnknown})
		}
	}
	for _, a := range answers {
		if slices.Contains(required, a.CheckID) || !a.Required {
			continue
		}
		if !valid(a.Result) {
			a.Result, a.Code = ResultUnknown, CodeCheckUnknown
		}
		out = append(out, a)
	}
	return out
}
