package numbering

import (
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/kernel"
)

func code(err error) string {
	if r, ok := kernel.AsRejection(err); ok {
		return r.Code + " " + r.Fields[0].Path
	}
	if err != nil {
		return "ERROR " + err.Error()
	}
	return "OK"
}

// POL-INV-005: a counter counts up one value at a time, in any period.
func TestCounterTakesTheNextValue(t *testing.T) {
	c := &Counter{DocumentType: "quote", Period: "2026"}
	if v, err := c.Take(99999); err != nil || v != 1 || c.Last != 1 {
		t.Fatal(v, err, c.Last)
	}
	if v, _ := c.Take(99999); v != 2 {
		t.Fatal(v)
	}
}

// POL-INV-005: a counter that would need more digits than the sequence allows is exhausted and
// takes nothing (the old Counter.Next: INV-2026-9999 is the last number of a width of 4), also when
// another sequence of the document type already took it beyond this sequence's capacity.
func TestExhaustedSequenceTakesNothing(t *testing.T) {
	c := &Counter{DocumentType: "invoice", Period: "2026", Last: 9998, Stored: true}
	if v, err := c.Take(9999); err != nil || v != 9999 {
		t.Fatal(v, err)
	}
	if _, err := c.Take(9999); code(err) != "SEQUENCE_EXHAUSTED /args/sequence" || c.Last != 9999 {
		t.Fatalf("%s, last %d", code(err), c.Last)
	}
	beyond := &Counter{DocumentType: "invoice", Period: "202612", Last: 12344, Stored: true}
	if _, err := beyond.Take(9999); code(err) != "SEQUENCE_EXHAUSTED /args/sequence" || beyond.Last != 12344 {
		t.Fatalf("%s, last %d", code(err), beyond.Last)
	}
	if _, err := (&Counter{}).Take(0); code(err) != "SEQUENCE_EXHAUSTED /args/sequence" {
		t.Fatal("a sequence without capacity holds nothing")
	}
}

// POL-INV-009: a counter moved on takes the value after it next; it never goes back or stays, and never leaves
// what the sequence holds.
func TestCounterIsMovedOnAndNeverBack(t *testing.T) {
	c := &Counter{DocumentType: "invoice", Period: "2026", Last: 40, Stored: true}
	if err := c.Advance(45, 9999); err != nil || c.Last != 45 {
		t.Fatal(err, c.Last)
	}
	for _, value := range []int64{-1, 0, 40, 45, 10000} {
		if err := c.Advance(value, 9999); code(err) != "INVALID_KNOWN_VALUE /args/to" || c.Last != 45 {
			t.Fatalf("to %d: %s, last %d", value, code(err), c.Last)
		}
	}
	if v, err := c.Take(9999); err != nil || v != 46 {
		t.Fatal(v, err)
	}
	if err := c.Advance(9999, 9999); err != nil {
		t.Fatal("the last value a sequence holds can be reached: ", err)
	}
}

// Python test_foundation.py test_number_and_plaintext_template_bind_snapshot (BUSINESS_KEY_CONFLICT)
// and POL-INV-005: the same business reference keeps its number; another sequence for it conflicts.
func TestBusinessReferenceKeepsItsNumber(t *testing.T) {
	existing := Issued{Number: "QT-2026-00001", BusinessRef: "quote1", SequenceID: "quote.seq"}
	if err := Reuse(existing, "quote.seq"); err != nil {
		t.Fatal(err)
	}
	if got := code(Reuse(existing, "other.seq")); got != "BUSINESS_KEY_CONFLICT /args/business_ref" {
		t.Fatal(got)
	}
}

// The form every context stores (brant_pol.issued_number's CHECK).
func TestValidNumber(t *testing.T) {
	for _, s := range []string{"QT-2026-00001", "7", "A-", strings.Repeat("9", 64)} {
		if !ValidNumber(s) {
			t.Error(s)
		}
	}
	for _, s := range []string{"", "-QT", "qt-1", "QT 1", "QT_1", "QT-{seq}", strings.Repeat("9", 65), "QT-1\n"} {
		if ValidNumber(s) {
			t.Errorf("%q", s)
		}
	}
}
