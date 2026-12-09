//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The claim's formal number (S7-12 batch 3; POL document type claim; Context Map R93): claim.open has
// POL issue it in its preparation, before CLM's transaction, and the claim is opened with it.

func (w *fulWorld) openCmd(id, shipment string) clmapi.OpenClaim {
	return clmapi.OpenClaim{IdempotencyKey: w.key(), ClaimID: id, OrderID: w.order.ObjectID, ShipmentID: shipment, ShipmentLineID: "S1",
		Reason: "客户投诉：色差"}
}

func (w *fulWorld) claimNumber(id string) string {
	w.t.Helper()
	v, err := w.c.CLM.GetClaim(w.merch, id)
	w.must(err)
	return v.Number
}

// A claim is opened with its number, from the company's rule in force for claims (the fixture's
// CLM-<year>-NNNNN), for its ID as business reference, and keeps it through its returns. The read and
// the event that announces the claim show it; the catalogue says claim.open takes it. An opening
// refused — of a line not confirmed, another request under a taken ID, a claim ID the opener does not
// see — takes no number, and an opening answered from the stored claim (the same command again, or the
// same request under another key) takes no second one.
func TestAClaimIsOpenedWithItsNumber(t *testing.T) {
	w := newFulWorld(t)
	w.confirmQuantity("shipment.1", "100")
	w.prepareOnly("shipment.prep", "10")
	_, err := w.c.CLM.OpenClaim(w.merch, w.openCmd("claim.prep", "shipment.prep"))
	w.want(err, kernel.CodeInvalidState)
	if n := w.issuedOf(polapi.DocumentTypeClaim); n != 0 {
		t.Fatalf("a refused opening took %d numbers", n)
	}
	cmd := w.openCmd("claim.1", "shipment.1")
	first, err := w.c.CLM.OpenClaim(w.merch, cmd)
	w.must(err)
	again, err := w.c.CLM.OpenClaim(w.merch, cmd)
	w.must(err)
	cmd.IdempotencyKey = w.key()
	answered, err := w.c.CLM.OpenClaim(w.merch, cmd)
	w.must(err)
	other := w.openCmd("claim.1", "shipment.1")
	other.Reason = "另一项投诉"
	_, err = w.c.CLM.OpenClaim(w.merch, other)
	w.want(err, clmapi.CodeBusinessKeyConflict)
	// Visibility first: an opener who sees only their own claims is told the merchandiser's claim
	// ID is not found, and takes no number for it.
	own := w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: actorRef("human", "clerk.own"),
		Permissions: []string{clmapi.CommandOpenClaim, clmapi.PermissionRead, "ful.read", "number.issue"}, DataScope: authorizationScope("own")})
	_, err = w.c.CLM.OpenClaim(own, w.openCmd("claim.1", "shipment.1"))
	w.want(err, kernel.CodeNotFound)
	if first.Replayed || !again.Replayed || !answered.Replayed || w.claimNumber("claim.1") != numberOf("CLM-", 1) ||
		w.issuedOf(polapi.DocumentTypeClaim) != 1 {
		t.Fatalf("claim.1: %+v %+v %+v, %q, %d numbers", first, again, answered, w.claimNumber("claim.1"), w.issuedOf(polapi.DocumentTypeClaim))
	}
	_, err = w.c.CLM.RegisterReturn(w.merch, clmapi.RegisterReturn{IdempotencyKey: w.key(), ClaimID: "claim.1", ReturnID: "return.1",
		Quantity: "10", Condition: "色差"})
	w.must(err)
	if n := w.claimNumber("claim.1"); n != numberOf("CLM-", 1) {
		t.Fatalf("after the return: %q", n)
	}
	if e := w.eventOf(clmapi.Source, clmapi.EventClaimOpened, "claim_id", "claim.1"); e == nil || e["number"] != numberOf("CLM-", 1) {
		t.Fatalf("the event: %v", e)
	}
	if got := w.numbersFor(w.merch, polapi.DocumentTypeClaim, "claim.1"); !slices.Equal(got, []string{numberOf("CLM-", 1)}) {
		t.Fatalf("POL's record: %v", got)
	}
	if by := w.numberedBy(w.merch, polapi.DocumentTypeClaim); !slices.Equal(by, []string{clmapi.CommandOpenClaim}) {
		t.Fatalf("the catalogue: %v", by)
	}
}

// The same opening after a transaction that did not commit is opened with the number POL issued the
// first time (the real preparation: the derived key, no rule named); two openings of one new claim
// at once, under two keys, open it once — the second is answered from it — with one number.
func TestAClaimsNumberAcrossARollbackAndARace(t *testing.T) {
	w := newFulWorld(t)
	w.confirmQuantity("shipment.1", "100")
	cmd := w.openCmd("claim.1", "shipment.1")
	drop := failInsertIn(w.world, "brant_clm.action_result")
	_, err := w.c.CLM.OpenClaim(w.merch, cmd)
	if _, refused := kernel.AsRejection(err); err == nil || refused || !strings.Contains(err.Error(), "test storage failure") {
		t.Fatalf("the opening whose transaction fails: %v", err)
	}
	if _, err = w.c.CLM.GetClaim(w.merch, "claim.1"); code(err) != kernel.CodeNotFound || w.issuedOf(polapi.DocumentTypeClaim) != 1 {
		t.Fatalf("after the rollback: %v, %d numbers", err, w.issuedOf(polapi.DocumentTypeClaim))
	}
	drop()
	r, err := w.c.CLM.OpenClaim(w.merch, cmd)
	w.must(err)
	if r.Replayed || w.claimNumber("claim.1") != numberOf("CLM-", 1) || w.issuedOf(polapi.DocumentTypeClaim) != 1 {
		t.Fatalf("the retry: %q (replayed %v)", w.claimNumber("claim.1"), r.Replayed)
	}
	race := w.openCmd("claim.race", "shipment.1")
	var wg sync.WaitGroup
	receipts := make([]clmapi.Receipt, 2)
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := race
			c.IdempotencyKey = w.key()
			receipts[i], errs[i] = w.c.CLM.OpenClaim(w.merch, c)
		}()
	}
	wg.Wait()
	w.must(errs[0])
	w.must(errs[1])
	if receipts[0].Replayed == receipts[1].Replayed || w.claimNumber("claim.race") != numberOf("CLM-", 2) || w.issuedOf(polapi.DocumentTypeClaim) != 2 {
		t.Fatalf("one claim opened at once twice: %+v, %q, %d numbers", receipts, w.claimNumber("claim.race"), w.issuedOf(polapi.DocumentTypeClaim))
	}
}

// Without the company's rule, or by an opener without number.issue, a claim is not opened: POL's
// refusal at /args/claim_id, nothing opened, nothing taken.
func TestAClaimWithoutARuleIsRefused(t *testing.T) {
	w := newFulWorld(t)
	w.confirmQuantity("shipment.1", "100")
	refusedByTheRule(t, w.world, ruleRefusals{docType: polapi.DocumentTypeClaim, fixture: "claim.seq", path: "/args/claim_id", actor: w.merch,
		bare: withoutNumberIssue(w.world, "clerk.bare", clmapi.CommandOpenClaim, clmapi.PermissionRead, "ful.read"),
		run: func(ctx context.Context) error {
			_, err := w.c.CLM.OpenClaim(ctx, w.openCmd("claim.x", "shipment.1"))
			return err
		},
		written: func() bool {
			_, err := w.c.CLM.GetClaim(w.merch, "claim.x")
			return code(err) != kernel.CodeNotFound
		}})
}

// A claim opened before claims were numbered has none and keeps none: a return is registered on it
// as before.
func TestAClaimFromBeforeClaimsWereNumbered(t *testing.T) {
	w := newFulWorld(t)
	w.confirmQuantity("shipment.1", "100")
	_, err := w.c.CLM.OpenClaim(w.merch, w.openCmd("claim.old", "shipment.1"))
	w.must(err)
	unnumbered(w.world, "brant_clm.claim_case", "claim_id", "claim.old")
	_, err = w.c.CLM.RegisterReturn(w.merch, clmapi.RegisterReturn{IdempotencyKey: w.key(), ClaimID: "claim.old", ReturnID: "return.1",
		Quantity: "10", Condition: "色差"})
	w.must(err)
	if n := w.claimNumber("claim.old"); n != "" || w.issuedOf(polapi.DocumentTypeClaim) != 1 {
		t.Fatalf("the claim from before: %q", n)
	}
}
