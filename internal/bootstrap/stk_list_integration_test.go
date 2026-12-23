//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// stkReaders are STK's commands and reads as the purchaser's and the administrator's jobs hold them
// between them, with number.issue (POL numbers a goods receipt, issue or adjustment as its
// recorder, S7-12).
var stkReaders = []string{stkapi.CommandReceive, stkapi.CommandIssue, stkapi.CommandAdjust, stkapi.PermissionRead, stkapi.PermissionAudit,
	"number.issue", "pol.read"}

// stkFixture is the stock of TestMovementListFollowsTheReadByID and of the schema test: movements of
// every kind, recorded by owners in two teams and one who sees only its own, some of them on a
// balance another owns — a balance's owner does not see them for that (the owner's decision of
// 2026-12-10).
//
//	mv.r1  receive     10 sku.1 (K1)   lead (store)   2026-01-01   K1 is the lead's
//	mv.r2  receive      5 sku.2 (K2)   eve (east)     2026-01-02   K2 is eve's
//	mv.i1  issue        2 K1           eve (east)     2026-01-03
//	mv.i2  issue        1 K1           solo (own)     2026-01-04
//	mv.a1  adjust_in    3 K1           lead           2026-01-05
//	mv.a2  adjust_out   1 K2           lead           2026-01-06
//	mv.r3  receive      4 sku.solo     solo           2026-01-08   K4 is solo's
//	ship   shipment_issue 2 K1 (shipment.1 S1, stk.admin, no team)   2026-03-01
//	mv.h1  handover_transfer 1 K1 → mv.h1.in at loc.factory (K3, the lead's), lead, now
type stkFixture struct {
	*stkWorld
	lead, eve, ann, mate, solo, outside, none context.Context
	ship                                      string
}

func newStkFixture(t *testing.T) *stkFixture {
	s := &stkFixture{stkWorld: newStkWorld(t)}
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return s.provision(bootstrap.Grant{Scope: s.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	s.lead = human("company.A", "stk.lead", authorization.DataScopeCompany, "store", stkReaders)
	s.eve = human("company.A", "stk.eve", authorization.DataScopeCompany, "east", stkReaders)
	s.ann = human("company.A", "stk.ann", authorization.DataScopeTeam, "east", stkReaders)
	s.mate = human("company.A", "stk.mate", authorization.DataScopeTeam, "store", stkReaders)
	s.solo = human("company.A", "stk.solo", "own", "west", slices.Concat(stkReaders, []string{"source.register", "evd.read", "sku.save_draft", "sku.confirm", "cat.read"}))
	s.source(s.solo, "src.solo", "规格书")
	s.sku(s.solo, "sku.solo", true, "src.solo") // who sees only its own receives only goods it recorded itself
	s.outside = human("company.B", "stk.outside", authorization.DataScopeCompany, "", stkReaders)
	s.none = human("company.A", "stk.none", authorization.DataScopeCompany, "", []string{stkapi.CommandReceive})
	at := func(day int) string { return kernel.FormatTimestamp(time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)) }
	in := func(ctx context.Context, id, sku, qty string, day int) {
		t.Helper()
		_, err := s.c.STK.ReceiveStock(ctx, receive(id, sku, qty, "100", "1", at(day)))
		s.must(err)
	}
	out := func(ctx context.Context, id, qty string, day int) {
		t.Helper()
		_, err := s.c.STK.IssueStock(ctx, stkapi.IssueStock{IdempotencyKey: id, MovementID: id, SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1",
			CustodyKind: stkapi.CustodyOwnWarehouse, Quantity: qty, UnitID: "PCS", UnitRevision: 1, Reason: "领用", IssuedAt: at(day)})
		s.must(err)
	}
	adjust := func(id, direction, sku, qty string, day int) {
		t.Helper()
		cmd := stkapi.AdjustStock{IdempotencyKey: id, MovementID: id, Direction: direction, SkuID: sku, LocationID: "loc.1", BatchID: "batch.1",
			CustodyKind: stkapi.CustodyOwnWarehouse, Quantity: qty, UnitID: "PCS", UnitRevision: 1, Reason: "盘点", AdjustedAt: at(day)}
		if direction == stkapi.AdjustIn {
			cmd.Currency, cmd.MinorUnits, cmd.UnitCostMinor, cmd.PriceBasisQty = "USD", 2, "120", "1"
		}
		_, err := s.c.STK.AdjustStock(s.lead, cmd)
		s.must(err)
	}
	in(s.lead, "mv.r1", "sku.1", "10", 1)
	in(s.eve, "mv.r2", "sku.2", "5", 2)
	out(s.eve, "mv.i1", "2", 3)
	out(s.solo, "mv.i2", "1", 4)
	adjust("mv.a1", stkapi.AdjustIn, "sku.1", "3", 5)
	adjust("mv.a2", stkapi.AdjustOut, "sku.2", "1", 6)
	in(s.solo, "mv.r3", "sku.solo", "4", 8)
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	s.must(err)
	shipped := callIssue(t, db, s.scope("company.A"), shipment("shipment.1", "S1", "sku.1", "", "2"))
	if !shipped.OK() {
		t.Fatalf("the shipment's issue: %+v", shipped)
	}
	s.ship = shipped.MovementID
	_, err = s.c.STK.RecordHandover(s.lead, stkapi.RecordHandover{IdempotencyKey: s.key(), MovementID: "mv.h1", CounterMovementID: "mv.h1.in",
		Kind: stkapi.HandoverTransfer, SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse,
		ToLocationID: "loc.factory", ToBatchID: "batch.1", ToCustodyKind: stkapi.CustodyExternalFactoryMaterial, Quantity: "1", UnitID: "PCS",
		UnitRevision: 1, Reason: "发料"})
	s.must(err)
	return s
}

// The four balances of the fixture.
var (
	stkK1 = stkapi.BalanceKey{SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse}
	stkK2 = stkapi.BalanceKey{SkuID: "sku.2", LocationID: "loc.1", BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse}
	stkK3 = stkapi.BalanceKey{SkuID: "sku.1", LocationID: "loc.factory", BatchID: "batch.1", CustodyKind: stkapi.CustodyExternalFactoryMaterial}
	stkK4 = stkapi.BalanceKey{SkuID: "sku.solo", LocationID: "loc.1", BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse}
)

// stock.movement.list and stock.movement.get over HTTP (S7-12 follow-up, ADR-BR-NUM-007): a page of
// the stock movements the caller sees, most recent first, each with its formal number, and the
// movement by ID with its cost. A movement is seen by whoever sees its owner, within the caller's data
// scope, and by nobody for seeing its balance (the owner's decision of 2026-12-10): the read by ID
// shows exactly what the list lists, for the company, the team, the owner, another company, another
// tenant, an AI and a system actor; the movements of a balance (ListMovements, in process) follow the
// same rule; a shipment issue and a handover leg are hidden from a caller who does not see their
// owner; an issue taken from another's receipt names that receipt only to a caller who reads it, and
// nothing of its layer but the layer's ID; an entry states what the read by ID shows. Each filter narrows, the cursor pages, a
// refused query is audited, and a caller without stk.read is refused.
func TestMovementListFollowsTheReadByID(t *testing.T) {
	s := newStkFixture(t)
	callers := append([]listCaller{{"the lead", s.lead}, {"the east owner", s.eve}, {"the east team", s.ann}, {"the lead's team", s.mate},
		{"an own-scope actor", s.solo}, {"another company", s.outside}, {"the keeper", s.keeper}}, otherCallers(s.world, "stk", stkReaders)...)
	universe := []string{"mv.r1", "mv.r2", "mv.r3", "mv.i1", "mv.i2", "mv.a1", "mv.a2", s.ship, "mv.h1", "mv.h1.in"}
	list := func(ctx context.Context, q stkapi.MovementListQuery) []string {
		t.Helper()
		p, err := s.c.STK.ListMovementPage(ctx, q)
		s.must(err)
		ids := []string{}
		for _, m := range p.Movements {
			ids = append(ids, m.MovementID)
		}
		return ids
	}
	all := func(ctx context.Context) []string {
		return list(ctx, stkapi.MovementListQuery{Limit: kernel.MaxListPage})
	}
	get := func(ctx context.Context, id string) error {
		_, err := s.c.STK.GetMovement(ctx, id)
		return err
	}
	sameSight(t, "stock movement", callers, universe, all, get)
	everything := []string{"mv.h1.in", "mv.h1", s.ship, "mv.r3", "mv.a2", "mv.a1", "mv.i2", "mv.i1", "mv.r2", "mv.r1"}
	for _, c := range []struct {
		ctx  context.Context
		name string
		want []string
	}{
		{s.lead, "the lead", everything},
		{s.ann, "the east team (eve's movements; not the lead's on eve's balance)", []string{"mv.i1", "mv.r2"}},
		{s.mate, "the lead's team (the lead's movements; not the others' on the lead's balance)", []string{"mv.h1.in", "mv.h1", "mv.a2", "mv.a1",
			"mv.r1"}},
		{s.solo, "an own-scope actor (its own, one of them on the lead's balance)", []string{"mv.r3", "mv.i2"}},
		{s.outside, "another company", []string{}},
		{callers[7].ctx, callers[7].name + " (as the east team)", []string{"mv.i1", "mv.r2"}},
		{callers[8].ctx, callers[8].name, everything},
		{callers[9].ctx, callers[9].name, []string{}},
	} {
		if got := all(c.ctx); !slices.Equal(got, c.want) {
			t.Errorf("%s lists %v, want %v (most recent first)", c.name, got, c.want)
		}
	}
	// A balance viewer does not see the movements others recorded on it: the lead's team reads the
	// lead's balance K1 and none of eve's issue, solo's issue or the shipment issue on it (recorded by
	// FUL's actor, who has no team); the east team none of the handover's legs (the lead's).
	if _, err := s.c.STK.GetBalance(s.mate, stkK1); err != nil {
		t.Fatalf("the lead's team reads the lead's balance: %v", err)
	}
	for c, ids := range map[listCaller][]string{{"the lead's team", s.mate}: {"mv.i1", "mv.i2", s.ship}, {"the east team", s.ann}: {"mv.h1", "mv.h1.in", "mv.a2"}} {
		for _, id := range ids {
			if err := get(c.ctx, id); code(err) != kernel.CodeNotFound {
				t.Errorf("%s reads %s: %s", c.name, id, code(err))
			}
		}
	}
	if ms, err := s.c.STK.ListMovements(s.mate, stkK1); err != nil || len(ms) != 3 || ms[0].MovementID != "mv.r1" || ms[1].MovementID != "mv.a1" ||
		ms[2].MovementID != "mv.h1" {
		t.Errorf("the movements of the lead's balance, to the lead's team: %+v %v", ms, err)
	}
	// The movements of a balance, as ListMovements shows them, are never one the read by ID hides.
	for _, c := range callers {
		for _, k := range []stkapi.BalanceKey{stkK1, stkK2, stkK3, stkK4} {
			ms, err := s.c.STK.ListMovements(c.ctx, k)
			if code(err) == kernel.CodeNotFound {
				continue
			}
			s.must(err)
			for _, m := range ms {
				if err := get(c.ctx, m.MovementID); err != nil {
					t.Errorf("%s: the movements of %s show %s, the read by ID answers %s", c.name, k.SkuID+"@"+k.LocationID, m.MovementID, code(err))
				}
			}
		}
	}

	// Every entry states what the read by ID shows of the movement.
	page, err := s.c.STK.ListMovementPage(s.lead, stkapi.MovementListQuery{})
	s.must(err)
	numbers := map[string]string{}
	for _, e := range page.Movements {
		v, err := s.c.STK.GetMovement(s.lead, e.MovementID)
		s.must(err)
		if e.Number != v.Number || e.Kind != v.Kind || e.SkuID != v.SkuID || e.LocationID != v.LocationID || e.BatchID != v.BatchID ||
			e.CustodyKind != v.CustodyKind || e.Quantity != v.Quantity || e.UnitID != v.UnitID || e.UnitRevision != v.UnitRevision ||
			e.SourceKind != v.SourceKind || e.SourceID != v.SourceID || e.SourceLineID != v.SourceLineID || e.Reason != v.Reason ||
			e.RecordedBy != v.RecordedBy || e.OwnerActorID != v.OwnerActorID || !e.At.Equal(v.At) || e.At.IsZero() || e.OwnerActorID == "" {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		numbers[e.MovementID] = e.Number
	}
	year := shanghaiYear()
	for id, want := range map[string]string{"mv.r1": "GRN-" + year + "-00001", "mv.r2": "GRN-" + year + "-00002", "mv.r3": "GRN-" + year + "-00003",
		"mv.i1": "GIN-" + year + "-00001", "mv.i2": "GIN-" + year + "-00002", "mv.a1": "SAJ-" + year + "-00001", "mv.a2": "SAJ-" + year + "-00002",
		s.ship: "", "mv.h1": "", "mv.h1.in": ""} {
		if numbers[id] != want {
			t.Errorf("%s is listed with number %q, want %q", id, numbers[id], want)
		}
	}
	// The cost: the layer a receipt opened, with what remains of it; the layers an issue took.
	r1, err := s.c.STK.GetMovement(s.solo, "mv.i2")
	s.must(err)
	if r1.RecordedBy != actorRef("human", "stk.solo") || r1.OwnerActorID != "stk.solo" || r1.Reason != "领用" || r1.CostLayer != nil ||
		len(r1.Allocations) != 1 || r1.Allocations[0].Quantity != "1" || r1.Allocations[0].AmountMinor != 100 ||
		r1.Allocations[0].Currency != "USD" || r1.Allocations[0].MinorUnits != 2 || r1.TotalCostMinor == nil ||
		*r1.TotalCostMinor != 100 || kernel.FormatTimestamp(r1.At) != "2026-01-04T00:00:00.000000Z" {
		t.Errorf("mv.i2 to its owner: %+v", r1)
	}
	// solo's issue took from the lead's receipt, which solo does not read: the allocation names the
	// layer and not the receipt (and states nothing else of the layer: MovementAllocation has no such
	// member, and the schema test reads the answer's members). The lead, who reads both, is told the
	// receipt.
	lead2, err := s.c.STK.GetMovement(s.lead, "mv.i2")
	s.must(err)
	if r1.Allocations[0].LayerID == "" || r1.Allocations[0].LayerMovementID != "" || len(lead2.Allocations) != 1 ||
		lead2.Allocations[0].LayerID != r1.Allocations[0].LayerID || lead2.Allocations[0].LayerMovementID != "mv.r1" {
		t.Errorf("the allocation of mv.i2 to solo %+v and to the lead %+v", r1.Allocations, lead2.Allocations)
	}
	receipt, err := s.c.STK.GetMovement(s.lead, "mv.r1")
	s.must(err)
	if receipt.CostLayer == nil || receipt.CostLayer.LayerID != r1.Allocations[0].LayerID {
		t.Errorf("mv.i2 took from %s, mv.r1 opened %+v", r1.Allocations[0].LayerID, receipt.CostLayer)
	}
	if l := receipt.CostLayer; l == nil || l.Currency != "USD" || l.MinorUnits != 2 || l.UnitCostMinor != 100 || l.PriceBasisQuantity != "1" ||
		l.OriginalQuantity != "10" || l.RemainingQuantity != "4" || kernel.FormatTimestamp(l.ReceivedAt) != "2026-01-01T00:00:00.000000Z" ||
		receipt.Allocations != nil || receipt.TotalCostMinor != nil {
		t.Errorf("mv.r1 with its layer: %+v %+v", receipt, receipt.CostLayer)
	}
	shipped, err := s.c.STK.GetMovement(s.lead, s.ship)
	s.must(err)
	if shipped.Kind != stkapi.MovementShipmentIssue || shipped.SourceKind != stkapi.SourceShipmentLine || shipped.SourceID != "shipment.1" ||
		shipped.SourceLineID != "S1" || shipped.Number != "" || shipped.TotalCostMinor == nil || *shipped.TotalCostMinor != 200 {
		t.Errorf("the shipment issue: %+v", shipped)
	}
	arrived, err := s.c.STK.GetMovement(s.mate, "mv.h1.in")
	s.must(err)
	if arrived.Kind != stkapi.HandoverTransfer || arrived.SourceID != "mv.h1" || arrived.CostLayer == nil || arrived.CostLayer.OriginalQuantity != "1" {
		t.Errorf("the arrival of the handover: %+v", arrived)
	}

	// Each filter narrows.
	for _, c := range []struct {
		q    stkapi.MovementListQuery
		want []string
	}{
		{stkapi.MovementListQuery{Kind: stkapi.MovementReceive}, []string{"mv.r3", "mv.r2", "mv.r1"}},
		{stkapi.MovementListQuery{Kind: stkapi.MovementShipmentIssue}, []string{s.ship}},
		{stkapi.MovementListQuery{DocumentType: "stock_adjustment"}, []string{"mv.a2", "mv.a1"}},
		{stkapi.MovementListQuery{DocumentType: "stock_issue"}, []string{"mv.i2", "mv.i1"}},
		{stkapi.MovementListQuery{DocumentType: "stock_adjustment", Kind: stkapi.AdjustIn}, []string{"mv.a1"}},
		{stkapi.MovementListQuery{DocumentType: "stock_adjustment", Kind: stkapi.MovementReceive}, []string{}},
		{stkapi.MovementListQuery{Number: numbers["mv.i1"]}, []string{"mv.i1"}},
		{stkapi.MovementListQuery{Number: "GRN-1999-99999"}, []string{}},
		{stkapi.MovementListQuery{SkuID: "sku.2"}, []string{"mv.a2", "mv.r2"}},
		{stkapi.MovementListQuery{SkuID: stkK1.SkuID, LocationID: stkK1.LocationID, BatchID: stkK1.BatchID, CustodyKind: stkK1.CustodyKind},
			[]string{"mv.h1", s.ship, "mv.a1", "mv.i2", "mv.i1", "mv.r1"}},
		{stkapi.MovementListQuery{LocationID: "loc.factory"}, []string{"mv.h1.in"}},
		{stkapi.MovementListQuery{CustodyKind: stkapi.CustodyExternalFactoryMaterial}, []string{"mv.h1.in"}},
		{stkapi.MovementListQuery{BatchID: "batch.none"}, []string{}},
		{stkapi.MovementListQuery{SourceKind: stkapi.SourceShipmentLine, SourceID: "shipment.1"}, []string{s.ship}},
		{stkapi.MovementListQuery{SourceKind: "mfg_handover"}, []string{"mv.h1.in", "mv.h1"}},
		{stkapi.MovementListQuery{SourceID: "mv.h1"}, []string{"mv.h1.in", "mv.h1"}},
		{stkapi.MovementListQuery{From: "2026-01-03T00:00:00.000000Z", Until: "2026-01-06T00:00:00.000000Z"}, []string{"mv.a1", "mv.i2", "mv.i1"}},
		{stkapi.MovementListQuery{From: "2026-01-08T00:00:00Z"}, []string{"mv.h1.in", "mv.h1", s.ship, "mv.r3"}},
		{stkapi.MovementListQuery{Until: "2026-01-02T00:00:00.000001Z"}, []string{"mv.r2", "mv.r1"}},
		// The zero instant bounds a period like any other: nothing is before it, everything after it.
		{stkapi.MovementListQuery{Until: "0001-01-01T00:00:00Z"}, []string{}},
		{stkapi.MovementListQuery{From: "0001-01-01T00:00:00Z"}, everything},
		{stkapi.MovementListQuery{Search: "I2"}, []string{"mv.i2"}},
		{stkapi.MovementListQuery{Search: strings.ToLower(numbers["mv.r1"])}, []string{"mv.r1"}},
		{stkapi.MovementListQuery{Search: "_"}, []string{}},
		{stkapi.MovementListQuery{DocumentType: "stock_receipt", SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1",
			CustodyKind: stkapi.CustodyOwnWarehouse, Number: numbers["mv.r1"], From: "2026-01-01T00:00:00Z", Until: "2026-01-02T00:00:00Z",
			Search: "r1"}, []string{"mv.r1"}},
	} {
		if got := list(s.lead, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	// A filter does not widen the sight.
	if got := list(s.solo, stkapi.MovementListQuery{SkuID: "sku.1"}); !slices.Equal(got, []string{"mv.i2"}) {
		t.Errorf("an own-scope actor lists sku.1's %v", got)
	}

	// Paging: three at a time, in the order of the whole list, the last page without a cursor.
	var paged []string
	after := ""
	for range 5 {
		p, err := s.c.STK.ListMovementPage(s.lead, stkapi.MovementListQuery{Limit: 3, After: after})
		s.must(err)
		for _, m := range p.Movements {
			paged = append(paged, m.MovementID)
		}
		if after = p.Next; after == "" {
			break
		}
	}
	if !slices.Equal(paged, everything) || after != "" {
		t.Errorf("paged %v, last cursor %q", paged, after)
	}

	// Refusals, each audited; a caller without stk.read; a movement that does not exist.
	bad := []stkapi.MovementListQuery{{Kind: "transfer"}, {DocumentType: "claim"}, {Number: "grn-1"}, {SkuID: "a b"}, {LocationID: "-x"},
		{BatchID: "b/1"}, {CustodyKind: "warehouse"}, {SourceKind: "x y"}, {SourceID: "a:b c"}, {From: "2026-01-01"}, {Until: "tomorrow"},
		{From: "2026-01-02T00:00:00Z", Until: "2026-01-02T00:00:00Z"}, {From: "0001-01-01T00:00:00Z", Until: "0001-01-01T00:00:00Z"},
		{From: "2026-01-03T00:00:00Z", Until: "2026-01-02T00:00:00Z"}, {Search: "a\nb"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}}
	for _, q := range bad {
		_, err = s.c.STK.ListMovementPage(s.lead, q)
		if code(err) != kernel.CodeSchemaInvalid || (q.From != "" && q.Until != "" && path(err) != "/until") {
			t.Errorf("%+v: %s at %s", q, code(err), path(err))
		}
	}
	_, err = s.c.STK.ListMovementPage(s.none, stkapi.MovementListQuery{})
	s.want(err, kernel.CodePermissionDenied)
	_, err = s.c.STK.GetMovement(s.none, "mv.r1")
	s.want(err, kernel.CodePermissionDenied)
	_, err = s.c.STK.GetMovement(s.lead, "mv.none")
	s.want(err, kernel.CodeNotFound)
	_, err = s.c.STK.GetMovement(s.lead, "a b")
	s.want(err, kernel.CodeSchemaInvalid)
	trail, err := s.c.STK.Audit(s.keeper)
	s.must(err)
	refused, read := 0, 0
	for _, e := range trail {
		switch {
		case e.Command == stkapi.CommandListMovements && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == stkapi.CommandGetMovement && e.Outcome == "read":
			read++
		}
	}
	if refused != len(bad) || read == 0 {
		t.Errorf("%d refused stock.movement.list and %d answered stock.movement.get entries in the audit trail", refused, read)
	}
}
