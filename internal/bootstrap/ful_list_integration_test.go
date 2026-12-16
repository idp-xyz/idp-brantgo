//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// shipment.list (owner 2026-12-15): a page of the shipments the caller sees, most recently prepared
// first, each with its formal number. A shipment is listed to a caller exactly when shipment.get
// shows it — its owner within the caller's data scope, for the company, the team, the owner, another
// company and another tenant alike — and an entry states what the read by ID shows of it. Each
// filter narrows (status, route, the sales order, the customer, a line's commitment, delivery and
// quality release, the number, the text of the ID or the number, the period of the preparation), the
// cursor pages to the end while shipments are prepared and confirmed, a refused query is audited,
// and a caller without ful.read is refused.
func TestShipmentListFollowsTheReadByID(t *testing.T) {
	w := newGoodsFlow(t).withQuality().withShipments()
	m, merch := w.c.FUL, w.merch
	// An actor of the east team prepares sh.s while it reads the order, and has the own scope since.
	solo := w.provision(goodsGrant(w.world, "gf.solo.ship", "company", "east", goodsOwners))
	_, err := m.PrepareShipment(solo, w.prepareCmd("sh.s", "2", fulapi.DeliveryLineRef{DeliveryID: "dl.a1", LineID: "L1", Version: 1}, "rel.a"))
	w.must(err)
	solo = w.provision(goodsGrant(w.world, "gf.solo.ship", "own", "east", goodsOwners))
	lead := w.provision(goodsGrant(w.world, "gf.lead", "company", "", goodsReaders))
	callers := append([]listCaller{{"the merchandiser", merch}, {"a company reader", lead}, {"the buyer's team", w.buyMate}, {"east's team", w.eastMate},
		{"the author's team", w.mate}, {"an own-scope actor", solo}, {"another own-scope actor", w.solo}, {"another company", w.outside}},
		otherCallers(w.world, "gfs", goodsReaders)...)
	universe := []string{"sh.a", "sh.x", "sh.b", "sh.c", "sh.s"}

	list := func(ctx context.Context, q fulapi.ShipmentListQuery) []string {
		t.Helper()
		p, err := m.ListShipments(ctx, q)
		w.must(err)
		ids := []string{}
		for _, s := range p.Shipments {
			ids = append(ids, s.ShipmentID)
		}
		return ids
	}
	all := func(ctx context.Context) []string { return list(ctx, fulapi.ShipmentListQuery{}) }
	sameSight(t, "shipment", callers, universe, all, func(ctx context.Context, id string) error { _, err := m.GetShipment(ctx, id); return err })
	everything := []string{"sh.s", "sh.c", "sh.b", "sh.x", "sh.a"}
	for name, want := range map[string][]string{"the merchandiser": everything, "the buyer's team": {"sh.b"}, "east's team": {"sh.s", "sh.c"},
		"the author's team": {}, "a company reader": everything, "an own-scope actor": {"sh.s"}, "another own-scope actor": {}, "another company": {},
		"an AI actor of the east team": {"sh.s", "sh.c"}, "a system actor": everything, "another tenant": {}} {
		for _, c := range callers {
			if c.name == name {
				if got := all(c.ctx); !slices.Equal(got, want) {
					t.Errorf("%s lists %v, want %v (most recently prepared first)", name, got, want)
				}
			}
		}
	}

	// Every entry states what the read by ID shows of the shipment.
	page, err := m.ListShipments(merch, fulapi.ShipmentListQuery{})
	w.must(err)
	numbers := map[string]string{}
	for _, e := range page.Shipments {
		v, err := m.GetShipment(merch, e.ShipmentID)
		w.must(err)
		var confirmed, cancelled time.Time
		if v.Confirmation != nil {
			confirmed = v.Confirmation.ConfirmedAt
		}
		if v.Cancellation != nil {
			cancelled = v.Cancellation.CancelledAt
		}
		if e.Number == "" || e.Number != v.Number || e.DocumentProfile != v.DocumentProfile || e.Status != v.Status || e.RowVersion != v.RowVersion ||
			e.Route != v.Route || e.OrderID != v.Order.OrderID || e.OrderRevision != v.Order.OrderRevision || e.CustomerID != v.CustomerID ||
			e.LineCount != int64(len(v.Lines)) || e.OwnerActorID != v.PreparedBy.ID || e.PreparedBy != v.PreparedBy || !e.PreparedAt.Equal(v.PreparedAt) ||
			e.PreparedAt.IsZero() || !e.ConfirmedAt.Equal(confirmed) || !e.CancelledAt.Equal(cancelled) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		numbers[e.ShipmentID] = e.Number
	}
	if a := page.Shipments[4]; a.ShipmentID != "sh.a" || a.Status != fulapi.StatusConfirmed || a.ConfirmedAt.IsZero() || !a.CancelledAt.IsZero() ||
		a.RowVersion != 3 || a.Route != fulapi.RouteSupplierDirect || a.OrderID != w.order.ObjectID || a.CustomerID == "" || a.OwnerActorID != "merch.1" {
		t.Errorf("sh.a is listed %+v", a)
	}
	if x := page.Shipments[3]; x.Status != fulapi.StatusCancelled || x.CancelledAt.IsZero() || !x.ConfirmedAt.IsZero() {
		t.Errorf("sh.x is listed %+v", x)
	}

	// Each filter narrows.
	now := time.Now()
	stamp := func(d time.Duration) string { return kernel.FormatTimestamp(now.Add(d)) }
	customer := page.Shipments[0].CustomerID
	for _, c := range []struct {
		q    fulapi.ShipmentListQuery
		want []string
	}{
		{fulapi.ShipmentListQuery{Status: fulapi.StatusConfirmed}, []string{"sh.a"}},
		{fulapi.ShipmentListQuery{Status: fulapi.StatusCancelled}, []string{"sh.x"}},
		{fulapi.ShipmentListQuery{Status: fulapi.StatusPrepared}, []string{"sh.s", "sh.c", "sh.b"}},
		{fulapi.ShipmentListQuery{Route: fulapi.RouteSupplierDirect}, everything},
		{fulapi.ShipmentListQuery{Route: fulapi.RouteStock}, []string{}},
		{fulapi.ShipmentListQuery{OrderID: w.order.ObjectID}, everything},
		{fulapi.ShipmentListQuery{OrderID: "order.none"}, []string{}},
		{fulapi.ShipmentListQuery{CustomerID: customer}, everything},
		{fulapi.ShipmentListQuery{CustomerID: "customer.none"}, []string{}},
		{fulapi.ShipmentListQuery{CommitmentID: "c.a"}, everything},
		{fulapi.ShipmentListQuery{CommitmentID: "c.b"}, []string{}},
		{fulapi.ShipmentListQuery{DeliveryID: "dl.a1"}, everything},
		{fulapi.ShipmentListQuery{DeliveryID: "dl.b1"}, []string{}},
		{fulapi.ShipmentListQuery{QualityReleaseID: "rel.a"}, everything},
		{fulapi.ShipmentListQuery{QualityReleaseID: "rel.b"}, []string{}},
		{fulapi.ShipmentListQuery{Number: numbers["sh.b"]}, []string{"sh.b"}},
		{fulapi.ShipmentListQuery{Number: "SH-1999-000001"}, []string{}},
		{fulapi.ShipmentListQuery{Search: "SH.X"}, []string{"sh.x"}},
		{fulapi.ShipmentListQuery{Search: strings.ToLower(numbers["sh.c"])}, []string{"sh.c"}},
		{fulapi.ShipmentListQuery{Search: "_"}, []string{}},
		{fulapi.ShipmentListQuery{From: stamp(-time.Hour), Until: stamp(time.Hour)}, everything},
		{fulapi.ShipmentListQuery{From: stamp(time.Hour)}, []string{}},
		{fulapi.ShipmentListQuery{Until: stamp(-time.Hour)}, []string{}},
		{fulapi.ShipmentListQuery{Status: fulapi.StatusConfirmed, Route: fulapi.RouteSupplierDirect, OrderID: w.order.ObjectID, CustomerID: customer,
			CommitmentID: "c.a", DeliveryID: "dl.a1", QualityReleaseID: "rel.a", Number: numbers["sh.a"], Search: "sh.", From: stamp(-time.Hour),
			Until: stamp(time.Hour)}, []string{"sh.a"}},
	} {
		if got := list(merch, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// A filter does not widen the sight: the buyer's team asks for the merchandiser's.
	if got := list(w.buyMate, fulapi.ShipmentListQuery{Status: fulapi.StatusConfirmed}); len(got) != 0 {
		t.Errorf("the buyer's team lists the merchandiser's shipment by its status: %v", got)
	}

	// Paging, two at a time, while shipments change: after the first page a shipment is prepared (it
	// is in front of the cursor) and one not yet returned is cancelled (it keeps its place) — the
	// pages that follow hold every shipment not yet returned, once, and the last has no cursor.
	p, err := m.ListShipments(merch, fulapi.ShipmentListQuery{Limit: 2})
	w.must(err)
	paged, after := []string{}, p.Next
	for _, s := range p.Shipments {
		paged = append(paged, s.ShipmentID)
	}
	_, err = m.PrepareShipment(merch, w.prepareCmd("sh.new", "1", fulapi.DeliveryLineRef{DeliveryID: "dl.a1", LineID: "L1", Version: 1}, "rel.a"))
	w.must(err)
	_, err = m.CancelShipment(w.buyer, fulapi.CancelShipment{IdempotencyKey: w.key(), ShipmentID: "sh.b", ExpectedVersion: 1, Reason: "合成：改期"})
	w.must(err)
	for range 5 {
		if after == "" {
			break
		}
		p, err = m.ListShipments(merch, fulapi.ShipmentListQuery{Limit: 2, After: after})
		w.must(err)
		for _, s := range p.Shipments {
			paged = append(paged, s.ShipmentID)
		}
		after = p.Next
	}
	if !slices.Equal(paged, everything) || after != "" {
		t.Errorf("paged %v, last cursor %q", paged, after)
	}
	if got := all(merch); !slices.Equal(got, append([]string{"sh.new"}, everything...)) {
		t.Errorf("after the changes the list is %v", got)
	}
	if p, err := m.ListShipments(merch, fulapi.ShipmentListQuery{Limit: 6}); err != nil || len(p.Shipments) != 6 || p.Next != "" {
		t.Errorf("a page that holds them all: %+v %v", p, err)
	}

	// Refusals, each audited; a caller without ful.read.
	bad := []fulapi.ShipmentListQuery{{Status: "booked"}, {Route: "air"}, {OrderID: "has space"}, {CustomerID: "a b"}, {CommitmentID: "c/1"},
		{DeliveryID: "-d"}, {QualityReleaseID: "r r"}, {Number: "sh-1"}, {Search: "a\x01b"}, {Search: strings.Repeat("x", kernel.MaxSearchText+1)},
		{From: "2026-01-01"}, {Until: "soon"}, {From: "2026-02-01T00:00:00Z", Until: "2026-02-01T00:00:00Z"}, {After: "x"},
		{Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = m.ListShipments(merch, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = m.ListShipments(w.none, fulapi.ShipmentListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	trail, err := m.Audit(lead)
	w.must(err)
	if refused, read := auditedList(trail, fulapi.CommandListShipments); refused != len(bad) || read == 0 {
		t.Errorf("%d refused (want %d) and %d answered shipment.list entries in the audit trail", refused, len(bad), read)
	}
}
