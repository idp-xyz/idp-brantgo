//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Unit S7-11: the reads the workbench's 单据编号 page is built from. The workbench computes
// nothing of the business, so what a person sees of a rule before it is published is what the
// server says, and the server says it with the functions that decide when the number is really
// issued and the rule really published. The heart of these tests: the preview says X, and the next
// issue is X.

func (w *world) preview(ctx context.Context, seq polapi.ConfigRef) polapi.NumberPreview {
	w.t.Helper()
	p, err := w.c.POL.PreviewNumber(ctx, seq.ConfigID, seq.Revision)
	w.must(err)
	return p
}

// sameRefusal reports whether a read's refusal is the rejection err: both absent, or the same
// code, path and reason.
func sameRefusal(r *polapi.Refusal, err error) bool {
	if r == nil || err == nil {
		return r == nil && err == nil
	}
	return r.Code == code(err) && r.Path == path(err) && r.Reason == reason(err)
}

// sameNumber reports whether two announced numbers are the same: the number, its value, and the
// gap with the sequence revision it is left for.
func sameNumber(a, b *polapi.NextNumber) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Number == b.Number && a.Value == b.Value && a.SkippedValues == b.SkippedValues && (a.SkippedFor == nil) == (b.SkippedFor == nil) &&
		(a.SkippedFor == nil || *a.SkippedFor == *b.SkippedFor)
}

// sequenceLines states the sequences of a catalogue row: "id state active working last status".
func sequenceLines(of []polapi.SequenceState) []string {
	out := []string{}
	for _, q := range of {
		if q.InForce != (q.State == polapi.SequenceInForce) || (q.Current != nil) != q.InForce {
			out = append(out, q.ConfigID+" says in_force and current inconsistently")
		}
		out = append(out, fmt.Sprintf("%s %s %d %d %d %s v%d", q.ConfigID, q.State, q.ActiveRevision, q.WorkingRevision, q.LastRevision, q.LastStatus, q.RootVersion))
	}
	return out
}

func refusalText(r *polapi.Refusal) string {
	if r == nil {
		return "none"
	}
	return r.Code + " " + r.Path + " (" + r.Reason + ")"
}

// The preview of a revision in force says the number the next number.issue returns, issue after
// issue, for every shape of rule: a prefix and a width, a monthly template, base 36, a check digit,
// a sequence that never resets. It says the period's last number, and that is the last number
// issued; then it says SEQUENCE_EXHAUSTED, and that is what the issue answers. It says when the
// next period begins and its first number, and the issue at that instant is that number while the
// instant before still belongs to the old period. A preview issues nothing: no counter moves, no
// number is stored, no event is written.
func TestThePreviewSaysWhatTheNextIssueIs(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	day := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	utc := func(y int, m time.Month, d, h int) time.Time { return time.Date(y, m, d, h, 0, 0, 0, time.UTC) }
	checked := templateSequence(polapi.DocumentTypePackingList, "PL-{yyyy}{mm}{dd}-{seq:4}{check}", polapi.ResetDaily, "Europe/Berlin")
	checked.CheckAlgorithm = polapi.CheckLuhn
	for i, c := range []struct {
		n    polapi.NumberSequence
		want polapi.NumberPreview // of the first preview, before any number
	}{
		{polapi.NumberSequence{DocumentType: polapi.DocumentTypeQuote, Prefix: "QT-", Width: 5, Reset: polapi.ResetAnnual, TimeZone: "Asia/Shanghai"},
			polapi.NumberPreview{Template: "QT-{yyyy}-{seq:5}", Reset: polapi.ResetAnnual, Capacity: 99999, Period: "2026",
				Next: &polapi.NextNumber{Number: "QT-2026-00001", Value: 1}, LastNumber: "QT-2026-99999",
				NextPeriod: &polapi.NextPeriod{Period: "2027", BeginsAt: utc(2026, 12, 31, 16), BeginsAtLocal: "2027-01-01T00:00:00+08:00",
					First: &polapi.NextNumber{Number: "QT-2027-00001", Value: 1}}}},
		{templateSequence(polapi.DocumentTypeFundReceipt, "RV-{yyyy}{mm}-{seq:5}", polapi.ResetMonthly, "America/Los_Angeles"),
			polapi.NumberPreview{Template: "RV-{yyyy}{mm}-{seq:5}", Reset: polapi.ResetMonthly, Capacity: 99999, Period: "202612",
				Next: &polapi.NextNumber{Number: "RV-202612-00001", Value: 1}, LastNumber: "RV-202612-99999",
				NextPeriod: &polapi.NextPeriod{Period: "202701", BeginsAt: utc(2027, 1, 1, 8), BeginsAtLocal: "2027-01-01T00:00:00-08:00",
					First: &polapi.NextNumber{Number: "RV-202701-00001", Value: 1}}}},
		{templateSequence(polapi.DocumentTypeOrder, "SC{yy}Q{q}-{seq36:4}", polapi.ResetQuarterly, "UTC"),
			polapi.NumberPreview{Template: "SC{yy}Q{q}-{seq36:4}", Reset: polapi.ResetQuarterly, Capacity: 1679615, Period: "2026Q4",
				Next: &polapi.NextNumber{Number: "SC26Q4-0001", Value: 1}, LastNumber: "SC26Q4-ZZZZ",
				NextPeriod: &polapi.NextPeriod{Period: "2027Q1", BeginsAt: utc(2027, 1, 1, 0), BeginsAtLocal: "2027-01-01T00:00:00Z",
					First: &polapi.NextNumber{Number: "SC27Q1-0001", Value: 1}}}},
		// 2026-12-02 04:00 UTC is 05:00 in Berlin; the day ends at 23:00 UTC. The Luhn digits by hand,
		// doubling every second digit from the right: 202612020001 sums to 18, digit 2; 202612029999
		// to 52, digit 8; 202612030001 to 20, digit 0.
		{checked, polapi.NumberPreview{Template: "PL-{yyyy}{mm}{dd}-{seq:4}{check}", CheckAlgorithm: polapi.CheckLuhn, Reset: polapi.ResetDaily,
			Capacity: 9999, Period: "20261202", Next: &polapi.NextNumber{Number: "PL-20261202-00012", Value: 1}, LastNumber: "PL-20261202-99998",
			NextPeriod: &polapi.NextPeriod{Period: "20261203", BeginsAt: utc(2026, 12, 2, 23), BeginsAtLocal: "2026-12-03T00:00:00+01:00",
				First: &polapi.NextNumber{Number: "PL-20261203-00010", Value: 1}}}},
		{templateSequence(polapi.DocumentTypePurchaseOrder, "PO-{seq:4}", polapi.ResetNever, "Asia/Shanghai"),
			polapi.NumberPreview{Template: "PO-{seq:4}", Reset: polapi.ResetNever, Capacity: 9999, Period: "",
				Next: &polapi.NextNumber{Number: "PO-0001", Value: 1}, LastNumber: "PO-9999"}},
	} {
		id := "seq." + strconv.Itoa(i)
		seq := w.numberSequence(editor, reviewer, id, c.n)
		w.at(day)
		first := w.preview(editor, seq)
		want := c.want
		want.Sequence, want.Status, want.DocumentType, want.TimeZone, want.At = seq, polapi.StatusActive, c.n.DocumentType, c.n.TimeZone, day
		want.LastValue = ptr(int64(0)) // nothing issued yet in the period the numbers are of
		if zone, err := time.LoadLocation(c.n.TimeZone); err != nil || first.NumbersAtLocal != day.In(zone).Format(time.RFC3339) {
			t.Fatalf("%s: the numbers are of %q, which is not %s in %s", c.n.Template+c.n.Prefix, first.NumbersAtLocal, day, c.n.TimeZone)
		}
		if got := fmt.Sprintf("%+v next %+v period %+v", first, first.Next, first.NextPeriod); first.SequenceRefusal != nil || first.NextRefusal != nil ||
			first.PublicationRefusal != nil || first.CollidesWith != nil || !previewsEqual(first, want) {
			t.Fatalf("%s: the first preview is %s", c.n.Template+c.n.Prefix, got)
		}
		// Preview, issue, compare: three times. A preview asked twice says the same and takes nothing.
		for k := 1; k <= 3; k++ {
			p, again := w.preview(editor, seq), w.preview(reviewer, seq)
			if p.Next == nil || !sameNumber(p.Next, again.Next) || lastValue(p) != int64(k-1) || p.Next.Value != int64(k) || !p.NumbersAt.Equal(day) {
				t.Fatalf("%s: preview %d: %+v", id, k, p.Next)
			}
			w.mustIssue(editor, seq, id+".ref."+strconv.Itoa(k), p.Next.Number)
		}
		// The last number of the period is the last number issued; after it the preview and the issue
		// refuse alike.
		w.must(w.exec("company.A", fmt.Sprintf(`UPDATE brant_pol.number_counter SET last_value = %d WHERE document_type = '%s' AND period = '%s'`,
			first.Capacity-1, c.n.DocumentType, first.Period)))
		last := w.preview(editor, seq)
		if last.Next == nil || last.Next.Number != first.LastNumber || last.Next.Value != first.Capacity || last.LastNumber != first.LastNumber {
			t.Fatalf("%s: before the last number: %+v, last number %s", id, last.Next, last.LastNumber)
		}
		w.mustIssue(editor, seq, id+".ref.last", first.LastNumber)
		exhausted := w.preview(editor, seq)
		_, err := w.issue(editor, seq, id+".ref.beyond")
		if exhausted.Next != nil || exhausted.NextRefusal == nil || exhausted.NextRefusal.Code != polapi.CodeSequenceExhausted ||
			exhausted.NextRefusal.Path != "/args/sequence" || !sameRefusal(exhausted.NextRefusal, err) || lastValue(exhausted) != first.Capacity {
			t.Fatalf("%s: exhausted: the preview says %s, the issue %v", id, refusalText(exhausted.NextRefusal), err)
		}
		if first.NextPeriod == nil {
			continue
		}
		// The instant before the next period begins is still this period; at the instant it begins,
		// the preview's period is the next and the issue is the first number the preview announced.
		w.at(first.NextPeriod.BeginsAt.Add(-time.Microsecond))
		if p := w.preview(editor, seq); p.Period != first.Period || p.NextRefusal == nil || !p.NextPeriod.BeginsAt.Equal(first.NextPeriod.BeginsAt) {
			t.Fatalf("%s: the instant before the next period: %+v", id, p)
		}
		w.at(first.NextPeriod.BeginsAt)
		turned := w.preview(editor, seq)
		if turned.Period != first.NextPeriod.Period || turned.Next == nil || !sameNumber(turned.Next, first.NextPeriod.First) || lastValue(turned) != 0 {
			t.Fatalf("%s: at the next period: %+v %+v", id, turned, turned.Next)
		}
		w.mustIssue(editor, seq, id+".ref.next", first.NextPeriod.First.Number)
	}

	// A preview takes nothing: the counters and the numbers are those the issues left, and no event
	// was written but the issues'.
	before, events := w.counters(), len(w.events("company.A", polapi.Source))
	stored := w.count("company.A", "brant_pol.issued_number")
	for i := range 5 {
		w.preview(editor, polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "seq." + strconv.Itoa(i), Revision: 1})
	}
	if !slices.Equal(w.counters(), before) || w.count("company.A", "brant_pol.issued_number") != stored || len(w.events("company.A", polapi.Source)) != events {
		t.Fatal("a preview took something")
	}
	// A sequence or a revision that does not exist is NOT_FOUND, as the configuration read answers.
	for _, missing := range []polapi.ConfigRef{{ConfigID: "seq.none", Revision: 1}, {ConfigID: "seq.0", Revision: 9}, {ConfigID: "not an id", Revision: 1}} {
		if _, err := w.c.POL.PreviewNumber(editor, missing.ConfigID, missing.Revision); code(err) != kernel.CodeNotFound {
			t.Errorf("%+v: %v", missing, err)
		}
	}
}

// previewsEqual compares what a preview says with what a test expects, member by member.
// lastValue is the counter value a preview states, and -1 for a preview that states none (a revision
// that issues nothing more).
func lastValue(p polapi.NumberPreview) int64 {
	if p.LastValue == nil {
		return -1
	}
	return *p.LastValue
}

func previewsEqual(got, want polapi.NumberPreview) bool {
	number := sameNumber
	period := (got.NextPeriod == nil) == (want.NextPeriod == nil)
	if period && got.NextPeriod != nil {
		g, w := got.NextPeriod, want.NextPeriod
		period = g.Period == w.Period && g.BeginsAt.Equal(w.BeginsAt) && g.BeginsAtLocal == w.BeginsAtLocal && number(g.First, w.First) && g.FirstRefusal == nil
	}
	return got.Sequence == want.Sequence && got.Status == want.Status && got.DocumentType == want.DocumentType && got.Template == want.Template &&
		got.CheckAlgorithm == want.CheckAlgorithm && got.Reset == want.Reset && got.TimeZone == want.TimeZone && got.Capacity == want.Capacity &&
		got.At.Equal(want.At) && got.NumbersAt.Equal(want.At) && got.Period == want.Period && lastValue(got) == lastValue(want) && number(got.Next, want.Next) &&
		got.LastNumber == want.LastNumber && period
}

// A draft is previewed like a revision in force, and the preview says what number.issue answers for
// the draft itself today: CONFIG_NOT_ACTIVE at the sequence, which is what the issue answers. Once
// a second person published it, the number the preview announced is the number issued. A revision
// outside its validity is CONFIG_EXPIRED in the preview and in the issue.
func TestThePreviewOfADraftIsWhatItsPublicationIssues(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	day := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	w.at(longAgo)
	data := templateSequence(polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:6}", polapi.ResetAnnual, "Asia/Shanghai")
	saved, err := w.saveConfig(editor, polapi.KindNumberSequence, "number.claim", 0, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &data})
	w.must(err)
	draft := polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "number.claim", Revision: 1}
	w.at(day)
	p := w.preview(editor, draft)
	_, err = w.issue(editor, draft, "claim.1")
	if p.Status != polapi.StatusWorking || p.SequenceRefusal == nil || p.SequenceRefusal.Code != polapi.CodeConfigNotActive || p.SequenceRefusal.Path != "/args/sequence" ||
		!sameRefusal(p.SequenceRefusal, err) || p.Next == nil || p.Next.Number != "CLM-2026-000001" || p.PublicationRefusal != nil {
		t.Fatalf("the draft: the preview says %s and %+v, the issue %v", refusalText(p.SequenceRefusal), p.Next, err)
	}
	w.at(longAgo)
	_, err = w.publish(reviewer, polapi.KindNumberSequence, "number.claim", saved.RowVersion, 1)
	w.must(err)
	w.at(day)
	if q := w.preview(editor, draft); q.Status != polapi.StatusActive || q.SequenceRefusal != nil || q.Next == nil || !sameNumber(q.Next, p.Next) {
		t.Fatalf("published: %+v %+v", q, q.Next)
	}
	w.mustIssue(editor, draft, "claim.1", p.Next.Number)

	// A sequence valid for 2026 only, asked in 2027.
	w.at(longAgo)
	bounded := w.configure(editor, reviewer, polapi.KindNumberSequence, "number.shipment", 0, longAgo, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		polapi.ConfigData{NumberSequence: &polapi.NumberSequence{DocumentType: polapi.DocumentTypeShipment, Template: "SH-{yyyy}-{seq:6}",
			Reset: polapi.ResetAnnual, TimeZone: "UTC"}}, true)
	w.at(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	p = w.preview(editor, bounded)
	_, err = w.issue(editor, bounded, "shipment.1")
	// It will never issue again, so the preview forms no number for it: a number of 2027 would be of
	// a period the revision cannot be in force in.
	if p.SequenceRefusal == nil || p.SequenceRefusal.Code != polapi.CodeConfigExpired || !sameRefusal(p.SequenceRefusal, err) || p.Next != nil ||
		p.NextRefusal != nil || !p.NumbersAt.IsZero() || p.Period != "" || p.LastNumber != "" || p.NextPeriod != nil || p.Template != "SH-{yyyy}-{seq:6}" {
		t.Fatalf("expired: the preview says %s and %+v, the issue %v", refusalText(p.SequenceRefusal), p, err)
	}
	// A retired sequence is CONFIG_NOT_ACTIVE in both.
	w.at(day)
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: polapi.KindNumberSequence, ConfigID: "number.claim", ExpectedVersion: 2, Reason: "停用"})
	w.must(err)
	p = w.preview(editor, draft)
	_, err = w.issue(editor, draft, "claim.2")
	if p.Status != polapi.StatusRetired || p.SequenceRefusal == nil || p.SequenceRefusal.Code != polapi.CodeConfigNotActive || !sameRefusal(p.SequenceRefusal, err) ||
		p.Next != nil || !p.NumbersAt.IsZero() || p.Reset != polapi.ResetAnnual || p.Capacity != 999999 {
		t.Fatalf("retired: the preview says %s, the issue %v", refusalText(p.SequenceRefusal), err)
	}
}

// The preview of a draft says what config.publish would answer for it, whoever publishes: here the
// refusals other than a collision, and the numbers of a draft whose validity has not begun (the
// second round of S7-11; found on the first real tenant: a draft of number.claim valid from
// 2027-03-01 was shown a number of 2026 and no refusal, and its publication was then refused).
//
// A draft is published only while it is valid. So a draft valid from a later day: the preview says
// CONFIG_EXPIRED at /args/revision, which is what the publication answers, until the instant its
// validity begins, and from that instant neither refuses. Its numbers are formed for that instant,
// not for today: the period, the next number, the period's last number and the next period are
// those of the first instant it can issue at, and the first number issued then is the number the
// preview announced months before. A draft whose validity has ended is refused alike and is shown
// no number. And a draft that is not yet valid and whose format can form another's numbers: the
// publication answers CONFIG_EXPIRED first and the collision once the validity has begun; the
// preview says the first each time, and names the sequence it collides with from the start.
func TestThePreviewOfADraftSaysWhatItsPublicationAnswers(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	const kind = polapi.KindNumberSequence
	today := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	march := time.Date(2027, 2, 28, 16, 0, 0, 0, time.UTC) // 2027-03-01 00:00 in Shanghai
	draftOf := func(id string, from, until time.Time, n polapi.NumberSequence) (polapi.ConfigRef, int64) {
		t.Helper()
		saved, err := w.saveConfig(editor, kind, id, 0, from, until, polapi.ConfigData{NumberSequence: &n})
		w.must(err)
		return polapi.ConfigRef{Kind: kind, ConfigID: id, Revision: 1}, saved.RowVersion
	}
	// judged previews the draft and has the reviewer try to publish it: the two must agree.
	judged := func(draft polapi.ConfigRef, version int64) (polapi.NumberPreview, error) {
		t.Helper()
		p := w.preview(editor, draft)
		_, err := w.publish(reviewer, kind, draft.ConfigID, version, draft.Revision)
		if !sameRefusal(p.PublicationRefusal, err) {
			t.Fatalf("%s at %s: the preview says %s, the publication %v (%s)", draft.ConfigID, p.At, refusalText(p.PublicationRefusal), err, reason(err))
		}
		return p, err
	}
	w.at(today)
	claim, version := draftOf("number.claim", march, time.Time{}, templateSequence(polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:5}", polapi.ResetAnnual, "Asia/Shanghai"))
	p, err := judged(claim, version)
	if code(err) != polapi.CodeConfigExpired || path(err) != "/args/revision" || p.CollidesWith != nil ||
		reason(err) != "The revision is not valid yet: its validity begins at 2027-02-28T16:00:00.000000Z" {
		t.Fatalf("a draft valid from March, published in December: %v (%s)", err, reason(err))
	}
	// Today it is a draft (CONFIG_NOT_ACTIVE to number.issue), and its numbers are those of March 2027.
	if p.SequenceRefusal == nil || p.SequenceRefusal.Code != polapi.CodeConfigNotActive || !p.At.Equal(today) || !p.NumbersAt.Equal(march) || p.Period != "2027" ||
		!sameNumber(p.Next, &polapi.NextNumber{Number: "CLM-2027-00001", Value: 1}) || p.LastNumber != "CLM-2027-99999" || p.NextPeriod == nil ||
		p.NextPeriod.Period != "2028" || !p.NextPeriod.BeginsAt.Equal(time.Date(2027, 12, 31, 16, 0, 0, 0, time.UTC)) ||
		!sameNumber(p.NextPeriod.First, &polapi.NextNumber{Number: "CLM-2028-00001", Value: 1}) {
		t.Fatalf("the numbers of a draft valid from March: %+v, next %+v, next period %+v", p, p.Next, p.NextPeriod)
	}
	// The same for a rule that resets monthly: its first number is of March, not of December.
	monthly, _ := draftOf("number.fund_receipt", march, time.Time{}, templateSequence(polapi.DocumentTypeFundReceipt, "RV-{yyyy}{mm}-{seq:5}", polapi.ResetMonthly, "Asia/Shanghai"))
	if m := w.preview(editor, monthly); m.Period != "202703" || !sameNumber(m.Next, &polapi.NextNumber{Number: "RV-202703-00001", Value: 1}) ||
		m.LastNumber != "RV-202703-99999" || m.NextPeriod.Period != "202704" || m.PublicationRefusal == nil || m.PublicationRefusal.Code != polapi.CodeConfigExpired {
		t.Fatalf("a monthly draft valid from March: %+v, next %+v", m, m.Next)
	}
	// One microsecond before its validity begins it is still refused, by both.
	w.at(march.Add(-time.Microsecond))
	if _, err = judged(claim, version); code(err) != polapi.CodeConfigExpired {
		t.Fatalf("the instant before the validity begins: %v", err)
	}
	// A second draft, of another document type, valid from June, whose format can form the claim
	// numbers once those are published: not yet a collision, since the claim rule is not published.
	june := time.Date(2027, 5, 31, 16, 0, 0, 0, time.UTC)
	shipment, shipmentVersion := draftOf("number.shipment", june, time.Time{}, templateSequence(polapi.DocumentTypeShipment, "CLM-{yyyy}-{seq36:5}", polapi.ResetAnnual, "Asia/Shanghai"))
	if q, err := judged(shipment, shipmentVersion); code(err) != polapi.CodeConfigExpired || q.CollidesWith != nil {
		t.Fatalf("the shipment draft before the claim rule is published: %v, collides with %+v", err, q.CollidesWith)
	}
	// At the instant the claim draft's validity begins neither refuses: it is published, and the
	// first number issued is the one the preview announced in December.
	w.at(march)
	if q := w.preview(editor, claim); q.PublicationRefusal != nil || !q.NumbersAt.Equal(march) || !sameNumber(q.Next, p.Next) {
		t.Fatalf("at the instant the validity begins: %s, %+v", refusalText(q.PublicationRefusal), q.Next)
	}
	if _, err = judged(claim, version); err != nil {
		t.Fatalf("published at the instant its validity begins: %v", err)
	}
	if q := w.preview(editor, claim); q.Status != polapi.StatusActive || q.SequenceRefusal != nil || q.PublicationRefusal != nil || !sameNumber(q.Next, p.Next) {
		t.Fatalf("published: %+v", q)
	}
	w.mustIssue(editor, claim, "claim.1", p.Next.Number)
	// The shipment draft now collides, and is still not valid: the publication answers CONFIG_EXPIRED,
	// and the preview says so and already names the sequence it will collide with.
	q, err := judged(shipment, shipmentVersion)
	if code(err) != polapi.CodeConfigExpired || q.CollidesWith == nil || *q.CollidesWith != claim || !q.NumbersAt.Equal(june) {
		t.Fatalf("not yet valid and colliding: %v, collides with %+v", err, q.CollidesWith)
	}
	// Once its validity has begun, the collision is what both answer.
	w.at(june)
	q, err = judged(shipment, shipmentVersion)
	if code(err) != polapi.CodeBusinessKeyConflict || path(err) != "/args/data/template" || q.CollidesWith == nil || *q.CollidesWith != claim {
		t.Fatalf("valid and colliding: %v, collides with %+v", err, q.CollidesWith)
	}
	// Its numbers pass over the claim's: what it would issue if it could be published.
	if !sameNumber(q.Next, &polapi.NextNumber{Number: "CLM-2027-00002", Value: 2, SkippedValues: 1, SkippedFor: &claim}) {
		t.Fatalf("the numbers of the colliding draft: %+v", q.Next)
	}
	// A draft whose validity has ended is refused alike and is shown no number.
	ended, endedVersion := draftOf("number.inspection", longAgo, today, templateSequence(polapi.DocumentTypeInspection, "QC-{yyyy}-{seq:6}", polapi.ResetAnnual, "UTC"))
	if q, err = judged(ended, endedVersion); code(err) != polapi.CodeConfigExpired || reason(err) != polapi.CodeConfigExpired || !q.NumbersAt.IsZero() || q.Next != nil || q.NextPeriod != nil ||
		q.Template != "QC-{yyyy}-{seq:6}" || q.Reset != polapi.ResetAnnual {
		t.Fatalf("a draft whose validity ended: %v, %+v", err, q)
	}
	// What the preview cannot know is the publisher: the draft's own editor is refused for the
	// independence of the review, which no preview states.
	open, openVersion := draftOf("number.charge", longAgo, time.Time{}, templateSequence(polapi.DocumentTypeCharge, "CHG-{yyyy}{mm}-{seq:5}", polapi.ResetMonthly, "UTC"))
	if q = w.preview(editor, open); q.PublicationRefusal != nil {
		t.Fatalf("a publishable draft: %s", refusalText(q.PublicationRefusal))
	}
	_, err = w.publish(editor, kind, "number.charge", openVersion, 1)
	w.want(err, polapi.CodeIndependentReviewRequired)
	if _, err = judged(open, openVersion); err != nil {
		t.Fatalf("published by a second person: %v", err)
	}
}

// Where the numbers of a format are another sequence's (formats published before colliding formats
// were refused), the preview says which number the issue will reach and how many values it passes
// over for whom, and the issue does exactly that; beyond the bound both refuse alike.
func TestThePreviewSaysTheGapTheIssueLeaves(t *testing.T) {
	w := newWorld(t)
	editor, _ := w.polActors()
	legacy := func(documentType string) string {
		return fmt.Sprintf(`{"document_type":"%s","prefix":"INV-","width":5,"reset":"annual","time_zone":"UTC"}`, documentType)
	}
	invoice := w.publishedBeforeTheRule("invoice.seq", legacy(polapi.DocumentTypeInvoice))
	proforma := w.publishedBeforeTheRule("proforma.seq", legacy(polapi.DocumentTypeProformaInvoice))
	packing := w.publishedBeforeTheRule("packing.seq", legacy(polapi.DocumentTypePackingList))
	w.at(time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC))
	for i := 1; i <= 3; i++ {
		w.mustIssue(editor, invoice, "shipment."+strconv.Itoa(i), fmt.Sprintf("INV-2026-%05d", i))
	}
	p := w.preview(editor, proforma)
	if !sameNumber(p.Next, &polapi.NextNumber{Number: "INV-2026-00004", Value: 4, SkippedValues: 3, SkippedFor: &invoice}) || lastValue(p) != 0 {
		t.Fatalf("the proforma sequence: %+v", p.Next)
	}
	w.mustIssue(editor, proforma, "order.1", p.Next.Number)
	var event map[string]any
	for _, e := range w.events("company.A", polapi.Source) {
		if e.Type == polapi.EventNumberIssued && e.Payload["document_number"] == "INV-2026-00004" {
			event = e.Payload
		}
	}
	// The event of the issue is unchanged: it names the same revision in a sentence.
	if event["skipped_values"] != float64(p.Next.SkippedValues) || event["skipped_for_sequence"] != "invoice.seq revision 1" || event["sequence_value"] != float64(p.Next.Value) {
		t.Fatalf("the event of the issue: %v", event)
	}
	if p = w.preview(editor, invoice); !sameNumber(p.Next, &polapi.NextNumber{Number: "INV-2026-00005", Value: 5, SkippedValues: 1, SkippedFor: &proforma}) {
		t.Fatalf("the invoice sequence: %+v", p.Next)
	}
	w.mustIssue(editor, invoice, "shipment.4", p.Next.Number)

	w.c.POL.NumberSkips = 2
	p = w.preview(editor, packing)
	_, err := w.issue(editor, packing, "set.1")
	if p.Next != nil || p.NextRefusal == nil || p.NextRefusal.Code != polapi.CodeBusinessKeyConflict || !sameRefusal(p.NextRefusal, err) {
		t.Fatalf("beyond the bound: the preview says %s, the issue %v", refusalText(p.NextRefusal), err)
	}
	w.c.POL.NumberSkips = 0
	p = w.preview(editor, packing)
	w.mustIssue(editor, packing, "set.1", "INV-2026-00006")
	if p.Next == nil || p.Next.Number != "INV-2026-00006" || p.Next.SkippedValues != 5 {
		t.Fatalf("with the usual bound: %+v", p.Next)
	}
}

// The preview of a draft judges a collision as config.publish does, because it asks the same
// function: for every pair of S7-10's publication test — the three shapes its review found, two
// document types with one prefix, and the pairs that are allowed — the preview's
// publication_refusal is the rejection the publication then answers, code, path and reason, with
// the other sequence in collides_with; and where the preview has none, the publication succeeds.
func TestThePreviewJudgesACollisionAsPublicationDoes(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	w.at(longAgo)
	const kind = polapi.KindNumberSequence
	// judge saves n as a draft of id, previews it, has the reviewer publish it, requires the two to
	// agree, and returns the root version and whether it was published.
	judge := func(id string, expected int64, n polapi.NumberSequence, collides string) int64 {
		t.Helper()
		saved, err := w.saveConfig(editor, kind, id, expected, longAgo, time.Time{}, polapi.ConfigData{NumberSequence: &n})
		w.must(err)
		v, err := w.c.POL.GetConfig(editor, kind, id)
		w.must(err)
		draft := polapi.ConfigRef{Kind: kind, ConfigID: id, Revision: v.WorkingRevision}
		p := w.preview(editor, draft)
		r, err := w.publish(reviewer, kind, id, saved.RowVersion, draft.Revision)
		if !sameRefusal(p.PublicationRefusal, err) {
			t.Fatalf("%s: the preview says %s, the publication %v (%s)", id, refusalText(p.PublicationRefusal), err, reason(err))
		}
		if collides == "" {
			if err != nil || p.CollidesWith != nil {
				t.Fatalf("%s is refused: %v, collides with %+v", id, err, p.CollidesWith)
			}
			if q := w.preview(editor, draft); q.Status != polapi.StatusActive || q.PublicationRefusal != nil {
				t.Fatalf("%s, published: %+v", id, q)
			}
			return r.RowVersion
		}
		named := ""
		if p.CollidesWith != nil {
			named = p.CollidesWith.ConfigID + " revision " + strconv.FormatInt(p.CollidesWith.Revision, 10)
		}
		if err == nil || p.PublicationRefusal.Code != polapi.CodeBusinessKeyConflict || named != collides || p.CollidesWith.Kind != kind ||
			!strings.Contains(p.PublicationRefusal.Reason, "numbers of "+collides+";") {
			t.Fatalf("%s: %s, collides with %q; want %s", id, refusalText(p.PublicationRefusal), named, collides)
		}
		return saved.RowVersion
	}
	prefix := func(documentType, prefix string, width int, zone string) polapi.NumberSequence {
		return polapi.NumberSequence{DocumentType: documentType, Prefix: prefix, Width: width, Reset: polapi.ResetAnnual, TimeZone: zone}
	}
	never := func(documentType, template string) polapi.NumberSequence {
		return templateSequence(documentType, template, polapi.ResetNever, "UTC")
	}
	monthly := func(documentType, template string) polapi.NumberSequence {
		return templateSequence(documentType, template, polapi.ResetMonthly, "UTC")
	}
	// 1. Base 10 to base 36 at one width, against the sequence's own first revision.
	version := judge("po.seq", 0, never(polapi.DocumentTypePurchaseOrder, "PO-{seq:4}"), "")
	version = judge("po.seq", version, never(polapi.DocumentTypePurchaseOrder, "PO-{seq36:4}"), "po.seq revision 1")
	judge("po.seq", version, never(polapi.DocumentTypePurchaseOrder, "PO-{seq36:5}"), "")
	judge("po.other", 0, never(polapi.DocumentTypePurchaseOrderChange, "PO-{seq36:4}"), "po.seq revision 1") // superseded, still counted
	// 2. Two sequences in one month. (The pairs here are of two document types: a second sequence of
	// a type is refused as a second rule before its format is looked at —
	// TestTheCatalogueStatesADraftsPublicationVerdict, TestNumberIssueForADocumentType.)
	judge("sc.a", 0, monthly(polapi.DocumentTypeOrder, "SC-{yyyy}{mm}-{seq:4}"), "")
	version = judge("sc.b", 0, monthly(polapi.DocumentTypeOrderAmendment, "SC-{yyyy}{mm}-{seq36:4}"), "sc.a revision 1")
	judge("sc.b", version, monthly(polapi.DocumentTypeOrderAmendment, "SD-{yyyy}{mm}-{seq36:4}"), "")
	// 3. A prefix sequence and a template that spells one of its years, both ways round.
	judge("quote.seq", 0, prefix(polapi.DocumentTypeQuote, "QT-", 6, "UTC"), "")
	judge("quote.fixed", 0, never(polapi.DocumentTypeClaim, "QT-2026-{seq:6}"), "quote.seq revision 1")
	judge("invoice.fixed", 0, never(polapi.DocumentTypeCreditNote, "IV-2026-{seq:6}"), "")
	judge("invoice.seq", 0, prefix(polapi.DocumentTypeCharge, "IV-", 6, "UTC"), "invoice.fixed revision 1")
	// 4. Two document types with one prefix and width; another literal and another width are free.
	version = judge("ci.seq", 0, prefix(polapi.DocumentTypeInvoice, "CI-", 5, "UTC"), "")
	pi := judge("pi.seq", 0, prefix(polapi.DocumentTypeProformaInvoice, "CI-", 5, "UTC"), "ci.seq revision 1")
	judge("pi.seq", pi, prefix(polapi.DocumentTypeProformaInvoice, "PI-", 5, "UTC"), "")
	judge("pl.seq", 0, prefix(polapi.DocumentTypePackingList, "CI-", 6, "UTC"), "")
	// 5. What numbers alike: the same sequence in another time zone, and the template that says
	// what the prefix says.
	version = judge("ci.seq", version, prefix(polapi.DocumentTypeInvoice, "CI-", 5, "Asia/Shanghai"), "")
	// (The template is published once the prefix sequence of its type is retired: a type has one rule.)
	_, err := w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: kind, ConfigID: "ci.seq", ExpectedVersion: version, Reason: "改用模板"})
	w.must(err)
	judge("ci.template", 0, templateSequence(polapi.DocumentTypeInvoice, "CI-{yyyy}-{seq:5}", polapi.ResetAnnual, "UTC"), "")
	// The path of the refusal is the member that states the format: the two drafts left refused.
	if p := w.preview(editor, polapi.ConfigRef{Kind: kind, ConfigID: "invoice.seq", Revision: 1}); p.PublicationRefusal == nil ||
		p.PublicationRefusal.Path != "/args/data/prefix" {
		t.Fatalf("a prefix sequence: %s", refusalText(p.PublicationRefusal))
	}
	if p := w.preview(editor, polapi.ConfigRef{Kind: kind, ConfigID: "quote.fixed", Revision: 1}); p.PublicationRefusal == nil ||
		p.PublicationRefusal.Path != "/args/data/template" {
		t.Fatalf("a template sequence: %s", refusalText(p.PublicationRefusal))
	}
}

func ptr[T any](v T) *T { return &v }

// The catalogue read lists the 26 document types with what the company has for each, and gives the
// draft that adopts the standard rule of a type that has no sequence, complete: the page saves it
// as it is with config.save_draft, a second person publishes it, and the type is numbered by the
// standard. A company that adopts the whole scheme publishes all of it: no two standards collide,
// nor does one collide with the company's own sequences here.
func TestTheStandardSchemeIsAdoptedFromWhatTheCatalogueStates(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	now := time.Now().UTC().Truncate(time.Microsecond)
	w.at(now)
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	w.must(err)
	scheme := func(ctx context.Context) (polapi.DocumentTypeScheme, map[string]polapi.DocumentTypeState) {
		t.Helper()
		s, err := w.c.POL.DocumentTypeScheme(ctx)
		w.must(err)
		states := map[string]polapi.DocumentTypeState{}
		for _, d := range s.DocumentTypes {
			states[d.Code] = d
		}
		if len(s.DocumentTypes) != 26 || len(states) != 26 || !s.At.Equal(now) {
			t.Fatalf("%d document types at %s", len(s.DocumentTypes), s.At)
		}
		return s, states
	}
	// Before the company has a profile in force, the catalogue is all there is: no time zone, no
	// standard draft.
	s, states := scheme(editor)
	if s.TimeZone != "" || s.DocumentTypes[0].Code != polapi.DocumentTypeQuote || !states["quote"].Numbered || !states["rfq"].Numbered || !states["sales_statement"].Numbered ||
		states["fund_receipt"].Name != "收款单" || states["fund_receipt"].Context != "stl" || !slices.Equal(states["fund_receipt"].Commands, []string{"fund.record"}) ||
		states["fund_receipt"].StandardTemplate != "RV-{yyyy}{mm}-{seq:5}" || states["fund_receipt"].StandardReset != polapi.ResetMonthly ||
		!slices.Equal(states["order"].NumberedBy, []string{"order.activate", "order.opening.decide", "order.document.generate"}) {
		t.Fatalf("the catalogue: %+v", s.DocumentTypes[:2])
	}
	for _, d := range s.DocumentTypes {
		if d.StandardDraft != nil || len(d.Sequences) != 0 {
			t.Fatalf("%s before anything is configured: %+v", d.Code, d)
		}
	}
	// The company's own state: a quote sequence of its own in force; an invoice sequence retired; a
	// claim sequence that took the ID the packing list standard would have; its profile in Shanghai.
	win := newWindow()
	w.currency(editor, reviewer, "CNY", win)
	w.company(editor, reviewer, win)
	own := func(id string, n polapi.NumberSequence) polapi.ConfigRef {
		return w.configure(editor, reviewer, polapi.KindNumberSequence, id, 0, win.from, time.Time{}, polapi.ConfigData{NumberSequence: &n}, true)
	}
	own("quote.seq", polapi.NumberSequence{DocumentType: polapi.DocumentTypeQuote, Prefix: "Q-", Width: 5, Reset: polapi.ResetAnnual, TimeZone: "UTC"})
	own("number.invoice", templateSequence(polapi.DocumentTypeInvoice, "CI-{yyyy}-{seq:6}", polapi.ResetAnnual, "UTC"))
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: polapi.KindNumberSequence, ConfigID: "number.invoice", ExpectedVersion: 2, Reason: "停用"})
	w.must(err)
	own("number.packing_list", templateSequence(polapi.DocumentTypeClaim, "CLM-{yyyy}-{seq:6}", polapi.ResetAnnual, "UTC"))

	s, states = scheme(editor)
	if s.TimeZone != "Asia/Shanghai" || !slices.Equal(sequenceLines(states["quote"].Sequences), []string{"quote.seq in_force 1 0 1 active v2"}) ||
		states["quote"].StandardDraft != nil || states["claim"].StandardDraft != nil ||
		!slices.Equal(sequenceLines(states["claim"].Sequences), []string{"number.packing_list in_force 1 0 1 active v2"}) {
		t.Fatalf("the company's own sequences: %+v, %+v", states["quote"], states["claim"])
	}
	// The retired invoice sequence is still a sequence of its type, listed as ended; the standard is
	// offered beside it.
	if !slices.Equal(sequenceLines(states["invoice"].Sequences), []string{"number.invoice ended 0 0 1 retired v3"}) || states["invoice"].StandardDraft == nil {
		t.Fatalf("the retired invoice sequence: %+v", states["invoice"])
	}
	adopted := 0
	for _, d := range s.DocumentTypes {
		draft := d.StandardDraft
		if draft == nil {
			continue
		}
		adopted++
		id, expected := "number."+d.Code, int64(0)
		switch d.Code {
		case polapi.DocumentTypeInvoice:
			expected = 3 // saved, published, retired: the same configuration takes the standard again
		case polapi.DocumentTypePackingList:
			id = "number.packing_list.2"
		}
		want := polapi.StandardDraft{Kind: polapi.KindNumberSequence, ID: id, ExpectedVersion: expected, ValidFrom: now.Truncate(time.Second),
			Data: polapi.NumberSequence{DocumentType: d.Code, Template: d.StandardTemplate, Reset: d.StandardReset, TimeZone: "Asia/Shanghai"}}
		if draft.Kind != want.Kind || draft.ID != want.ID || draft.ExpectedVersion != want.ExpectedVersion || !draft.ValidFrom.Equal(want.ValidFrom) || draft.Data != want.Data {
			t.Fatalf("%s: the standard draft is %+v, want %+v", d.Code, *draft, want)
		}
		// The page saves the draft as the catalogue states it.
		data := draft.Data
		saved, err := w.c.POL.SaveDraft(editor, polapi.SaveDraft{IdempotencyKey: w.key(), Kind: draft.Kind, ConfigID: draft.ID, ExpectedVersion: draft.ExpectedVersion,
			ValidFrom: kernel.FormatTimestamp(draft.ValidFrom), Data: polapi.ConfigData{NumberSequence: &data}})
		w.must(err)
		// The drafter sees, before anyone is asked to publish, that nothing collides and what the
		// first number will be.
		v, err := w.c.POL.GetConfig(editor, draft.Kind, draft.ID)
		w.must(err)
		p := w.preview(editor, polapi.ConfigRef{Kind: draft.Kind, ConfigID: draft.ID, Revision: v.WorkingRevision})
		if p.PublicationRefusal != nil || p.Reset != d.StandardReset || p.Next == nil || p.Next.Value != 1 || p.TimeZone != "Asia/Shanghai" {
			t.Fatalf("%s: the adopted draft: %+v, %s", d.Code, p, refusalText(p.PublicationRefusal))
		}
		_, err = w.publish(reviewer, draft.Kind, draft.ID, saved.RowVersion, v.WorkingRevision)
		w.must(err)
	}
	if adopted != 24 {
		t.Fatalf("%d standards adopted", adopted)
	}
	// Every document type has a sequence in force now, and no standard is proposed twice.
	_, states = scheme(reviewer)
	for code, d := range states {
		if d.StandardDraft != nil || len(d.Sequences) != 1 || !d.Sequences[0].InForce || d.Sequences[0].ActiveRevision == 0 || d.Sequences[0].WorkingRevision != 0 {
			t.Errorf("%s after the scheme is adopted: %+v", code, d)
			continue
		}
		// The row says what the sequence in force produces, and says what the preview of that
		// revision says: the same rule, the same counter, the same next number.
		q := d.Sequences[0]
		p := w.preview(editor, polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: q.ConfigID, Revision: q.ActiveRevision})
		c := q.Current
		if c == nil || c.Revision != q.ActiveRevision || c.Template != p.Template || c.CheckAlgorithm != p.CheckAlgorithm || c.Reset != p.Reset ||
			c.TimeZone != p.TimeZone || c.Period != p.Period || c.LastValue != lastValue(p) || !sameNumber(c.Next, p.Next) || c.Next == nil ||
			c.Next.Value != 1 || c.NextRefusal != nil || p.SequenceRefusal != nil {
			t.Errorf("%s: the row says %+v (next %+v), the preview %+v (next %+v)", code, c, c.Next, p, p.Next)
		}
	}
	// A type numbered by its adopted standard, in the company's time zone.
	month := now.In(shanghai).Format("200601")
	w.mustIssue(editor, polapi.ConfigRef{Kind: polapi.KindNumberSequence, ConfigID: "number.fund_receipt", Revision: 1}, "fund.1", "RV-"+month+"-00001")
	// A draft is a sequence of its type too: while it waits for its publication no standard is proposed.
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: polapi.KindNumberSequence, ConfigID: "number.charge", ExpectedVersion: 2, Reason: "改规则"})
	w.must(err)
	if _, states = scheme(editor); states["charge"].StandardDraft == nil || states["charge"].StandardDraft.ExpectedVersion != 3 ||
		!slices.Equal(sequenceLines(states["charge"].Sequences), []string{"number.charge ended 0 0 1 retired v3"}) {
		t.Fatalf("a type whose sequence was retired: %+v", states["charge"])
	}
	_, err = w.saveConfig(editor, polapi.KindNumberSequence, "charge.own", 0, win.from, time.Time{}, polapi.ConfigData{NumberSequence: ptr(
		templateSequence(polapi.DocumentTypeCharge, "FEE-{yyyy}{mm}-{seq:5}", polapi.ResetMonthly, "UTC"))})
	w.must(err)
	if _, states = scheme(editor); states["charge"].StandardDraft != nil ||
		!slices.Equal(sequenceLines(states["charge"].Sequences), []string{"charge.own draft 0 1 1 working v1", "number.charge ended 0 0 1 retired v3"}) {
		t.Fatalf("a type with a draft: %+v", states["charge"])
	}
	// A draft that is discarded ends its sequence: it stays in the row, and the standard is offered again.
	_, err = w.c.POL.DiscardDraft(reviewer, polapi.DiscardDraft{IdempotencyKey: w.key(), Kind: polapi.KindNumberSequence, ConfigID: "charge.own", ExpectedVersion: 1, Reason: "不用了"})
	w.must(err)
	if _, states = scheme(editor); states["charge"].StandardDraft == nil ||
		!slices.Equal(sequenceLines(states["charge"].Sequences), []string{"charge.own ended 0 0 1 discarded v2", "number.charge ended 0 0 1 retired v3"}) {
		t.Fatalf("a type whose sequences all ended: %+v", states["charge"])
	}
	// Another company of the tenant has none of this.
	other := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "editor.b"},
		Permissions: allPermissions, DataScope: "company"})
	sb, err := w.c.POL.DocumentTypeScheme(other)
	w.must(err)
	for _, d := range sb.DocumentTypes {
		if sb.TimeZone != "" || len(d.Sequences) != 0 || d.StandardDraft != nil {
			t.Fatalf("company.B reads %+v", d)
		}
	}
}

// The counters and the issued numbers of a company are listed, a page at a time, most recent first;
// a number is found by its text, and by business reference and document type; another company
// reads none of them; a refused query is audited; and each read needs pol.read. config.lookup of
// kind number_sequence states which document each sequence in force numbers.
func TestCountersAndIssuedNumbersAreRead(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	quote := w.numberSequence(editor, reviewer, "quote.seq", polapi.NumberSequence{DocumentType: polapi.DocumentTypeQuote, Prefix: "QT-", Width: 5,
		Reset: polapi.ResetAnnual, TimeZone: "UTC"})
	receipt := w.numberSequence(editor, reviewer, "receipt.seq", templateSequence(polapi.DocumentTypeFundReceipt, "RV-{yyyy}{mm}-{seq:5}", polapi.ResetMonthly, "UTC"))
	po := w.numberSequence(editor, reviewer, "po.seq", templateSequence(polapi.DocumentTypePurchaseOrder, "PO-{seq:6}", polapi.ResetNever, "UTC"))
	minute := func(m int) time.Time { return time.Date(2026, 11, 30, 23, m, 0, 0, time.UTC) }
	w.at(minute(1))
	w.mustIssue(editor, quote, "quote.1:1", "QT-2026-00001")
	w.at(minute(2))
	w.mustIssue(reviewer, receipt, "fund.1", "RV-202611-00001")
	w.at(minute(3))
	w.mustIssue(editor, po, "commitment.1", "PO-000001")
	w.at(minute(4))
	w.mustIssue(editor, quote, "quote.2:1", "QT-2026-00002")
	w.at(minute(65)) // December
	w.mustIssue(editor, receipt, "fund.2", "RV-202612-00001")
	w.at(minute(66))
	w.mustIssue(editor, receipt, "fund.3", "RV-202612-00002")

	counters := func(ctx context.Context, q polapi.CounterQuery) ([]string, string) {
		t.Helper()
		p, err := w.c.POL.ListCounters(ctx, q)
		w.must(err)
		out := []string{}
		for _, c := range p.Counters {
			out = append(out, fmt.Sprintf("%s %s %d %s", c.DocumentType, c.Period, c.LastValue, c.UpdatedAt.UTC().Format("15:04")))
		}
		return out, p.Next
	}
	all, next := counters(editor, polapi.CounterQuery{})
	if !slices.Equal(all, []string{"fund_receipt 202612 2 00:06", "quote 2026 2 23:04", "purchase_order  1 23:03", "fund_receipt 202611 1 23:02"}) || next != "" {
		t.Fatalf("counters %q, next %q", all, next)
	}
	if got, _ := counters(editor, polapi.CounterQuery{DocumentType: polapi.DocumentTypeFundReceipt}); !slices.Equal(got, []string{all[0], all[3]}) {
		t.Fatalf("counters of one type %q", got)
	}
	var paged []string
	for after, pages := "", 0; ; pages++ {
		page, next := counters(editor, polapi.CounterQuery{After: after, Limit: 3})
		paged = append(paged, page...)
		if after = next; after == "" {
			if pages != 1 {
				t.Fatalf("%d pages of counters", pages+1)
			}
			break
		}
	}
	if !slices.Equal(paged, all) {
		t.Fatalf("counters page by page %q", paged)
	}

	numbers := func(ctx context.Context, q polapi.IssuedNumberQuery) ([]string, string) {
		t.Helper()
		p, err := w.c.POL.ListIssuedNumbers(ctx, q)
		w.must(err)
		out := []string{}
		for _, n := range p.Numbers {
			out = append(out, n.Number)
		}
		return out, p.Next
	}
	everything := []string{"RV-202612-00002", "RV-202612-00001", "QT-2026-00002", "PO-000001", "RV-202611-00001", "QT-2026-00001"}
	if got, next := numbers(editor, polapi.IssuedNumberQuery{}); !slices.Equal(got, everything) || next != "" {
		t.Fatalf("numbers %q", got)
	}
	for name, c := range map[string]struct {
		q    polapi.IssuedNumberQuery
		want []string
	}{
		"a number by its text":             {polapi.IssuedNumberQuery{Number: "PO-000001"}, []string{"PO-000001"}},
		"a number nobody issued":           {polapi.IssuedNumberQuery{Number: "PO-000002"}, []string{}},
		"a reference of a document type":   {polapi.IssuedNumberQuery{DocumentType: polapi.DocumentTypeQuote, BusinessRef: "quote.2:1"}, []string{"QT-2026-00002"}},
		"a reference of another type":      {polapi.IssuedNumberQuery{DocumentType: polapi.DocumentTypeInvoice, BusinessRef: "quote.2:1"}, []string{}},
		"a document type":                  {polapi.IssuedNumberQuery{DocumentType: polapi.DocumentTypeFundReceipt}, []string{"RV-202612-00002", "RV-202612-00001", "RV-202611-00001"}},
		"a document type and a period":     {polapi.IssuedNumberQuery{DocumentType: polapi.DocumentTypeFundReceipt, Period: "202611"}, []string{"RV-202611-00001"}},
		"a sequence":                       {polapi.IssuedNumberQuery{SequenceID: "quote.seq"}, []string{"QT-2026-00002", "QT-2026-00001"}},
		"a number and the wrong reference": {polapi.IssuedNumberQuery{Number: "PO-000001", DocumentType: polapi.DocumentTypePurchaseOrder, BusinessRef: "commitment.2"}, []string{}},
	} {
		if got, _ := numbers(editor, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	paged = nil
	for after := ""; ; {
		page, next := numbers(reviewer, polapi.IssuedNumberQuery{After: after, Limit: 4})
		paged = append(paged, page...)
		if after = next; after == "" {
			break
		}
	}
	if !slices.Equal(paged, everything) {
		t.Fatalf("numbers page by page %q", paged)
	}
	// The record of a number: what it numbers, from which value of which period, by which revision,
	// who issued it when.
	p, err := w.c.POL.ListIssuedNumbers(editor, polapi.IssuedNumberQuery{Number: "RV-202611-00001"})
	w.must(err)
	if n := p.Numbers[0]; n.DocumentType != polapi.DocumentTypeFundReceipt || n.Period != "202611" || n.Value != 1 || n.BusinessRef != "fund.1" || n.Sequence != receipt ||
		n.IssuedBy != (kernel.ActorRef{Kind: kernel.ActorHuman, ID: "reviewer"}) || !n.IssuedAt.Equal(minute(2)) || n.AuthorityEpoch < 1 {
		t.Fatalf("the record %+v", n)
	}

	// config.lookup: the sequences in force with the document each numbers; no other kind says one.
	w.at(minute(70))
	in, err := w.c.POL.ConfigsInForce(editor, polapi.KindNumberSequence)
	w.must(err)
	if !slices.Equal(in.Configs, []polapi.ConfigInForce{{ID: "po.seq", Revision: 1, DocumentType: polapi.DocumentTypePurchaseOrder},
		{ID: "quote.seq", Revision: 1, DocumentType: polapi.DocumentTypeQuote}, {ID: "receipt.seq", Revision: 1, DocumentType: polapi.DocumentTypeFundReceipt}}) {
		t.Fatalf("the sequences in force: %+v", in.Configs)
	}
	w.at(time.Now())
	w.currency(editor, reviewer, "USD", newWindow())
	if in, err = w.c.POL.ConfigsInForce(editor, polapi.KindCurrency); err != nil || len(in.Configs) != 1 || in.Configs[0].DocumentType != "" {
		t.Fatalf("currencies in force: %+v, %v", in.Configs, err)
	}

	// Another company reads nothing of this.
	other := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "editor.b"},
		Permissions: allPermissions, DataScope: "company"})
	if got, _ := counters(other, polapi.CounterQuery{}); len(got) != 0 {
		t.Fatalf("company.B reads counters %q", got)
	}
	if got, _ := numbers(other, polapi.IssuedNumberQuery{Number: "PO-000001"}); len(got) != 0 {
		t.Fatalf("company.B reads numbers %q", got)
	}
	if _, err = w.c.POL.PreviewNumber(other, "quote.seq", 1); code(err) != kernel.CodeNotFound {
		t.Fatalf("company.B previews: %v", err)
	}
	// A query the contract refuses is refused and audited under its read.
	audited := func(command string) int {
		entries, err := w.c.POL.Audit(editor)
		w.must(err)
		n := 0
		for _, e := range entries {
			if e.Command == command && e.Outcome == "rejected" && e.Code == kernel.CodeSchemaInvalid {
				n++
			}
		}
		return n
	}
	_, err = w.c.POL.ListCounters(editor, polapi.CounterQuery{DocumentType: "Quote"})
	w.want(err, kernel.CodeSchemaInvalid)
	_, err = w.c.POL.ListIssuedNumbers(editor, polapi.IssuedNumberQuery{BusinessRef: "quote.1:1"})
	w.want(err, kernel.CodeSchemaInvalid)
	if path(err) != "/document_type" || audited("number_counter.list") != 1 || audited("issued_number.list") != 1 {
		t.Fatalf("refused queries: %s, audited %d and %d", path(err), audited("number_counter.list"), audited("issued_number.list"))
	}
	// Each read is under pol.read; someone without it reads none, whatever else they hold.
	blind := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "blind"},
		Permissions: without(allPermissions, "pol.read"), DataScope: "company"})
	_, e1 := w.c.POL.DocumentTypeScheme(blind)
	_, e2 := w.c.POL.PreviewNumber(blind, "quote.seq", 1)
	_, e3 := w.c.POL.ListCounters(blind, polapi.CounterQuery{})
	_, e4 := w.c.POL.ListIssuedNumbers(blind, polapi.IssuedNumberQuery{})
	for i, err := range []error{e1, e2, e3, e4} {
		if code(err) != kernel.CodePermissionDenied {
			t.Errorf("read %d without pol.read: %v", i+1, err)
		}
	}
	// And with pol.read alone, each is answered: the reads take no other permission.
	reader := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "reader"},
		Permissions: []string{"pol.read"}, DataScope: "own"})
	_, e1 = w.c.POL.DocumentTypeScheme(reader)
	_, e2 = w.c.POL.PreviewNumber(reader, "quote.seq", 1)
	got, _ := counters(reader, polapi.CounterQuery{})
	found, _ := numbers(reader, polapi.IssuedNumberQuery{})
	if e1 != nil || e2 != nil || len(got) != 4 || len(found) != 6 {
		t.Fatalf("with pol.read alone: %v, %v, %d counters, %d numbers", e1, e2, len(got), len(found))
	}
}

// The read of a configuration states its history (the second round of S7-11): who saved, published,
// retired or discarded which revision when, and the reason given at publication, retirement and
// discard, which the page collects and could not show. It is POL's audit trail of the
// configuration, written in each command's transaction; each revision also states its publication's
// reason and, when it was retired or discarded, by whom and why. It is so for every kind. A
// configuration that was not written by the commands alone has the entries without a revision.
func TestAConfigurationsHistoryIsRead(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	const kind = polapi.KindNumberSequence
	rule := func(prefix string) polapi.ConfigData {
		return polapi.ConfigData{NumberSequence: &polapi.NumberSequence{DocumentType: polapi.DocumentTypeQuote, Prefix: prefix, Width: 5,
			Reset: polapi.ResetAnnual, TimeZone: "UTC"}}
	}
	win := newWindow()
	// Revision 1: saved twice, published. Revision 2: saved, published (1 is superseded), retired.
	// Revision 3: a draft, discarded.
	_, err := w.saveConfig(editor, kind, "quote.seq", 0, win.from, time.Time{}, rule("QA-"))
	w.must(err)
	_, err = w.saveConfig(editor, kind, "quote.seq", 1, win.from, time.Time{}, rule("QB-"))
	w.must(err)
	_, err = w.c.POL.Publish(reviewer, polapi.Publish{IdempotencyKey: w.key(), Kind: kind, ConfigID: "quote.seq", ExpectedVersion: 2, Revision: 1,
		EvidenceIDs: []string{"evidence"}, Reason: "新年度启用"})
	w.must(err)
	_, err = w.saveConfig(reviewer, kind, "quote.seq", 3, win.from, time.Time{}, rule("QC-"))
	w.must(err)
	_, err = w.c.POL.Publish(editor, polapi.Publish{IdempotencyKey: w.key(), Kind: kind, ConfigID: "quote.seq", ExpectedVersion: 4, Revision: 2,
		EvidenceIDs: []string{"evidence"}, Reason: "前缀改为 QC"})
	w.must(err)
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: kind, ConfigID: "quote.seq", ExpectedVersion: 5, Reason: "改用标准方案"})
	w.must(err)
	_, err = w.saveConfig(editor, kind, "quote.seq", 6, win.from, time.Time{}, rule("QD-"))
	w.must(err)
	_, err = w.c.POL.DiscardDraft(reviewer, polapi.DiscardDraft{IdempotencyKey: w.key(), Kind: kind, ConfigID: "quote.seq", ExpectedVersion: 7, Reason: "不需要了"})
	w.must(err)

	v, err := w.c.POL.GetConfig(editor, kind, "quote.seq")
	w.must(err)
	var got []string
	for _, e := range v.History {
		got = append(got, fmt.Sprintf("%s r%d %s %s %q", e.Command, e.Revision, e.Actor.Kind, e.Actor.ID, e.Reason))
		if e.At.IsZero() || e.AuthorityEpoch < 1 {
			t.Errorf("an entry without its instant or epoch: %+v", e)
		}
	}
	if !slices.Equal(got, []string{
		`config.save_draft r1 human editor ""`, `config.save_draft r1 human editor ""`, `config.publish r1 human reviewer "新年度启用"`,
		`config.save_draft r2 human reviewer ""`, `config.publish r2 human editor "前缀改为 QC"`, `config.retire r2 human reviewer "改用标准方案"`,
		`config.save_draft r3 human editor ""`, `config.discard_draft r3 human reviewer "不需要了"`}) {
		t.Fatalf("the history:\n%s", strings.Join(got, "\n"))
	}
	if !slices.IsSortedFunc(v.History, func(a, b polapi.ConfigEvent) int { return a.At.Compare(b.At) }) {
		t.Fatal("the history is not in the order of the commands")
	}
	var revisions []string
	for _, r := range v.Revisions {
		revisions = append(revisions, fmt.Sprintf("r%d %s published by %q for %q, ended by %q for %q", r.Revision, r.Status, r.PublishedBy.ID, r.PublishReason,
			r.EndedBy.ID, r.EndReason))
	}
	if !slices.Equal(revisions, []string{
		`r1 superseded published by "reviewer" for "新年度启用", ended by "" for ""`,
		`r2 retired published by "editor" for "前缀改为 QC", ended by "reviewer" for "改用标准方案"`,
		`r3 discarded published by "" for "", ended by "reviewer" for "不需要了"`}) {
		t.Fatalf("the revisions:\n%s", strings.Join(revisions, "\n"))
	}
	// Every kind has it: a currency.
	w.currency(editor, reviewer, "USD", win)
	usd, err := w.c.POL.GetConfig(editor, polapi.KindCurrency, "USD")
	w.must(err)
	if len(usd.History) != 2 || usd.History[1].Command != polapi.CommandPublish || usd.History[1].Revision != 1 || usd.History[1].Actor.ID != "reviewer" ||
		usd.History[1].Reason != "核实合成测试配置" || usd.Revisions[0].PublishReason != "核实合成测试配置" {
		t.Fatalf("a currency's history: %+v", usd.History)
	}
	// A configuration stored by another path has no trail; once commands write to it, their entries
	// are stated, and none names a revision, since the trail does not account for the first.
	stored := w.publishedBeforeTheRule("po.seq", `{"document_type":"purchase_order","prefix":"PO-","width":5,"reset":"annual","time_zone":"UTC"}`)
	if po, err := w.c.POL.GetConfig(editor, kind, stored.ConfigID); err != nil || len(po.History) != 0 || po.Revisions[0].PublishReason != "" {
		t.Fatalf("a configuration without a trail: %+v, %v", po.History, err)
	}
	_, err = w.c.POL.Retire(reviewer, polapi.Retire{IdempotencyKey: w.key(), Kind: kind, ConfigID: "po.seq", ExpectedVersion: 2, Reason: "停用"})
	w.must(err)
	po, err := w.c.POL.GetConfig(editor, kind, "po.seq")
	w.must(err)
	if len(po.History) != 1 || po.History[0].Command != polapi.CommandRetire || po.History[0].Revision != 0 || po.History[0].Reason != "停用" ||
		po.Revisions[0].EndReason != "" || po.Revisions[0].Status != polapi.StatusRetired {
		t.Fatalf("a trail that does not account for the revisions: %+v, %+v", po.History, po.Revisions[0])
	}
	// Another company reads neither the configuration nor its history.
	other := w.provision(bootstrap.Grant{Scope: w.scope("company.B"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "editor.b"},
		Permissions: allPermissions, DataScope: "company"})
	if _, err = w.c.POL.GetConfig(other, kind, "quote.seq"); code(err) != kernel.CodeNotFound {
		t.Fatalf("company.B reads the sequence: %v", err)
	}
}
