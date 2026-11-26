package execution

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
)

// q01ToolsSHA256 is the SHA-256 of the JSON of the Q01 bundle's tool list (23 tools, each with the
// hash of its schema) as main had it before S7-03. A member added to the api type of a command the
// Q01 agent holds changes it unless the member is kept out of the tool schema (ai:"-"), as
// DocumentProfile, SampleStage, CostBOMRef, ApparelWaivers, DeliveryTolerance and the scenario's
// cost_bom_ref are. S7-04 is the slice that changes the bundle on purpose (the plugin fingerprint,
// ADR-BR-EXT-006): it replaces this value, with the reason, in the same change. Nothing else does.
const q01ToolsSHA256 = "bfe6539e59eef544c27d92e87645773309f1b3103db9ee656f19fa65323b61d4"

func TestQ01ToolListIsPinned(t *testing.T) {
	reg, err := capability.Q01Registry(capability.Q01Targets{})
	if err != nil {
		t.Fatal(err)
	}
	// The bundle is built without a model profile: only its tool list is hashed here.
	b, _ := Q01Bundle(reg, executionevidence.ModelProfile{}, Q01DefaultBudget())
	raw, err := json.Marshal(b.Tools)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != q01ToolsSHA256 || len(b.Tools) != 23 {
		t.Fatalf("the Q01 tool list changed: %d tools, SHA-256 %s, pinned %s; keep a new member out of the tool schema (ai:\"-\") or, in S7-04, change the pin on purpose",
			len(b.Tools), got, q01ToolsSHA256)
	}
}
