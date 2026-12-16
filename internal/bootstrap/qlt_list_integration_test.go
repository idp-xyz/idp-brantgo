//go:build integration

package bootstrap_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// inspection.list and quality_release.list (owner 2026-12-15): each lists a caller exactly the
// objects its read by ID does not answer NOT_FOUND for — the owner within the caller's data scope,
// for the company, the team, the owner, another company and another tenant alike — in full when the
// read by ID shows the object, and restricted, with nothing but its ID, owner and time, when the read
// by ID refuses: REFERENCE_INVALID because the caller does not read the subject in PUR (east's team,
// whose inspection is of the author's commitment) or a source the inspection cites (the buyer's
// team, of an inspection that cites another team's evidence), PERMISSION_DENIED because the caller may not read
// the sources an inspection cites (a reader without evd.read, whose releases are still listed in
// full: a release cites no source). A full entry states what the read by ID shows. Each filter
// narrows, the cursor pages to the end while rows change, a refused query is audited, and a caller
// without qlt.read is refused.
func TestQualityListsFollowTheReadsByID(t *testing.T) {
	w := newGoodsFlow(t).withQuality()
	m, qc := w.c.QLT, w.qc
	lead := w.provision(goodsGrant(w.world, "gf.lead", "company", "", goodsReaders))
	noEvd := w.provision(goodsGrant(w.world, "gf.noevd", "team", "buy", []string{qltapi.PermissionRead, "pur.read", "trd.read"}))
	callers := append([]listCaller{{"the inspector", qc}, {"a company reader", lead}, {"the buyer", w.buyer}, {"the buyer's team", w.buyMate},
		{"east's team", w.eastMate}, {"the author's team", w.mate}, {"the buyer's team without evd.read", noEvd}, {"an own-scope actor", w.solo},
		{"another company", w.outside}}, otherCallers(w.world, "gfq", goodsReaders)...)

	inspections := func(ctx context.Context, q qltapi.InspectionListQuery) []qltapi.InspectionSummary {
		t.Helper()
		p, err := m.ListInspections(ctx, q)
		w.must(err)
		return p.Inspections
	}
	releases := func(ctx context.Context, q qltapi.ReleaseListQuery) []qltapi.ReleaseSummary {
		t.Helper()
		p, err := m.ListReleases(ctx, q)
		w.must(err)
		return p.Releases
	}
	followsRead(t, "inspection", callers, []string{"insp.a", "insp.b0", "insp.b", "insp.e"}, func(ctx context.Context) map[string]bool {
		out := map[string]bool{}
		for _, e := range inspections(ctx, qltapi.InspectionListQuery{}) {
			out[e.InspectionID] = e.Restricted
		}
		return out
	}, func(ctx context.Context, id string) error { _, err := m.GetInspection(ctx, id); return err })
	followsRead(t, "release", callers, []string{"rel.a", "rel.b", "rel.e"}, func(ctx context.Context) map[string]bool {
		out := map[string]bool{}
		for _, e := range releases(ctx, qltapi.ReleaseListQuery{}) {
			out[e.ReleaseID] = e.Restricted
		}
		return out
	}, func(ctx context.Context, id string) error { _, err := m.GetRelease(ctx, id); return err })

	mark := map[bool]string{true: " restricted", false: ""}
	inspectionIDs := func(es []qltapi.InspectionSummary) (out []string) {
		for _, e := range es {
			out = append(out, e.InspectionID+mark[e.Restricted])
		}
		return out
	}
	releaseIDs := func(es []qltapi.ReleaseSummary) (out []string) {
		for _, e := range es {
			out = append(out, e.ReleaseID+mark[e.Restricted])
		}
		return out
	}
	everything := []string{"insp.e", "insp.b", "insp.b0", "insp.a"}
	for _, c := range []struct {
		name                  string
		inspections, releases []string
	}{{"the inspector", everything, []string{"rel.e", "rel.b", "rel.a"}}, {"a company reader", everything, []string{"rel.e", "rel.b", "rel.a"}},
		{"the buyer's team", []string{"insp.b", "insp.b0 restricted"}, []string{"rel.b"}}, // insp.b0 cites a source of another team
		{"east's team", []string{"insp.e restricted"}, []string{"rel.e restricted"}}, {"the author's team", nil, nil},
		{"the buyer's team without evd.read", []string{"insp.b restricted", "insp.b0 restricted"}, []string{"rel.b"}},
		{"an own-scope actor", nil, nil}, {"another company", nil, nil},
		{"an AI actor of the east team", []string{"insp.e restricted"}, []string{"rel.e restricted"}},
		{"a system actor", everything, []string{"rel.e", "rel.b", "rel.a"}}, {"another tenant", nil, nil}} {
		for _, caller := range callers {
			if caller.name == c.name {
				if got := inspectionIDs(inspections(caller.ctx, qltapi.InspectionListQuery{})); !slices.Equal(got, c.inspections) {
					t.Errorf("%s lists the inspections %v, want %v", c.name, got, c.inspections)
				}
				if got := releaseIDs(releases(caller.ctx, qltapi.ReleaseListQuery{})); !slices.Equal(got, c.releases) {
					t.Errorf("%s lists the releases %v, want %v", c.name, got, c.releases)
				}
			}
		}
	}
	// A reader EVD refuses outright is told so of an inspection it sees, and of one outside its data
	// scope what it is told of a missing one.
	_, err := m.GetInspection(noEvd, "insp.b")
	w.want(err, kernel.CodePermissionDenied)
	_, unseen := m.GetInspection(noEvd, "insp.a")
	_, missing := m.GetInspection(noEvd, "insp.none")
	if code(unseen) != kernel.CodeNotFound || code(missing) != kernel.CodeNotFound || path(unseen) != path(missing) {
		t.Errorf("an inspection outside the data scope: %v; a missing one: %v", unseen, missing)
	}
	// A restricted entry holds nothing but what identifies it.
	for _, e := range inspections(w.eastMate, qltapi.InspectionListQuery{}) {
		if only := (qltapi.InspectionSummary{InspectionID: "insp.e", Restricted: true, OwnerActorID: "gf.east", RecordedAt: e.RecordedAt}); !reflect.DeepEqual(e, only) || e.RecordedAt.IsZero() {
			t.Errorf("the restricted inspection: %+v", e)
		}
	}
	for _, e := range releases(w.eastMate, qltapi.ReleaseListQuery{}) {
		if only := (qltapi.ReleaseSummary{ReleaseID: "rel.e", Restricted: true, OwnerActorID: "gf.east", GrantedAt: e.GrantedAt}); !reflect.DeepEqual(e, only) || e.GrantedAt.IsZero() {
			t.Errorf("the restricted release: %+v", e)
		}
	}

	// Every full entry states what the read by ID shows.
	numbers := map[string]string{}
	for _, e := range inspections(qc, qltapi.InspectionListQuery{}) {
		v, err := m.GetInspection(qc, e.InspectionID)
		w.must(err)
		var disposed time.Time
		if v.Disposition != nil {
			disposed = v.Disposition.DecidedAt
		}
		s := v.Subject
		if e.Restricted || e.Number == "" || e.Number != v.Number || e.Status != v.Status || deref(e.RowVersion) != v.RowVersion ||
			e.SubjectKind != s.Ref.Kind || e.SubjectID != s.Ref.ID || e.SubjectLineID != s.Ref.LineID || e.SupplierID != s.SupplierID ||
			e.OrderID != s.OrderID || e.OrderLineID != s.OrderLineID || e.SkuID != s.SkuID || e.UnitID != s.UnitID ||
			e.InspectedQuantity != v.InspectedQuantity || e.ConformingQuantity != v.ConformingQuantity ||
			e.NonconformingQuantity != v.NonconformingQuantity || e.SamplingMethod != v.Sampling.Method || e.InspectorKind != v.Inspector.Kind ||
			e.InspectorActorID != v.Inspector.ActorID || e.InspectorActorID == "" || e.AgencyPartyID != "" || !e.InspectedAt.Equal(v.InspectedAt) ||
			e.SupersedesInspectionID != v.SupersedesInspectionID || e.SupersededByInspectionID != v.SupersededBy ||
			!e.SupersededAt.Equal(v.SupersededAt) || e.OwnerActorID != v.RecordedBy.ID || !e.RecordedAt.Equal(v.RecordedAt) || !e.DisposedAt.Equal(disposed) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		numbers[e.InspectionID] = e.Number
	}
	all := inspections(qc, qltapi.InspectionListQuery{})
	if b := all[1]; b.InspectionID != "insp.b" || b.Status != qltapi.StatusDisposed || b.NonconformingQuantity != "2" || b.ConformingQuantity != "38" ||
		b.SupersedesInspectionID != "insp.b0" || b.DisposedAt.IsZero() || b.SubjectKind != qltapi.SubjectCommitmentLine || b.SubjectID != "c.b" ||
		b.SubjectLineID != "L1" || b.OrderID != w.order.ObjectID || b.SamplingMethod != qltapi.SamplingFull || b.InspectorKind != qltapi.InspectorInternal {
		t.Errorf("insp.b is listed %+v", b)
	}
	if b0 := all[2]; b0.Status != qltapi.StatusSuperseded || b0.SupersededByInspectionID != "insp.b" || b0.SupersededAt.IsZero() {
		t.Errorf("insp.b0 is listed %+v", b0)
	}
	for _, e := range releases(qc, qltapi.ReleaseListQuery{}) {
		v, err := m.GetRelease(qc, e.ReleaseID)
		w.must(err)
		var revoked time.Time
		if v.Revocation != nil {
			revoked = v.Revocation.RevokedAt
		}
		s := v.Subject
		if e.Restricted || e.Status != v.Status || deref(e.RowVersion) != v.RowVersion || e.SubjectKind != s.Ref.Kind || e.SubjectID != s.Ref.ID ||
			e.SubjectLineID != s.Ref.LineID || e.SupplierID != s.SupplierID || e.OrderID != s.OrderID || e.OrderLineID != s.OrderLineID ||
			e.SkuID != s.SkuID || e.UnitID != s.UnitID || e.Quantity != v.Quantity || e.ConcessionQuantity != v.ConcessionQuantity ||
			!e.ValidFrom.Equal(v.ValidFrom) || !e.ValidUntil.Equal(v.ValidUntil) || !slices.Equal(e.InspectionIDs, v.InspectionIDs) ||
			len(e.InspectionIDs) == 0 || e.OwnerActorID != v.GrantedBy.ID || !e.GrantedAt.Equal(v.GrantedAt) || !e.RevokedAt.Equal(revoked) ||
			(e.Status == qltapi.StatusRevoked) == e.RevokedAt.IsZero() {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}

	// Each filter narrows.
	now := time.Now()
	stamp := func(d time.Duration) string { return kernel.FormatTimestamp(now.Add(d)) }
	supplier := all[0].SupplierID
	line := qltapi.SubjectCommitmentLine
	for _, c := range []struct {
		q    qltapi.InspectionListQuery
		want []string
	}{
		{qltapi.InspectionListQuery{Status: qltapi.StatusRecorded}, []string{"insp.e", "insp.a"}},
		{qltapi.InspectionListQuery{Status: qltapi.StatusDisposed}, []string{"insp.b"}},
		{qltapi.InspectionListQuery{Status: qltapi.StatusSuperseded}, []string{"insp.b0"}},
		{qltapi.InspectionListQuery{Nonconforming: true}, []string{"insp.b"}},
		{qltapi.InspectionListQuery{Nonconforming: true, Status: qltapi.StatusRecorded}, nil},
		{qltapi.InspectionListQuery{SubjectKind: line}, everything},
		{qltapi.InspectionListQuery{SubjectKind: qltapi.SubjectSubcontractOperation}, nil},
		{qltapi.InspectionListQuery{SubjectID: "c.a"}, []string{"insp.e", "insp.a"}},
		{qltapi.InspectionListQuery{SubjectKind: line, SubjectID: "c.b", SubjectLineID: "L1"}, []string{"insp.b", "insp.b0"}},
		{qltapi.InspectionListQuery{SubjectID: "c.b", SubjectLineID: "L2"}, nil},
		{qltapi.InspectionListQuery{SupplierID: supplier}, everything},
		{qltapi.InspectionListQuery{SupplierID: "supplier.none"}, nil},
		{qltapi.InspectionListQuery{OrderID: w.order.ObjectID}, everything},
		{qltapi.InspectionListQuery{OrderID: "order.none"}, nil},
		{qltapi.InspectionListQuery{Number: numbers["insp.b0"]}, []string{"insp.b0"}},
		{qltapi.InspectionListQuery{Number: "QC-1999-000001"}, nil},
		{qltapi.InspectionListQuery{Search: "P.B"}, []string{"insp.b", "insp.b0"}},
		{qltapi.InspectionListQuery{Search: strings.ToLower(numbers["insp.a"])}, []string{"insp.a"}},
		{qltapi.InspectionListQuery{From: stamp(-2 * time.Hour), Until: stamp(time.Minute)}, everything},
		{qltapi.InspectionListQuery{From: stamp(-time.Minute)}, nil}, // every inspection of the fixture was made an hour ago
		{qltapi.InspectionListQuery{Until: stamp(-2 * time.Hour)}, nil},
		{qltapi.InspectionListQuery{Status: qltapi.StatusDisposed, Nonconforming: true, SubjectKind: line, SubjectID: "c.b", SubjectLineID: "L1",
			SupplierID: supplier, OrderID: w.order.ObjectID, Number: numbers["insp.b"], Search: "insp", From: stamp(-2 * time.Hour),
			Until: stamp(time.Minute)}, []string{"insp.b"}},
	} {
		if got := inspectionIDs(inspections(qc, c.q)); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	for _, c := range []struct {
		q    qltapi.ReleaseListQuery
		want []string
	}{
		{qltapi.ReleaseListQuery{Status: qltapi.StatusGranted}, []string{"rel.e", "rel.a"}},
		{qltapi.ReleaseListQuery{Status: qltapi.StatusRevoked}, []string{"rel.b"}},
		{qltapi.ReleaseListQuery{SubjectKind: line, SubjectID: "c.a", SubjectLineID: "L1"}, []string{"rel.e", "rel.a"}},
		{qltapi.ReleaseListQuery{SubjectKind: qltapi.SubjectSubcontractOperation}, nil},
		{qltapi.ReleaseListQuery{SubjectID: "c.c"}, nil},
		{qltapi.ReleaseListQuery{SupplierID: supplier}, []string{"rel.e", "rel.b", "rel.a"}},
		{qltapi.ReleaseListQuery{SupplierID: "supplier.none"}, nil},
		{qltapi.ReleaseListQuery{OrderID: w.order.ObjectID}, []string{"rel.e", "rel.b", "rel.a"}},
		{qltapi.ReleaseListQuery{OrderID: "order.none"}, nil},
		{qltapi.ReleaseListQuery{InspectionID: "insp.b"}, []string{"rel.b"}},
		{qltapi.ReleaseListQuery{InspectionID: "insp.b0"}, nil},
		{qltapi.ReleaseListQuery{Search: "EL.B"}, []string{"rel.b"}},
		{qltapi.ReleaseListQuery{Status: qltapi.StatusRevoked, SubjectKind: line, SubjectID: "c.b", SubjectLineID: "L1", SupplierID: supplier,
			OrderID: w.order.ObjectID, InspectionID: "insp.b", Search: "rel"}, []string{"rel.b"}},
	} {
		if got := releaseIDs(releases(qc, c.q)); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// A filter does not widen the sight: the buyer's team asks for the inspector's.
	if got := inspections(w.buyMate, qltapi.InspectionListQuery{SubjectID: "c.a"}); len(got) != 0 {
		t.Errorf("the buyer's team lists the inspections of c.a: %+v", got)
	}
	if got := releases(w.buyMate, qltapi.ReleaseListQuery{SubjectID: "c.a"}); len(got) != 0 {
		t.Errorf("the buyer's team lists the releases of c.a: %+v", got)
	}

	// Paging, one at a time, while rows change: after the first page the buyer records a new
	// inspection of c.b that supersedes insp.b (the new one is in front of the cursor, insp.b keeps
	// its place) and a new release is granted — the pages that follow hold every object not yet
	// returned, once, and the last has no cursor.
	p, err := m.ListInspections(qc, qltapi.InspectionListQuery{Limit: 1})
	w.must(err)
	r, err := m.ListReleases(qc, qltapi.ReleaseListQuery{Limit: 1})
	w.must(err)
	w.inspected(w.buyer, "insp.b2", "c.b", "40", "40", "0", "standard.b", "report.b", "insp.b")
	_, err = m.GrantRelease(w.buyer, qltapi.GrantRelease{IdempotencyKey: w.key(), ReleaseID: "rel.b2",
		Subject: qltapi.SubjectRef{Kind: line, ID: "c.b", LineID: "L1"}, Quantity: "40", ValidUntil: stamp(24 * time.Hour)})
	w.must(err)
	pagedInspections, after := inspectionIDs(p.Inspections), p.Next
	for range 5 {
		if after == "" {
			break
		}
		p, err = m.ListInspections(qc, qltapi.InspectionListQuery{Limit: 1, After: after})
		w.must(err)
		pagedInspections, after = append(pagedInspections, inspectionIDs(p.Inspections)...), p.Next
	}
	pagedReleases, next := releaseIDs(r.Releases), r.Next
	for range 5 {
		if next == "" {
			break
		}
		r, err = m.ListReleases(qc, qltapi.ReleaseListQuery{Limit: 1, After: next})
		w.must(err)
		pagedReleases, next = append(pagedReleases, releaseIDs(r.Releases)...), r.Next
	}
	if !slices.Equal(pagedInspections, everything) || after != "" || !slices.Equal(pagedReleases, []string{"rel.e", "rel.b", "rel.a"}) || next != "" {
		t.Errorf("paged inspections %v (cursor %q), releases %v (cursor %q)", pagedInspections, after, pagedReleases, next)
	}
	if got := inspections(qc, qltapi.InspectionListQuery{}); len(got) != 5 || got[0].InspectionID != "insp.b2" || got[2].Status != qltapi.StatusSuperseded ||
		got[2].SupersededByInspectionID != "insp.b2" {
		t.Errorf("after the re-inspection the list is %+v", got)
	}
	if p, err := m.ListInspections(qc, qltapi.InspectionListQuery{Limit: 5}); err != nil || len(p.Inspections) != 5 || p.Next != "" {
		t.Errorf("a page that holds them all: %+v %v", p, err)
	}

	// Refusals, each audited; a caller without qlt.read.
	long := strings.Repeat("x", kernel.MaxSearchText+1)
	badInspections := []qltapi.InspectionListQuery{{Status: qltapi.StatusGranted}, {SubjectKind: "shipment"}, {SubjectID: "a b"},
		{SubjectLineID: "L1"}, {SubjectID: "c.a", SubjectLineID: "a b"}, {SupplierID: "a b"}, {OrderID: "-x"}, {Number: "qc-1"}, {Search: long},
		{From: "2026-01-01"}, {Until: "x"}, {From: "2026-02-01T00:00:00Z", Until: "2026-01-01T00:00:00Z"}, {After: "x"},
		{Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range badInspections {
		if _, err = m.ListInspections(qc, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	badReleases := []qltapi.ReleaseListQuery{{Status: qltapi.StateExpired}, {SubjectKind: "x"}, {SubjectID: "a b"}, {SubjectLineID: "L1"},
		{SupplierID: "a b"}, {OrderID: "-x"}, {InspectionID: "i i"}, {Search: "a\x01b"}, {After: "x"}, {Limit: -1}}
	for _, q := range badReleases {
		if _, err = m.ListReleases(qc, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = m.ListInspections(w.none, qltapi.InspectionListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = m.ListReleases(w.none, qltapi.ReleaseListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	trail, err := m.Audit(lead)
	w.must(err)
	for command, bad := range map[string]int{qltapi.CommandListInspections: len(badInspections), qltapi.CommandListReleases: len(badReleases)} {
		if refused, read := auditedList(trail, command); refused != bad || read == 0 {
			t.Errorf("%s: %d refused (want %d) and %d answered entries in the audit trail", command, refused, bad, read)
		}
	}
}
