//go:build integration

package bootstrap_test

import (
	"slices"
	"testing"
	"time"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// number.issue for a document type (S7-12; the owner's decision of 2026-12-02): a document type has
// one numbering rule in a company, a request that names no sequence is numbered by it, and nothing
// stands in for it.

// A request that names the document type alone is numbered by the type's rule in force — the
// sequence the catalogue of document types shows in force, with the number the catalogue shows as
// its next — and refused CONFIG_NOT_ACTIVE at /args/document_type while there is none. A business
// reference that has its number gets it back whatever happened to the rule since. A second rule of
// a type is not published: BUSINESS_KEY_CONFLICT at the document type, naming the rule that stands,
// which is what the preview of the draft and the catalogue's row state beforehand; the rule is
// changed by a new revision of its own configuration, or replaced once it is retired. A company
// that has two in force from rows that predate this is refused BUSINESS_KEY_CONFLICT naming both
// until one is retired. A request that names both is numbered by the sequence, which must be of the
// type. A refusal takes nothing.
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
	// No rule in force.
	const noRule = "This company has no numbering rule in force for 索赔 (document type claim); publish one in 设置 › 单据编号"
	_, err := issue(polapi.DocumentTypeClaim, "claim.1", nil)
	if ids, _ := inForce(); code(err) != polapi.CodeConfigNotActive || path(err) != "/args/document_type" || len(ids) != 0 || reason(err) != noRule {
		t.Fatalf("no rule in force (the catalogue: %v): %v (%s)", ids, err, reason(err))
	}
	// The rule in force: it numbers, and it is the one the catalogue states, with the number it states.
	a := w.numberSequence(editor, reviewer, "claim.a", templateSequence(polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:5}", polapi.ResetAnnual, "UTC"))
	quotes := w.numberSequence(editor, reviewer, "quote.seq", templateSequence(polapi.DocumentTypeQuote, "QT-{yyyy}-{seq:5}", polapi.ResetAnnual, "UTC"))
	w.at(at)
	ids, next := inForce()
	first, err := issue(polapi.DocumentTypeClaim, "claim.1", nil)
	if err != nil || first != "CLM-2026-00001" || !slices.Equal(ids, []string{"claim.a"}) || next != first {
		t.Fatalf("the rule in force (the catalogue: %v, next %s): %s, %v", ids, next, first, err)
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

	// A second rule of the type is not published while the first stands. The preview of the draft
	// and the catalogue's row say so before anybody is asked to publish, with the rule that stands.
	second := templateSequence(polapi.DocumentTypeClaim, "CL-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "UTC")
	_, err = w.saveConfig(editor, polapi.KindNumberSequence, "claim.b", 0, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &second})
	w.must(err)
	b := polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "claim.b", Revision: 1}
	const taken = "Document type claim has one numbering rule; change it by a new revision of it, or retire it first: it is numbered by claim.a revision 1"
	stated := w.preview(editor, b)
	_, err = w.publish(reviewer, b.Kind, b.ConfigID, 1, 1)
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/data/document_type" || reason(err) != taken ||
		!sameRefusal(stated.PublicationRefusal, err) || stated.RuleOfType == nil || *stated.RuleOfType != a || stated.CollidesWith != nil {
		t.Fatalf("a second rule of the type: the publication answers %v (%s), the preview %+v with rule %+v", err, reason(err), stated.PublicationRefusal,
			stated.RuleOfType)
	}
	s, err := w.c.POL.DocumentTypeScheme(editor)
	w.must(err)
	for _, d := range s.DocumentTypes {
		for _, q := range d.Sequences {
			if q.ConfigID == "claim.b" && (q.Draft == nil || q.Draft.RuleOfType == nil || *q.Draft.RuleOfType != a || q.Draft.PublicationRefusal == nil ||
				*q.Draft.PublicationRefusal != *stated.PublicationRefusal) {
				t.Fatalf("the catalogue's row of the draft: %+v", q.Draft)
			}
		}
	}
	if ids, _ := inForce(); !slices.Equal(ids, []string{"claim.a"}) {
		t.Fatalf("after the refused publication the catalogue states %v in force", ids)
	}
	// The rule itself is changed by a new revision of its own configuration.
	w.at(longAgo)
	wider := templateSequence(polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:6}", polapi.ResetAnnual, "UTC")
	saved, err := w.saveConfig(editor, polapi.KindNumberSequence, "claim.a", 2, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &wider})
	w.must(err)
	_, err = w.publish(reviewer, polapi.KindNumberSequence, "claim.a", saved.RowVersion, 2)
	w.must(err)
	w.at(at)
	if n, err := issue(polapi.DocumentTypeClaim, "claim.3", nil); err != nil || n != "CLM-2026-000003" {
		t.Fatalf("after the rule's new revision: %s, %v", n, err)
	}

	// A company from before the invariant: a second rule of the type in force, as its rows have it.
	w.publishedBeforeTheRule("claim.old", `{"document_type":"claim","prefix":"CO-","width":4,"reset":"annual","time_zone":"UTC"}`)
	_, err = issue(polapi.DocumentTypeClaim, "claim.4", nil)
	if ids, _ := inForce(); code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/document_type" || !slices.Equal(ids, []string{"claim.a", "claim.old"}) ||
		reason(err) != "This company has 2 numbering rules in force for 索赔 (document type claim); retire all but one in 设置 › 单据编号: claim.a revision 2, claim.old revision 1" {
		t.Fatalf("two rules in force (the catalogue: %v): %v (%s)", ids, err, reason(err))
	}
	// A reference that has its number is answered while the company is ambiguous, also when the
	// request states the other sequence with the type; a request that names a sequence alone and
	// not the one that numbered the reference is the conflict it always was.
	legacy := polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "claim.old", Revision: 1}
	if again, err := issue(polapi.DocumentTypeClaim, "claim.1", nil); err != nil || again != first {
		t.Fatalf("a numbered reference while two rules are in force: %s, %v", again, err)
	}
	if again, err := issue(polapi.DocumentTypeClaim, "claim.1", &legacy); err != nil || again != first {
		t.Fatalf("a numbered reference, the type stated with another sequence: %s, %v", again, err)
	}
	if _, err = w.issue(editor, legacy, "claim.1"); code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/business_ref" ||
		reason(err) != "The reference has number "+first+" from sequence claim.a; a number is not issued for it from another sequence" {
		t.Fatalf("a numbered reference from another sequence alone: %v (%s)", err, reason(err))
	}
	if !slices.Equal(w.counters(), []string{"claim 2026 3"}) {
		t.Fatalf("the refusals took something: %v", w.counters())
	}
	// One of the two retired: the other is the rule and numbers in its format, the number the
	// catalogue states; and the references the retired rule numbered keep their numbers.
	w.at(at.Add(-time.Hour))
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: a.Kind, ConfigID: a.ConfigID, ExpectedVersion: 4, Reason: "改用旧规则"})
	w.must(err)
	w.at(at)
	ids, next = inForce()
	fourth, err := issue(polapi.DocumentTypeClaim, "claim.4", nil)
	if err != nil || fourth != "CO-2026-0004" || !slices.Equal(ids, []string{"claim.old"}) || next != fourth {
		t.Fatalf("after one was retired (the catalogue: %v, next %s): %s, %v", ids, next, fourth, err)
	}
	if again, err := issue(polapi.DocumentTypeClaim, "claim.1", nil); err != nil || again != first {
		t.Fatalf("the reference of a retired rule: %s, %v", again, err)
	}
	// The draft still waits: another configuration is the type's rule. Once that is retired too,
	// there is no rule — nothing is issued from the draft, the retired rules or the standard — and
	// the draft is published and numbers.
	if _, err = w.publish(reviewer, b.Kind, b.ConfigID, 1, 1); code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/data/document_type" {
		t.Fatalf("the second rule while the legacy one stands: %v", err)
	}
	w.at(at.Add(-30 * time.Minute))
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: legacy.Kind, ConfigID: legacy.ConfigID, ExpectedVersion: 2, Reason: "停用"})
	w.must(err)
	w.at(at)
	if _, err = issue(polapi.DocumentTypeClaim, "claim.5", nil); code(err) != polapi.CodeConfigNotActive || reason(err) != noRule {
		t.Fatalf("no rule in force after both were retired: %v (%s)", err, reason(err))
	}
	w.at(longAgo)
	_, err = w.publish(reviewer, b.Kind, b.ConfigID, 1, 1)
	w.must(err)
	w.at(at)
	if n, err := issue(polapi.DocumentTypeClaim, "claim.5", nil); err != nil || n != "CL-202612-0001" {
		t.Fatalf("the rule published after the others were retired: %s, %v", n, err)
	}
	// Without number.issue nothing is said of the company's rules.
	plain := w.actor("human.plain", without(allPermissions, "number.issue")...)
	if _, err = w.c.POL.IssueNumber(plain, polapi.IssueNumber{IdempotencyKey: w.key(), DocumentType: polapi.DocumentTypeShipment, BusinessRef: "s.1"}); code(err) != kernel.CodePermissionDenied {
		t.Fatalf("an issue without number.issue: %v", err)
	}
}

// The catalogue states, for a sequence with a draft, what the publication of that draft would
// answer — the verdict the preview of the draft states, from the same function — so the page that
// lists drafts asks no preview per draft: nothing for a draft that can be published, the refusal
// of one whose validity has not begun, the refusal and the other revision of one whose format
// collides, the refusal and the standing rule of one whose document type has its rule. A sequence
// without a draft has no verdict. And a revision that issues nothing more states no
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
	second := draft("quote.second", polapi.DocumentTypeQuote, "QX-{yyyy}-{seq:6}", win.from) // quotes have their rule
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
	if len(verdicts) != 4 {
		t.Fatalf("the drafts of the catalogue: %v", verdicts)
	}
	same := func(a, b *polapi.ConfigRef) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	for _, c := range []struct {
		ref            polapi.ConfigRef
		code, path     string
		rule, collides bool
	}{{fine, "", "", false, false}, {later, polapi.CodeConfigExpired, "/args/revision", false, false},
		{colliding, polapi.CodeBusinessKeyConflict, "/args/data/template", false, true},
		{second, polapi.CodeBusinessKeyConflict, "/args/data/document_type", true, false}} {
		got, p := verdicts[c.ref.ConfigID], w.preview(editor, c.ref)
		if got == nil || got.Revision != c.ref.Revision {
			t.Fatalf("%s: the catalogue states %+v", c.ref.ConfigID, got)
		}
		if (got.PublicationRefusal == nil) != (c.code == "") || (c.code != "" && (got.PublicationRefusal.Code != c.code || got.PublicationRefusal.Path != c.path)) ||
			(got.CollidesWith != nil) != c.collides || (c.collides && *got.CollidesWith != published) ||
			(got.RuleOfType != nil) != c.rule || (c.rule && *got.RuleOfType != published) {
			t.Errorf("%s: the catalogue states %+v, rule %+v, collision %+v", c.ref.ConfigID, got.PublicationRefusal, got.RuleOfType, got.CollidesWith)
		}
		// The catalogue's verdict is the preview's, member for member.
		if (got.PublicationRefusal == nil) != (p.PublicationRefusal == nil) || (got.PublicationRefusal != nil && *got.PublicationRefusal != *p.PublicationRefusal) ||
			!same(got.CollidesWith, p.CollidesWith) || !same(got.RuleOfType, p.RuleOfType) {
			t.Errorf("%s: the catalogue states %+v, %+v and %+v, the preview %+v, %+v and %+v", c.ref.ConfigID, got.PublicationRefusal, got.RuleOfType,
				got.CollidesWith, p.PublicationRefusal, p.RuleOfType, p.CollidesWith)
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

// What number.issue tells a request that named no sequence when the type's rule cannot issue
// (the reviewer's defect 6), and what its receipt and its check say (defects 3 and 5). Every
// refusal is at /args/document_type, the member such a request has, with what a person does: a
// rule that is published but whose validity is over is named with that validity; a rule that has
// issued its last number is named with the period, and the way out. The receipt states the
// sequence revision that issued the number — for a number the reference already had, the one that
// issued it then — and the check says beforehand, issuing nothing, what the issue then answers.
func TestWhatAnIssueByTypeAnswersWhenTheRuleCannotIssue(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	at := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	kind := polapi.KindNumberSequence
	issue := func(ref string) (polapi.NumberReceipt, error) {
		return w.c.POL.IssueNumber(editor, polapi.IssueNumber{IdempotencyKey: w.key(), DocumentType: polapi.DocumentTypeClaim, BusinessRef: ref})
	}
	check := func(ref string) polapi.NumberIssueCheck {
		t.Helper()
		c, err := w.c.POL.CheckNumberIssue(editor, polapi.DocumentTypeClaim, ref)
		w.must(err)
		return c
	}
	// The check and the issue answer alike: the same refusal, or the number the check announced
	// from the sequence it named.
	both := func(ref string) (polapi.NumberIssueCheck, polapi.NumberReceipt, error) {
		t.Helper()
		c := check(ref)
		r, err := issue(ref)
		switch {
		case err != nil:
			if !sameRefusal(c.Refusal, err) || c.Next != "" || c.Number != "" {
				t.Fatalf("%s: the check says %+v (next %q), the issue %v (%s)", ref, c.Refusal, c.Next, err, reason(err))
			}
		case c.Refusal != nil || c.Sequence == nil || *c.Sequence != r.Sequence || (c.Next != r.ObjectID && c.Number != r.ObjectID):
			t.Fatalf("%s: the check says %+v, the issue %+v", ref, c, r)
		}
		return c, r, err
	}
	// A rule that is published and no longer valid.
	w.at(longAgo)
	ended := templateSequence(polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:4}", polapi.ResetAnnual, "UTC")
	saved, err := w.saveConfig(editor, kind, "claim.a", 0, longAgo, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), polapi.ConfigData{NumberSequence: &ended})
	w.must(err)
	_, err = w.publish(reviewer, kind, "claim.a", saved.RowVersion, 1)
	w.must(err)
	w.at(at)
	_, _, err = both("claim.1")
	if code(err) != polapi.CodeConfigNotActive || path(err) != "/args/document_type" || reason(err) != "This company has no numbering rule in force for 索赔 (document type claim); "+
		"publish a revision valid now in 设置 › 单据编号: claim.a revision 1 is valid until 2026-06-01T00:00:00.000000Z" {
		t.Fatalf("a rule whose validity is over: %v (%s)", err, reason(err))
	}
	// Its new revision, valid now: the check announces the number and the revision, the issue gives them.
	w.at(longAgo)
	open := ended
	saved, err = w.saveConfig(editor, kind, "claim.a", 2, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &open})
	w.must(err)
	_, err = w.publish(reviewer, kind, "claim.a", saved.RowVersion, 2)
	w.must(err)
	w.at(at)
	rule := polapi.ConfigRef{Kind: kind, ConfigID: "claim.a", Revision: 2}
	announced, first, err := both("claim.1")
	if err != nil || first.ObjectID != "CLM-2026-0001" || first.Sequence != rule || announced.Next != first.ObjectID || announced.Number != "" {
		t.Fatalf("the rule in force: the check %+v, the issue %+v, %v", announced, first, err)
	}
	if again := check("claim.1"); again.Number != first.ObjectID || again.Next != "" || again.Sequence == nil || *again.Sequence != rule || again.Refusal != nil {
		t.Fatalf("the check of a numbered reference: %+v", again)
	}
	// The rule's last number: the counter of the year at its capacity.
	w.must(w.exec("company.A", `UPDATE brant_pol.number_counter SET last_value = 9999 WHERE document_type = 'claim'`))
	_, _, err = both("claim.2")
	if code(err) != polapi.CodeSequenceExhausted || path(err) != "/args/document_type" || reason(err) != "The numbering rule in force for 索赔 (document type claim) "+
		"has issued the last number of period 2026; widen it or change its reset in 设置 › 单据编号: claim.a revision 2" {
		t.Fatalf("an exhausted rule: %v (%s)", err, reason(err))
	}
	// A request that names the sequence is answered where it always was.
	if _, err = w.issue(editor, rule, "claim.2"); code(err) != polapi.CodeSequenceExhausted || path(err) != "/args/sequence" {
		t.Fatalf("an exhausted sequence, named: %v", err)
	}
	// The rule retired and another in its place: the numbered reference keeps its number, and the
	// receipt names the revision that issued it, not the rule of today.
	w.at(at.Add(-time.Hour))
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: kind, ConfigID: "claim.a", ExpectedVersion: 4, Reason: "改用新规则"})
	w.must(err)
	w.at(longAgo)
	today := w.configure(editor, reviewer, kind, "claim.b", 0, longAgo, time.Time{},
		polapi.ConfigData{NumberSequence: ptr(templateSequence(polapi.DocumentTypeClaim, "CL-{yyyy}{mm}-{seq:4}", polapi.ResetMonthly, "UTC"))}, true)
	w.at(at)
	_, kept, err := both("claim.1")
	if err != nil || kept.ObjectID != first.ObjectID || kept.Sequence != rule {
		t.Fatalf("the numbered reference after its rule was replaced: %+v, %v", kept, err)
	}
	named, err := w.c.POL.IssueNumber(editor, polapi.IssueNumber{IdempotencyKey: w.key(), Sequence: today, DocumentType: polapi.DocumentTypeClaim, BusinessRef: "claim.1"})
	if err != nil || named.ObjectID != first.ObjectID || named.Sequence != rule {
		t.Fatalf("the numbered reference, today's rule named: %+v, %v", named, err)
	}
	if _, next, err := both("claim.2"); err != nil || next.ObjectID != "CL-202612-0001" || next.Sequence != today {
		t.Fatalf("the next reference: %+v, %v", next, err)
	}
	// A check is a read of POL's (pol.read) and takes nothing.
	if !slices.Equal(w.counters(), []string{"claim 2026 9999", "claim 202612 1"}) || w.count("company.A", "brant_pol.issued_number") != 2 {
		t.Fatalf("the checks and the refusals took something: %v, %d numbers", w.counters(), w.count("company.A", "brant_pol.issued_number"))
	}
	blind := w.actor("human.blind", without(allPermissions, "pol.read")...)
	if _, err = w.c.POL.CheckNumberIssue(blind, polapi.DocumentTypeClaim, "claim.3"); code(err) != kernel.CodePermissionDenied {
		t.Fatalf("a check without pol.read: %v", err)
	}
	if _, err = w.c.POL.CheckNumberIssue(editor, "ticket", "claim.3"); code(err) != kernel.CodeSchemaInvalid || path(err) != "/args/document_type" {
		t.Fatalf("a check for a type POL does not number: %v", err)
	}
}
