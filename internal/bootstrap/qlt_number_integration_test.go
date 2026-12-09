//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The inspection report's formal number (S7-12 batch 3; POL document type inspection; Context Map
// R91): inspection.record has POL issue it in its preparation, before QLT's transaction, and the
// inspection is recorded with it.

func (x *qltWorld) inspectionNumber(id string) string {
	x.t.Helper()
	v, err := x.q.GetInspection(x.qc, id)
	x.must(err)
	return v.Number
}

// An inspection is recorded with its number, from the company's rule in force for inspection
// reports (the fixture's QC-<year>-NNNNN), for its ID as business reference; a re-inspection is a
// new inspection with a number of its own and the one it supersedes keeps its number. The read by ID,
// the subject's inspections and the event that announces the inspection show it; the catalogue
// says inspection.record takes it. A recording refused — in the future, above the subject's
// quantity, superseding an inspection the recorder does not see, another request under a taken ID —
// takes no number, and one answered from the stored inspection (the same command again, or the same
// request under another key) takes no second one.
func TestAnInspectionIsRecordedWithItsNumber(t *testing.T) {
	x := newQltWorld(t)
	x.subjects.put(commitmentLine("commitment.1", "120"))
	subject := subjectOf("commitment.1")
	_, err := x.inspect(x.qc, "insp.future", subject, "10", "10", func(c *qltapi.RecordInspection) {
		c.InspectedAt = kernel.FormatTimestamp(x.now.Add(time.Hour))
	})
	x.want(err, kernel.CodeInvalidKnownValue)
	_, err = x.inspect(x.qc, "insp.over", subject, "121", "121")
	x.want(err, "INSPECTION_QUANTITY_EXCEEDED")
	if n := x.issuedOf(polapi.DocumentTypeInspection); n != 0 {
		t.Fatalf("refused recordings took %d numbers", n)
	}
	cmd := x.inspection("insp.1", subject, "100", "90")
	first, err := x.q.RecordInspection(x.qc, cmd)
	x.must(err)
	again, err := x.q.RecordInspection(x.qc, cmd)
	x.must(err)
	cmd.IdempotencyKey = x.key()
	answered, err := x.q.RecordInspection(x.qc, cmd)
	x.must(err)
	_, err = x.inspect(x.qc, "insp.1", subject, "100", "80")
	x.want(err, "BUSINESS_KEY_CONFLICT")
	// Visibility first: a recorder who sees only their own records cannot supersede the inspector's.
	own := x.provision(bootstrap.Grant{Scope: x.scope("company.A"), Actor: actorRef("human", "qc.own"),
		Permissions: []string{qltapi.CommandRecordInspection, qltapi.PermissionRead, "evd.read", "number.issue"}, DataScope: authorizationScope("own")})
	_, err = x.inspect(own, "insp.hidden", subject, "100", "100", func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.1", "复检"
	})
	x.want(err, kernel.CodeReferenceInvalid)
	if first.Replayed || !again.Replayed || !answered.Replayed || x.inspectionNumber("insp.1") != numberOf("QC-", 1) ||
		x.issuedOf(polapi.DocumentTypeInspection) != 1 {
		t.Fatalf("insp.1: %+v %+v %+v, %q, %d numbers", first, again, answered, x.inspectionNumber("insp.1"), x.issuedOf(polapi.DocumentTypeInspection))
	}
	_, err = x.inspect(x.qc, "insp.2", subject, "100", "100", func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.1", "返工后复检"
	})
	x.must(err)
	old, err := x.q.GetInspection(x.qc, "insp.1")
	x.must(err)
	if old.Status != qltapi.StatusSuperseded || old.Number != numberOf("QC-", 1) || x.inspectionNumber("insp.2") != numberOf("QC-", 2) {
		t.Fatalf("the re-inspection: %s %q, %q", old.Status, old.Number, x.inspectionNumber("insp.2"))
	}
	s, err := x.q.GetSubject(x.qc, subject)
	x.must(err)
	var listed []string
	for _, i := range s.Inspections {
		listed = append(listed, i.InspectionID+"="+i.Number)
	}
	if !slices.Equal(listed, []string{"insp.1=" + numberOf("QC-", 1), "insp.2=" + numberOf("QC-", 2)}) {
		t.Fatalf("the subject's inspections: %v", listed)
	}
	// Who does not see an inspection sees neither its ID nor its number among the subject's.
	s, err = x.q.GetSubject(own, subject)
	x.must(err)
	for _, i := range s.Inspections {
		if i.InspectionID != "" || i.Number != "" {
			t.Fatalf("an inspection the reader does not see: %+v", i)
		}
	}
	if e := x.eventOf(qltapi.Source, qltapi.EventInspectionRecorded, "inspection_id", "insp.2"); e == nil || e["number"] != numberOf("QC-", 2) {
		t.Fatalf("the event: %v", e)
	}
	if got := x.numbersFor(x.qc, polapi.DocumentTypeInspection, "insp.1"); !slices.Equal(got, []string{numberOf("QC-", 1)}) {
		t.Fatalf("POL's record: %v", got)
	}
	if by := x.numberedBy(x.qc, polapi.DocumentTypeInspection); !slices.Equal(by, []string{qltapi.CommandRecordInspection}) {
		t.Fatalf("the catalogue: %v", by)
	}
}

// The same recording after a transaction that did not commit is recorded with the number POL issued
// the first time (the real preparation: the derived key, no rule named); two recordings of one new
// inspection at once, under two keys, record it once — the second is answered from it — with one
// number.
//
// The race is made certain (S7-12 batch 4 review round): insp.1's row, which both copies lock with the
// subject's inspections, is held; the first copy is sent and waits for it, then the second, which has
// looked for its inspection ID before the lock (not there yet) and waits behind the first. Released,
// the first records insp.race; the second then reads the subject's inspections with insp.race among
// them (50 + 50 + 50 of 120). It is answered from insp.race because QLT looks for its inspection ID
// again after the subject's lock (f4a90fc); before that it was refused INSPECTION_QUANTITY_EXCEEDED
// (run with the re-read taken out: section "Review round" of the S7-12 batch 4 report).
func TestAnInspectionsNumberAcrossARollbackAndARace(t *testing.T) {
	x := newQltWorld(t)
	x.subjects.put(commitmentLine("commitment.1", "120"))
	cmd := x.inspection("insp.1", subjectOf("commitment.1"), "50", "50")
	drop := failInsertIn(x.world, "brant_qlt.action_result")
	_, err := x.q.RecordInspection(x.qc, cmd)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the recording whose transaction fails: %v", err)
	}
	if _, err = x.q.GetInspection(x.qc, "insp.1"); code(err) != kernel.CodeNotFound || x.issuedOf(polapi.DocumentTypeInspection) != 1 {
		t.Fatalf("after the rollback: %v, %d numbers", err, x.issuedOf(polapi.DocumentTypeInspection))
	}
	drop()
	r, err := x.q.RecordInspection(x.qc, cmd)
	x.must(err)
	if r.Replayed || x.inspectionNumber("insp.1") != numberOf("QC-", 1) || x.issuedOf(polapi.DocumentTypeInspection) != 1 {
		t.Fatalf("the retry: %q (replayed %v)", x.inspectionNumber("insp.1"), r.Replayed)
	}
	race := x.inspection("insp.race", subjectOf("commitment.1"), "50", "50")
	release := holdRow(t, x.world, "brant_qlt.inspection", "inspection_id = 'insp.1'")
	until := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				release()
				t.Fatalf("%d sessions waiting, want %d", waiters(t), n)
			}
		}
	}
	type answer struct {
		r   qltapi.InspectionReceipt
		err error
	}
	first, second := make(chan answer, 1), make(chan answer, 1)
	send := func(to chan answer) {
		c := race
		c.IdempotencyKey = x.key()
		r, err := x.q.RecordInspection(x.qc, c)
		to <- answer{r, err}
	}
	go send(first)
	until(1)
	go send(second)
	until(2)
	release()
	a, b := <-first, <-second
	x.must(a.err)
	x.must(b.err)
	if a.r.Replayed || !b.r.Replayed || b.r.ObjectID != "insp.race" || x.inspectionNumber("insp.race") != numberOf("QC-", 2) ||
		x.issuedOf(polapi.DocumentTypeInspection) != 2 {
		t.Fatalf("one inspection recorded at once twice: %+v %+v, %q, %d numbers", a.r, b.r, x.inspectionNumber("insp.race"),
			x.issuedOf(polapi.DocumentTypeInspection))
	}
}

// Without the company's rule, or by an actor without number.issue, an inspection is not recorded:
// POL's refusal at /args/inspection_id, nothing recorded, nothing taken.
func TestAnInspectionWithoutARuleIsRefused(t *testing.T) {
	x := newQltWorld(t)
	x.subjects.put(commitmentLine("commitment.1", "120"))
	refusedByTheRule(t, x.world, ruleRefusals{docType: polapi.DocumentTypeInspection, fixture: "inspection.seq", path: "/args/inspection_id",
		actor: x.qc, bare: withoutNumberIssue(x.world, "qc.bare", qltapi.CommandRecordInspection, qltapi.PermissionRead),
		run: func(ctx context.Context) error {
			_, err := x.inspect(ctx, "insp.1", subjectOf("commitment.1"), "10", "10")
			return err
		},
		written: func() bool {
			_, err := x.q.GetInspection(x.qc, "insp.1")
			return code(err) != kernel.CodeNotFound
		}})
}

// An inspection recorded before inspection reports were numbered has none and keeps none: it is
// disposed as before, and a re-inspection that supersedes it takes a number of its own while the old
// one stays without.
func TestAnInspectionFromBeforeInspectionsWereNumbered(t *testing.T) {
	x := newQltWorld(t)
	x.subjects.put(commitmentLine("commitment.1", "120"))
	_, err := x.inspect(x.qc, "insp.old", subjectOf("commitment.1"), "100", "90", internal)
	x.must(err)
	unnumbered(x.world, "brant_qlt.inspection", "inspection_id", "insp.old")
	if n := x.inspectionNumber("insp.old"); n != "" {
		t.Fatalf("the inspection from before: %q", n)
	}
	v, err := x.q.GetInspection(x.qc, "insp.old")
	x.must(err)
	_, err = x.q.DecideDisposition(x.qc, qltapi.DecideDisposition{IdempotencyKey: x.key(), InspectionID: "insp.old", ExpectedVersion: v.RowVersion,
		Items: []qltapi.DispositionItem{{Action: qltapi.DispositionRework, Quantity: "10"}}, Reason: "返工"})
	x.must(err)
	_, err = x.inspect(x.qc, "insp.again", subjectOf("commitment.1"), "100", "100", internal, func(c *qltapi.RecordInspection) {
		c.SupersedesInspectionID, c.Reason = "insp.old", "返工后复检"
	})
	x.must(err)
	old, err := x.q.GetInspection(x.qc, "insp.old")
	x.must(err)
	if old.Number != "" || old.Status != qltapi.StatusSuperseded || x.inspectionNumber("insp.again") != numberOf("QC-", 2) {
		t.Fatalf("after the release: the old %q (%s), the re-inspection %q", old.Number, old.Status, x.inspectionNumber("insp.again"))
	}
}

// A recording sent behind a re-inspection that will make room for it: the subject (100) is covered
// by insp.1 (100); insp.2 supersedes it with 60, and insp.3 records 40 more. insp.3 prepares while
// insp.1 still counts — its judgement refuses (INSPECTION_QUANTITY_EXCEEDED), so no number is taken —
// and its transaction, which waited for the subject's inspections behind insp.2, finds the room. It is
// then prepared again, takes the next number and is recorded; it is never an internal error. The
// order of the two commits is made certain: a session holds insp.1's row, which both recordings lock
// with the subject's inspections; insp.2 queues on it first, then insp.3.
func TestARecordingPreparedBeforeTheReinspectionThatMakesRoom(t *testing.T) {
	x := newQltWorld(t)
	x.subjects.put(commitmentLine("commitment.1", "100"))
	subject := subjectOf("commitment.1")
	_, err := x.inspect(x.qc, "insp.1", subject, "100", "100", internal)
	x.must(err)
	release := holdRow(t, x.world, "brant_qlt.inspection", "inspection_id = 'insp.1'")
	until := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				release()
				t.Fatalf("%d sessions waiting, want %d", waiters(t), n)
			}
		}
	}
	superseded, recorded := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := x.inspect(x.qc, "insp.2", subject, "60", "60", internal, func(c *qltapi.RecordInspection) {
			c.SupersedesInspectionID, c.Reason = "insp.1", "复检：其余 40 件另行检验"
		})
		superseded <- err
	}()
	until(1)
	go func() { _, err := x.inspect(x.qc, "insp.3", subject, "40", "40", internal); recorded <- err }()
	until(2)
	if n := x.issuedOf(polapi.DocumentTypeInspection); n != 2 {
		release()
		t.Fatalf("while both wait: %d inspection numbers, want insp.1's and insp.2's", n)
	}
	release()
	x.must(<-superseded)
	x.must(<-recorded)
	if x.inspectionNumber("insp.2") != numberOf("QC-", 2) || x.inspectionNumber("insp.3") != numberOf("QC-", 3) ||
		x.issuedOf(polapi.DocumentTypeInspection) != 3 {
		t.Fatalf("insp.2 %q, insp.3 %q, %d numbers", x.inspectionNumber("insp.2"), x.inspectionNumber("insp.3"),
			x.issuedOf(polapi.DocumentTypeInspection))
	}
}
