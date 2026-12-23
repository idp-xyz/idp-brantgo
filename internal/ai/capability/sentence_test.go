package capability

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// GET /ai/capabilities is read by the person who lets an agent do something: every capability of the
// platform's profile (the industry profiles offer the same commands) says what it does in one plain
// sentence, which is not the tool description the model gets.
func TestEveryCapabilitySaysWhatItDoesInOneSentence(t *testing.T) {
	reg, err := Q01Registry(Q01Targets{})
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(sentences)); !slices.Equal(got, reg.Commands()) {
		t.Fatalf("sentences for %v, capabilities %v", got, reg.Commands())
	}
	for _, c := range reg.Capabilities() {
		s := c.Sentence()
		if !strings.HasSuffix(s, ".") || strings.Count(s, ".") != 1 || strings.Contains(s, "_") || len(s) > 120 || s == c.Summary {
			t.Errorf("%s: %q is not one plain sentence", c.Command, s)
		}
	}
}
