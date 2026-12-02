// Package docnumber forms document numbers with the numbering of the platform library
// (go.idp.xyz/idp-platform-go/numbering, owner decision 2026-12-02: every document number is formed
// by it). It is the only package of Brant that imports the library.
//
// The library owns the code and the application owns the data (the library's governance model).
// From the library: the template DSL and its validation (Registry), the period a counter belongs
// to (Template.PeriodKey), and the number (Assigner.Assign: the period, the allocation through the
// SequenceAllocator port, the rendering and the check digit). From POL: the counter row under
// tenant and company in brant_pol, which Take reaches (POL implements the allocator port over its
// own table and does not create the library's numbering_sequence table, which has neither tenant
// and company columns for FORCE RLS nor a capacity, and whose rows the issued numbers could not
// reference); the instant, taken in the sequence's time zone before the library sees it, since the
// library reads the date from the time it is given; exhaustion; and everything domain/config
// decides about which templates a number_sequence may state.
package docnumber

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	polnumbering "go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/numbering"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-platform-go/numbering"
)

// Sequence is a number_sequence the library accepted.
type Sequence struct {
	documentType string
	format       config.NumberFormat
	registry     *numbering.Registry
	template     *numbering.Template
	zone         *time.Location
}

// Compile hands the format of n to the library. An error that is numbering.ErrInvalidSpec is the
// library's refusal of the template or the check algorithm.
func Compile(n *config.NumberSequence) (*Sequence, error) {
	zone, err := time.LoadLocation(n.TimeZone)
	if err != nil {
		return nil, err
	}
	f := n.Format()
	registry, err := numbering.NewRegistry(map[string]numbering.DocTypeSpec{
		n.DocumentType: {Template: f.Template, CheckAlgo: numbering.CheckAlgo(f.CheckAlgorithm)}})
	if err != nil {
		return nil, err
	}
	// The registry keeps its parsed template to itself, and POL needs the period before it may
	// take a value (the counter is locked first), so the template is parsed once more.
	template, err := numbering.Parse(f.Template)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", numbering.ErrInvalidSpec, err)
	}
	return &Sequence{documentType: n.DocumentType, format: f, registry: registry, template: template, zone: zone}, nil
}

// Local returns at in the sequence's time zone: the instant the library takes the date from.
func (s *Sequence) Local(at time.Time) time.Time { return at.In(s.zone) }

// Period returns the library's key of the period the counter of a number issued at at belongs to.
func (s *Sequence) Period(at time.Time) string { return s.template.PeriodKey(s.Local(at)) }

// NextPeriod returns the first instant after at at which the library names another period for
// the sequence, to the microsecond, and false for a sequence whose period never changes. POL does
// not know how long a period is: it asks the library for the period of later instants, an hour
// ahead and then twice as far each time until the key differs, and halves the gap between the last
// instant of this period it found and the first of another. One microsecond before the answer the
// library still names at's period; at the answer it names the next.
func (s *Sequence) NextPeriod(at time.Time) (time.Time, bool) {
	if s.template.Granularity() == numbering.Continuous {
		return time.Time{}, false
	}
	at = at.UTC().Truncate(time.Microsecond)
	key := s.Period(at)
	in, out := at, at
	for step := time.Hour; ; step *= 2 {
		if out = at.Add(step); s.Period(out) != key {
			break
		}
		if in = out; step > 800*24*time.Hour {
			return time.Time{}, false // longer than any period the library has
		}
	}
	for out.Sub(in) > time.Microsecond {
		if mid := in.Add(out.Sub(in) / 2).Truncate(time.Microsecond); s.Period(mid) == key {
			in = mid
		} else {
			out = mid
		}
	}
	return out, true
}

// Template returns the template the library was given and the check algorithm of its {check}.
func (s *Sequence) Template() (template, checkAlgorithm string) {
	return s.format.Template, s.format.CheckAlgorithm
}

// Zone returns the sequence's time zone.
func (s *Sequence) Zone() *time.Location { return s.zone }

// Capacity returns the largest counter value the sequence holds.
func (s *Sequence) Capacity() int64 { return s.format.Capacity }

// Reset returns the reset the library derives from the template, in the words of a number_sequence.
func (s *Sequence) Reset() string {
	switch s.template.Granularity() {
	case numbering.Yearly:
		return config.ResetAnnual
	case numbering.Quarterly:
		return config.ResetQuarterly
	case numbering.Monthly:
		return config.ResetMonthly
	case numbering.Daily:
		return config.ResetDaily
	case numbering.Continuous:
		return config.ResetNever
	}
	return ""
}

// Take takes the next value of the sequence's counter for a period: the library's
// SequenceAllocator port in POL's terms. The caller holds the counter's row lock and refuses a
// value the sequence cannot hold.
type Take func(ctx context.Context, period string) (int64, error)

// allocator is POL's implementation of the library's allocator port. The library's scope is
// tenant and company in one string; the counter row is found by the scope of POL's transaction.
type allocator struct {
	documentType string
	take         Take
}

func (a allocator) Next(ctx context.Context, key numbering.SequenceKey) (int64, error) {
	if key.DocType != a.documentType {
		return 0, fmt.Errorf("docnumber: the library asked for document type %q of a %s sequence", key.DocType, a.documentType)
	}
	return a.take(ctx, key.Period)
}

// Number has the library form the number of a value take takes, issued at at: Assigner.Assign
// decides the period, calls take once and renders. A rejection of take comes back as it is.
func (s *Sequence) Number(ctx context.Context, scope kernel.Scope, at time.Time, take Take) (string, error) {
	number, err := s.assign(ctx, scope, at, take)
	if err != nil {
		return "", err
	}
	if !polnumbering.ValidNumber(number) {
		return "", fmt.Errorf("docnumber: the library formed %q, which is not a document number", number)
	}
	return number, nil
}

func (s *Sequence) assign(ctx context.Context, scope kernel.Scope, at time.Time, take Take) (string, error) {
	local := s.Local(at)
	assigner, err := numbering.NewAssigner(s.registry, allocator{s.documentType, take}, numbering.WithNow(func() time.Time { return local }))
	if err != nil {
		return "", err
	}
	number, err := assigner.Assign(ctx, string(scope.Tenant)+"/"+string(scope.Company), s.documentType)
	if rej, ok := kernel.AsRejection(err); ok {
		return "", rej
	}
	return number, err
}

// Check judges a number_sequence being saved with the library, after domain/config judged which
// tokens it uses: the library accepts the template and the check algorithm (TEMPLATE_INVALID at the
// template); the reset the sequence states is the one the library derives from the template
// (INVALID_KNOWN_VALUE at the reset); and the first and the last number of a period, formed by the
// library, are document numbers of the same length, so the capacity POL enforces is the width the
// library renders (TEMPLATE_INVALID).
func Check(ctx context.Context, n *config.NumberSequence) error {
	bad := func(reason string) error {
		return kernel.RejectAs(config.CodeTemplateInvalid, config.Categories[config.CodeTemplateInvalid], "/args/data/template", reason)
	}
	s, err := Compile(n)
	if errors.Is(err, numbering.ErrInvalidSpec) {
		return bad("The numbering library refuses the template")
	}
	if err != nil {
		return err
	}
	if reset := s.Reset(); reset != n.Reset {
		return kernel.Reject(kernel.CodeInvalidKnownValue, "/args/data/reset", "The template's reset is "+reset)
	}
	var numbers [2]string
	for i, value := range []int64{1, s.Capacity()} {
		numbers[i], err = s.assign(ctx, kernel.Scope{Tenant: "tenant", Company: "company"}, sample, func(context.Context, string) (int64, error) {
			return value, nil
		})
		if err != nil {
			return err
		}
		if !polnumbering.ValidNumber(numbers[i]) {
			return bad("A document number has at most 64 upper-case letters, digits and hyphens")
		}
	}
	if s.Capacity() < 1 || len(numbers[0]) != len(numbers[1]) {
		return bad("The sequence token does not hold its capacity")
	}
	return nil
}

// sample is the instant of the numbers Check forms; every date token has a fixed width.
var sample = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
