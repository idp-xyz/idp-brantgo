package application

import (
	"errors"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The key STL asks POL for a number under (S7-12 batch 4) is derived from the command's name and idempotency key: the
// same command sent again asks under the same key, another command or another key under another; it is a valid
// idempotency key of POL's ledger.
func TestTheNumbersKeyIsTheCommandsDerived(t *testing.T) {
	k := numberKey("settlement.confirm", "k1")
	if !strings.HasPrefix(k, "stl.") || len(k) != 60 || !kernel.ValidIdentifier(k) || k != numberKey("settlement.confirm", "k1") {
		t.Fatalf("%q", k)
	}
	for _, other := range []string{numberKey("fund.record", "k1"), numberKey("settlement.confirm", "k2"), numberKey("settlement.confirm\nk", "1")} {
		if other == k {
			t.Fatalf("%q is another command's key too", k)
		}
	}
}

// A transaction writes a document with the number its preparation took: with none, the command is prepared again
// (errNumberNotPrepared); a number taken for another kind of document (a statement's kind, a fund record's
// direction) or in another form than POL's is an invariant broken — an internal error that says so, never a
// second preparation, which POL would refuse under the same derived key (S7-12 batch 4 review round, item 3).
func TestANumberIsPreparedForTheKindOfDocumentWritten(t *testing.T) {
	for _, c := range []struct {
		number, takenFor, writing string
		want                      string // "": written; "prepare": prepared again; "invariant": an internal error
	}{
		{"ARS-2026-00001", "sales", "sales", ""},
		{"RV-202612-00001", "in", "in", ""},
		{"CN-2026-00001", "", "", ""},
		{"", "", "", "prepare"},
		{"", "sales", "sales", "prepare"},
		{"ARS-2026-00001", "sales", "purchase", "invariant"},
		{"PV-202612-00001", "out", "in", "invariant"},
		{"ars-2026-1", "", "", "invariant"},
		{"-ARS", "", "", "invariant"},
		{strings.Repeat("A", 65), "", "", "invariant"},
	} {
		err := checkPrepared(c.number, c.takenFor, c.writing)
		got := ""
		switch {
		case errors.Is(err, errNumberNotPrepared):
			got = "prepare"
		case err != nil && strings.Contains(err.Error(), "invariant broken"):
			got = "invariant"
		case err != nil:
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%q taken for %q, writing %q: %v", c.number, c.takenFor, c.writing, err)
		}
	}
}
