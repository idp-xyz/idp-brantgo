//go:build integration

package bootstrap_test

import (
	"context"
	"errors"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// betweenSteps is QLT's port to the subjects' owner with something happening while it is asked:
// then runs once, when a list asks about its subjects — after the list scanned its rows and before
// its audited read.
type betweenSteps struct {
	qlt.Subjects
	then  func()
	asked int   // how often it was asked
	down  error // when set, what every lookup answers: the owner cannot be asked
}

func (b *betweenSteps) ResolveSubjects(ctx context.Context, refs []qltapi.SubjectRef) (map[qltapi.SubjectRef]qlt.Subject, error) {
	b.asked++
	if b.down != nil {
		return nil, b.down
	}
	if then := b.then; then != nil {
		b.then = nil
		then()
	}
	return b.Subjects.ResolveSubjects(ctx, refs)
}

// An inspection that changes between the list's scan and its audited read (review of the list
// reads, 2026-12-16): it was judged at the row version it had, and a disposition adds sources to
// what it cites, so the list does not vouch for it — without a filter it is listed restricted in
// that answer and in full, disposed, in the next; under the filter it no longer matches it is not
// in the answer at all.
func TestAnInspectionThatChangesWhileItIsListedIsNotListedInFull(t *testing.T) {
	w := newFulWorld(t)
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	w.must(err)
	port := &betweenSteps{Subjects: w.subjects}
	m, err := qlt.New(db, qlt.Upstream{Subjects: port, Sources: w.c.EVD, Agencies: qlt.PTYAgencies(w.c.PTY), Consumption: qlt.FULReleaseConsumption(),
		Numbers: w.c.POL})
	w.must(err)
	record := func(id, commitment string) {
		t.Helper()
		ref := qltapi.SubjectRef{Kind: qltapi.SubjectCommitmentLine, ID: commitment, LineID: "L1"}
		w.subjects.put(qlt.Subject{Ref: ref, Revision: 1, Hash: hex64("commitment " + commitment), Status: "issued", SupplierID: "supplier.1",
			OrderID: w.order.ObjectID, OrderRevision: w.order.OrderRevision, OrderHash: w.order.OrderHash, OrderLineID: "L1", SkuID: w.line.Sku.SkuID,
			SpecRevision: w.line.Sku.SpecRevision, UnitID: w.line.UnitRef.ID, UnitRevision: w.line.UnitRef.Revision, Quantity: "120"})
		_, err := m.RecordInspection(w.qc, qltapi.RecordInspection{IdempotencyKey: w.key(), InspectionID: id, Subject: ref, InspectedQuantity: "10",
			ConformingQuantity: "8", NonconformingQuantity: "2", Sampling: qltapi.Sampling{Method: qltapi.SamplingFull},
			Standard: qltapi.StandardRef{SourceID: "standard"}, Inspector: qltapi.Inspector{Kind: qltapi.InspectorInternal}, ReportFileID: "report",
			InspectedAt: kernel.FormatTimestamp(time.Now().Add(-time.Hour))})
		w.must(err)
	}
	dispose := func(id string) func() {
		return func() {
			_, err := m.DecideDisposition(w.qc, qltapi.DecideDisposition{IdempotencyKey: w.key(), InspectionID: id, ExpectedVersion: 1,
				Items: []qltapi.DispositionItem{{Action: qltapi.DispositionRework, Quantity: "2"}}, Reason: "合成：返工"})
			w.must(err)
		}
	}
	record("insp.x", "commitment.x")
	port.then = dispose("insp.x")
	p, err := m.ListInspections(w.qc, qltapi.InspectionListQuery{})
	w.must(err)
	if len(p.Inspections) != 1 || p.Inspections[0].InspectionID != "insp.x" || !p.Inspections[0].Restricted || p.Inspections[0].Status != "" || port.then != nil {
		t.Fatalf("the inspection disposed of while it was listed: %+v", p)
	}
	p, err = m.ListInspections(w.qc, qltapi.InspectionListQuery{})
	w.must(err)
	if len(p.Inspections) != 1 || p.Inspections[0].Restricted || p.Inspections[0].Status != qltapi.StatusDisposed || *p.Inspections[0].RowVersion != 2 {
		t.Fatalf("the next read: %+v", p)
	}
	record("insp.y", "commitment.y")
	port.then = dispose("insp.y")
	p, err = m.ListInspections(w.qc, qltapi.InspectionListQuery{Status: qltapi.StatusRecorded})
	w.must(err)
	if len(p.Inspections) != 0 || p.Next != "" || port.then != nil {
		t.Fatalf("the recorded inspections, one disposed of while they were listed: %+v", p)
	}
	if p, err = m.ListInspections(w.qc, qltapi.InspectionListQuery{Status: qltapi.StatusDisposed}); err != nil || len(p.Inspections) != 2 || p.Inspections[0].Restricted {
		t.Fatalf("the disposed inspections afterwards: %+v %v", p, err)
	}

	// One refusal that decides for every row is not scanned for (second review, 2026-12-16): a reader
	// without evd.read reads nothing an inspection cites, so every inspection it sees is restricted.
	// Under a filter it is answered the empty last page at once, and the subjects' owner is not asked
	// about a single row; without a filter the inspections are listed restricted, the owner not asked
	// either.
	noEvd := w.provision(goodsGrant(w.world, "qc.noevd", "company", "", []string{qltapi.PermissionRead, "pur.read", "trd.read"}))
	port.asked = 0
	if p, err = m.ListInspections(noEvd, qltapi.InspectionListQuery{Status: qltapi.StatusDisposed, Limit: 1}); err != nil || len(p.Inspections) != 0 ||
		p.Next != "" || port.asked != 0 {
		t.Fatalf("a reader without evd.read, filtered: %+v %v, the subjects' owner asked %d times", p, err, port.asked)
	}
	if p, err = m.ListInspections(noEvd, qltapi.InspectionListQuery{}); err != nil || len(p.Inspections) != 2 || !p.Inspections[0].Restricted ||
		!p.Inspections[1].Restricted || port.asked != 0 {
		t.Fatalf("a reader without evd.read, unfiltered: %+v %v, the subjects' owner asked %d times", p, err, port.asked)
	}
	if p, err = m.ListInspections(w.qc, qltapi.InspectionListQuery{Status: qltapi.StatusDisposed, Limit: 1}); err != nil || len(p.Inspections) != 1 ||
		p.Next == "" || port.asked == 0 {
		t.Fatalf("the inspector, filtered: %+v %v, the subjects' owner asked %d times", p, err, port.asked)
	}

	// A failure to ask is not a refusal (third review round, 2026-12-16): while the subjects' owner
	// cannot be asked — an error that is not its answer — the lists fail, filtered or not: the
	// disposition worklist is not shown as finished, and the rows are not shown as restricted.
	port.down = errors.New("synthetic: the subjects' owner is down")
	for _, q := range []qltapi.InspectionListQuery{{}, {Status: qltapi.StatusDisposed}, {Nonconforming: true}} {
		if p, err = m.ListInspections(w.qc, q); !errors.Is(err, port.down) || len(p.Inspections) != 0 || p.Next != "" {
			t.Fatalf("%+v while the subjects' owner is down: %+v %v", q, p, err)
		}
	}
	if _, rejection := kernel.AsRejection(err); rejection {
		t.Fatalf("the failure is answered as a refusal: %v", err)
	}
	port.down = nil
	if p, err = m.ListInspections(w.qc, qltapi.InspectionListQuery{Status: qltapi.StatusDisposed}); err != nil || len(p.Inspections) != 2 {
		t.Fatalf("once the owner answers again: %+v %v", p, err)
	}
}
