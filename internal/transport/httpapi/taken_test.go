package httpapi

import (
	"errors"
	"testing"

	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// A version conflict of a command that was to make something new says that its ID was given before; any other answer is the
// context's own.
func TestATakenIDIsCalledTaken(t *testing.T) {
	const at, said = "/args/expected_version", "Expected version 0 makes a new one, and one stands under this ID already"
	conflict := kernel.Reject(kernel.CodeVersionConflict, at, "")
	for name, c := range map[string]struct {
		cmd  any
		err  error
		want string
	}{
		"a new party":                    {ptyapi.SaveParty{PartyID: "p"}, conflict, said},
		"by its pointer":                 {&ptyapi.SaveParty{PartyID: "p"}, conflict, said},
		"a party somebody changed":       {ptyapi.SaveParty{PartyID: "p", ExpectedVersion: 3}, conflict, kernel.CodeVersionConflict},
		"a command without a version":    {ptyapi.PartyQuery{}, conflict, kernel.CodeVersionConflict},
		"a reason of the context":        {ptyapi.SaveParty{}, kernel.Reject(kernel.CodeVersionConflict, at, "The list moved on"), "The list moved on"},
		"another member":                 {ptyapi.SaveParty{}, kernel.Reject(kernel.CodeVersionConflict, "/args/rule", ""), kernel.CodeVersionConflict},
		"another refusal of the version": {ptyapi.SaveParty{}, kernel.Reject(kernel.CodeSchemaInvalid, at, ""), kernel.CodeSchemaInvalid},
	} {
		rej, ok := kernel.AsRejection(taken(c.cmd, c.err))
		if !ok || rej.Fields[0].Reason != c.want {
			t.Errorf("%s: %+v", name, rej)
		}
	}
	if _, ok := kernel.AsRejection(taken(ptyapi.SaveParty{}, errors.New("the database is gone"))); ok {
		t.Error("a failure is not a refusal")
	}
}
