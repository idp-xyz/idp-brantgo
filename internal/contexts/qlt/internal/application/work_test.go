package application

import (
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/inspection"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/release"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// What of a commitment waits for quality: a line until valid inspections cover all it buys, and until what they found conforming is
// released; the earliest promised day is that of a waiting line, and a line that buys nothing any more waits for nothing.
func TestWhatOfACommitmentWaits(t *testing.T) {
	line := func(id, quantity string) Subject {
		return Subject{Ref: api.SubjectRef{Kind: api.SubjectCommitmentLine, ID: "c.1", LineID: id}, Revision: 1, SupplierID: "s.1", OrderID: "o.1", OrderLineID: id,
			SkuID: "sku." + id, SpecRevision: 1, UnitID: "PCS", UnitRevision: 1, Quantity: quantity}
	}
	w := Work{At: kernel.ListCursor{At: time.Unix(1, 0).UTC(), ID: "c.1"}, PONumber: "PO-1", Lines: []Subject{line("L1", "100"), line("L2", "50"), line("L3", "0"), line("L4", "10")},
		Dates: []string{"2027-02-01", "2027-01-15", "2026-01-01", ""}}
	found := func(id, covered, conforming string) *inspection.Inspection {
		subject, err := subjectOf(w.Lines[map[string]int{"L1": 0, "L2": 1, "L4": 3}[id]])
		if err != nil {
			t.Fatal(err)
		}
		return &inspection.Inspection{ID: "i." + id, Subject: *subject, Status: api.StatusRecorded, Inspected: kernel.MustDecimal(covered),
			Conforming: kernel.MustDecimal(conforming), Nonconforming: kernel.MustDecimal(covered).Sub(kernel.MustDecimal(conforming))}
	}
	at := standing{inspections: map[inspection.SubjectRef][]*inspection.Inspection{}, releases: map[inspection.SubjectRef][]*release.Release{}}
	for id, i := range map[string]*inspection.Inspection{"L1": found("L1", "60", "0"), "L2": found("L2", "50", "50")} {
		at.inspections[inspection.SubjectRef{Kind: api.SubjectCommitmentLine, ID: "c.1", LineID: id}] = []*inspection.Inspection{i}
	}
	for kind, want := range map[string]struct {
		lines []string
		date  string
	}{"": {[]string{"L1", "L2", "L4"}, "2027-01-15"}, api.WaitingInspection: {[]string{"L1", "L4"}, "2027-02-01"}, api.WaitingRelease: {[]string{"L2"}, "2027-01-15"}} {
		e := waiting(w, at, kind)
		if e == nil || len(e.Lines) != len(want.lines) || e.SupplierDate != want.date || e.SubjectID != "c.1" || e.PONumber != "PO-1" || e.SupplierID != "s.1" {
			t.Fatalf("waiting for %q: %+v", kind, e)
		}
		for i, l := range e.Lines {
			if l.SubjectLineID != want.lines[i] {
				t.Fatalf("waiting for %q: line %d is %s, want %s", kind, i, l.SubjectLineID, want.lines[i])
			}
		}
	}
	if e := waiting(Work{At: w.At, Lines: w.Lines[2:3], Dates: w.Dates[2:3]}, standing{}, ""); e != nil {
		t.Fatalf("a line that buys nothing waits: %+v", e)
	}
}

// The closed contract of the list, and a process without PUR's list.
func TestSubjectListQueryIsClosed(t *testing.T) {
	for _, q := range []api.SubjectListQuery{{Waiting: "shipment"}, {SupplierID: "a b"}, {OrderID: "a b"}, {After: "x"}, {Limit: -1}, {Limit: 201}} {
		if q.Validate() == nil {
			t.Errorf("accepted %+v", q)
		}
	}
	if err := (api.SubjectListQuery{Waiting: api.WaitingRelease, SupplierID: "s.1", OrderID: "o.1", Limit: 200}).Validate(); err != nil {
		t.Error(err)
	}
}
