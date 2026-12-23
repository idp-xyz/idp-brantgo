package execution

import (
	"strings"
	"testing"
	"unicode/utf8"

	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
)

// What an agent said when it ended its turn becomes the note of task.verify, whatever it is made of: one
// line, bounded, and nothing for an answer without words, so that no answer has the verification refused.
func TestTheAgentsWordsBecomeANoteTheTaskTakes(t *testing.T) {
	for said, want := range map[string]string{
		"": "", " \n\t ": "", "\x00\x07": "",
		"草稿已改好。\n客户要 7.90，请决定是否同意。": "草稿已改好。 客户要 7.90，请决定是否同意。",
		"a\x00b \xff c": "a b c",
	} {
		if got := note(said); got != want {
			t.Errorf("note(%q) = %q, want %q", said, got, want)
		}
	}
	if got := note(strings.Repeat("长 ", 5000)); utf8.RuneCountInString(got) > tskapi.MaxReason ||
		(tskapi.VerifyTask{IdempotencyKey: "k", TaskID: "task.1", ExpectedVersion: 1, Note: got}).Validate() != nil {
		t.Fatalf("a long answer: %d characters", utf8.RuneCountInString(got))
	}
}
