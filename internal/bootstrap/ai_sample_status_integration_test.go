//go:build integration

package bootstrap_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/ai/execution"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

// sampleTold is what the apparel agent is told of the first line's sample for target: its status, the
// stage, and whether it counts (freshness and reason), read under the agent's own role template.
func (w *agentWorld) sampleTold(target tskapi.Target) string {
	w.t.Helper()
	reg, ok := w.c.Plugins.IndustryFor(plugin.ProfileApparel)
	if !ok {
		w.t.Fatal("no apparel plugin")
	}
	facts, err := execution.IndustryContext(reg, execution.IndustryReads{Rfqs: w.c.INQ, Skus: w.c.CAT, Styles: w.c.CAT, Snapshots: w.c.CST, Estimates: w.c.CST,
		BOMs: w.c.CST, Samples: w.c.CAT, Quotes: w.c.TRD, Configs: w.c.POL})(w.agent, tskapi.TaskView{Target: target}, time.Now())
	w.must(err)
	raw, err := json.Marshal(facts)
	w.must(err)
	var told struct {
		Context []struct {
			Subject, Freshness, Reason string
			Values                     map[string]string
		}
	}
	w.must(json.Unmarshal(raw, &told))
	for _, c := range told.Context {
		if c.Subject == plugin.SubjectSampleApproval {
			return strings.TrimSpace(c.Values["stage"] + ": " + c.Values["status"] + ", " + c.Freshness + " " + c.Reason)
		}
	}
	return "nothing"
}

// NB-02: the apparel agent knows whether the sample is approved. It is told so from CAT's own records, at
// the stage the pricing policy of the task's quote requires, and at the default stage before there is a
// quote; an approval of an earlier specification revision, or one given before a substitution with sample
// impact, is told as stale; a revoked one is none.
func TestTheApparelAgentKnowsWhetherTheSampleIsApproved(t *testing.T) {
	w := newAgentWorld(t, false)
	w.enableApparel()
	d := w.apparelDraft()
	target := tskapi.Target{CustomerID: "customer.1", RfqID: "rfq.apparel"}
	is := func(when, want string) {
		t.Helper()
		if got := w.sampleTold(target); got != want {
			t.Fatalf("%s: %q, want %q", when, got, want)
		}
	}
	is("no sample", "pp_sample: not approved, unconfirmed no_approval_found")
	approved := w.approvedSample("sample.pp", apparelSKU, 1, catapi.StagePPSample)
	is("approved", "pp_sample: approved r1, current")
	// A draft beside the approval withdraws nothing.
	saved, err := w.c.CAT.SaveSample(w.author, catapi.SaveSample{IdempotencyKey: w.key(), SampleApprovalID: "sample.pp", ExpectedVersion: approved.RowVersion,
		SkuID: apparelSKU, SpecRevision: 1, SampleStage: catapi.StagePPSample, TechPackSHA256: strings.Repeat("ef", 32), EvidenceIDs: []string{"evidence"}})
	w.must(err)
	is("with a newer draft", "pp_sample: approved r1, current")

	// The quote's pricing policy asks for the fit sample.
	fit := w.configure(w.author, w.reviewer, polapi.KindPricingPolicy, "policy.fit", 0, w.win.from, time.Time{}, polapi.ConfigData{
		PricingPolicy: &polapi.PricingPolicy{Name: "fit sample first", CalculationCurrency: "USD", MinimumMargin: "0.1", QuoteValidDays: 7,
			MaxFXAgeSeconds: 3600, TaxProfile: w.tax, Apparel: &polapi.ApparelPolicy{RequiredSampleStage: catapi.StageFit,
				SampleMissing: polapi.ApparelBlock, Unmeasured: polapi.ApparelBlock}}}, true)
	target.QuoteID = "quote.fit"
	is("a target quote that is not saved yet", "pp_sample: approved r1, current")
	d.PricingPolicyRef = trefp(fit)
	_, err = w.saveQuote(w.author, "quote.fit", 0, d)
	w.must(err)
	is("a quote whose policy asks for the fit sample", "fit: not approved, unconfirmed no_approval_found")
	w.approvedSample("sample.fit", apparelSKU, 1, catapi.StageFit)
	is("the fit sample approved", "fit: approved r1, current")

	// The approval is revoked, and the SKU moves on to specification revision 2.
	target.QuoteID = ""
	_, err = w.c.CAT.RevokeSample(w.reviewer, catapi.RevokeSample{IdempotencyKey: w.key(), SampleApprovalID: "sample.pp", ExpectedVersion: saved.RowVersion,
		Reason: "面料批次不符"})
	w.must(err)
	is("revoked", "pp_sample: not approved, unconfirmed no_approval_found")
	w.newSample("sample.pp", apparelSKU, saved.RowVersion+1)
	is("approved again", "pp_sample: approved r2, current")
	w.moveSkuToRevision2()
	is("for the specification before", "pp_sample: approved r2, stale approval_binds_another_specification_revision")

	// Approved before a substitution with sample impact, and after it.
	_, sample, _ := w.substitutedChain("s1")
	target = tskapi.Target{CustomerID: "customer.1", RfqID: "rfq.s1"}
	is("before the substitution", "pp_sample: approved r1, stale approved_before_substitution_with_sample_impact")
	w.newSample("sample.s1", "sku.s1", sample.RowVersion)
	is("after it", "pp_sample: approved r2, current")
}
