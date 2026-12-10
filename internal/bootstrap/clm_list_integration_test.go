//go:build integration

package bootstrap_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// clmOpeners are what a claim's opener holds: claim.open and return.register with CLM's read and
// audit, FUL's read (the shipment line is read as the opener) and number.issue (POL numbers a claim
// as its opener, S7-12).
var clmOpeners = []string{clmapi.CommandOpenClaim, clmapi.CommandRegisterReturn, clmapi.PermissionRead, clmapi.PermissionAudit, "ful.read",
	"number.issue"}

// clmFixture is the claims of TestClaimListFollowsTheReadByID and of the schema test, on two confirmed
// shipments of the order world:
//
//	claim.m1  shipment.1  the merchandiser (no team)   open, citing evidence, a return of 10 with evidence and a note
//	claim.e1  shipment.1  eve (east)                   a credit note of 100.00 decided, closed
//	claim.l1  shipment.2  the lead (after-sales)       open, a rejection decided
type clmFixture struct {
	*fulWorld
	lead, eve, ann, mate, solo, outside, none, reviewer context.Context
}

func newClmFixture(t *testing.T) *clmFixture {
	w := &clmFixture{fulWorld: newFulWorld(t)}
	w.confirmQuantity("shipment.1", "100")
	w.confirmQuantity("shipment.2", "20")
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.lead = human("company.A", "clm.lead", authorization.DataScopeCompany, "after", clmOpeners)
	w.eve = human("company.A", "clm.eve", authorization.DataScopeCompany, "east", clmOpeners)
	w.ann = human("company.A", "clm.ann", authorization.DataScopeTeam, "east", clmOpeners)
	w.mate = human("company.A", "clm.mate", authorization.DataScopeTeam, "after", clmOpeners)
	w.solo = human("company.A", "clm.solo", "own", "west", clmOpeners)
	w.outside = human("company.B", "clm.outside", authorization.DataScopeCompany, "", clmOpeners)
	w.none = human("company.A", "clm.none", authorization.DataScopeCompany, "", []string{clmapi.CommandOpenClaim, "ful.read"})
	w.reviewer = w.assign("clm.reviewer", "order_reviewer")
	open := func(ctx context.Context, id, shipment, reason string, evidence ...string) {
		t.Helper()
		_, err := w.c.CLM.OpenClaim(ctx, clmapi.OpenClaim{IdempotencyKey: w.key(), ClaimID: id, OrderID: w.order.ObjectID, ShipmentID: shipment,
			ShipmentLineID: "S1", Reason: reason, EvidenceIDs: evidence})
		w.must(err)
	}
	decide := func(id, kind, amount string, version int64) {
		t.Helper()
		_, err := w.c.CLM.DecideRemedy(w.reviewer, clmapi.DecideRemedy{IdempotencyKey: w.key(), ClaimID: id, RemedyID: "rem." + id, RemedyKind: kind,
			AmountMinor: amount, Reason: "复核", ExpectedVersion: version})
		w.must(err)
	}
	open(w.merch, "claim.m1", "shipment.1", "客户投诉：色差", "evidence")
	_, err := w.c.CLM.RegisterReturn(w.merch, clmapi.RegisterReturn{IdempotencyKey: w.key(), ClaimID: "claim.m1", ReturnID: "return.1",
		Quantity: "10", Condition: "色差", Note: "退回 10 件，待复检", EvidenceIDs: []string{"evidence"}})
	w.must(err)
	open(w.eve, "claim.e1", "shipment.1", "客户投诉：短装")
	decide("claim.e1", clmapi.KindCreditNote, "10000", 1)
	_, err = w.c.CLM.CloseClaim(w.merch2, clmapi.CloseClaim{IdempotencyKey: w.key(), ClaimID: "claim.e1", ExpectedVersion: 2, Summary: "折让已决"})
	w.must(err)
	open(w.lead, "claim.l1", "shipment.2", "客户投诉：包装")
	decide("claim.l1", clmapi.KindReject, "", 1)
	return w
}

// claim.list and claim.get over HTTP (S7-12 follow-up, ADR-BR-NUM-007): a page of the claims the
// caller sees, most recently opened first, each with its formal number. A claim is listed to a
// caller exactly when claim.get shows it — its owner within the caller's data scope, for the
// company, the team, the owner and another company alike — and an entry states what the read by ID
// shows of it. Each filter narrows (status, order, customer, shipment, number, the text of the ID or
// the number), the cursor pages, a refused query is audited, and a caller without clm.read is
// refused.
func TestClaimListFollowsTheReadByID(t *testing.T) {
	w := newClmFixture(t)
	callers := append([]listCaller{{"the merchandiser", w.merch}, {"the lead", w.lead}, {"the east owner", w.eve}, {"the east team", w.ann},
		{"the lead's team", w.mate}, {"an own-scope actor", w.solo}, {"another company", w.outside}}, otherCallers(w.world, "clm", clmOpeners)...)
	universe := []string{"claim.m1", "claim.e1", "claim.l1"}
	list := func(ctx context.Context, q clmapi.ClaimListQuery) []string {
		t.Helper()
		p, err := w.c.CLM.ListClaims(ctx, q)
		w.must(err)
		ids := []string{}
		for _, c := range p.Claims {
			ids = append(ids, c.ClaimID)
		}
		return ids
	}
	all := func(ctx context.Context) []string { return list(ctx, clmapi.ClaimListQuery{}) }
	get := func(ctx context.Context, id string) error {
		_, err := w.c.CLM.GetClaim(ctx, id)
		return err
	}
	sameSight(t, "claim", callers, universe, all, get)
	for _, c := range []struct {
		ctx  context.Context
		name string
		want []string
	}{
		{w.merch, "the merchandiser", []string{"claim.l1", "claim.e1", "claim.m1"}},
		{w.ann, "the east team", []string{"claim.e1"}},
		{w.mate, "the lead's team", []string{"claim.l1"}},
		{w.solo, "an own-scope actor", []string{}},
		{w.outside, "another company", []string{}},
		{callers[7].ctx, callers[7].name + " (as the east team)", []string{"claim.e1"}},
		{callers[8].ctx, callers[8].name, []string{"claim.l1", "claim.e1", "claim.m1"}},
		{callers[9].ctx, callers[9].name, []string{}},
	} {
		if got := all(c.ctx); !slices.Equal(got, c.want) {
			t.Errorf("%s lists %v, want %v (most recently opened first)", c.name, got, c.want)
		}
	}

	// Every entry states what the read by ID shows of the claim.
	page, err := w.c.CLM.ListClaims(w.merch, clmapi.ClaimListQuery{})
	w.must(err)
	numbers := map[string]string{}
	for _, e := range page.Claims {
		v, err := w.c.CLM.GetClaim(w.merch, e.ClaimID)
		w.must(err)
		kind, amount := "", ""
		if v.Remedy != nil {
			kind, amount = v.Remedy.Kind, v.Remedy.AmountMinor
		}
		if e.Number == "" || e.Number != v.Number || e.Status != v.Status || e.RowVersion != v.RowVersion || e.OrderID != v.OrderID ||
			e.CustomerID != v.CustomerID || e.ShipmentID != v.ShipmentID || e.ShipmentLineID != v.ShipmentLineID || e.OrderLineID != v.OrderLineID ||
			e.SkuID != v.SkuID || e.ShippedQuantity != v.ShippedQuantity || e.UnitID != v.UnitID || e.Currency != v.Currency ||
			e.MinorUnits != v.MinorUnits || e.Reason != v.Reason ||
			e.RemedyKind != kind || e.RemedyAmountMinor != amount || e.OpenedBy != v.OpenedBy || e.OwnerActorID != v.OpenedBy.ID ||
			!e.OpenedAt.Equal(v.OpenedAt) || e.OpenedAt.IsZero() || !e.ClosedAt.Equal(v.ClosedAt) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
		numbers[e.ClaimID] = e.Number
	}
	year := shanghaiYear()
	if numbers["claim.m1"] != "CLM-"+year+"-00001" || numbers["claim.e1"] != "CLM-"+year+"-00002" || numbers["claim.l1"] != "CLM-"+year+"-00003" {
		t.Errorf("the numbers %v", numbers)
	}
	closed, err := w.c.CLM.GetClaim(w.eve, "claim.e1")
	w.must(err)
	if e := page.Claims[1]; e.Status != clmapi.StatusClosed || e.RemedyKind != clmapi.KindCreditNote || e.RemedyAmountMinor != "10000" ||
		e.Currency != "USD" || e.MinorUnits != 2 || e.ShippedQuantity != "100" || e.ClosedAt.IsZero() || e.OwnerActorID != "clm.eve" || e.SkuID == "" ||
		closed.SkuID != e.SkuID || closed.SpecRevision < 1 || closed.OrderLineID != "L1" {
		t.Errorf("claim.e1 is listed %+v, read %+v", e, closed)
	}
	if e := page.Claims[2]; e.Status != clmapi.StatusOpen || e.RemedyKind != "" || e.RemedyAmountMinor != "" || !e.ClosedAt.IsZero() {
		t.Errorf("claim.m1 is listed %+v", e)
	}
	if e := page.Claims[0]; e.RemedyKind != clmapi.KindReject || e.RemedyAmountMinor != "0" || e.ShipmentID != "shipment.2" {
		t.Errorf("claim.l1 is listed %+v", e)
	}

	// Each filter narrows.
	customer := page.Claims[0].CustomerID
	for _, c := range []struct {
		q    clmapi.ClaimListQuery
		want []string
	}{
		{clmapi.ClaimListQuery{Status: clmapi.StatusOpen}, []string{"claim.l1", "claim.m1"}},
		{clmapi.ClaimListQuery{Status: clmapi.StatusClosed}, []string{"claim.e1"}},
		{clmapi.ClaimListQuery{OrderID: w.order.ObjectID}, []string{"claim.l1", "claim.e1", "claim.m1"}},
		{clmapi.ClaimListQuery{OrderID: "order.none"}, []string{}},
		{clmapi.ClaimListQuery{CustomerID: customer}, []string{"claim.l1", "claim.e1", "claim.m1"}},
		{clmapi.ClaimListQuery{CustomerID: "customer.none"}, []string{}},
		{clmapi.ClaimListQuery{ShipmentID: "shipment.2"}, []string{"claim.l1"}},
		{clmapi.ClaimListQuery{ShipmentID: "shipment.1"}, []string{"claim.e1", "claim.m1"}},
		{clmapi.ClaimListQuery{Number: numbers["claim.e1"]}, []string{"claim.e1"}},
		{clmapi.ClaimListQuery{Number: "CLM-1999-99999"}, []string{}},
		{clmapi.ClaimListQuery{Search: "M1"}, []string{"claim.m1"}},
		{clmapi.ClaimListQuery{Search: strings.ToLower(numbers["claim.l1"])}, []string{"claim.l1"}},
		{clmapi.ClaimListQuery{Status: clmapi.StatusOpen, OrderID: w.order.ObjectID, CustomerID: customer, ShipmentID: "shipment.1",
			Number: numbers["claim.m1"], Search: "claim"}, []string{"claim.m1"}},
	} {
		if got := list(w.merch, c.q); !slices.Equal(got, c.want) {
			t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
		}
	}
	if got := list(w.ann, clmapi.ClaimListQuery{ShipmentID: "shipment.2"}); len(got) != 0 {
		t.Errorf("the east team lists the lead's claim by its shipment: %v", got)
	}

	// Paging: two at a time, in the order of the whole list, the last page without a cursor.
	first, err := w.c.CLM.ListClaims(w.merch, clmapi.ClaimListQuery{Limit: 2})
	w.must(err)
	second, err := w.c.CLM.ListClaims(w.merch, clmapi.ClaimListQuery{Limit: 2, After: first.Next})
	w.must(err)
	if len(first.Claims) != 2 || first.Next == "" || len(second.Claims) != 1 || second.Claims[0].ClaimID != "claim.m1" || second.Next != "" ||
		first.Claims[0].ClaimID != "claim.l1" || first.Claims[1].ClaimID != "claim.e1" {
		t.Errorf("pages %+v then %+v", first, second)
	}

	// Refusals, each audited; a caller without clm.read.
	bad := []clmapi.ClaimListQuery{{Status: "decided"}, {OrderID: "a b"}, {CustomerID: "-c"}, {ShipmentID: "s/1"}, {Number: "clm-1"},
		{Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}, {Limit: -1}}
	for _, q := range bad {
		_, err = w.c.CLM.ListClaims(w.merch, q)
		if code(err) != kernel.CodeSchemaInvalid {
			t.Errorf("%+v: %s", q, code(err))
		}
	}
	_, err = w.c.CLM.ListClaims(w.none, clmapi.ClaimListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = w.c.CLM.GetClaim(w.none, "claim.m1")
	w.want(err, kernel.CodePermissionDenied)
	trail, err := w.c.CLM.Audit(w.lead)
	w.must(err)
	refused, read := 0, 0
	for _, e := range trail {
		switch {
		case e.Command == clmapi.CommandListClaims && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == clmapi.CommandListClaims && e.Outcome == "read":
			read++
		}
	}
	if refused != len(bad) || read == 0 {
		t.Errorf("%d refused and %d answered claim.list entries in the audit trail", refused, read)
	}
}
