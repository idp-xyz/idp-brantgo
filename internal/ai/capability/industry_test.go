package capability

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	inqapi "go.idp.xyz/idp-brant/internal/contexts/inq/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
)

type profiler struct {
	actions []string
	declare []plugin.ActionSpec
}

func (profiler) PluginID() string                        { return plugin.ApparelPluginID }
func (profiler) DocumentProfile() plugin.DocumentProfile { return plugin.ProfileApparel }
func (p profiler) Actions() []plugin.ActionSpec          { return p.declare }
func (p profiler) TaskProfile() plugin.TaskProfile {
	return plugin.TaskProfile{ProfileID: "task.profile.apparel.q01", ProfileVersion: "0.1.0", Goals: []string{"quote_ready"},
		AllowedActions: p.actions, RequiredChecks: []string{"apparel.sample"}, InstructionRef: "i", Instruction: "i",
		InstructionSHA256: plugin.InstructionHash("i"), MaxSteps: 8}
}

func industryOf(t *testing.T, actions ...string) (Industry, error) {
	t.Helper()
	p := profiler{actions: actions, declare: []plugin.ActionSpec{{Command: "item.save_draft", Context: "cat", SideEffect: plugin.ActionDraft},
		{Command: cstapi.CommandSaveCostBOM, Context: "cst", SideEffect: plugin.ActionDraft}}}
	return Apparel(Q01Targets{}, plugin.Registration{Manifest: plugin.ApparelManifest(), TaskProfile: p, Actions: p})
}

// task.profile.v1 and action.provider.v1 (design 7.2): the profile's registry holds the platform's
// reads and only the writing commands the profile allows; a human-only command or a command the
// platform cannot execute refuses the profile; a declared action without a capability is not
// offered; and the document profile is the platform's to set, never an argument.
func TestApparelRegistryIsThePlatformsNotThePlugins(t *testing.T) {
	ind, err := industryOf(t, inqapi.CommandSaveRfq, trdapi.CommandSaveDraft, cstapi.CommandSaveScenario)
	if err != nil {
		t.Fatal(err)
	}
	var writes []string
	for _, c := range ind.Registry.Capabilities() {
		if c.SideEffect != Read {
			writes = append(writes, c.Command)
		}
	}
	if want := []string{"cost_scenario.save_draft", "quote.save_draft", "rfq.save_draft"}; !slices.Equal(writes, want) {
		t.Fatalf("writing capabilities = %v", writes)
	}
	if !slices.Equal(ind.Unbound, []string{"item.save_draft", "cost_bom.save_draft"}) {
		t.Fatalf("unbound = %v", ind.Unbound)
	}
	for name, actions := range map[string][]string{
		"a human-only command":           {inqapi.CommandSaveRfq, "sample.approve"},
		"quote.activate":                 {"quote.activate"},
		"a command without a capability": {inqapi.CommandSaveRfq, "item.save_draft"},
		"the cost BOM draft":             {inqapi.CommandSaveRfq, cstapi.CommandSaveCostBOM},
	} {
		if _, err := industryOf(t, actions...); err == nil {
			t.Errorf("%s: the profile is accepted", name)
		}
	}

	// The platform marks the drafts apparel: the preparation sets what the model cannot name.
	rfq, _ := ind.Registry.Lookup("tenant.1", inqapi.CommandSaveRfq, "/command")
	prepared, err := rfq.Prepare(context.Background(), inqapi.SaveRfq{RfqID: "rfq.1"})
	if err != nil || prepared.(inqapi.SaveRfq).DocumentProfile != "apparel" || rfq.Version != ApparelSaveRfqVersion {
		t.Fatalf("rfq.save_draft prepared %+v v%d, %v", prepared, rfq.Version, err)
	}
	quote, _ := ind.Registry.Lookup("tenant.1", trdapi.CommandSaveDraft, "/command")
	if _, err = quote.Prepare(context.Background(), trdapi.SaveDraft{QuoteID: "quote.1"}); err == nil {
		t.Fatal("an apparel quote draft that a freeze would refuse is prepared: the platform's own preparation was dropped")
	}
	// AI-INV-004 is not relaxed for the cost BOM draft: its api type has a member named Scope.
	_, err = Define(Spec{Command: cstapi.CommandSaveCostBOM, Context: "cst", Contract: cstapi.Contract, Version: 1, SideEffect: Draft, Risk: RiskLow,
		Approval: ApprovalNone, Summary: "x"}, func(c cstapi.SaveCostBOM) ObjectRef { return ObjectRef{} },
		func(context.Context, cstapi.SaveCostBOM) (cstapi.Receipt, error) { return cstapi.Receipt{}, nil })
	if err == nil || !strings.Contains(err.Error(), "CostBOMSurcharge.Scope is platform-owned") {
		t.Fatalf("cost_bom.save_draft as a capability: %v", err)
	}
	// No schema of the profile offers a document profile on the RFQ or the quote.
	for _, command := range []string{inqapi.CommandSaveRfq, trdapi.CommandSaveDraft} {
		c, _ := ind.Registry.Lookup("tenant.1", command, "/command")
		schema, err := c.Schema()
		if err != nil || strings.Contains(string(schema), "DocumentProfile") {
			t.Fatalf("%s offers the document profile: %v", command, err)
		}
	}
	// The Q01 registry's own capabilities are not the apparel ones: same command, no marking.
	q01, _ := Q01Registry(Q01Targets{})
	plain, _ := q01.Lookup("tenant.1", inqapi.CommandSaveRfq, "/command")
	prepared, err = plain.Prepare(context.Background(), inqapi.SaveRfq{RfqID: "rfq.1"})
	if err != nil || prepared.(inqapi.SaveRfq).DocumentProfile != "" {
		t.Fatalf("the Q01 rfq.save_draft marks a profile: %+v, %v", prepared, err)
	}
}

// Offering (unit file point 4): the apparel cost_scenario.save_draft offers CostBOMRef and
// SourcingMode; the Q01 one does not; a member the gateway cannot decode is never offered.
func TestOfferingAddsOnlyDecodableMembers(t *testing.T) {
	ind, err := industryOf(t, cstapi.CommandSaveScenario)
	if err != nil {
		t.Fatal(err)
	}
	offered, _ := ind.Registry.Lookup("tenant.1", cstapi.CommandSaveScenario, "/command")
	q01, _ := Q01Registry(Q01Targets{})
	plain, _ := q01.Lookup("tenant.1", cstapi.CommandSaveScenario, "/command")
	data := func(c Capability) map[string]any {
		raw, err := c.Schema()
		if err != nil {
			t.Fatal(err)
		}
		var s struct {
			Properties map[string]struct {
				Properties map[string]any `json:"properties"`
			} `json:"properties"`
		}
		if err = json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		return s.Properties["Data"].Properties
	}
	with, without := data(offered), data(plain)
	for _, member := range []string{"CostBOMRef", "SourcingMode"} {
		if _, ok := with[member]; !ok {
			t.Errorf("the apparel schema lacks %s", member)
		}
		if _, ok := without[member]; ok {
			t.Errorf("the Q01 schema offers %s", member)
		}
	}
	if len(with) != len(without)+2 || offered.Version != ApparelSaveScenarioVersion || plain.Version != 1 {
		t.Fatalf("members %d against %d, versions %d and %d", len(with), len(without), offered.Version, plain.Version)
	}
	quote, _ := q01.Lookup("tenant.1", trdapi.CommandSaveDraft, "/command")
	if _, err = Offering(quote, nil, 2, "QuoteData.DocumentProfile"); err == nil {
		t.Fatal("a member hidden from JSON is offered")
	}
	if _, err = Offering(plain, nil, 1, "ScenarioData.SourcingMode"); err == nil {
		t.Fatal("offering members without a new version")
	}
}
