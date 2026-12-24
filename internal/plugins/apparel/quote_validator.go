package apparel

import (
	"cmp"
	"fmt"
	"slices"

	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// quote.validate.v1 (design 5.2). TRD calls it when it freezes and when it activates an apparel
// quote, after its own checks, with what it read: the lines as its calculation bound them, the
// confirmed style cells of their SKUs, SampleGuard v1's answers, the RFQ's verified matrix,
// CostBOMGuard v1's answer and the company policy. The validator returns every finding of every
// rule, a pass included, in rule and path order; TRD merges them (reject > requires_approval >
// pass) and stores them all. Paths are relative to the quote's data.
//
//	APP-VAL-01  reject             every SKU is one cell of a confirmed apparel style, and a
//	                               quantity in another unit converts to whole pieces exactly
//	APP-VAL-02  reject             the quantities are the RFQ's verified matrix, line by line and in total
//	APP-VAL-03  reject or          a required sample stage is approved for the quoted specification,
//	            requires_approval  and after the last substitution with sample impact that made the
//	                               cost BOM revision — which requires an approval of every line,
//	                               at the default stage where the policy and the line name none;
//	                               an approval of another specification revision always rejects
//	APP-VAL-04  reject or          the cited cost BOM has a grade for every size, no blocking
//	            requires_approval  substitution without a decision, and measured parameters
//	APP-VAL-05  requires_approval  a relaxation the quote asks for is approved explicitly (waivable)

// ApprovalScope is the command whose approval covers a requires_approval finding of a quote.
const ApprovalScope = trdapi.CommandDecideReview

// QuoteValidator is the apparel implementation of plugin.QuoteValidator.
type QuoteValidator struct{}

// NewQuoteValidator returns the quote validator of the apparel document profile.
func NewQuoteValidator() QuoteValidator { return QuoteValidator{} }

// PluginID is the plugin the validator belongs to.
func (QuoteValidator) PluginID() string { return PluginID }

// DocumentProfile is the profile the validator is bound to.
func (QuoteValidator) DocumentProfile() plugin.DocumentProfile { return plugin.ProfileApparel }

// sampleStages are the stages a policy or a line may require.
var sampleStages = []string{plugin.SampleProto, plugin.SampleFit, plugin.SamplePP, plugin.SampleShipment}

// ValidateQuote returns the findings of in. An error means the input itself is not what the
// contract admits (an unknown stage or policy value): nothing was validated.
func (QuoteValidator) ValidateQuote(in plugin.QuoteValidationInput) ([]plugin.Finding, error) {
	if in.Stage != plugin.StageFreeze && in.Stage != plugin.StageActivate {
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/stage", "")
	}
	if in.Policy.RequiredSampleStage != plugin.SampleNone && !slices.Contains(sampleStages, in.Policy.RequiredSampleStage) {
		// An empty or unknown stage is never read as "none": the caller states the default.
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/policy/required_sample_stage", "")
	}
	if len(in.Lines) == 0 {
		return nil, kernel.Reject(kernel.CodeSchemaInvalid, "/lines", "")
	}
	var out []plugin.Finding
	for _, rule := range []func(plugin.QuoteValidationInput) []plugin.Finding{styleMatrix, rfqMatrix, samples, costBOM, waivers} {
		out = append(out, rule(in)...)
	}
	return out, nil
}

func linePath(l plugin.QuoteLine, member string) string {
	return fmt.Sprintf("/lines/%d/%s", l.Index, member)
}

func reject(rule, code, path, message string) plugin.Finding {
	return plugin.Finding{RuleID: rule, Verdict: plugin.VerdictReject, Code: code, Path: path, Message: message}
}

func needsApproval(rule, code, path, message string) plugin.Finding {
	return plugin.Finding{RuleID: rule, Verdict: plugin.VerdictRequiresApproval, Code: code, Path: path, Message: message,
		Waivable: true, ApprovalScope: ApprovalScope}
}

// passed returns findings, or the rule's pass when it found nothing.
func passed(rule, path string, findings []plugin.Finding) []plugin.Finding {
	if len(findings) == 0 {
		return []plugin.Finding{{RuleID: rule, Verdict: plugin.VerdictPass, Path: path}}
	}
	return findings
}

// styleMatrix is APP-VAL-01.
func styleMatrix(in plugin.QuoteValidationInput) []plugin.Finding {
	var out []plugin.Finding
	for _, l := range in.Lines {
		p := linePath(l, "sku_ref")
		var apparel, other int
		for _, c := range l.Styles {
			if c.DocumentProfile == string(plugin.ProfileApparel) {
				apparel++
			} else {
				other++
			}
		}
		switch {
		case apparel == 0 && other > 0:
			out = append(out, reject(RuleStyleMatrix, plugin.CodeDocumentProfileMismatch, p, "The SKU belongs to a style of another document profile"))
		case apparel == 0:
			out = append(out, reject(RuleStyleMatrix, kernel.CodeReferenceInvalid, p, "The SKU is no cell of a confirmed apparel style"))
		case apparel > 1:
			out = append(out, reject(RuleStyleMatrix, kernel.CodeReferenceInvalid, p, "The SKU is a cell of more than one confirmed apparel style"))
		}
		q := linePath(l, "quantity")
		switch {
		case l.Quantity.Sign() <= 0 || l.Converted.Sign() <= 0:
			out = append(out, reject(RuleStyleMatrix, kernel.CodeInvalidKnownValue, q, "A quantity is positive"))
		case l.Unit == l.BaseUnit && !l.Quantity.Equal(l.Converted):
			out = append(out, reject(RuleStyleMatrix, trdapi.CodeBaseQuantityMismatch, q, "A quantity in the RFQ's unit is not converted"))
		case l.BaseUnit == "PCS" && !l.Converted.IsInteger():
			out = append(out, reject(RuleStyleMatrix, trdapi.CodeBaseQuantityMismatch, q,
				fmt.Sprintf("%s %s converts to %s PCS; garments are counted in whole pieces", l.Quantity, l.Unit, l.Converted)))
		}
	}
	return passed(RuleStyleMatrix, "/lines", out)
}

// rfqMatrix is APP-VAL-02.
func rfqMatrix(in plugin.QuoteValidationInput) []plugin.Finding {
	var out []plugin.Finding
	asked := map[string]plugin.QuoteRfqLine{}
	total := kernel.Decimal{}
	for _, r := range in.RfqLines {
		asked[r.LineID] = r
		total = total.Add(r.Quantity)
	}
	quoted := map[string]bool{}
	sum := kernel.Decimal{}
	for _, l := range in.Lines {
		p := linePath(l, "quantity")
		r, ok := asked[l.RfqLineID]
		switch {
		case !ok:
			out = append(out, reject(RuleRfqMatrix, trdapi.CodeComparisonBasisMismatch, linePath(l, "rfq_line_id"), "The RFQ's matrix has no such line"))
			continue
		case quoted[l.RfqLineID]:
			out = append(out, reject(RuleRfqMatrix, trdapi.CodeComparisonBasisMismatch, linePath(l, "rfq_line_id"), "A cell of the RFQ's matrix is quoted once"))
			continue
		case r.SkuID != l.SkuID:
			out = append(out, reject(RuleRfqMatrix, trdapi.CodeComparisonBasisMismatch, linePath(l, "sku_ref"), "The SKU is not the one the RFQ's matrix asks for"))
		case r.UOM != l.BaseUnit || !r.Quantity.Equal(l.Converted):
			out = append(out, reject(RuleRfqMatrix, trdapi.CodeComparisonBasisMismatch, p,
				fmt.Sprintf("The line quotes %s %s; the RFQ's matrix asks %s %s", l.Converted, l.BaseUnit, r.Quantity, r.UOM)))
		}
		quoted[l.RfqLineID] = true
		sum = sum.Add(l.Converted)
	}
	if len(quoted) != len(asked) || !sum.Equal(total) {
		out = append(out, reject(RuleRfqMatrix, trdapi.CodeComparisonBasisMismatch, "/lines",
			fmt.Sprintf("The quote states %s in total; the RFQ's verified matrix sums to %s", sum, total)))
	}
	return passed(RuleRfqMatrix, "/lines", out)
}

// samples is APP-VAL-03.
//
// A line is judged at the stage the company's policy requires and at the stage it names itself.
// When the cost BOM requires a sample approval to date from an instant (a substitution with sample
// impact made the revision, design 4.3), every line needs an approval given after it, whatever the
// policy: a line of which neither the policy nor the line requires a stage is judged at the
// fallback fact for plugin.DefaultSampleStage, and a line without any fact is a finding, never a
// pass. Without such a requirement a fallback fact is not read.
func samples(in plugin.QuoteValidationInput) []plugin.Finding {
	var out []plugin.Finding
	// missing is the finding for a stage without an approval that counts: by the company's policy
	// for a missing approval.
	missing := func(p, subject, message string, approvalID string) plugin.Finding {
		x := reject(RuleSampleCurrent, catapi.CodeSampleApprovalRequired, p, message)
		if in.Policy.SampleMissingNeedsApproval {
			x = needsApproval(RuleSampleCurrent, catapi.CodeSampleApprovalRequired, p, message+"; the company's policy lets a reviewer accept that")
		}
		x.Subject, x.EvidenceIDs = subject, evidence(approvalID)
		return x
	}
	for _, l := range in.Lines {
		bom := bomOf(in, l)
		dated := bom != nil && !bom.SampleRequiredFrom.IsZero()
		p := linePath(l, "sample_stage")
		required := in.Policy.RequiredSampleStage
		judged := required == plugin.SampleNone
		read := false
		facts := slices.SortedFunc(slices.Values(l.Samples), func(a, b plugin.SampleFact) int { return cmp.Compare(a.Stage, b.Stage) })
		for _, f := range facts {
			if f.Fallback && !dated {
				continue // nothing requires a sample of this line
			}
			read = true
			if f.Stage == required {
				judged = true
			}
			switch {
			case f.Approved && f.Code == "" && !predates(f, bom):
			case f.Approved && f.Code == "":
				// Design 4.3: the approval was given before a substitution that affects the sample. It
				// is of the material that was replaced, so the stage has no approval that counts; the
				// company's policy for a missing approval decides, and the finding has a subject of its
				// own so that an approval of "no sample" does not cover "a sample of the old material".
				out = append(out, missing(p, f.Stage+SubjectAfterSubstitution, fmt.Sprintf(
					"The %s sample approval of %s was given before the substitution with sample impact approved at %s; approve a new sample",
					f.Stage, kernel.FormatTimestamp(f.ApprovedAt), kernel.FormatTimestamp(bom.SampleRequiredFrom)), f.SampleApprovalID))
			case f.Code == catapi.CodeSampleSpecMismatch:
				out = append(out, plugin.Finding{RuleID: RuleSampleCurrent, Verdict: plugin.VerdictReject, Code: f.Code, Path: p, Subject: f.Stage,
					Message:     fmt.Sprintf("The %s sample approval binds specification revision %d, not revision %d", f.Stage, f.ApprovedSpecRevision, l.SpecRevision),
					EvidenceIDs: evidence(f.SampleApprovalID)})
			case f.Fallback:
				// Neither the policy nor the line names a stage, and the substitution requires a sample.
				out = append(out, missing(p, f.Stage+SubjectAfterSubstitution, fmt.Sprintf(
					"No approved %s sample, which the substitution with sample impact approved at %s requires", f.Stage,
					kernel.FormatTimestamp(bom.SampleRequiredFrom)), ""))
			case in.Policy.SampleMissingNeedsApproval:
				// The stage is the finding's subject: an approval of "no fit sample" is not one of "no pp_sample".
				x := needsApproval(RuleSampleCurrent, catapi.CodeSampleApprovalRequired, p, "No approved "+f.Stage+" sample; the company's policy lets a reviewer accept that")
				x.Subject = f.Stage
				out = append(out, x)
			default:
				x := reject(RuleSampleCurrent, catapi.CodeSampleApprovalRequired, p, "No approved "+f.Stage+" sample for this specification revision")
				x.Subject = f.Stage
				out = append(out, x)
			}
		}
		if !judged {
			// The stage the policy requires was not checked: that is never taken as approved.
			x := reject(RuleSampleCurrent, catapi.CodeSampleApprovalRequired, p, "The "+required+" sample the company's policy requires was not checked")
			x.Subject = required
			out = append(out, x)
		}
		if dated && !read {
			// The substitution requires a sample approval and none was checked for the line: the
			// caller handed over no fact. That is never taken as approved.
			x := reject(RuleSampleCurrent, catapi.CodeSampleApprovalRequired, p, fmt.Sprintf(
				"The sample approval the substitution with sample impact approved at %s requires was not checked",
				kernel.FormatTimestamp(bom.SampleRequiredFrom)))
			x.Subject = plugin.DefaultSampleStage + SubjectAfterSubstitution
			out = append(out, x)
		}
	}
	return passed(RuleSampleCurrent, "/lines", out)
}

// bomOf is the cost BOM line l was estimated from: the quote's, or of several the one the line names,
// nil when none of that ID was judged (costBOM refuses such a line).
func bomOf(in plugin.QuoteValidationInput, l plugin.QuoteLine) *plugin.QuoteBOM {
	if l.BomID == "" || (in.BOM != nil && in.BOM.BomID == l.BomID) {
		return in.BOM
	}
	for i := range in.FurtherBOMs {
		if in.FurtherBOMs[i].BomID == l.BomID {
			return &in.FurtherBOMs[i]
		}
	}
	return nil
}

// SubjectAfterSubstitution is appended to the stage in the subject of an APP-VAL-03 finding about
// an approval that predates a substitution with sample impact.
const SubjectAfterSubstitution = ":after_substitution"

// predates reports whether approval f was given at or before the instant from which the cost BOM
// requires a sample approval to date. Without a cost BOM or a requirement nothing predates.
func predates(f plugin.SampleFact, bom *plugin.QuoteBOM) bool {
	return bom != nil && !bom.SampleRequiredFrom.IsZero() && !f.ApprovedAt.After(bom.SampleRequiredFrom)
}

func evidence(ids ...string) []string {
	var out []string
	for _, id := range ids {
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

// costBOM is APP-VAL-04. An apparel quote is always judged against a cost BOM: the one its cost
// snapshot was estimated from. Without one nothing was judged, and that is never a pass
// (ADR-BR-EXT-005).
//
// A quote whose cost was estimated from one cost BOM for each of several styles is judged against
// every one of them, and each line against its own. The subject of a finding about a further one
// ends with "@" and the cost BOM's ID: findings of two styles at one path stay two.
func costBOM(in plugin.QuoteValidationInput) []plugin.Finding {
	if in.BOM == nil {
		return []plugin.Finding{reject(RuleCostBOM, cstapi.CodeBOMUnverified, "/cost_snapshot_ref", "No cost BOM was judged for this quote")}
	}
	out := judgedBOM(*in.BOM, in.Policy, "")
	for _, b := range in.FurtherBOMs {
		out = append(out, judgedBOM(b, in.Policy, "@"+b.BomID)...)
	}
	for _, l := range in.Lines {
		if bomOf(in, l) == nil {
			out = append(out, reject(RuleCostBOM, cstapi.CodeBOMUnverified, linePath(l, "rfq_line_id"), "The cost BOM the line was estimated from was not judged"))
		}
	}
	return passed(RuleCostBOM, cmp.Or(in.BOM.Path, "/cost_bom_ref"), out)
}

// judgedBOM is the findings of APP-VAL-04 about cost BOM b; style ends their subjects.
func judgedBOM(b plugin.QuoteBOM, policy plugin.QuotePolicy, style string) []plugin.Finding {
	p := cmp.Or(b.Path, "/cost_bom_ref")
	var out []plugin.Finding
	add := func(f plugin.Finding, subject string) {
		f.Subject = subject + style
		out = append(out, f)
	}
	for _, size := range slices.Sorted(slices.Values(b.MissingSizes)) {
		add(reject(RuleCostBOM, cstapi.CodeBOMSizeGradeMissing, p, "The cost BOM has no grade for size "+size+"; the base size is never used instead"), "size:"+size)
	}
	if b.SubstitutionUnapproved {
		add(reject(RuleCostBOM, cstapi.CodeBOMSubstitutionUnapproved, p, "A substitution of this cost BOM revision waits for its decision"), "substitution")
	}
	// What is an estimate: the BOM's own lines, and each other input the estimate names.
	var estimates []string
	if b.Unmeasured {
		estimates = append(estimates, "cost_bom_line")
	}
	estimates = append(estimates, b.UnmeasuredInputs...)
	slices.Sort(estimates)
	for _, input := range slices.Compact(estimates) {
		message := "The estimate rests on a value that is an estimate, not a measurement: " + input
		if policy.UnmeasuredNeedsApproval {
			add(needsApproval(RuleCostBOM, cstapi.CodeBOMUnverified, p, message+"; the company's policy lets a reviewer accept that"), "unmeasured:"+input)
		} else {
			add(reject(RuleCostBOM, cstapi.CodeBOMUnverified, p, message), "unmeasured:"+input)
		}
	}
	return out
}

// waivers is APP-VAL-05.
func waivers(in plugin.QuoteValidationInput) []plugin.Finding {
	var out []plugin.Finding
	for _, w := range in.Waivers {
		p := fmt.Sprintf("/apparel_waivers/%d", w.Index)
		switch w.Kind {
		case plugin.WaiverDyeLotTolerance:
			x := needsApproval(RuleWaiver, trdapi.CodeApprovalRequired, p, "The quote relaxes the style's dye lot rule: "+w.Reason)
			x.Subject = w.Kind
			out = append(out, x)
		case plugin.WaiverSizeSurcharge:
			x := needsApproval(RuleWaiver, trdapi.CodeApprovalRequired, p, "The quote waives a size premium: "+w.Reason)
			x.Subject = w.Kind
			out = append(out, x)
		default:
			out = append(out, reject(RuleWaiver, kernel.CodeInvalidKnownValue, p+"/kind", "The waiver is dye_lot_tolerance or size_surcharge"))
		}
	}
	return passed(RuleWaiver, "/apparel_waivers", out)
}
