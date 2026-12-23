//go:build integration

package bootstrap_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// POL-INV-009, as brant-admin counter uses it after a restore that lost the last minutes: the counter moves
// on to the value given, the numbers passed over are never issued, the audit trail keeps the actor and the
// reason, and without -apply nothing changes. It never goes back, never leaves what the rule holds, and
// needs the type's one rule in force. A period without a number yet can be moved on too.
func TestACounterIsMovedOnAfterARestoreWithLoss(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	quote := w.numberSequence(editor, reviewer, "quote.seq", templateSequence(polapi.DocumentTypeQuote, "QT-{yyyy}-{seq:4}", polapi.ResetAnnual, "UTC"))
	w.numberSequence(editor, reviewer, "packing.seq", templateSequence(polapi.DocumentTypePackingList, "PL-{seq:4}", polapi.ResetNever, "UTC"))
	now := time.Now().UTC()
	w.at(now)
	year := strconv.Itoa(now.Year())
	w.mustIssue(editor, quote, "quote.1", "QT-"+year+"-0001")
	const reason = "restore of 2026-12-22, QT-2026-0005 is with a customer; decided by the operations lead"
	move := func(documentType string, to int64, apply bool) (polapi.CounterAdvance, error) {
		t.Helper()
		return w.platform.AdvanceCounter(context.Background(), w.tenant, w.home, documentType, to, reason, apply)
	}

	for _, apply := range []bool{false, true} {
		a, err := move(polapi.DocumentTypeQuote, 5, apply)
		w.must(err)
		if a.Period != year || a.From != 1 || a.To != 5 || a.FirstPassedOver != "QT-"+year+"-0002" || a.LastPassedOver != "QT-"+year+"-0005" ||
			a.Next == nil || a.Next.Number != "QT-"+year+"-0006" || a.NextRefusal != nil {
			t.Fatalf("apply %v: %+v", apply, a)
		}
		want := []string{"quote " + year + " 1"}
		if apply {
			want = []string{"quote " + year + " 5"}
		}
		if got := w.counters(); !slices.Equal(got, want) {
			t.Fatalf("apply %v: counters %q, want %q", apply, got, want)
		}
	}
	w.mustIssue(editor, quote, "quote.2", "QT-"+year+"-0006")

	// A period without a number, and a sequence that never resets.
	a, err := move(polapi.DocumentTypePackingList, 12, true)
	w.must(err)
	if a.Period != "" || a.From != 0 || a.FirstPassedOver != "PL-0001" || a.Next.Number != "PL-0013" {
		t.Fatalf("%+v", a)
	}
	// The last value the rule holds: nothing is left to issue, and the check says so.
	if a, err = move(polapi.DocumentTypePackingList, 9999, false); err != nil || a.Next != nil || a.NextRefusal == nil || a.NextRefusal.Code != "SEQUENCE_EXHAUSTED" {
		t.Fatalf("%+v %v", a, err)
	}

	before := w.counters()
	for _, c := range []struct {
		documentType string
		to           int64
		code, path   string
	}{
		{polapi.DocumentTypeQuote, 6, "INVALID_KNOWN_VALUE", "/args/to"},     // where it stands
		{polapi.DocumentTypeQuote, 5, "INVALID_KNOWN_VALUE", "/args/to"},     // back
		{polapi.DocumentTypeQuote, 10000, "INVALID_KNOWN_VALUE", "/args/to"}, // more than the rule holds
		{polapi.DocumentTypeQuote, 0, "SCHEMA_INVALID", "/args/to"},
		{"no_such_type", 5, "SCHEMA_INVALID", "/args/document_type"},
		{polapi.DocumentTypeInvoice, 5, "CONFIG_NOT_ACTIVE", "/args/document_type"},
	} {
		for _, apply := range []bool{false, true} {
			if _, err := move(c.documentType, c.to, apply); code(err) != c.code || path(err) != c.path {
				t.Errorf("%s to %d, apply %v: %v, want %s %s", c.documentType, c.to, apply, err, c.code, c.path)
			}
		}
	}
	if _, err := w.platform.AdvanceCounter(context.Background(), w.tenant, w.home, polapi.DocumentTypeQuote, 9, " ", true); path(err) != "/args/reason" {
		t.Errorf("without a reason: %v", err)
	}
	if got := w.counters(); !slices.Equal(got, before) {
		t.Fatalf("a refusal moved a counter: %q, was %q", got, before)
	}

	var trail []string
	w.must(w.query(w.home, `SELECT actor_kind || ':' || actor_id || ' ' || object_id || ' ' || reason FROM brant_pol.audit_event
		WHERE command = 'number_counter.advance' AND outcome = 'succeeded' ORDER BY seq`, func(rows pgx.Rows) error {
		var line string
		err := rows.Scan(&line)
		trail = append(trail, line)
		return err
	}))
	if !slices.Equal(trail, []string{"system:pol.counter quote:" + year + " " + reason, "system:pol.counter packing_list: " + reason}) {
		t.Fatalf("audit trail %q", trail)
	}
}

// The command is the system's alone: a person or an AI actor given the permission is still refused, and so is
// a system actor without it.
func TestOnlyTheSystemMovesACounter(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	w.numberSequence(editor, reviewer, "quote.seq", templateSequence(polapi.DocumentTypeQuote, "QT-{yyyy}-{seq:4}", polapi.ResetAnnual, "UTC"))
	for _, g := range []bootstrap.Grant{
		{Actor: actorRef("human", "person"), Permissions: polapi.CounterPermissions},
		{Actor: actorRef("ai", "agent"), Permissions: polapi.CounterPermissions},
		{Actor: actorRef("system", "other"), Permissions: []string{"pol.read"}},
	} {
		g.Scope = w.scope(w.home)
		_, err := w.c.POL.AdvanceCounter(w.provision(g), polapi.AdvanceCounter{IdempotencyKey: w.key(), DocumentType: polapi.DocumentTypeQuote, To: 5, Reason: "no"})
		if code(err) != kernel.CodePermissionDenied {
			t.Errorf("%s: %v", g.Actor, err)
		}
	}
	if got := w.counters(); len(got) != 0 {
		t.Fatalf("counters %q", got)
	}
}

// A counter moved on while people take numbers: no number is issued twice, and none of the values passed
// over is issued by anybody who takes a number after it.
func TestACounterIsMovedOnBetweenIssues(t *testing.T) {
	w := newWorld(t)
	editor, reviewer := w.polActors()
	quote := w.numberSequence(editor, reviewer, "quote.seq", templateSequence(polapi.DocumentTypeQuote, "QT-{seq:4}", polapi.ResetNever, "UTC"))
	const n, to = 12, 500
	numbers, errs := make([]string, n), make([]error, n+1)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			r, err := w.c.POL.IssueNumber(editor, polapi.IssueNumber{IdempotencyKey: "issue." + strconv.Itoa(i), Sequence: quote, BusinessRef: "quote." + strconv.Itoa(i)})
			numbers[i], errs[i] = r.ObjectID, err
		})
	}
	wg.Go(func() {
		_, errs[n] = w.platform.AdvanceCounter(context.Background(), w.tenant, w.home, polapi.DocumentTypeQuote, to, "restore", true)
	})
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	slices.Sort(numbers)
	early, _ := slices.BinarySearch(numbers, "QT-0500") // the numbers taken before the counter moved
	var want []string
	for i := range n {
		value := i + 1
		if i >= early {
			value += to - early
		}
		want = append(want, fmt.Sprintf("QT-%04d", value))
	}
	if !slices.Equal(numbers, want) {
		t.Fatalf("numbers %q, want %q", numbers, want)
	}
}
