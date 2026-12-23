//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/bootstrap"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	stkapi "go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/foundation/database/pgtest"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The formal numbers of a goods receipt, a goods issue and a stock adjustment (S7-12 batch 3; POL
// document types stock_receipt, stock_issue, stock_adjustment; Context Map R92): stock.receive,
// stock.issue and stock.adjust have POL issue the number of the movement they record in their
// preparation, before STK's transaction. The movements shipment.confirm writes through
// StockAvailability v1 and those of a handover take none.

// stkWorld is a company with STK enabled, the fixture's rules and the keeper: a human with STK's
// commands and number.issue, as the purchaser's and the administrator's jobs have them between them.
type stkWorld struct {
	*world
	keeper context.Context
}

func newStkWorld(t *testing.T) *stkWorld {
	w := newWorld(t)
	w.fulfilmentNumbers()
	s := &stkWorld{world: w}
	s.keeper = w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: "stk.keeper"},
		Permissions: []string{stkapi.CommandConfigure, stkapi.CommandReceive, stkapi.CommandIssue, stkapi.CommandAdjust, stkapi.CommandPlace,
			stkapi.CommandRelease, stkapi.PermissionRead, stkapi.PermissionAudit, "number.issue", "pol.read"}, DataScope: "company"})
	w.must(enable(w, s.keeper))
	w.knownSkus("sku.1", "sku.2")
	return s
}

func (s *stkWorld) issue(ctx context.Context, key, id, qty string) (stkapi.Receipt, error) {
	return s.c.STK.IssueStock(ctx, stkapi.IssueStock{IdempotencyKey: key, MovementID: id, SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1",
		CustodyKind: stkapi.CustodyOwnWarehouse, Quantity: qty, UnitID: "PCS", UnitRevision: 1})
}

func (s *stkWorld) adjust(ctx context.Context, key, id, direction, qty string) (stkapi.Receipt, error) {
	cmd := stkapi.AdjustStock{IdempotencyKey: key, MovementID: id, Direction: direction, SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1",
		CustodyKind: stkapi.CustodyOwnWarehouse, Quantity: qty, UnitID: "PCS", UnitRevision: 1, Reason: "盘点"}
	if direction == stkapi.AdjustIn {
		cmd.Currency, cmd.MinorUnits, cmd.UnitCostMinor, cmd.PriceBasisQty = "USD", 2, "100", "1"
	}
	return s.c.STK.AdjustStock(ctx, cmd)
}

// numbers returns the movements of sku.1's balance at loc.1, batch.1, as "<movement>:<kind>=<number>".
func (s *stkWorld) numbers() []string {
	s.t.Helper()
	ms, err := s.c.STK.ListMovements(s.keeper, stkapi.BalanceKey{SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1",
		CustodyKind: stkapi.CustodyOwnWarehouse})
	if code(err) == kernel.CodeNotFound {
		return nil // no balance yet
	}
	s.must(err)
	var out []string
	for _, m := range ms {
		out = append(out, m.MovementID+":"+m.Kind+"="+m.Number)
	}
	slices.Sort(out)
	return out
}

// A goods receipt, a goods issue and a stock adjustment (in or out) are each recorded with their
// number, from the company's rule in force for their type (the fixture's GRN-, GIN- and SAJ-<year>-
// NNNNN), for the movement ID as business reference. The movement list and the events show them; the
// catalogue says which command takes each. A movement refused — an issue the balance does not cover,
// another request under a taken movement ID — takes no number, and the same command again is
// answered from its result. The movement shipment.confirm writes through StockAvailability v1 and a
// handover's take none.
func TestStockDocumentsAreNumberedAsTheyAreRecorded(t *testing.T) {
	s := newStkWorld(t)
	_, err := s.issue(s.keeper, s.key(), "mv.short", "1")
	s.want(err, stkapi.CodeStockInsufficient)
	r := receive("mv.r1", "sku.1", "10", "100", "1", "")
	first, err := s.c.STK.ReceiveStock(s.keeper, r)
	s.must(err)
	again, err := s.c.STK.ReceiveStock(s.keeper, r)
	s.must(err)
	r.IdempotencyKey = s.key()
	_, err = s.c.STK.ReceiveStock(s.keeper, r)
	s.want(err, stkapi.CodeBusinessKeyConflict)
	if first.Replayed || !again.Replayed || s.issuedOf(polapi.DocumentTypeStockReceipt) != 1 || s.issuedOf(polapi.DocumentTypeStockIssue) != 0 {
		t.Fatalf("the receipt: %+v %+v, %d receipts, %d issues numbered", first, again, s.issuedOf(polapi.DocumentTypeStockReceipt),
			s.issuedOf(polapi.DocumentTypeStockIssue))
	}
	_, err = s.issue(s.keeper, s.key(), "mv.i1", "4")
	s.must(err)
	_, err = s.adjust(s.keeper, s.key(), "mv.a1", stkapi.AdjustIn, "2")
	s.must(err)
	_, err = s.adjust(s.keeper, s.key(), "mv.a2", stkapi.AdjustOut, "1")
	s.must(err)
	db, err := bentopg.NewDB(pgtest.AppPool(t))
	s.must(err)
	shipped := callIssue(t, db, s.scope("company.A"), shipment("shipment.1", "S1", "sku.1", "", "2"))
	if !shipped.OK() {
		t.Fatalf("the shipment's issue: %+v", shipped)
	}
	_, err = s.c.STK.RecordHandover(s.keeper, stkapi.RecordHandover{IdempotencyKey: s.key(), MovementID: "mv.h1", Kind: stkapi.HandoverScrap,
		SkuID: "sku.1", LocationID: "loc.1", BatchID: "batch.1", CustodyKind: stkapi.CustodyOwnWarehouse, Quantity: "1", UnitID: "PCS",
		UnitRevision: 1, Reason: "报废"})
	s.must(err)
	want := []string{"mv.a1:adjust_in=" + numberOf("SAJ-", 1), "mv.a2:adjust_out=" + numberOf("SAJ-", 2), "mv.h1:handover_scrap=",
		"mv.i1:issue=" + numberOf("GIN-", 1), "mv.r1:receive=" + numberOf("GRN-", 1), shipped.MovementID + ":shipment_issue="}
	slices.Sort(want)
	if got := s.numbers(); !slices.Equal(got, want) {
		t.Fatalf("the movements: %v, want %v", got, want)
	}
	for _, x := range []struct{ typ, id, number string }{{stkapi.EventStockReceived, "mv.r1", numberOf("GRN-", 1)},
		{stkapi.EventStockIssued, "mv.i1", numberOf("GIN-", 1)}, {stkapi.EventStockAdjusted, "mv.a1", numberOf("SAJ-", 1)},
		{stkapi.EventStockAdjusted, "mv.a2", numberOf("SAJ-", 2)}, {stkapi.EventStockIssued, "mv.h1", ""}} {
		e := s.eventOf(stkapi.Source, x.typ, "movement_id", x.id)
		if got, _ := e["number"].(string); e == nil || got != x.number {
			t.Fatalf("the event of %s: %v", x.id, e)
		}
	}
	if s.issuedOf(polapi.DocumentTypeStockReceipt) != 1 || s.issuedOf(polapi.DocumentTypeStockIssue) != 1 ||
		s.issuedOf(polapi.DocumentTypeStockAdjustment) != 2 {
		t.Fatal("POL issued numbers for other movements")
	}
	if got := s.numbersFor(s.keeper, polapi.DocumentTypeStockIssue, "mv.i1"); !slices.Equal(got, []string{numberOf("GIN-", 1)}) {
		t.Fatalf("POL's record: %v", got)
	}
	for typ, command := range map[string]string{polapi.DocumentTypeStockReceipt: stkapi.CommandReceive, polapi.DocumentTypeStockIssue: stkapi.CommandIssue,
		polapi.DocumentTypeStockAdjustment: stkapi.CommandAdjust} {
		if by := s.numberedBy(s.keeper, typ); !slices.Equal(by, []string{command}) {
			t.Fatalf("the catalogue of %s: %v", typ, by)
		}
	}
}

// The same receipt after a transaction that did not commit is recorded with the number POL issued the
// first time (the real preparation: the derived key, no rule named); two receipts of one new movement
// at once, under two keys, record it once — the other is refused, the movement ID taken — with one
// number.
func TestAStockMovementsNumberAcrossARollbackAndARace(t *testing.T) {
	s := newStkWorld(t)
	r := receive("mv.r1", "sku.1", "10", "100", "1", "")
	drop := failInsertIn(s.world, "brant_stk.action_result")
	_, err := s.c.STK.ReceiveStock(s.keeper, r)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the receipt whose transaction fails: %v", err)
	}
	if len(s.numbers()) != 0 || s.issuedOf(polapi.DocumentTypeStockReceipt) != 1 {
		t.Fatalf("after the rollback: %v, %d numbers", s.numbers(), s.issuedOf(polapi.DocumentTypeStockReceipt))
	}
	drop()
	got, err := s.c.STK.ReceiveStock(s.keeper, r)
	s.must(err)
	if got.Replayed || !slices.Equal(s.numbers(), []string{"mv.r1:receive=" + numberOf("GRN-", 1)}) || s.issuedOf(polapi.DocumentTypeStockReceipt) != 1 {
		t.Fatalf("the retry: %v (replayed %v)", s.numbers(), got.Replayed)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); _, errs[i] = s.issue(s.keeper, s.key(), "mv.race", "3") }()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("two issues of one movement at once: %v, %v", errs[0], errs[1])
	}
	for _, err := range errs {
		if err != nil && code(err) != stkapi.CodeBusinessKeyConflict && code(err) != kernel.CodeVersionConflict {
			t.Fatalf("the second issue: %v", err)
		}
	}
	if s.issuedOf(polapi.DocumentTypeStockIssue) != 1 || !slices.Contains(s.numbers(), "mv.race:issue="+numberOf("GIN-", 1)) {
		t.Fatalf("one issue recorded at once twice: %v, %d numbers", s.numbers(), s.issuedOf(polapi.DocumentTypeStockIssue))
	}
}

// An issue sent while a receipt into its balance is committing: the issue prepares on the empty
// balance — its judgement refuses, so no number is taken — and its transaction, which waited for the
// balance behind the receipt, finds the stock. It is then prepared again, takes its number and is
// recorded; it is never an internal error. The order of the two commits is made certain: a session
// holds the balance row both commands lock; the receipt queues on it first, then the issue.
func TestAnIssuePreparedBeforeTheStockArrives(t *testing.T) {
	s := newStkWorld(t)
	_, err := s.c.STK.ReceiveStock(s.keeper, receive("mv.r0", "sku.1", "1", "100", "1", ""))
	s.must(err)
	_, err = s.issue(s.keeper, s.key(), "mv.i0", "1")
	s.must(err)
	release := holdRow(t, s.world, "brant_stk.stock_balance", "sku_id = 'sku.1'")
	until := func(n int) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); waiters(t) < n; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				release()
				t.Fatalf("%d sessions waiting, want %d", waiters(t), n)
			}
		}
	}
	received, issued := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := s.c.STK.ReceiveStock(s.keeper, receive("mv.r1", "sku.1", "5", "100", "1", ""))
		received <- err
	}()
	until(1)
	go func() { _, err := s.issue(s.keeper, s.key(), "mv.i1", "3"); issued <- err }()
	until(2)
	if n := s.issuedOf(polapi.DocumentTypeStockIssue); n != 1 {
		release()
		t.Fatalf("the issue prepared on the empty balance took a number: %d issue numbers", n)
	}
	release()
	s.must(<-received)
	s.must(<-issued)
	if got := s.numbers(); !slices.Contains(got, "mv.i1:issue="+numberOf("GIN-", 2)) || s.issuedOf(polapi.DocumentTypeStockIssue) != 2 {
		t.Fatalf("the issue: %v", got)
	}
}

// Without the company's rule of its type, or by an actor without number.issue, a movement is not
// recorded: POL's refusal at /args/movement_id, nothing recorded, nothing taken.
func TestAStockMovementWithoutARuleIsRefused(t *testing.T) {
	for _, x := range []struct {
		docType, fixture string
		run              func(s *stkWorld, ctx context.Context) error
	}{
		{polapi.DocumentTypeStockReceipt, "stock_receipt.seq", func(s *stkWorld, ctx context.Context) error {
			r := receive("mv.x", "sku.1", "1", "100", "1", "")
			r.IdempotencyKey = s.key()
			_, err := s.c.STK.ReceiveStock(ctx, r)
			return err
		}},
		{polapi.DocumentTypeStockIssue, "stock_issue.seq", func(s *stkWorld, ctx context.Context) error {
			_, err := s.issue(ctx, s.key(), "mv.x", "1")
			return err
		}},
		{polapi.DocumentTypeStockAdjustment, "stock_adjustment.seq", func(s *stkWorld, ctx context.Context) error {
			_, err := s.adjust(ctx, s.key(), "mv.x", stkapi.AdjustOut, "1")
			return err
		}},
	} {
		t.Run(x.docType, func(t *testing.T) {
			s := newStkWorld(t)
			_, err := s.c.STK.ReceiveStock(s.keeper, receive("mv.stock", "sku.1", "10", "100", "1", ""))
			s.must(err)
			refusedByTheRule(t, s.world, ruleRefusals{docType: x.docType, fixture: x.fixture, path: "/args/movement_id", actor: s.keeper,
				bare: withoutNumberIssue(s.world, "stk.bare", stkapi.CommandReceive, stkapi.CommandIssue, stkapi.CommandAdjust, stkapi.PermissionRead),
				run:  func(ctx context.Context) error { return x.run(s, ctx) },
				written: func() bool {
					return slices.ContainsFunc(s.numbers(), func(m string) bool { return strings.HasPrefix(m, "mv.x:") })
				}})
		})
	}
}

// A movement recorded before stock documents were numbered has none and keeps none (the table is
// append-only); the balance it made is issued from as before.
func TestAStockMovementFromBeforeStockDocumentsWereNumbered(t *testing.T) {
	s := newStkWorld(t)
	_, err := s.c.STK.ReceiveStock(s.keeper, receive("mv.old", "sku.1", "10", "100", "1", ""))
	s.must(err)
	unnumbered(s.world, "brant_stk.stock_movement", "movement_id", "mv.old")
	_, err = s.issue(s.keeper, s.key(), "mv.i1", "4")
	s.must(err)
	if got := s.numbers(); !slices.Equal(got, []string{"mv.i1:issue=" + numberOf("GIN-", 1), "mv.old:receive="}) {
		t.Fatalf("the movements: %v", got)
	}
}
