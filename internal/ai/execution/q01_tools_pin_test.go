package execution

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
)

// q01ToolsSHA256 is the SHA-256 of the JSON of the Q01 bundle's tool list (23 tools, each with the
// hash of its schema) as main had it before S7-03. A member added to the api type of a command the
// Q01 agent holds changes it unless the member is kept out of the tool schema (ai:"-"), as
// DocumentProfile, SampleStage, CostBOMRef, ApparelWaivers, DeliveryTolerance and the scenario's
// cost_bom_ref are. S7-04 is the slice that changes the bundle on purpose (the plugin fingerprint,
// ADR-BR-EXT-006): it replaces this value, with the reason, in the same change. Q01LIVE changed it on
// purpose (before: bfe6539e59eef544c27d92e87645773309f1b3103db9ee656f19fa65323b61d4): the schema of
// rfq.save_draft says which open questions belong into UnresolvedFields. Nothing else does.
const q01ToolsSHA256 = "06c12aba498367a6d1bb798a4ad230b299b841bf96fd0832a86342222594128d"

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

// q01BundleSHA256 is the SHA-256 of the whole Q01 bundle (q01.agent) with the scripted model
// profile "scripted-q01-v1" and the default budget, measured on the tree before S7-04 (base
// 8005df9) and unchanged by it. It is what a generic task in flight recorded as its
// execution_bundle: while this value holds, the runner still runs that task and nothing pauses it
// (CT14). S7-04 added the plugin fingerprint to the bundle's format (ADR-BR-EXT-006) and kept this
// hash by writing no plugins member for a bundle that names no plugin; the apparel task profile
// has a bundle of its own beside it (apparel.go).
//
// Q01LIVE moved it on purpose, by the prompt (a person's instruction, a change after a freeze, who reads its last words) and the
// tool list above. A task recorded under q01BundleBeforeQ01Live pauses, unless the operator names that
// hash in brant-worker -agent-accept-bundles.
const q01BundleSHA256 = "a5ba05211c88bf0296e77421fe93d506ab523442273e6e47c23d5878404f0513"

const q01BundleBeforeQ01Live = "145cf2ae0bfa319c568745adfdb43f49fd849f56432ee307da32dc5776251c21"

// q01BundleStrataSHA256 is the same bundle with the profile of the local model service,
// StrataProfile("qwen3.8-flash-next-iq3_xxs"): the hash a task of the owner's live runs records. Up to
// Q01LIVE it was 6cc7ec7757aafda44a942d4d66cdd623e5d1f460f39fb9850a6f41d9e9d5fd78.
const q01BundleStrataSHA256 = "9b8d7f16fdd69e6d695ae39c9fb8239300e2463564b2f44bd43fbf7a6d888d4a"

func TestGenericQ01BundleHashOfTheLiveProfileIsPinned(t *testing.T) {
	reg, err := capability.Q01Registry(capability.Q01Targets{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Q01Bundle(reg, StrataProfile("qwen3.8-flash-next-iq3_xxs"), Q01DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	if ref, err := b.Ref(); err != nil || ref.SHA256 != q01BundleStrataSHA256 {
		t.Fatalf("the generic Q01 bundle of the live profile changed: %s, %v, pinned %s", ref.SHA256, err, q01BundleStrataSHA256)
	}
}

func TestGenericQ01BundleHashIsTheOneTasksInFlightRecorded(t *testing.T) {
	reg, err := capability.Q01Registry(capability.Q01Targets{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Q01Bundle(reg, ScriptedProfile("scripted-q01-v1"), Q01DefaultBudget())
	if err != nil {
		t.Fatal(err)
	}
	ref, err := b.Ref()
	if err != nil {
		t.Fatal(err)
	}
	if ref.BundleID != Q01BundleID || ref.SHA256 != q01BundleSHA256 || len(b.Plugins) != 0 {
		t.Fatalf("the generic Q01 bundle changed: %s %s with %d plugins, pinned %s; every generic AI task in flight would pause with EXECUTION_BUNDLE_INCOMPATIBLE",
			ref.BundleID, ref.SHA256, len(b.Plugins), q01BundleSHA256)
	}
	// The upgrade note's way: a task of the bundle before goes on once the operator accepts its hash.
	r := &Runner{Bundle: b, Prompt: Q01Prompt}
	if err := r.initProfiles(ref); err != nil {
		t.Fatal(err)
	}
	before := tskapi.TaskView{ExecutionBundle: &tskapi.BundleRef{BundleID: Q01BundleID, SHA256: q01BundleBeforeQ01Live}}
	if _, err := r.servedFor(before); err == nil {
		t.Fatal("a task of the bundle before runs without the operator's word")
	}
	r.Accepts = []string{q01BundleBeforeQ01Live}
	if _, err := r.servedFor(before); err != nil {
		t.Fatalf("an accepted task of the bundle before: %v", err)
	}
}
