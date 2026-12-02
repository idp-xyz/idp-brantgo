//go:build integration

package bootstrap_test

import (
	"slices"
	"testing"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// number.issue for a document type (S7-12): a request that names no sequence is numbered by the
// company's one sequence in force for the type, the sequence the catalogue of document types
// states as in force.

// A request that names the document type alone: refused while no sequence is in force for the type
// (CONFIG_NOT_ACTIVE) or several are (BUSINESS_KEY_CONFLICT), at /args/document_type, with what to
// do; numbered by the one in force otherwise — which is the sequence the catalogue shows in force,
// and the number the catalogue shows as its next. A business reference that has its number gets it
// back whatever is in force now. A request that names both is numbered by the sequence, which must
// be of the type. A refusal takes nothing.
func TestNumberIssueForADocumentType(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	issue := func(documentType, ref string, seq *polapi.ConfigRef) (string, error) {
		cmd := polapi.IssueNumber{IdempotencyKey: w.key(), DocumentType: documentType, BusinessRef: ref}
		if seq != nil {
			cmd.Sequence = *seq
		}
		r, err := w.c.POL.IssueNumber(editor, cmd)
		return r.ObjectID, err
	}
	inForce := func() (ids []string, next string) {
		t.Helper()
		s, err := w.c.POL.DocumentTypeScheme(editor)
		w.must(err)
		for _, d := range s.DocumentTypes {
			if d.Code != polapi.DocumentTypeClaim {
				continue
			}
			for _, q := range d.Sequences {
				if q.InForce {
					ids = append(ids, q.ConfigID)
					if q.Current != nil && q.Current.Next != nil {
						next = q.Current.Next.Number
					}
				}
			}
		}
		return ids, next
	}
	w.at(at)
	// None in force.
	_, err := issue(polapi.DocumentTypeClaim, "claim.1", nil)
	if ids, _ := inForce(); code(err) != polapi.CodeConfigNotActive || path(err) != "/args/document_type" || len(ids) != 0 ||
		reason(err) != "No number sequence is in force for document type claim; publish one, or name the sequence to use" {
		t.Fatalf("no sequence in force (the catalogue: %v): %v (%s)", ids, err, reason(err))
	}
	// One in force: it numbers, and it is the one the catalogue states, with the number it states.
	a := w.numberSequence(editor, reviewer, "claim.a", templateSequence(polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:5}", polapi.ResetAnnual, "UTC"))
	quotes := w.numberSequence(editor, reviewer, "quote.seq", templateSequence(polapi.DocumentTypeQuote, "QT-{yyyy}-{seq:5}", polapi.ResetAnnual, "UTC"))
	w.at(at)
	ids, next := inForce()
	first, err := issue(polapi.DocumentTypeClaim, "claim.1", nil)
	if err != nil || first != "CLM-2026-00001" || !slices.Equal(ids, []string{"claim.a"}) || next != first {
		t.Fatalf("one sequence in force (the catalogue: %v, next %s): %s, %v", ids, next, first, err)
	}
	if issued := w.issuedFor(editor, polapi.DocumentTypeClaim, "claim.1"); len(issued) != 1 || issued[0].Sequence != a {
		t.Fatalf("POL's record: %+v", issued)
	}
	// The reference again, under another key: its number, and nothing taken.
	if again, err := issue(polapi.DocumentTypeClaim, "claim.1", nil); err != nil || again != first || !slices.Equal(w.counters(), []string{"claim 2026 1"}) {
		t.Fatalf("the reference again: %s, %v; counters %v", again, err, w.counters())
	}
	// Both named: the sequence numbers, and must be of the type.
	if n, err := issue(polapi.DocumentTypeClaim, "claim.2", &a); err != nil || n != "CLM-2026-00002" {
		t.Fatalf("the type and its sequence: %s, %v", n, err)
	}
	if _, err = issue(polapi.DocumentTypeClaim, "claim.3", &quotes); code(err) != kernel.CodeReferenceInvalid || path(err) != "/args/sequence" ||
		reason(err) != "The sequence numbers document type quote, not claim" {
		t.Fatalf("the type and a sequence of another: %v (%s)", err, reason(err))
	}
	// Two in force.
	b := w.numberSequence(editor, reviewer, "claim.b", templateSequence(polapi.DocumentTypeClaim, "CL-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "UTC"))
	w.at(at)
	_, err = issue(polapi.DocumentTypeClaim, "claim.3", nil)
	if ids, _ := inForce(); code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/document_type" || !slices.Equal(ids, []string{"claim.a", "claim.b"}) ||
		reason(err) != "2 number sequences are in force for document type claim (claim.a revision 1, claim.b revision 1); name the sequence to use, or retire the others" {
		t.Fatalf("two sequences in force (the catalogue: %v): %v (%s)", ids, err, reason(err))
	}
	// A reference that has its number is answered whatever is in force; naming another sequence than
	// the one that numbered it is the conflict it always was.
	if again, err := issue(polapi.DocumentTypeClaim, "claim.1", nil); err != nil || again != first {
		t.Fatalf("a numbered reference while two sequences are in force: %s, %v", again, err)
	}
	if _, err = issue(polapi.DocumentTypeClaim, "claim.1", &b); code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/business_ref" {
		t.Fatalf("a numbered reference from another sequence: %v", err)
	}
	if !slices.Equal(w.counters(), []string{"claim 2026 2"}) {
		t.Fatalf("the refusals took something: %v", w.counters())
	}
	// One of the two retired: the other numbers, in its format, the number the catalogue states.
	w.at(at.Add(-time.Hour))
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: a.Kind, ConfigID: a.ConfigID, ExpectedVersion: 2, Reason: "改用按月编号"})
	w.must(err)
	w.at(at)
	ids, next = inForce()
	third, err := issue(polapi.DocumentTypeClaim, "claim.3", nil)
	if err != nil || third != "CL-202612-0001" || !slices.Equal(ids, []string{"claim.b"}) || next != third {
		t.Fatalf("after one was retired (the catalogue: %v, next %s): %s, %v", ids, next, third, err)
	}
	// The reference the retired sequence numbered keeps its number.
	if again, err := issue(polapi.DocumentTypeClaim, "claim.1", nil); err != nil || again != first {
		t.Fatalf("the reference of a retired sequence: %s, %v", again, err)
	}
	// Without number.issue nothing is said of the company's sequences.
	plain := w.actor("human.plain", without(allPermissions, "number.issue")...)
	if _, err = w.c.POL.IssueNumber(plain, polapi.IssueNumber{IdempotencyKey: w.key(), DocumentType: polapi.DocumentTypeShipment, BusinessRef: "s.1"}); code(err) != kernel.CodePermissionDenied {
		t.Fatalf("an issue without number.issue: %v", err)
	}
}

// The catalogue states, for a sequence with a draft, what the publication of that draft would
// answer — the verdict the preview of the draft states, from the same function — so the page that
// lists drafts asks no preview per draft: nothing for a draft that can be published, the refusal
// of one whose validity has not begun, the refusal and the rule of one whose format collides. A
// sequence without a draft has no verdict. And a revision that issues nothing more states no
// counter value and no instant of its numbers.
func TestTheCatalogueStatesADraftsPublicationVerdict(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	win := newWindow()
	w.currency(editor, reviewer, "CNY", win)
	w.company(editor, reviewer, win)
	draft := func(id, documentType, template string, from time.Time) polapi.ConfigRef {
		t.Helper()
		n := templateSequence(documentType, template, polapi.ResetAnnual, "Asia/Shanghai")
		_, err := w.saveConfig(editor, polapi.KindNumberSequence, id, 0, from, time.Time{}, polapi.ConfigData{NumberSequence: &n})
		w.must(err)
		return polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: id, Revision: 1}
	}
	published := w.configure(editor, reviewer, polapi.KindNumberSequence, "number.quote", 0, win.from, time.Time{},
		polapi.ConfigData{NumberSequence: ptr(templateSequence(polapi.DocumentTypeQuote, "QT-{yyyy}-{seq:6}", polapi.ResetAnnual, "Asia/Shanghai"))}, true)
	fine := draft("number.claim", polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:5}", win.from)
	later := draft("number.shipment", polapi.DocumentTypeShipment, "SH-{yyyy}-{seq:5}", time.Now().AddDate(1, 0, 0).UTC().Truncate(time.Second))
	colliding := draft("number.proforma_invoice", polapi.DocumentTypeProformaInvoice, "QT-{yyyy}-{seq36:6}", win.from)
	s, err := w.c.POL.DocumentTypeScheme(editor)
	w.must(err)
	verdicts := map[string]*polapi.DraftPublication{}
	for _, d := range s.DocumentTypes {
		for _, q := range d.Sequences {
			if q.Draft != nil || q.WorkingRevision != 0 {
				verdicts[q.ConfigID] = q.Draft
			}
			if q.ConfigID == published.ConfigID && (q.Draft != nil || q.WorkingRevision != 0) {
				t.Fatalf("a sequence without a draft: %+v", q)
			}
		}
	}
	if len(verdicts) != 3 {
		t.Fatalf("the drafts of the catalogue: %v", verdicts)
	}
	for _, c := range []struct {
		ref      polapi.ConfigRef
		code     string
		collides bool
	}{{fine, "", false}, {later, polapi.CodeConfigExpired, false}, {colliding, polapi.CodeBusinessKeyConflict, true}} {
		got, p := verdicts[c.ref.ConfigID], w.preview(editor, c.ref)
		if got == nil || got.Revision != c.ref.Revision {
			t.Fatalf("%s: the catalogue states %+v", c.ref.ConfigID, got)
		}
		if (got.PublicationRefusal == nil) != (c.code == "") || (c.code != "" && got.PublicationRefusal.Code != c.code) ||
			(got.CollidesWith != nil) != c.collides || (c.collides && *got.CollidesWith != published) {
			t.Errorf("%s: the catalogue states %+v, %+v", c.ref.ConfigID, got.PublicationRefusal, got.CollidesWith)
		}
		// The catalogue's verdict is the preview's, member for member.
		if (got.PublicationRefusal == nil) != (p.PublicationRefusal == nil) || (got.PublicationRefusal != nil && *got.PublicationRefusal != *p.PublicationRefusal) ||
			(got.CollidesWith == nil) != (p.CollidesWith == nil) || (got.CollidesWith != nil && *got.CollidesWith != *p.CollidesWith) {
			t.Errorf("%s: the catalogue states %+v and %+v, the preview %+v and %+v", c.ref.ConfigID, got.PublicationRefusal, got.CollidesWith,
				p.PublicationRefusal, p.CollidesWith)
		}
		// And what the publication answers.
		_, err := w.publish(reviewer, c.ref.Kind, c.ref.ConfigID, 1, c.ref.Revision)
		if !sameRefusal(got.PublicationRefusal, err) {
			t.Errorf("%s: the catalogue states %+v, the publication answers %v", c.ref.ConfigID, got.PublicationRefusal, err)
		}
	}
	// The draft that was fine is published now; retired, it issues nothing more, and its preview
	// states no numbers: no instant, no period, no counter value.
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: fine.Kind, ConfigID: fine.ConfigID, ExpectedVersion: 2, Reason: "停用"})
	w.must(err)
	ended := w.preview(editor, fine)
	if ended.Status != polapi.StatusRetired || !ended.NumbersAt.IsZero() || ended.NumbersAtLocal != "" || ended.Period != "" || ended.LastValue != nil ||
		ended.Next != nil || ended.NextPeriod != nil {
		t.Fatalf("the preview of a retired revision: %+v", ended)
	}
	// A revision in force states the instant of its numbers in the sequence's zone too.
	live := w.preview(editor, published)
	zone, _ := time.LoadLocation("Asia/Shanghai")
	if live.LastValue == nil || *live.LastValue != 0 || live.NumbersAtLocal != live.NumbersAt.In(zone).Format(time.RFC3339) || live.NumbersAtLocal == "" {
		t.Fatalf("the preview of a revision in force: %+v", live)
	}
}
