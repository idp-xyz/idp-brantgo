//go:build integration

package bootstrap_test

import (
	"context"
	"math/big"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/contexts/cnx"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// licenseListFixture is the export licences of the licence list tests and of their schema test (unit ui-reads-c, the
// page 出口许可), in the licence world (newLicenseWorld: the documentation clerks doc.1 and doc.2, the agent, FUL's
// shipments and export lots in memory). Every licence is synthetic. In the order they were last changed, oldest
// first:
//
//	b  SYN-EL-LB, for DE, expired a month ago
//	c  SYN-EL-LC, for FR, valid from in ten days: not yet valid
//	d  SYN-EL-LD, for DE, of the classification CN-2026 6109100021, allocated 300 PCS of export lot lot.L1 of shipment
//	   ship.L
//	a  SYN-EL-LA, for DE, allocated 600 PCS of shipment ship.1 by the agent, 100 PCS (USD 1,000.00) of which released
//	   on an amended declaration's receipt: usage 500 allocated, 500 available
//
// Readers of company.A besides the clerks and the agent: own (own scope), ann (team scope, team east), neither of whom
// registered anything; none (no cnx.read); outside is company.B's clerk.
type licenseListFixture struct {
	*licenseWorld
	own, ann, none, auditor context.Context
	license                 map[string]cnxapi.LicenseReceipt
	now                     time.Time
}

func newLicenseListFixture(t *testing.T) *licenseListFixture {
	t.Helper()
	w := &licenseListFixture{licenseWorld: newLicenseWorld(t), license: map[string]cnxapi.LicenseReceipt{}, now: time.Now().UTC()}
	human := func(id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.own = human("lic.own", "own", "", cnxReaders)
	w.ann = human("lic.ann", authorization.DataScopeTeam, "east", cnxReaders)
	w.none = human("lic.none", authorization.DataScopeCompany, "", []string{"evd.read"})
	w.auditor = human("lic.auditor", authorization.DataScopeCompany, "", []string{cnxapi.PermissionAudit})
	register := func(name string, cmd cnxapi.RegisterLicense) {
		t.Helper()
		r, err := w.cnx.RegisterLicense(w.doc1, cmd)
		w.must(err)
		w.license[name] = r
	}
	b := w.registerCmd("SYN-EL-LB")
	b.ValidFrom, b.ValidUntil = kernel.FormatTimestamp(w.now.AddDate(0, 0, -60)), kernel.FormatTimestamp(w.now.AddDate(0, 0, -30))
	register("b", b)
	c := w.registerCmd("SYN-EL-LC")
	c.Destination, c.ValidFrom, c.ValidUntil = "FR", kernel.FormatTimestamp(w.now.AddDate(0, 0, 10)), kernel.FormatTimestamp(w.now.AddDate(0, 0, 40))
	register("c", c)
	register("a", w.registerCmd("SYN-EL-LA"))
	w.shipment("ship.1", "600")
	_, err := w.allocate(w.agent, w.license["a"].LicenseID, "alloc.la", "ship.1")
	w.must(err)
	d := w.registerCmd("SYN-EL-LD")
	d.Goods = cnxapi.LicensedGoods{Classification: &cnxapi.Classification{CodeTableVersion: codeTable, CommodityCodes: []string{"6109100021"}}}
	register("d", d)
	value, err := kernel.MoneyFromMinor(kernel.MustCurrency("USD", 2), big.NewInt(300000))
	w.must(err)
	w.ful.put(cnx.Export{Ref: cnx.ExportRef{Kind: cnxapi.TargetExportLot, ID: "lot.L1"}, Status: cnx.ExportLotRegistered, Version: 1, OrderID: "order.1",
		OrderRevision: 1, Destination: "DE", EndUserPartyID: "customer.1", EndUserSource: cnxapi.EndUserStated, Value: value,
		Lines: []cnx.ExportLine{{LineID: "lot.L1.e1", SkuID: "sku.1", SpecRevision: 1, Quantity: kernel.MustDecimal("300"), Unit: "PCS",
			ShipmentID: "ship.L", ShipmentLineID: "ship.L.l1"}}})
	_, err = w.cnx.AllocateLicense(w.doc1, cnxapi.AllocateLicense{IdempotencyKey: w.key(), LicenseID: w.license["d"].LicenseID,
		AllocationID: "alloc.ld", Target: cnxapi.ExportTarget{Kind: cnxapi.TargetExportLot, ID: "lot.L1"}})
	w.must(err)
	view, err := w.cnx.GetLicense(w.doc1, w.license["a"].LicenseID)
	w.must(err)
	_, err = w.cnx.ReleaseLicense(w.doc1, w.releaseCmd(w.license["a"].LicenseID, view.RowVersion, "alloc.la", "release.la", cnxapi.ExternalAmended))
	w.must(err)
	return w
}

func (w *licenseListFixture) ids(names ...string) []string {
	out := []string{}
	for _, n := range names {
		out = append(out, w.license[n].LicenseID)
	}
	return out
}

func (w *licenseListFixture) callers() []listCaller {
	return append([]listCaller{{"the documentation clerk", w.doc1}, {"another clerk", w.doc2}, {"the agent", w.agent}, {"an own-scope reader", w.own},
		{"a team-scope reader", w.ann}, {"another company", w.outside}}, otherCallers(w.world, "cnx", cnxReaders)...)
}

func cnxLicenseIDs(p cnxapi.LicensePage) []string {
	out := []string{}
	for _, e := range p.Licenses {
		out = append(out, e.LicenseID)
	}
	return out
}

// export_license.list (GET /cnx/export_licenses), brought into the pattern of the list reads for the page 出口许可: a
// page of the company's licences, most recently changed first. A licence is the company's, as export_license.get
// decides: every reader of the company is listed all of them, whatever its data scope, another company or tenant
// none. An entry states what the read by ID shows — the licence's terms, its state now and its usage as its
// allocations and releases leave it. The state is judged when the page is read; the shipment is an allocation's own or
// its export lot's; the period keeps the licences whose validity overlaps it. Each filter narrows, the cursor pages
// while a licence changes and one is registered, a refused query is audited, and a caller without cnx.read is refused.
func TestTheLicenceListFollowsTheReadByID(t *testing.T) {
	w := newLicenseListFixture(t)
	list := func(ctx context.Context, q cnxapi.LicenseListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.cnx.ListLicenses, q, cnxLicenseIDs)
	}
	all := func(ctx context.Context) []string { return list(ctx, cnxapi.LicenseListQuery{}) }
	whole := w.ids("a", "d", "c", "b")
	sameSight(t, "export licence", w.callers(), whole, all, func(ctx context.Context, id string) error {
		_, err := w.cnx.GetLicense(ctx, id)
		return err
	})
	for _, c := range w.callers() {
		want := whole
		if c.name == "another company" || c.name == "another tenant" {
			want = []string{}
		}
		if got := all(c.ctx); !slices.Equal(got, want) {
			t.Errorf("%s lists %v, want %v (most recently changed first)", c.name, got, want)
		}
	}

	// Every entry states what the read by ID shows.
	page, err := w.cnx.ListLicenses(w.own, cnxapi.LicenseListQuery{})
	w.must(err)
	for _, e := range page.Licenses {
		v, err := w.cnx.GetLicense(w.own, e.LicenseID)
		w.must(err)
		if e.LicenseNumber != v.LicenseNumber || e.Issuer != v.Issuer || e.Holder != v.Holder || !reflect.DeepEqual(e.Goods, v.Goods) ||
			e.Destination != v.Destination || e.EndUserID != v.EndUser.PartyID || e.EndUserName != v.EndUser.Name || !e.ValidFrom.Equal(v.ValidFrom) ||
			!e.ValidUntil.Equal(v.ValidUntil) || e.UsageMode != v.UsageMode || e.CustomsOffice != v.CustomsOffice || e.Currency != v.Currency ||
			e.Status != v.Status ||
			e.State != v.State || e.RowVersion != v.RowVersion || e.Usage != v.Usage || e.Allocations != len(v.Allocations) ||
			e.RegisteredBy != v.RegisteredBy || !e.RegisteredAt.Equal(v.RegisteredAt) || e.UpdatedAt.Before(e.RegisteredAt) || e.CheckedAt.IsZero() {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	entry := map[string]cnxapi.LicenseEntry{}
	for _, e := range page.Licenses {
		entry[e.LicenseID] = e
	}
	if e := entry[w.license["a"].LicenseID]; e.State != cnxapi.LicenseValid || e.Status != cnxapi.LicenseStatusRegistered || e.Allocations != 1 ||
		e.Usage != (cnxapi.Usage{Unit: "PCS", LicensedQuantity: "1000", AllocatedQuantity: "500", AvailableQuantity: "500", Currency: "USD",
			LicensedValueMinor: "1000000", AllocatedValueMinor: "500000", AvailableValueMinor: "500000"}) || e.RowVersion != 3 ||
		e.RegisteredBy.ID != "doc.1" || !e.UpdatedAt.After(e.RegisteredAt) || e.Currency.Code != "USD" || e.Currency.MinorUnits != 2 ||
		e.Currency.ID != w.usd.ConfigID || e.Currency.Revision != w.usd.Revision {
		t.Errorf("a, allocated and released in part: %+v", e)
	}
	if e := entry[w.license["b"].LicenseID]; e.State != cnxapi.LicenseExpired || e.Allocations != 0 || e.Usage.AllocatedQuantity != "0" ||
		!e.UpdatedAt.Equal(e.RegisteredAt) {
		t.Errorf("b, expired: %+v", e)
	}
	if e := entry[w.license["c"].LicenseID]; e.State != cnxapi.LicenseNotYetValid || e.Destination != "FR" {
		t.Errorf("c, not yet valid: %+v", e)
	}
	if e := entry[w.license["d"].LicenseID]; e.Goods.Classification == nil || len(e.Goods.SkuSpecs) != 0 || e.Usage.AllocatedQuantity != "300" ||
		e.Allocations != 1 {
		t.Errorf("d, by classification: %+v", e)
	}

	// Each filter narrows.
	at := func(d int) string { return kernel.FormatTimestamp(w.now.AddDate(0, 0, d)) }
	for _, x := range []struct {
		q    cnxapi.LicenseListQuery
		want []string
	}{
		{cnxapi.LicenseListQuery{State: cnxapi.LicenseValid}, w.ids("a", "d")},
		{cnxapi.LicenseListQuery{State: cnxapi.LicenseExpired}, w.ids("b")},
		{cnxapi.LicenseListQuery{State: cnxapi.LicenseNotYetValid}, w.ids("c")},
		{cnxapi.LicenseListQuery{Number: "SYN-EL-LC"}, w.ids("c")},
		{cnxapi.LicenseListQuery{Number: "SYN-EL-L"}, []string{}},
		{cnxapi.LicenseListQuery{Destination: "FR"}, w.ids("c")},
		{cnxapi.LicenseListQuery{Destination: "DE"}, w.ids("a", "d", "b")},
		{cnxapi.LicenseListQuery{Destination: "JP"}, []string{}},
		{cnxapi.LicenseListQuery{ShipmentID: "ship.1"}, w.ids("a")},
		{cnxapi.LicenseListQuery{ShipmentID: "ship.L"}, w.ids("d")},
		{cnxapi.LicenseListQuery{ShipmentID: "lot.L1"}, []string{}},
		{cnxapi.LicenseListQuery{ShipmentID: "ship.none"}, []string{}},
		{cnxapi.LicenseListQuery{From: at(5)}, w.ids("a", "d", "c")},
		{cnxapi.LicenseListQuery{Until: at(-40)}, w.ids("b")},
		{cnxapi.LicenseListQuery{From: at(-45), Until: at(-35)}, w.ids("b")},
		{cnxapi.LicenseListQuery{From: at(-20), Until: at(-10)}, []string{}},
		{cnxapi.LicenseListQuery{From: at(35), Until: at(36)}, w.ids("c")},
		{cnxapi.LicenseListQuery{Search: "el-ld"}, w.ids("d")},
		{cnxapi.LicenseListQuery{Search: "发证机关"}, whole},
		{cnxapi.LicenseListQuery{Search: "合成出口商"}, whole},
		{cnxapi.LicenseListQuery{Search: strings.ToUpper(w.license["b"].LicenseID)}, w.ids("b")},
		{cnxapi.LicenseListQuery{Search: "SYN_EL"}, []string{}},
		{cnxapi.LicenseListQuery{State: cnxapi.LicenseValid, Number: "SYN-EL-LD", Destination: "DE", ShipmentID: "ship.L", From: at(-1), Until: at(1),
			Search: "syn"}, w.ids("d")},
	} {
		if got := list(w.doc2, x.q); !slices.Equal(got, x.want) {
			t.Errorf("%+v lists %v, want %v", x.q, got, x.want)
		}
	}

	// Paging: one at a time to the end, while a licence not yet met changes (d's allocation is withdrawn: it moves to
	// the front) and a new one is registered: no licence twice, none of the others missed.
	first, err := w.cnx.ListLicenses(w.doc2, cnxapi.LicenseListQuery{Limit: 1})
	w.must(err)
	if got := cnxLicenseIDs(first); !slices.Equal(got, w.ids("a")) || first.Next == "" {
		t.Fatalf("the first page %v, next %q", got, first.Next)
	}
	dv, err := w.cnx.GetLicense(w.doc1, w.license["d"].LicenseID)
	w.must(err)
	_, err = w.cnx.ReleaseLicense(w.doc1, w.releaseCmd(dv.LicenseID, dv.RowVersion, "alloc.ld", "release.ld", cnxapi.ExternalWithdrawn))
	w.must(err)
	e, err := w.cnx.RegisterLicense(w.doc1, w.registerCmd("SYN-EL-LE"))
	w.must(err)
	w.license["e"] = e
	met, next := cnxLicenseIDs(first), first.Next
	for next != "" {
		p, err := w.cnx.ListLicenses(w.doc2, cnxapi.LicenseListQuery{Limit: 1, After: next})
		w.must(err)
		if len(p.Licenses) != 1 {
			t.Fatalf("a page of %d after %q", len(p.Licenses), next)
		}
		met, next = append(met, cnxLicenseIDs(p)...), p.Next
	}
	if want := w.ids("a", "c", "b"); !slices.Equal(met, want) {
		t.Errorf("paging met %v, want %v (d changed, e is new: both are before the first page now)", met, want)
	}
	if got, want := all(w.own), w.ids("e", "d", "a", "c", "b"); !slices.Equal(got, want) {
		t.Errorf("after the changes the list is %v, want %v", got, want)
	}
	released, err := w.cnx.ListLicenses(w.own, cnxapi.LicenseListQuery{Number: "SYN-EL-LD"})
	w.must(err)
	if len(released.Licenses) != 1 || released.Licenses[0].Usage.AllocatedQuantity != "0" || released.Licenses[0].Allocations != 1 {
		t.Errorf("d after its allocation was withdrawn: %+v", released)
	}
	// The shipment of a withdrawn allocation still finds the licence: the allocation stays, released.
	if got := list(w.own, cnxapi.LicenseListQuery{ShipmentID: "ship.L"}); !slices.Equal(got, w.ids("d")) {
		t.Errorf("ship.L lists %v", got)
	}

	// Refusals, each audited; a caller without cnx.read.
	bad := []cnxapi.LicenseListQuery{{State: "registered"}, {Number: " "}, {Destination: "de"}, {Destination: "XX"}, {ShipmentID: "a b"},
		{From: "2026-12-01"}, {From: at(1), Until: at(1)}, {Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		if _, err = w.cnx.ListLicenses(w.doc2, q); code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.cnx.ListLicenses(w.doc2, cnxapi.LicenseListQuery{From: at(1), Until: at(0)})
	wantRefused(t, "a period back", err, kernel.CodeSchemaInvalid, "/until")
	_, err = w.cnx.ListLicenses(w.none, cnxapi.LicenseListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	cnxRefusedAndAudited(t, w.cnx, w.auditor, cnxapi.CommandLicenses, len(bad)+1)
}

// ctAt is a clock that always reads one instant.
type ctAt time.Time

func (c ctAt) Now() time.Time { return time.Time(c) }

// The licence list's state and period at their bounds (review of ui-reads-c): a licence is valid from valid_from
// included to valid_until excluded, as the domain's ValidityInterval contains an instant; read with the clock at
// exactly valid_from it is valid and not yet valid one microsecond before, at exactly valid_until it is expired and
// valid one microsecond before — the state the filter keeps and the state the entry states alike. A period keeps a
// licence when its validity overlaps it: one that begins at valid_until or ends at valid_from does not.
func TestTheLicenceListStateAndPeriodAtTheirBounds(t *testing.T) {
	w := newLicenseWorld(t)
	from := kernel.Instant(time.Now().UTC().Add(-time.Hour).Truncate(time.Second))
	until := from.Add(2 * time.Hour)
	cmd := w.registerCmd("SYN-EL-BOUND")
	cmd.ValidFrom, cmd.ValidUntil = kernel.FormatTimestamp(from), kernel.FormatTimestamp(until)
	x, err := w.cnx.RegisterLicense(w.doc1, cmd)
	w.must(err)
	at := func(clock time.Time, q cnxapi.LicenseListQuery) cnxapi.LicensePage {
		t.Helper()
		m := *w.cnx
		m.Clock = ctAt(clock)
		q.Number = "SYN-EL-BOUND"
		p, err := m.ListLicenses(w.doc2, q)
		w.must(err)
		return p
	}
	us := time.Microsecond
	for _, c := range []struct {
		clock time.Time
		state string
	}{{from.Add(-us), cnxapi.LicenseNotYetValid}, {from, cnxapi.LicenseValid}, {until.Add(-us), cnxapi.LicenseValid}, {until, cnxapi.LicenseExpired}} {
		for _, state := range cnxapi.LicenseStates {
			p := at(c.clock, cnxapi.LicenseListQuery{State: state})
			want := []string{}
			if state == c.state {
				want = []string{x.LicenseID}
			}
			if got := cnxLicenseIDs(p); !slices.Equal(got, want) {
				t.Errorf("at %s, state %s lists %v, want %v", kernel.FormatTimestamp(c.clock), state, got, want)
			}
		}
		if p := at(c.clock, cnxapi.LicenseListQuery{}); len(p.Licenses) != 1 || p.Licenses[0].State != c.state || !p.Licenses[0].CheckedAt.Equal(c.clock) {
			t.Errorf("at %s the entry is %+v, want state %s", kernel.FormatTimestamp(c.clock), p.Licenses, c.state)
		}
	}
	stamp := kernel.FormatTimestamp
	for _, c := range []struct {
		from, until time.Time
		in          bool
	}{
		{until, time.Time{}, false},          // begins where the validity ends
		{until.Add(-us), time.Time{}, true},  // the validity's last microsecond
		{time.Time{}, from, false},           // ends where the validity begins
		{time.Time{}, from.Add(us), true},    // the validity's first microsecond
		{from, until, true},                  // the validity itself
		{until, until.Add(time.Hour), false}, // the hour after
		{from.Add(-time.Hour), from, false},  // the hour before
		{from.Add(-time.Hour), from.Add(us), true},
	} {
		q := cnxapi.LicenseListQuery{}
		if !c.from.IsZero() {
			q.From = stamp(c.from)
		}
		if !c.until.IsZero() {
			q.Until = stamp(c.until)
		}
		want := []string{}
		if c.in {
			want = []string{x.LicenseID}
		}
		if got := cnxLicenseIDs(at(time.Now(), q)); !slices.Equal(got, want) {
			t.Errorf("from %q until %q lists %v, want %v", q.From, q.Until, got, want)
		}
	}
}
