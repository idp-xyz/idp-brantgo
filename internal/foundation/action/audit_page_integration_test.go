//go:build integration

package action_test

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The page of an audit trail of a few hundred entries: most recently recorded first, every entry once whatever the
// page size, each filter as the whole trail filtered by hand, a period with its start and without its end. A refused
// query and a reading of the trail leave no entry, another company reads its own trail alone, and nobody reads it
// without the read command's permission.
func TestAuditPage(t *testing.T) {
	r := newRig(t)
	r.grant(other, "note.save", "note.read")
	for i := range 60 {
		id := fmt.Sprintf("note.%d", i%7)
		author := human
		if i%7%3 == 0 {
			author = other
		}
		ctx := action.WithCorrelation(r.as(author), fmt.Sprintf("corr.%d", i%11))
		if _, err := r.save(ctx, fmt.Sprintf("k%d", i), id, "text", int64(i/7)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.save(ctx, fmt.Sprintf("k%d", i), id, "text", int64(i/7)); err != nil { // replayed
			t.Fatal(err)
		}
		if _, err := r.save(ctx, fmt.Sprintf("late%d", i), id, "text", 99); code(err) != kernel.CodeVersionConflict {
			t.Fatal(err)
		}
		for range 2 {
			if err := r.ledger.Read(ctx, "note.get", id, func(context.Context, bentopg.Executor, authorization.Decision) error { return nil }); err != nil {
				t.Fatal(err)
			}
		}
	}
	trail, err := r.ledger.Audit(r.as(human), "note.get")
	if err != nil || len(trail) != 300 {
		t.Fatalf("the trail has %d entries, %v", len(trail), err)
	}
	slices.Reverse(trail)
	if !slices.IsSortedFunc(trail, func(a, b action.AuditEntry) int { return b.RecordedAt.Compare(a.RecordedAt) }) {
		t.Fatal("the fixture's entries were recorded in another order than their numbers")
	}
	// read pages through the query's answer.
	read := func(q kernel.AuditQuery) []action.AuditEntry {
		t.Helper()
		var out []action.AuditEntry
		for {
			page, err := r.ledger.AuditPage(r.as(human), "note.get", q)
			if err != nil {
				t.Fatalf("%+v: %v", q, err)
			}
			if size := kernel.ListSize(q.Limit); len(page.Entries) > size || (page.Next != "" && len(page.Entries) != size) {
				t.Fatalf("%+v: a page of %d entries, next %q", q, len(page.Entries), page.Next)
			}
			out = append(out, page.Entries...)
			if page.Next == "" {
				return out
			}
			q.After = page.Next
		}
	}
	from, until := trail[220].RecordedAt, trail[90].RecordedAt
	for _, c := range []struct {
		q    kernel.AuditQuery
		keep func(action.AuditEntry) bool
		min  int
	}{
		{kernel.AuditQuery{}, func(action.AuditEntry) bool { return true }, 300},
		{kernel.AuditQuery{ActorID: other.ID}, func(e action.AuditEntry) bool { return e.Actor == other }, 100},
		{kernel.AuditQuery{ObjectID: "note.3"}, func(e action.AuditEntry) bool { return e.ObjectID == "note.3" }, 40},
		{kernel.AuditQuery{Command: "note.get"}, func(e action.AuditEntry) bool { return e.Command == "note.get" }, 120},
		{kernel.AuditQuery{Outcomes: []string{"rejected"}}, func(e action.AuditEntry) bool { return e.Outcome == "rejected" && e.Code == kernel.CodeVersionConflict }, 60},
		{kernel.AuditQuery{Outcomes: []string{"replayed"}}, func(e action.AuditEntry) bool { return e.Outcome == "replayed" }, 60},
		{kernel.AuditQuery{Outcomes: []string{"replayed", "rejected"}}, func(e action.AuditEntry) bool { return e.Outcome == "replayed" || e.Outcome == "rejected" }, 120},
		{kernel.AuditQuery{CorrelationID: "corr.4"}, func(e action.AuditEntry) bool { return e.CorrelationID == "corr.4" }, 25},
		{kernel.AuditQuery{From: kernel.FormatTimestamp(from), Until: kernel.FormatTimestamp(until)},
			func(e action.AuditEntry) bool { return !e.RecordedAt.Before(from) && e.RecordedAt.Before(until) }, 100},
		{kernel.AuditQuery{ActorID: human.ID, Command: "note.save", Outcomes: []string{"succeeded"}, Until: kernel.FormatTimestamp(until)}, func(e action.AuditEntry) bool {
			return e.Actor == human && e.Command == "note.save" && e.Outcome == "succeeded" && e.RecordedAt.Before(until)
		}, 10},
		{kernel.AuditQuery{ActorID: "nobody"}, func(action.AuditEntry) bool { return false }, 0},
	} {
		var want []action.AuditEntry
		for _, e := range trail {
			if c.keep(e) {
				want = append(want, e)
			}
		}
		if len(want) < c.min {
			t.Fatalf("%+v: the fixture has %d such entries", c.q, len(want))
		}
		for _, limit := range []int{0, 7, 200} {
			c.q.Limit, c.q.After = limit, ""
			if got := read(c.q); !reflect.DeepEqual(got, want) {
				t.Errorf("%+v: %d entries, want %d", c.q, len(got), len(want))
			}
		}
	}

	next := kernel.ListCursor{At: time.Now(), ID: "note.1"}.String()
	for _, c := range []struct {
		path string
		q    kernel.AuditQuery
	}{
		{"/actor_id", kernel.AuditQuery{ActorID: "a b"}}, {"/object_id", kernel.AuditQuery{ObjectID: "-"}}, {"/command", kernel.AuditQuery{Command: "note save"}},
		{"/outcome", kernel.AuditQuery{Outcomes: []string{"refused"}}}, {"/outcome", kernel.AuditQuery{Outcomes: []string{"read", ""}}},
		{"/outcome", kernel.AuditQuery{Outcomes: []string{"read", "rejected", "read"}}}, {"/correlation_id", kernel.AuditQuery{CorrelationID: "%"}},
		{"/from", kernel.AuditQuery{From: "2026-12-22"}}, {"/until", kernel.AuditQuery{From: "2026-12-22T00:00:00Z", Until: "2026-12-22T00:00:00Z"}},
		{"/after", kernel.AuditQuery{After: next}}, {"/limit", kernel.AuditQuery{Limit: 201}},
	} {
		_, err := r.ledger.AuditPage(r.as(human), "note.get", c.q)
		if rej, ok := kernel.AsRejection(err); !ok || rej.Code != kernel.CodeSchemaInvalid || len(rej.Fields) != 1 || rej.Fields[0].Path != c.path {
			t.Errorf("%+v: %v, want SCHEMA_INVALID at %s", c.q, err, c.path)
		}
	}
	r.grant(other, "note.save")
	if _, err := r.ledger.AuditPage(r.as(other), "note.get", kernel.AuditQuery{}); code(err) != kernel.CodePermissionDenied {
		t.Errorf("without the permission: %v", err)
	}
	if n := len(r.audit()); n != 300 {
		t.Errorf("reading the trail left %d entries", n-300)
	}

	mine := r.scope
	r.scope = kernel.Scope{Tenant: mine.Tenant, Company: kernel.CompanyID(pgtest.UniqueID(t, "company."))}
	r.grant(human, "note.read")
	if page, err := r.ledger.AuditPage(r.as(human), "note.get", kernel.AuditQuery{}); err != nil || len(page.Entries) != 0 || page.Next != "" {
		t.Errorf("another company reads %d entries, %v", len(page.Entries), err)
	}
}
