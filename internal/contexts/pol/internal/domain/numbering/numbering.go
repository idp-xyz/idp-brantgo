// Package numbering is the DocumentNumberSequence aggregate: the counter of one document type in a
// company for one period, identified by (tenant, company, document_type, period), and the numbers
// it issued (POL-INV-005). A value is taken under the counter's row lock, so concurrent issues
// never duplicate; a business reference keeps the number it got first, so a retry never takes
// another; a counter that would need more digits than its sequence allows is exhausted. Numbers are
// issued before the downstream transaction that uses them, so a downstream rollback leaves a gap.
//
// The number itself is formed by the platform library's numbering (go.idp.xyz/idp-platform-go,
// owner decision 2026-12-02), which POL reaches through adapters/docnumber: the library decides the
// period a counter belongs to (its period key: "2026" for a year, "202612" for a month, "2026Q4",
// "20261202", empty for a sequence that never resets) and renders the value into the sequence's
// template. This package keeps what the library does not have: the counter under tenant and
// company, exhaustion, and one number per business reference.
package numbering

import (
	"regexp"
	"strconv"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Codes of POL's error catalog rows that numbering decides.
const (
	CodeSequenceExhausted   = "SEQUENCE_EXHAUSTED"
	CodeBusinessKeyConflict = "BUSINESS_KEY_CONFLICT"
)

// Categories are the categories of the codes above (422 and 409 in the error catalog).
var Categories = map[string]kernel.Category{
	CodeSequenceExhausted:   kernel.CategoryInvalid,
	CodeBusinessKeyConflict: kernel.CategoryConflict,
}

var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// ValidNumber reports whether s is a document number: 1 to 64 upper-case letters, digits and
// hyphens, not starting with a hyphen. Every context that stores a number expects this form.
func ValidNumber(s string) bool { return documentNumber.MatchString(s) }

// Counter is the root: the last value issued for a document type in a period. Stored is false until
// the period's first number is issued.
type Counter struct {
	DocumentType string
	Period       string
	Last         int64
	Stored       bool
}

// Issued is a document number and what it was issued for.
type Issued struct {
	Number           string
	DocumentType     string
	Period           string
	Value            int64
	BusinessRef      string
	SequenceID       string
	SequenceRevision int64
}

// Take takes the counter's next value for a sequence that holds values up to capacity. A value
// above it is SEQUENCE_EXHAUSTED and takes nothing.
func (c *Counter) Take(capacity int64) (int64, error) {
	if c.Last >= capacity {
		return 0, kernel.RejectAs(CodeSequenceExhausted, Categories[CodeSequenceExhausted], "/args/sequence", "")
	}
	c.Last++
	return c.Last, nil
}

// Advance moves the counter on to value without a number: the values passed over are never issued. A
// counter only counts up, and not beyond capacity (INVALID_KNOWN_VALUE at /args/to).
func (c *Counter) Advance(value, capacity int64) error {
	refuse := func(reason string) error { return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/to", reason) }
	switch {
	case value <= c.Last:
		return refuse("The counter stands at " + strconv.FormatInt(c.Last, 10) + " and only counts up")
	case value > capacity:
		return refuse("The numbering rule in force holds values up to " + strconv.FormatInt(capacity, 10))
	}
	c.Last = value
	return nil
}

// Reuse decides a request for a business reference that already has a number: the same sequence
// gets the original number back, another sequence is BUSINESS_KEY_CONFLICT, with the number and
// the sequence it came from, so that the caller can name that one.
func Reuse(existing Issued, sequenceID string) error {
	if existing.SequenceID != sequenceID {
		return kernel.RejectAs(CodeBusinessKeyConflict, Categories[CodeBusinessKeyConflict], "/args/business_ref",
			"The reference has number "+existing.Number+" from sequence "+existing.SequenceID+"; a number is not issued for it from another sequence")
	}
	return nil
}
