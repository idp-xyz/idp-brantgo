package application

import (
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

// A transaction writes a document only with a number of the form POL issues, taken for a document of the kind it writes
// (a statement's kind, a fund record's direction): a number taken for the other kind, or none, sends the command back
// to its preparation.
func TestANumberIsPreparedForTheKindOfDocumentWritten(t *testing.T) {
	for _, c := range []struct {
		number, takenFor, writing string
		want                      bool
	}{
		{"ARS-2026-00001", "sales", "sales", true},
		{"RV-202612-00001", "in", "in", true},
		{"CN-2026-00001", "", "", true},
		{"ARS-2026-00001", "sales", "purchase", false},
		{"PV-202612-00001", "out", "in", false},
		{"", "", "", false},
		{"ars-2026-1", "", "", false},
		{"-ARS", "", "", false},
		{strings.Repeat("A", 65), "", "", false},
	} {
		if got := numberPrepared(c.number, c.takenFor, c.writing); got != c.want {
			t.Errorf("%q taken for %q, writing %q: %v", c.number, c.takenFor, c.writing, got)
		}
	}
}
