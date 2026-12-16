//go:build integration

package bootstrap_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// followsRead fails unless a list gives each caller every object of universe as its read by ID
// decides it: absent when the read answers NOT_FOUND, in full when it shows the object, restricted
// when it refuses any other way (REFERENCE_INVALID: an upstream the caller no longer reads;
// PERMISSION_DENIED: an upstream that refuses the caller outright). list returns the IDs listed and
// whether each is restricted. This is the rule of the list reads: a list never shows a caller what
// the read by ID hides.
func followsRead(t *testing.T, what string, callers []listCaller, universe []string, list func(context.Context) map[string]bool,
	get func(context.Context, string) error) {
	t.Helper()
	for _, c := range callers {
		listed := list(c.ctx)
		for _, id := range universe {
			restricted, in := listed[id]
			switch answer := code(get(c.ctx, id)); answer {
			case kernel.CodeNotFound:
				if in {
					t.Errorf("%s %s for %s: listed, the read by ID answers NOT_FOUND", what, id, c.name)
				}
			case "OK":
				if !in || restricted {
					t.Errorf("%s %s for %s: the read by ID shows it, the list has it %v restricted %v", what, id, c.name, in, restricted)
				}
			case kernel.CodeReferenceInvalid, kernel.CodePermissionDenied:
				if !in || !restricted {
					t.Errorf("%s %s for %s: the read by ID answers %s, the list has it %v restricted %v", what, id, c.name, answer, in, restricted)
				}
			default:
				t.Errorf("%s %s for %s: the read by ID answers %s", what, id, c.name, answer)
			}
		}
		for id := range listed {
			if !slices.Contains(universe, id) {
				t.Errorf("%s: %s is listed %s, which the test does not know", what, c.name, id)
			}
		}
	}
}

// auditedList counts, in trail, the refused and the answered entries of the list command.
func auditedList(trail []kernel.AuditEntry, command string) (refused, read int) {
	for _, e := range trail {
		switch {
		case e.Command == command && e.ObjectID == "" && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == command && e.ObjectID == "" && e.Outcome == "read":
			read++
		}
	}
	return refused, read
}

func versionPtr(n int64) *int64 { return &n }

func deref(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

// purchase.commitment.list, supplier_delivery.list and purchase.draft.list as pages (owner
// 2026-12-15): each lists a caller exactly the objects its read by ID does not answer NOT_FOUND for
// — the owner within the caller's data scope, for the company, the team, the owner, another company
// and another tenant alike — in full when the read by ID shows the object and restricted, with
// nothing but its ID, owner and time, when the read by ID answers REFERENCE_INVALID because the
// caller does not read the order in TRD. A full entry states what the read by ID shows. Each filter
// narrows, the cursor pages to the end while rows change, a refused query is audited, and a caller
// without pur.read is refused.
func TestPurchaseListsFollowTheReadsByID(t *testing.T) {
	w := newGoodsFlow(t)
	author, m := w.author, w.c.PUR
	callers := append([]listCaller{{"the author", author}, {"the buyer", w.buyer}, {"east", w.east}, {"the author's team", w.mate},
		{"the buyer's team", w.buyMate}, {"east's team", w.eastMate}, {"an own-scope actor", w.solo}, {"another company", w.outside}},
		otherCallers(w.world, "gf", goodsReaders)...)

	// Sight: what is listed, and whether in full, follows the read by ID.
	commitments := func(ctx context.Context, q purapi.CommitmentListQuery) []purapi.CommitmentSummary {
		t.Helper()
		p, err := m.ListCommitments(ctx, q)
		w.must(err)
		return p.Commitments
	}
	deliveries := func(ctx context.Context, q purapi.DeliveryListQuery) []purapi.DeliverySummary {
		t.Helper()
		p, err := m.ListDeliveries(ctx, q)
		w.must(err)
		return p.Deliveries
	}
	drafts := func(ctx context.Context, q purapi.DraftListQuery) []purapi.DraftSummary {
		t.Helper()
		p, err := m.ListDrafts(ctx, q)
		w.must(err)
		return p.Drafts
	}
	followsRead(t, "commitment", callers, []string{"c.a0", "c.a", "c.b", "c.c"}, func(ctx context.Context) map[string]bool {
		out := map[string]bool{}
		for _, e := range commitments(ctx, purapi.CommitmentListQuery{}) {
			out[e.CommitmentID] = e.Restricted
		}
		return out
	}, func(ctx context.Context, id string) error { _, err := m.GetCommitment(ctx, id); return err })
	followsRead(t, "delivery", callers, []string{"dl.a1", "dl.a2", "dl.b1"}, func(ctx context.Context) map[string]bool {
		out := map[string]bool{}
		for _, e := range deliveries(ctx, purapi.DeliveryListQuery{}) {
			out[e.DeliveryID] = e.Restricted
		}
		return out
	}, func(ctx context.Context, id string) error { _, err := m.GetDelivery(ctx, id); return err })
	followsRead(t, "draft", callers, []string{"draft.a", "draft.b", "draft.c", "draft.v"}, func(ctx context.Context) map[string]bool {
		out := map[string]bool{}
		for _, e := range drafts(ctx, purapi.DraftListQuery{}) {
			out[e.DraftID] = e.Restricted
		}
		return out
	}, func(ctx context.Context, id string) error { _, err := m.GetDraft(ctx, id); return err })

	// Who is listed what, most recently changed first; the teams of the buyer and of east see their
	// own team's objects and do not read the author's order: restricted.
	ids := func(es []purapi.CommitmentSummary) (out []string) {
		for _, e := range es {
			out = append(out, e.CommitmentID+map[bool]string{true: " restricted", false: ""}[e.Restricted])
		}
		return out
	}
	for _, c := range []struct {
		name string
		want []string
	}{{"the author", []string{"c.c", "c.b", "c.a", "c.a0"}}, {"the buyer", []string{"c.c", "c.b", "c.a", "c.a0"}},
		{"the author's team", []string{"c.a", "c.a0"}}, {"the buyer's team", []string{"c.b restricted"}},
		{"east's team", []string{"c.c restricted"}}, {"an own-scope actor", nil}, {"another company", nil},
		{"an AI actor of the east team", []string{"c.c restricted"}}, {"a system actor", []string{"c.c", "c.b", "c.a", "c.a0"}}, {"another tenant", nil}} {
		for _, caller := range callers {
			if caller.name == c.name {
				if got := ids(commitments(caller.ctx, purapi.CommitmentListQuery{})); !slices.Equal(got, c.want) {
					t.Errorf("%s lists %v, want %v", c.name, got, c.want)
				}
			}
		}
	}
	// A restricted entry holds nothing but what identifies it.
	for _, e := range commitments(w.buyMate, purapi.CommitmentListQuery{}) {
		if only := (purapi.CommitmentSummary{CommitmentID: "c.b", Restricted: true, OwnerActorID: "gf.buyer", UpdatedAt: e.UpdatedAt}); !reflect.DeepEqual(e, only) || e.UpdatedAt.IsZero() {
			t.Errorf("the restricted commitment: %+v", e)
		}
	}
	for _, e := range deliveries(w.buyMate, purapi.DeliveryListQuery{}) {
		if only := (purapi.DeliverySummary{DeliveryID: "dl.b1", Restricted: true, OwnerActorID: "gf.buyer", UpdatedAt: e.UpdatedAt}); !reflect.DeepEqual(e, only) || e.UpdatedAt.IsZero() {
			t.Errorf("the restricted delivery: %+v", e)
		}
	}
	if es := drafts(w.eastMate, purapi.DraftListQuery{}); len(es) != 2 || !reflect.DeepEqual(es[1], purapi.DraftSummary{DraftID: "draft.c", Restricted: true,
		OwnerActorID: "gf.east", PreparedAt: es[1].PreparedAt}) || es[0].DraftID != "draft.v" || !es[0].Restricted || es[1].PreparedAt.IsZero() {
		t.Errorf("the restricted drafts: %+v", es)
	}

	// Every full entry states what the read by ID shows.
	for _, e := range commitments(author, purapi.CommitmentListQuery{}) {
		v, err := m.GetCommitment(author, e.CommitmentID)
		w.must(err)
		if e.Restricted || e.PONumber != v.PONumber || e.Status != v.Status || deref(e.RowVersion) != v.RowVersion || deref(e.Revision) != v.Revision ||
			e.DraftID != v.DraftID || e.OrderID != v.OrderID || e.SupplierID != v.SupplierID || e.Currency != v.Currency ||
			!e.SupplyValidUntil.Equal(v.SupplyValidUntil) || !e.ValidUntil.Equal(v.ValidUntil) || e.OwnerActorID != v.RequestedBy.ID ||
			!e.RequestedAt.Equal(v.RequestedAt) || !e.DecidedAt.Equal(v.DecidedAt) || !e.IssuedAt.Equal(v.IssuedAt) || !e.SentAt.Equal(v.SentAt) ||
			!e.CancelledAt.Equal(v.CancelledAt) || e.UpdatedAt.IsZero() || e.SupplierID == "" || e.RequestedAt.IsZero() {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	all := commitments(author, purapi.CommitmentListQuery{})
	if a := all[2]; a.CommitmentID != "c.a" || a.Status != purapi.CommitmentConfirmed || a.PONumber == "" || a.IssuedAt.IsZero() || a.SentAt.IsZero() ||
		a.DecidedAt.IsZero() || a.ValidUntil.IsZero() || a.DraftID != "draft.a" || a.OwnerActorID == "" {
		t.Errorf("c.a is listed %+v", a)
	}
	if a := all[3]; a.Status != purapi.CommitmentRejected || a.PONumber != "" || !a.IssuedAt.IsZero() || a.DecidedAt.IsZero() || !a.ValidUntil.IsZero() {
		t.Errorf("c.a0 is listed %+v", a)
	}
	for _, e := range deliveries(author, purapi.DeliveryListQuery{}) {
		v, err := m.GetDelivery(author, e.DeliveryID)
		w.must(err)
		latest := v.Versions[len(v.Versions)-1]
		verified, pending := versionPtr(v.VerifiedVersion), versionPtr(v.PendingVersion)
		if v.VerifiedVersion == 0 {
			verified = nil
		}
		if v.PendingVersion == 0 {
			pending = nil
		}
		if e.Restricted || e.Number != v.Number || e.Status != v.Status || deref(e.RowVersion) != v.RowVersion || e.CommitmentID != v.CommitmentID ||
			e.PONumber != v.PONumber || e.PONumber == "" || e.OrderID != v.OrderID || e.SupplierID != v.SupplierID ||
			deref(e.LatestVersion) != v.LatestVersion || !reflect.DeepEqual(e.VerifiedVersion, verified) || !reflect.DeepEqual(e.PendingVersion, pending) ||
			e.HandoverPlace != latest.HandoverPlace || !e.HandedOverAt.Equal(latest.HandedOverAt) || e.SupplierReference != latest.SupplierReference ||
			e.CreatedAt.IsZero() || e.UpdatedAt.Before(e.CreatedAt) || e.OwnerActorID == "" {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	dls := deliveries(author, purapi.DeliveryListQuery{})
	if len(dls) != 3 || dls[0].DeliveryID != "dl.b1" || dls[0].Status != purapi.DeliveryRecorded || deref(dls[0].PendingVersion) != 1 || dls[0].Number != "" ||
		dls[1].DeliveryID != "dl.a2" || dls[1].Status != purapi.DeliveryRejected || dls[1].PendingVersion != nil ||
		dls[2].DeliveryID != "dl.a1" || dls[2].Status != purapi.DeliveryVerified || dls[2].Number == "" || deref(dls[2].VerifiedVersion) != 1 ||
		deref(dls[2].PendingVersion) != 2 || deref(dls[2].LatestVersion) != 2 || dls[2].HandoverPlace != "CNNGB" || dls[2].SupplierReference != "DN-2026-17" {
		t.Errorf("the deliveries are listed %+v", dls)
	}
	for _, e := range drafts(author, purapi.DraftListQuery{}) {
		v, err := m.GetDraft(author, e.DraftID)
		w.must(err)
		if e.Restricted || e.Status != v.Status || deref(e.RowVersion) != v.RowVersion || e.OrderID != v.OrderID || deref(e.OrderRevision) != v.OrderRevision ||
			e.SupplierID != v.SupplierID || e.Currency != v.Currency || deref(e.LineCount) != int64(len(v.Lines)) ||
			!e.SupplyValidUntil.Equal(v.SupplyValidUntil) || e.OwnerActorID != v.PreparedBy.ID || !e.PreparedAt.Equal(v.PreparedAt) ||
			!e.VoidedAt.Equal(v.VoidedAt) || e.PreparedAt.IsZero() || (e.Status == purapi.StatusVoided) == e.VoidedAt.IsZero() {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}

	// Each filter narrows.
	now := time.Now()
	stamp := func(d time.Duration) string { return kernel.FormatTimestamp(now.Add(d)) }
	po := all[2].PONumber
	for _, c := range []struct {
		q    purapi.CommitmentListQuery
		want []string
	}{
		{purapi.CommitmentListQuery{Status: purapi.CommitmentConfirmed}, []string{"c.a"}},
		{purapi.CommitmentListQuery{Status: purapi.CommitmentIssued}, []string{"c.b"}},
		{purapi.CommitmentListQuery{Status: purapi.CommitmentRequested}, []string{"c.c"}},
		{purapi.CommitmentListQuery{Status: purapi.CommitmentRejected}, []string{"c.a0"}},
		{purapi.CommitmentListQuery{Status: purapi.CommitmentCancelled}, nil},
		{purapi.CommitmentListQuery{SupplierID: all[0].SupplierID}, []string{"c.c", "c.b", "c.a", "c.a0"}},
		{purapi.CommitmentListQuery{SupplierID: "supplier.none"}, nil},
		{purapi.CommitmentListQuery{OrderID: w.order.ObjectID}, []string{"c.c", "c.b", "c.a", "c.a0"}},
		{purapi.CommitmentListQuery{OrderID: "order.none"}, nil},
		{purapi.CommitmentListQuery{DraftID: "draft.a"}, []string{"c.a", "c.a0"}},
		{purapi.CommitmentListQuery{Number: po}, []string{"c.a"}},
		{purapi.CommitmentListQuery{Number: "PO-NONE"}, nil},
		{purapi.CommitmentListQuery{Search: "C.A"}, []string{"c.a", "c.a0"}},
		{purapi.CommitmentListQuery{Search: strings.ToLower(po)}, []string{"c.a"}},
		{purapi.CommitmentListQuery{Search: "%"}, nil},
		{purapi.CommitmentListQuery{From: stamp(-time.Hour), Until: stamp(time.Hour)}, []string{"c.c", "c.b", "c.a", "c.a0"}},
		{purapi.CommitmentListQuery{From: stamp(time.Hour)}, nil},
		{purapi.CommitmentListQuery{Until: stamp(-time.Hour)}, nil},
		{purapi.CommitmentListQuery{Status: purapi.CommitmentConfirmed, SupplierID: all[0].SupplierID, OrderID: w.order.ObjectID, DraftID: "draft.a",
			Number: po, Search: "c.a", From: stamp(-time.Hour), Until: stamp(time.Hour)}, []string{"c.a"}},
	} {
		if got := ids(commitments(author, c.q)); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	number := dls[2].Number
	for _, c := range []struct {
		q    purapi.DeliveryListQuery
		want []string
	}{
		{purapi.DeliveryListQuery{Status: purapi.DeliveryVerified}, []string{"dl.a1"}},
		{purapi.DeliveryListQuery{Status: purapi.DeliveryRejected}, []string{"dl.a2"}},
		{purapi.DeliveryListQuery{Status: purapi.DeliveryRecorded}, []string{"dl.b1"}},
		{purapi.DeliveryListQuery{Pending: true}, []string{"dl.b1", "dl.a1"}},
		{purapi.DeliveryListQuery{Pending: true, Status: purapi.DeliveryVerified}, []string{"dl.a1"}},
		{purapi.DeliveryListQuery{CommitmentID: "c.a"}, []string{"dl.a2", "dl.a1"}},
		{purapi.DeliveryListQuery{CommitmentID: "c.c"}, nil},
		{purapi.DeliveryListQuery{SupplierID: dls[0].SupplierID}, []string{"dl.b1", "dl.a2", "dl.a1"}},
		{purapi.DeliveryListQuery{SupplierID: "supplier.none"}, nil},
		{purapi.DeliveryListQuery{OrderID: w.order.ObjectID}, []string{"dl.b1", "dl.a2", "dl.a1"}},
		{purapi.DeliveryListQuery{OrderID: "order.none"}, nil},
		{purapi.DeliveryListQuery{Number: number}, []string{"dl.a1"}},
		{purapi.DeliveryListQuery{Number: "SDN-1999-000001"}, nil},
		{purapi.DeliveryListQuery{Search: "A2"}, []string{"dl.a2"}},
		{purapi.DeliveryListQuery{Search: strings.ToLower(number)}, []string{"dl.a1"}},
		{purapi.DeliveryListQuery{From: stamp(-time.Hour), Until: stamp(time.Hour)}, []string{"dl.b1", "dl.a2", "dl.a1"}},
		{purapi.DeliveryListQuery{From: stamp(time.Hour)}, nil},
		{purapi.DeliveryListQuery{Status: purapi.DeliveryVerified, Pending: true, CommitmentID: "c.a", SupplierID: dls[0].SupplierID,
			OrderID: w.order.ObjectID, Number: number, Search: "dl", From: stamp(-time.Hour), Until: stamp(time.Hour)}, []string{"dl.a1"}},
	} {
		var got []string
		for _, e := range deliveries(author, c.q) {
			got = append(got, e.DeliveryID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	supplier := all[0].SupplierID
	for _, c := range []struct {
		q    purapi.DraftListQuery
		want []string
	}{
		{purapi.DraftListQuery{}, []string{"draft.v", "draft.c", "draft.b", "draft.a"}},
		{purapi.DraftListQuery{Status: purapi.StatusVoided}, []string{"draft.v"}},
		{purapi.DraftListQuery{Status: purapi.StatusPrepared}, []string{"draft.c", "draft.b", "draft.a"}},
		{purapi.DraftListQuery{SupplierID: supplier}, []string{"draft.v", "draft.c", "draft.b", "draft.a"}},
		{purapi.DraftListQuery{SupplierID: "supplier.none"}, nil},
		{purapi.DraftListQuery{OrderID: w.order.ObjectID, Search: "T.B"}, []string{"draft.b"}},
		{purapi.DraftListQuery{OrderID: "order.none"}, nil},
		{purapi.DraftListQuery{From: stamp(-time.Hour), Until: stamp(time.Hour)}, []string{"draft.v", "draft.c", "draft.b", "draft.a"}},
		{purapi.DraftListQuery{Until: stamp(-time.Hour)}, nil},
	} {
		var got []string
		for _, e := range drafts(author, c.q) {
			got = append(got, e.DraftID)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// A filter does not widen the sight: east's team asks for the author's.
	if got := commitments(w.eastMate, purapi.CommitmentListQuery{DraftID: "draft.a"}); len(got) != 0 {
		t.Errorf("east's team lists the author's commitments by their draft: %+v", got)
	}
	if got := deliveries(w.eastMate, purapi.DeliveryListQuery{CommitmentID: "c.a"}); len(got) != 0 {
		t.Errorf("east's team lists the author's deliveries by their commitment: %+v", got)
	}

	// Paging, one at a time, while rows change: after the first page the supplier confirms c.b (it
	// moves to the front, behind the cursor) — the pages that follow hold every commitment not yet
	// returned, once, and the last has no cursor.
	p, err := m.ListCommitments(author, purapi.CommitmentListQuery{Limit: 1})
	w.must(err)
	if len(p.Commitments) != 1 || p.Commitments[0].CommitmentID != "c.c" || p.Next == "" {
		t.Fatalf("the first page: %+v", p)
	}
	_, err = w.px.p.confirm(w.buyer, "c.b", 3, "")
	w.must(err)
	paged, after := []string{"c.c"}, p.Next
	for range 5 {
		p, err = m.ListCommitments(author, purapi.CommitmentListQuery{Limit: 1, After: after})
		w.must(err)
		paged = append(paged, ids(p.Commitments)...)
		if after = p.Next; after == "" {
			break
		}
	}
	if !slices.Equal(paged, []string{"c.c", "c.a", "c.a0"}) || after != "" {
		t.Errorf("paged %v, last cursor %q", paged, after)
	}
	if got := ids(commitments(author, purapi.CommitmentListQuery{})); !slices.Equal(got, []string{"c.b", "c.c", "c.a", "c.a0"}) {
		t.Errorf("after the confirmation the list is %v", got)
	}
	if p, err := m.ListCommitments(author, purapi.CommitmentListQuery{Limit: 4}); err != nil || len(p.Commitments) != 4 || p.Next != "" {
		t.Errorf("a page that holds them all: %+v %v", p, err)
	}
	var pagedDeliveries, pagedDrafts []string
	for after = ""; ; {
		p, err := m.ListDeliveries(author, purapi.DeliveryListQuery{Limit: 2, After: after})
		w.must(err)
		for _, e := range p.Deliveries {
			pagedDeliveries = append(pagedDeliveries, e.DeliveryID)
		}
		if after = p.Next; after == "" {
			break
		}
	}
	for after = ""; ; {
		p, err := m.ListDrafts(author, purapi.DraftListQuery{Limit: 3, After: after})
		w.must(err)
		for _, e := range p.Drafts {
			pagedDrafts = append(pagedDrafts, e.DraftID)
		}
		if after = p.Next; after == "" {
			break
		}
	}
	if !slices.Equal(pagedDeliveries, []string{"dl.b1", "dl.a2", "dl.a1"}) || !slices.Equal(pagedDrafts, []string{"draft.v", "draft.c", "draft.b", "draft.a"}) {
		t.Errorf("paged deliveries %v, drafts %v", pagedDeliveries, pagedDrafts)
	}

	// Refusals, each audited; a caller without pur.read.
	long := strings.Repeat("x", kernel.MaxSearchText+1)
	badCommitments := []purapi.CommitmentListQuery{{Status: purapi.CommitmentStateExpired}, {SupplierID: "a b"}, {OrderID: "-x"}, {DraftID: "d/1"},
		{Number: long}, {Search: "a\x01b"}, {From: "2026-01-01"}, {Until: "yesterday"},
		{From: "2026-02-01T00:00:00Z", Until: "2026-02-01T00:00:00Z"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range badCommitments {
		if _, err = m.ListCommitments(author, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	badDeliveries := []purapi.DeliveryListQuery{{Status: purapi.DeliverySuperseded}, {CommitmentID: "a b"}, {SupplierID: "a b"}, {OrderID: "-x"},
		{Number: "sdn-1"}, {Search: long}, {From: "x"}, {From: "2026-02-02T00:00:00Z", Until: "2026-02-01T00:00:00Z"}, {After: "x"}, {Limit: -1}}
	for _, q := range badDeliveries {
		if _, err = m.ListDeliveries(author, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	badDrafts := []purapi.DraftListQuery{{Status: purapi.StatusSupplyExpired}, {SupplierID: "a b"}, {OrderID: "-x"}, {Search: " "}, {Until: "x"},
		{After: "x"}, {Limit: kernel.MaxListPage + 1}}
	for _, q := range badDrafts {
		if _, err = m.ListDrafts(author, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = m.ListCommitments(w.none, purapi.CommitmentListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = m.ListDeliveries(w.none, purapi.DeliveryListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = m.ListDrafts(w.none, purapi.DraftListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	trail, err := m.Audit(author)
	w.must(err)
	for command, bad := range map[string]int{purapi.CommandGetOrderCommitments: len(badCommitments), purapi.CommandGetCommitmentDeliveries: len(badDeliveries),
		purapi.CommandListDrafts: len(badDrafts)} {
		if refused, read := auditedList(trail, command); refused != bad || read == 0 {
			t.Errorf("%s: %d refused (want %d) and %d answered entries in the audit trail", command, refused, bad, read)
		}
	}
}
