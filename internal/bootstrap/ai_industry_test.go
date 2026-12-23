package bootstrap

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/plugins/apparel"
)

// The pins of the apparel task profile's bundle live here, in the composition root: it is the one
// package that may import both the AI layer and the plugin (tools/dependency-check).

// apparelToolsSHA256 is the SHA-256 of the JSON of the tool list of the apparel task profile's
// bundle (q01.agent.apparel, task.profile.apparel.q01@0.1.0): 23 tools, the commands of the Q01
// list. S7-04 created this bundle beside q01.agent, whose own pin (execution's q01ToolsSHA256) it did not move.
// Against the Q01 list:
//
//	cost_scenario.save_draft  v1 -> v2, schema moved: Data.CostBOMRef and Data.SourcingMode are offered
//	quote.save_draft          v1 -> v2, same schema: the platform marks the draft apparel
//	rfq.save_draft            v2 -> v3, same schema: the platform marks the draft apparel
//
// Every other tool is the Q01 tool, version and schema hash alike (TestApparelToolListAgainstQ01).
// A change of an api type that moves this value moves an apparel task's bundle hash and pauses the
// apparel tasks in flight: change it on purpose, with the reason, or keep the member out (ai:"-").
// Q01LIVE moved it with the Q01 list (the words of rfq.save_draft's UnresolvedFields), and the bundle
// below also by the prompt; before, the bundle was
// 78516810c80fcd7a799d657dbc325ecfad661cf138ad80a40a00d1a08c5cc095.
const apparelToolsSHA256 = "89dad4c4b604860477618e623015a4c4c39150a3ac9e41dadf77f59a8a2e7626"

// apparelBundleSHA256 is the SHA-256 of the whole apparel bundle with the scripted model profile
// "scripted-q01-v1" and the default budget: the tool list above, the apparel prompt (Q01 prompt,
// the plugin's instruction and vocabulary) and the fingerprint of industry.apparel 0.1.0.
const apparelBundleSHA256 = "595f9f424e39a035274604639ce17342bd9e2e41e21eff06126157ca397389a8"

func toolsHash(t *testing.T, tools []executionevidence.ToolRef) string {
	t.Helper()
	raw, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Unit file point 4: the apparel tool list is pinned, and what differs from the Q01 list is exactly
// the three tools the pin's comment names.
func TestApparelToolListAgainstQ01(t *testing.T) {
	reg := apparel.New(apparel.Options{})
	ind, err := capability.Apparel(capability.Q01Targets{}, reg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ind.Unbound, []string{"item.save_draft", "sample.save_draft", "cost_bom.save_draft"}) {
		t.Fatalf("unbound plugin actions = %v", ind.Unbound)
	}
	b, prompt, err := execution.IndustryBundle(ind.Registry, reg, execution.ScriptedProfile("scripted-q01-v1"), execution.Q01DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	if got := toolsHash(t, b.Tools); got != apparelToolsSHA256 || len(b.Tools) != 23 {
		t.Fatalf("the apparel tool list changed: %d tools, SHA-256 %s, pinned %s", len(b.Tools), got, apparelToolsSHA256)
	}
	ref, err := b.Ref()
	if err != nil {
		t.Fatal(err)
	}
	if ref.BundleID != "q01.agent.apparel" || ref.SHA256 != apparelBundleSHA256 {
		t.Fatalf("the apparel bundle changed: %s %s, pinned %s", ref.BundleID, ref.SHA256, apparelBundleSHA256)
	}
	if b.TaskProfile != "task.profile.apparel.q01@0.1.0" || len(b.Plugins) != 1 || b.Plugins[0] != execution.PluginFingerprint(apparel.Manifest()) ||
		b.PromptSHA256 != executionevidence.SHA256Hex([]byte(prompt)) {
		t.Fatalf("bundle %+v", b)
	}
	if !strings.HasPrefix(prompt, execution.Q01Prompt) || !strings.Contains(prompt, apparel.Instruction) || !strings.Contains(prompt, "产前样") ||
		!strings.Contains(prompt, "dozen, 12 pieces") {
		t.Fatal("the apparel prompt is not the Q01 prompt, the instruction and the vocabulary")
	}
	q01, err := capability.Q01Registry(capability.Q01Targets{})
	if err != nil {
		t.Fatal(err)
	}
	generic, err := executionevidence.ToolsOf(q01)
	if err != nil {
		t.Fatal(err)
	}
	was := map[string]executionevidence.ToolRef{}
	for _, tool := range generic {
		was[tool.Command] = tool
	}
	var diff []string
	for _, tool := range b.Tools {
		old, ok := was[tool.Command]
		delete(was, tool.Command)
		switch {
		case !ok:
			diff = append(diff, tool.Command+" new")
		case old.SchemaSHA256 != tool.SchemaSHA256:
			diff = append(diff, tool.Command+" schema")
		case old != tool:
			diff = append(diff, tool.Command+" version")
		}
	}
	if len(was) != 0 {
		t.Fatalf("the apparel profile lacks Q01 tools: %v", was)
	}
	if want := []string{"cost_scenario.save_draft schema", "quote.save_draft version", "rfq.save_draft version"}; !slices.Equal(diff, want) {
		t.Fatalf("against the Q01 tool list: %v, want %v", diff, want)
	}
}
