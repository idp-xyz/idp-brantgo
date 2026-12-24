package apparel

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The five AI industry contracts of industry.apparel (design 7.2; baseline 8.8, 18.1, appendix B;
// WBS S7-04): what an agent on an apparel inquiry is told, may do and is held to. Everything here
// is a value or a pure function: the platform reads the records, as the agent or under its guards,
// and hands them over typed. Nothing here grants a permission or completes a task.

// AI is the apparel implementation of the five AI contract ports of the plugin platform.
type AI struct{}

// NewAI returns the AI contracts of the apparel document profile.
func NewAI() AI { return AI{} }

// PluginID is the plugin the contracts belong to.
func (AI) PluginID() string { return PluginID }

// DocumentProfile is the profile the contracts are bound to.
func (AI) DocumentProfile() plugin.DocumentProfile { return plugin.ProfileApparel }

// --- industry.semantics.v1 ---------------------------------------------------------------------

// SemanticsID names the apparel vocabulary.
const SemanticsID = "semantics.apparel.q01"

func member(id string) plugin.SourceRef { return plugin.SourceRef{Kind: "contract_member", ID: id} }

// Semantics is the garment vocabulary: style, colour, size and the SKU they stand for; pieces and
// dozens; the sample stages; the fabric parameters; the cost BOM and how a garment is sourced. Each
// term names the contract member it comes from. The one conversion a mapping names is the
// platform's uom.convert_dozen_to_pcs.
func (AI) Semantics() plugin.Semantics {
	return plugin.Semantics{SemanticsID: SemanticsID, Version: plugin.ContractVersionAI,
		Terms: []plugin.Term{
			{TermID: "apparel.style", Label: "style", Aliases: []string{"style no", "style code", "article", "款号", "款式"},
				Concept: plugin.ConceptStyle, Source: member("brant.cat/0.1.0:item.style_code")},
			{TermID: "apparel.color", Label: "colour", Aliases: []string{"color", "colour code", "colorway", "色号", "颜色"},
				Concept: plugin.ConceptColor, Source: member("brant.cat/0.1.0:item.variants.color_code")},
			{TermID: "apparel.size", Label: "size", Aliases: []string{"size code", "尺码", "码"},
				Concept: plugin.ConceptSize, Source: member("brant.cat/0.1.0:item.variants.size_code")},
			{TermID: "apparel.sku", Label: "SKU of one style, colour and size", Aliases: []string{"style-colour-size", "款色码"},
				Concept: plugin.ConceptSku, Source: member("brant.cat/0.1.0:item.variants.sku_id")},
			{TermID: "apparel.piece", Label: "piece", Aliases: []string{"PCS", "pc", "pcs", "件"},
				Concept: plugin.ConceptUOM, Source: member("brant.pol/0.1.0:unit.PCS")},
			{TermID: "apparel.dozen", Label: "dozen, 12 pieces", Aliases: []string{"DOZEN", "DZ", "doz", "打"},
				Concept: plugin.ConceptUOM, Source: member("brant.pol/0.1.0:unit.DOZEN")},
			{TermID: "apparel.proto_sample", Label: "proto sample", Aliases: []string{"proto", "初样"},
				Concept: plugin.ConceptSample, Source: member("brant.cat/0.1.0:sample.stage.proto")},
			{TermID: "apparel.fit_sample", Label: "fit sample", Aliases: []string{"fit", "size set", "尺寸样"},
				Concept: plugin.ConceptSample, Source: member("brant.cat/0.1.0:sample.stage.fit")},
			{TermID: "apparel.pp_sample", Label: "pre-production sample", Aliases: []string{"pp sample", "PP", "PPS", "产前样", "产前封样"},
				Concept: plugin.ConceptSample, Source: member("brant.cat/0.1.0:sample.stage.pp_sample")},
			{TermID: "apparel.shipment_sample", Label: "shipment sample", Aliases: []string{"TOP sample", "船头样", "大货样"},
				Concept: plugin.ConceptSample, Source: member("brant.cat/0.1.0:sample.stage.shipment")},
			{TermID: "apparel.fabric_width", Label: "fabric width in cm", Aliases: []string{"width", "cuttable width", "幅宽"},
				Concept: plugin.ConceptSpecification, Source: member("brant.cat/0.1.0:item.fabric_width")},
			{TermID: "apparel.fabric_weight", Label: "fabric weight in g/m2", Aliases: []string{"weight", "GSM", "gram weight", "克重"},
				Concept: plugin.ConceptSpecification, Source: member("brant.cat/0.1.0:item.fabric_gsm")},
			{TermID: "apparel.shrinkage", Label: "shrinkage in percent, warp and weft", Aliases: []string{"warp shrinkage", "weft shrinkage", "缩水率", "缩水"},
				Concept: plugin.ConceptSpecification, Source: member("brant.cat/0.1.0:item.shrinkage")},
			{TermID: "apparel.cost_bom", Label: "cost BOM", Aliases: []string{"BOM", "consumption", "单耗", "用料"},
				Concept: plugin.ConceptCost, Source: member("brant.cst/0.1.0:cost_bom")},
			{TermID: "apparel.sourcing_mode", Label: "sourcing mode: full_package or cut_make_trim",
				Aliases: []string{"FOB", "full package", "CMT", "cut make trim", "包工包料", "来料加工"},
				Concept: plugin.ConceptCost, Source: member("brant.cst/0.1.0:cost_scenario.sourcing_mode")},
		},
		Mappings: []plugin.Mapping{
			{IndustryPath: "apparel.style_colour_size", CorePath: "inq.rfq.lines.sku_id", Transform: plugin.TransformIdentity},
			{IndustryPath: "apparel.quantity_in_dozens", CorePath: "trd.quote.calculation.lines.normalized_quantity", Transform: plugin.TransformDozenToPieces},
			{IndustryPath: "apparel.sample_stage", CorePath: "trd.quote.lines.sample_stage", Transform: plugin.TransformIdentity},
		},
		RequiredFields: []string{"inq.rfq.lines.sku_id", "inq.rfq.lines.quantity", "inq.rfq.lines.uom"},
	}
}

// --- task.profile.v1 ---------------------------------------------------------------------------

// The apparel task profile and its instruction.
const (
	TaskProfileID  = "task.profile.apparel.q01"
	InstructionRef = "instruction.apparel.q01@0.1.0"
	MaxSteps       = 8
)

// Outcome checks the apparel profile requires of a goal, one per rule of quote.validate.v1.
const (
	CheckStyleMatrix = "apparel.style_matrix" // APP-VAL-01
	CheckRfqMatrix   = "apparel.rfq_matrix"   // APP-VAL-02
	CheckSample      = "apparel.sample"       // APP-VAL-03
	CheckCostBOM     = "apparel.cost_bom"     // APP-VAL-04
	CheckWaiver      = "apparel.waiver"       // APP-VAL-05
)

var checkOfRule = map[string]string{RuleStyleMatrix: CheckStyleMatrix, RuleRfqMatrix: CheckRfqMatrix, RuleSampleCurrent: CheckSample,
	RuleCostBOM: CheckCostBOM, RuleWaiver: CheckWaiver}

// Instruction is the versioned instruction of the apparel task profile. The platform appends it,
// with the vocabulary, to the instruction every Q01 agent gets; its hash is part of the task
// profile and of the execution bundle. It widens nothing: the tools offered, the delegation and
// the approvals are the platform's.
const Instruction = `This task is an apparel inquiry. The platform marks your RFQ and quote drafts as apparel; you never name a profile.

Each requested item is one cell of a style: a style code, a colour and a size stand for one SKU. An RFQ line
counts pieces (UOM PCS). When the inquiry states a quantity in another unit, such as dozens, do not convert it: leave
that line's Quantity out and name it in UnresolvedFields in the inquiry's own words ("L1 quantity: 2 dozen"), so a
person verifies the pieces. Never state a quantity you converted yourself.

The facts' industry member is what the platform read for you of the style matrix, the cost BOM and the sample
approvals, each with a freshness: current, stale, conflict or unconfirmed. Unconfirmed means nothing was found. It is
never "approved" and never "confirmed": do not write that a sample is approved or a style confirmed unless the facts
say current. On stale or conflict, name it in your answer and leave the decision to people.

A cost scenario of an apparel inquiry states CostBOMRef (the verified cost BOM revision it is estimated from) and
SourcingMode (full_package or cut_make_trim). Take both from the facts or from what people recorded; without them the
scenario is not yours to guess. Drafting, confirming and verifying a style, a sample approval or a cost BOM are
people's commands: you are offered none of them.

The goal is verified against the style matrix, the sample approval of the quoted specification revision and the cost
BOM the cost was estimated from. Nothing you say about them changes that.`

// TaskProfile is task.profile.apparel.q01@0.1.0: both Q01 goals; the Q01 agent's writing commands
// (reads are the platform's and are not listed; the apparel drafts of Actions are not allowed here
// until the platform can execute them as task actions); the five checks above; the instruction
// with its hash; and the step limit of a turn.
func (AI) TaskProfile() plugin.TaskProfile {
	return plugin.TaskProfile{ProfileID: TaskProfileID, ProfileVersion: plugin.ContractVersionAI,
		Goals: []string{"quote_ready", "order_active"},
		AllowedActions: []string{evdapi.CommandRegisterSource, evdapi.CommandRegisterFile, inqapi.CommandSaveRfq, cstapi.CommandSaveContext,
			cstapi.CommandSaveScenario, cstapi.CommandEvaluateScenario, trdapi.CommandSaveDraft, trdapi.CommandRevise,
			trdapi.CommandUpdateMetadata, trdapi.CommandRecordResponse, trdapi.CommandPrepareOrder, trdapi.CommandRequestOrderReview},
		RequiredChecks: []string{CheckStyleMatrix, CheckRfqMatrix, CheckSample, CheckCostBOM, CheckWaiver},
		InstructionRef: InstructionRef, Instruction: Instruction, InstructionSHA256: plugin.InstructionHash(Instruction), MaxSteps: MaxSteps}
}

// --- action.provider.v1 ------------------------------------------------------------------------

// Actions are the apparel drafts an agent may write: a style draft and a sample submission (CAT),
// a cost BOM draft (CST), and the cost BOM citation and the sourcing mode of a cost scenario. The
// platform binds what it can execute as a task action; a declaration alone offers nothing.
func (AI) Actions() []plugin.ActionSpec {
	return []plugin.ActionSpec{
		{Command: catapi.CommandSaveItem, Context: "cat", SideEffect: plugin.ActionDraft},
		{Command: catapi.CommandSaveSample, Context: "cat", SideEffect: plugin.ActionDraft},
		{Command: cstapi.CommandSaveCostBOM, Context: "cst", SideEffect: plugin.ActionDraft},
		{Command: cstapi.CommandSaveScenario, Context: "cst", SideEffect: plugin.ActionDraft, Members: []string{"cost_bom_ref", "sourcing_mode"}},
	}
}

// --- context.provider.v1 -----------------------------------------------------------------------

// Context says, for every line of the inquiry, what the platform read of the style matrix and of
// the sample approval of the stage the company requires, and for the inquiry what cost BOM its
// cost was estimated from, each with its freshness. Nothing found is unconfirmed. A company that
// requires no stage is asked for the default one once a cost basis rests on a substitution with sample
// impact, as its quote will be (design 4.3).
func (AI) Context(in plugin.ContextInput) ([]plugin.ContextResult, error) {
	var out []plugin.ContextResult
	stage := in.RequiredSampleStage
	if stage == plugin.SampleNone && !requiredFrom(in, "").IsZero() {
		stage = plugin.DefaultSampleStage
	}
	styles := map[string]plugin.ContextStyle{} // the one apparel cell of each line that has exactly one
	for _, l := range in.Lines {
		r := plugin.ContextResult{Subject: plugin.SubjectStyleMatrix, Key: l.LineID, Values: map[string]string{"sku_id": l.SkuID}}
		var apparel []plugin.ContextStyle
		for _, c := range l.Styles {
			if c.DocumentProfile == string(plugin.ProfileApparel) {
				apparel = append(apparel, c)
			}
			r.Refs = append(r.Refs, plugin.ContextRef{Kind: "style", ID: c.ItemID, Version: c.Revision, Hash: c.ContentHash})
		}
		switch {
		case len(l.Styles) == 0:
			r.Freshness, r.Reason = plugin.FreshUnconfirmed, "no_confirmed_style"
		case len(apparel) == 0:
			r.Freshness, r.Reason = plugin.FreshConflict, "style_of_another_profile"
		case len(apparel) > 1:
			r.Freshness, r.Reason = plugin.FreshConflict, "several_styles"
		default:
			c := apparel[0]
			styles[l.LineID] = c
			r.Values["style_code"], r.Values["color_code"], r.Values["size_code"] = c.StyleCode, c.ColorCode, c.SizeCode
			switch {
			case l.SpecRevision == 0:
				r.Freshness, r.Reason = plugin.FreshUnconfirmed, "sku_specification_not_read"
			case c.SpecRevision != l.SpecRevision:
				r.Freshness, r.Reason = plugin.FreshStale, "specification_revision_moved"
			default:
				r.Freshness = plugin.FreshCurrent
			}
		}
		out = append(out, r)
		if stage != "" && stage != plugin.SampleNone {
			out = append(out, sampleContext(l, stage, requiredFrom(in, styles[l.LineID].ItemID)))
		}
	}
	out = append(out, costContext(in, styles))
	return out, nil
}

// requiredFrom is the latest instant from which a sample approval must date for the inquiry's
// adoptable cost bases: the decision of a substitution with sample impact (design 4.3). Of a cost
// basis of several styles only the cost BOM of style counts for a line of that style; every one
// counts when style is "" (a line of no known style, and the question whether any requires a sample).
func requiredFrom(in plugin.ContextInput, style string) time.Time {
	var out time.Time
	for _, b := range in.CostBases {
		for _, s := range b.Styles() {
			other := len(b.Further) > 0 && style != "" && s.StyleID != "" && s.StyleID != style
			if b.Adoptable && !other && s.SampleRequiredFrom.After(out) {
				out = s.SampleRequiredFrom
			}
		}
	}
	return out
}

// sampleContext tells the sample approval of line l at stage. Its status is one of "approved r<n>" (n the
// approval's revision), "not approved" and "not read"; whether an approval counts for the inquiry is the
// freshness, which is current only when it binds the SKU's specification revision and was given after from.
func sampleContext(l plugin.ContextLine, stage string, from time.Time) plugin.ContextResult {
	r := plugin.ContextResult{Subject: plugin.SubjectSampleApproval, Key: l.LineID + ":" + stage,
		Values: map[string]string{"sku_id": l.SkuID, "stage": stage, "status": "not read"}}
	if !l.SamplesRead {
		r.Freshness, r.Reason = plugin.FreshUnconfirmed, "not_readable"
		return r
	}
	var approved []plugin.ContextSample
	for _, s := range l.Samples {
		if s.Stage != stage {
			continue
		}
		r.Refs = append(r.Refs, plugin.ContextRef{Kind: "sample_approval", ID: s.ApprovalID, Version: s.Revision})
		if s.Status == "approved" {
			approved = append(approved, s)
		}
	}
	r.Values["status"] = "not approved"
	if len(approved) > 0 {
		r.Values["status"] = "approved r" + strconv.FormatInt(approved[0].Revision, 10)
	}
	switch {
	case len(approved) == 0:
		r.Freshness, r.Reason = plugin.FreshUnconfirmed, "no_approval_found"
	case len(approved) > 1:
		r.Freshness, r.Reason = plugin.FreshConflict, "several_approvals"
	case l.SpecRevision == 0:
		r.Freshness, r.Reason = plugin.FreshUnconfirmed, "sku_specification_not_read"
	case approved[0].SpecRevision != l.SpecRevision:
		r.Freshness, r.Reason = plugin.FreshStale, "approval_binds_another_specification_revision"
		r.Values["approved_specification_revision"] = strconv.FormatInt(approved[0].SpecRevision, 10)
	case !from.IsZero() && !approved[0].ApprovedAt.After(from):
		// The approval is of the material a substitution replaced, or its instant is not known: it
		// does not count for the cost BOM revision the inquiry is costed from (design 4.3).
		r.Freshness, r.Reason = plugin.FreshStale, "approved_before_substitution_with_sample_impact"
		r.Values["sample_required_from"] = kernel.FormatTimestamp(from)
	default:
		r.Freshness = plugin.FreshCurrent
	}
	return r
}

func costContext(in plugin.ContextInput, styles map[string]plugin.ContextStyle) plugin.ContextResult {
	r := plugin.ContextResult{Subject: plugin.SubjectCostBOM, Key: "inquiry", Values: map[string]string{}}
	var adoptable []plugin.ContextCostBasis
	for _, b := range in.CostBases {
		for _, s := range b.Styles() {
			r.Refs = append(r.Refs, plugin.ContextRef{Kind: "cost_bom", ID: s.BomID, Version: s.Revision, Hash: s.ContentSHA256})
		}
		if b.Adoptable {
			adoptable = append(adoptable, b)
		}
	}
	slices.SortStableFunc(r.Refs, func(a, b plugin.ContextRef) int {
		return cmp.Or(cmp.Compare(a.ID, b.ID), cmp.Compare(a.Version, b.Version))
	})
	r.Refs = slices.Compact(r.Refs)
	switch {
	case len(in.CostBases) == 0:
		r.Freshness, r.Reason = plugin.FreshUnconfirmed, "no_cost_basis"
		return r
	case len(adoptable) == 0:
		r.Freshness, r.Reason = plugin.FreshStale, "no_adoptable_cost_snapshot"
		return r
	}
	b := adoptable[len(adoptable)-1]
	r.Values["bom_id"], r.Values["revision"], r.Values["sourcing_mode"] = b.BomID, strconv.FormatInt(b.Revision, 10), b.SourcingMode
	var unmeasured int
	var from time.Time
	var further []string
	for i, s := range b.Styles() {
		unmeasured += len(s.Unmeasured)
		if s.SampleRequiredFrom.After(from) {
			from = s.SampleRequiredFrom
		}
		if i > 0 {
			further = append(further, s.BomID+" r"+strconv.FormatInt(s.Revision, 10))
		}
	}
	r.Values["unmeasured_inputs"] = strconv.Itoa(unmeasured)
	if len(further) > 0 {
		// The inquiry asks for several styles, each costed from a cost BOM of its own.
		r.Values["further_cost_boms"] = strings.Join(further, ", ")
	}
	if !from.IsZero() {
		// The revision came from a substitution with sample impact: only a sample approved after it counts.
		r.Values["sample_required_from"] = kernel.FormatTimestamp(from)
	}
	sameBOM := func(x, y plugin.ContextCostBasis) bool {
		return x.BomID == y.BomID && x.Revision == y.Revision && x.ContentSHA256 == y.ContentSHA256
	}
	for _, other := range adoptable {
		if !slices.EqualFunc(other.Styles(), b.Styles(), sameBOM) {
			r.Freshness, r.Reason = plugin.FreshConflict, "several_cost_boms"
			return r
		}
	}
	r.Freshness = plugin.FreshCurrent
	for _, l := range in.Lines {
		c, ok := styles[l.LineID]
		if !slices.ContainsFunc(b.Styles(), func(s plugin.ContextCostBasis) bool {
			return s.StyleID == "" || (ok && c.ItemID == s.StyleID && c.Revision == s.StyleRevision && c.ContentHash == s.StyleHash)
		}) {
			r.Freshness, r.Reason = plugin.FreshStale, "style_changed_since_estimate"
			break
		}
	}
	return r
}

// --- outcome.check.v1 --------------------------------------------------------------------------

// CheckOutcome answers the apparel profile's required checks of a goal from the facts the platform
// read under its guards: the rules of quote.validate.v1, one check per rule. A rule that finds
// nothing is satisfied; a rejecting finding is unsatisfied with its code and path; a finding that
// requires approval is satisfied only under an approval that covers it (NeedsApproval). What was
// not read is unknown, never satisfied: the sample stage the policy requires without SampleGuard's
// answer for a line, and a quote without a guarded cost BOM.
func (AI) CheckOutcome(in plugin.OutcomeInput) ([]plugin.CheckResult, error) {
	return checkOutcome(in, checkOfRule)
}

// checkOutcome is CheckOutcome with the rule-to-check map given. A finding of a rule the map does
// not hold is an error, never a finding left out: a rule added to the validator without a check
// would otherwise refuse an activation and leave the goal satisfied. The platform answers every
// registered check unknown on that error.
func checkOutcome(in plugin.OutcomeInput, checks map[string]string) ([]plugin.CheckResult, error) {
	q := in.Quote
	findings, err := NewQuoteValidator().ValidateQuote(q)
	if err != nil {
		return nil, err
	}
	var out []plugin.CheckResult
	unread := map[string]bool{} // check, path and subject answered unknown: the validator's finding there is dropped
	if stage := q.Policy.RequiredSampleStage; stage != plugin.SampleNone {
		for _, l := range q.Lines {
			if !slices.ContainsFunc(l.Samples, func(f plugin.SampleFact) bool { return f.Stage == stage }) {
				p := linePath(l, "sample_stage")
				unread[CheckSample+"\x1f"+p+"\x1f"+stage] = true
				out = append(out, plugin.CheckResult{CheckID: CheckSample, Required: true, Result: plugin.ResultUnknown, Code: plugin.CodeCheckUnknown,
					Path: p, Subject: stage, RuleID: RuleSampleCurrent})
			}
		}
	}
	if q.BOM == nil {
		unread[CheckCostBOM+"\x1f/cost_snapshot_ref\x1f"] = true
		out = append(out, plugin.CheckResult{CheckID: CheckCostBOM, Required: true, Result: plugin.ResultUnknown, Code: plugin.CodeCheckUnknown,
			Path: "/cost_snapshot_ref", RuleID: RuleCostBOM})
	}
	for _, f := range findings {
		check, ok := checks[f.RuleID]
		if !ok {
			return nil, fmt.Errorf("apparel: rule %s of quote.validate.v1 answers no outcome check", f.RuleID)
		}
		if unread[check+"\x1f"+f.Path+"\x1f"+f.Subject] {
			continue
		}
		r := plugin.CheckResult{CheckID: check, Required: true, Code: f.Code, Path: f.Path, Subject: f.Subject, RuleID: f.RuleID}
		switch f.Verdict {
		case plugin.VerdictPass:
			r.Result = plugin.ResultSatisfied
		case plugin.VerdictRequiresApproval:
			r.Result, r.NeedsApproval = plugin.ResultSatisfied, true
		default:
			r.Result = plugin.ResultUnsatisfied
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b plugin.CheckResult) int { return cmp.Compare(rank(a.CheckID), rank(b.CheckID)) })
	return out, nil
}

func rank(check string) int {
	return slices.Index([]string{CheckStyleMatrix, CheckRfqMatrix, CheckSample, CheckCostBOM, CheckWaiver}, check)
}
