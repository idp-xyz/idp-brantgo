package bootstrap

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/transport/taskclerk"
)

// The role templates' taskSystemActors name the system identities that move tasks on, because no
// person's template holds the commands only they may send. What the design data says of each is what
// its brant-admin command grants.
func TestTheTaskActorsHoldWhatTheDesignSays(t *testing.T) {
	raw, err := os.ReadFile("../../docs/05_TACTICAL_DDD/06_IDP_Brant_Role_Templates_V0.1.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Actors []struct {
			SystemActor string   `json:"systemActor"`
			Permissions []string `json:"permissions"`
		} `json:"taskSystemActors"`
	}
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	granted := map[string][]string{execution.RunnerActor: execution.RunnerPermissions, taskclerk.Actor: taskclerk.Permissions}
	if len(doc.Actors) != len(granted) {
		t.Fatalf("%d task actors in the design data, %d in the code", len(doc.Actors), len(granted))
	}
	for _, a := range doc.Actors {
		if want := slices.Sorted(slices.Values(granted[a.SystemActor])); !slices.Equal(a.Permissions, want) {
			t.Errorf("%s holds %v, the design data says %v", a.SystemActor, want, a.Permissions)
		}
	}
}
