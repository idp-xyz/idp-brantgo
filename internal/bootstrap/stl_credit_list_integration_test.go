//go:build integration

package bootstrap_test

import (
	"context"
	"math/big"
	"reflect"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	"go.idp.xyz/idp-brant/internal/contexts/stl"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// rdCreditFixture is the credit of three customers for the list reads of the page 客户信用 (owner 2026-12-21,
// ui-reads-d), in the credit world (E-2's synthetic policy: USD, default limit 0, tiers credit_officer 1,000.00 and
// credit_manager 5,000.00, two approvers above). Three people own what they write: the lead (company scope, team
// fin), eve (company scope, team east) and solo (own scope, team west; its own customer customer.solo and its own
// evidence, since it sees no one else's). manager.1 and manager.2 (credit_manager) and officer.1 (credit_officer)
// decide; system:inbox.stl consumes. In the order things happened:
//
//	limit requests  req.lead (lead, customer.1, 10,000.00; two approvals, published: limit version 1), req.solo (solo,
//	                customer.solo, 3,000.00, published), req.rej (lead, customer.1, 500.00, rejected), req.eve (eve,
//	                customer.2, 2,000.00, requested), req.half (eve, customer.2, 8,000.00, requested), req.solo2
//	                (solo, customer.solo, 4,000.00, requested), then manager.1 approves req.half (the first of two:
//	                it stays requested at version 2 and keeps its place)
//	reservations    res.a (lead, order.a 1,000.00, reserved), res.b (lead, order.b 500.00, consumed by the system),
//	                res.c (eve, order.c 300.00 of customer.1, released: abandoned), res.s (solo, order.s 1,000.00),
//	                res.e (eve, order.e 800.00 of customer.2, on decision dec.e)
//	decisions       dec.e (eve's credit.reserve of order.e: customer.2 has no limit; released by officer.1, then used
//	                by res.e), dec.x (lead, order.x 20,000.00 above customer.1's limit), dec.r (solo, order.r 5,000.00
//	                above customer.solo's; rejected by manager.1), then manager.1 approves dec.x (the first of two: it
//	                stays open at version 2 and keeps its place)
//
// Readers: ann (team scope, east), mate (team scope, fin), outside (company.B), none (no stl.read).
type rdCreditFixture struct {
	*creditWorld
	lead, eve, solo, ann, mate, outside, none context.Context
	soloEvidence                              string
	decE, decX, decR                          string
}

// rdReaders is what a reader of the credit lists holds; rdOwners what the three owners hold.
var (
	rdReaders = []string{stlapi.PermissionRead, stlapi.PermissionAudit}
	rdOwners  = slices.Concat(allPermissions, rdReaders, []string{stlapi.CommandRequestLimit, stlapi.CommandReserve, stlapi.CommandRelease})
)

func newRdCreditFixture(t *testing.T) *rdCreditFixture {
	t.Helper()
	w := &rdCreditFixture{creditWorld: newCreditWorld(t)}
	human := func(company, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
		return w.provision(bootstrap.Grant{Scope: w.scope(company), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
			Permissions: permissions, DataScope: ds, Team: team})
	}
	w.lead = human("company.A", "rd.lead", authorization.DataScopeCompany, "fin", rdOwners)
	w.eve = human("company.A", "rd.eve", authorization.DataScopeCompany, "east", rdOwners)
	w.solo = human("company.A", "rd.solo", "own", "west", rdOwners)
	w.ann = human("company.A", "rd.ann", authorization.DataScopeTeam, "east", rdReaders)
	w.mate = human("company.A", "rd.mate", authorization.DataScopeTeam, "fin", rdReaders)
	w.outside = human("company.B", "rd.outside", authorization.DataScopeCompany, "", rdReaders)
	w.none = human("company.A", "rd.none", authorization.DataScopeCompany, "", []string{stlapi.PermissionAudit})
	w.party(w.editor, "customer.2", true, "evidence")
	w.soloEvidence = w.source(w.solo, "assessment.solo", "合成内部信用评估（solo 自己登记）")
	w.party(w.solo, "customer.solo", true, w.soloEvidence)

	request := func(ctx context.Context, id, party, amount, evidence string) {
		t.Helper()
		cmd := w.limitCmd(id, amount)
		cmd.PartyID, cmd.Sources[0].EvidenceIDs = party, []string{evidence}
		_, err := w.stl.RequestCreditLimit(ctx, cmd)
		w.must(err)
	}
	decide := func(ctx context.Context, id string, expected int64, decision, status string) {
		t.Helper()
		r, err := w.publish(ctx, id, expected, decision)
		if err != nil || r.Status != status {
			t.Fatalf("%s %s: %+v %v", id, decision, r, err)
		}
	}
	request(w.lead, "req.lead", "customer.1", "10000.00", "assessment.1")
	decide(w.manager1, "req.lead", 1, stlapi.DecisionPublish, stlapi.RequestRequested)
	decide(w.manager2, "req.lead", 2, stlapi.DecisionPublish, stlapi.RequestPublished)
	request(w.solo, "req.solo", "customer.solo", "3000.00", w.soloEvidence)
	decide(w.manager1, "req.solo", 1, stlapi.DecisionPublish, stlapi.RequestPublished)
	request(w.lead, "req.rej", "customer.1", "500.00", "assessment.1")
	decide(w.manager1, "req.rej", 1, stlapi.DecisionReject, stlapi.RequestRejected)
	request(w.eve, "req.eve", "customer.2", "2000.00", "assessment.1")
	request(w.eve, "req.half", "customer.2", "8000.00", "assessment.1")
	request(w.solo, "req.solo2", "customer.solo", "4000.00", w.soloEvidence)
	decide(w.manager1, "req.half", 1, stlapi.DecisionPublish, stlapi.RequestRequested)

	reserve := func(ctx context.Context, id string, o stl.Order, status string) stlapi.ReservationReceipt {
		t.Helper()
		r, err := w.reserve(ctx, id, o)
		if err != nil || r.Status != status {
			t.Fatalf("reserve %s: %+v %v", id, r, err)
		}
		return r
	}
	a, b := w.rdOrder("order.a", "customer.1", "100000"), w.rdOrder("order.b", "customer.1", "50000")
	reserve(w.lead, "res.a", a, stlapi.ReservationReserved)
	reserve(w.lead, "res.b", b, stlapi.ReservationReserved)
	_, err := w.stl.ConsumeCredit(w.system, stlapi.ConsumeCredit{IdempotencyKey: w.key(), ReservationID: "res.b", OrderID: "order.b",
		OrderRevision: 1, OrderHash: orderHashOf("order.b", 1), ActivatedAt: kernel.FormatTimestamp(time.Now())})
	w.must(err)
	reserve(w.eve, "res.c", w.rdOrder("order.c", "customer.1", "30000"), stlapi.ReservationReserved)
	_, err = w.release(w.eve, "res.c", 1)
	w.must(err)
	reserve(w.solo, "res.s", w.rdOrder("order.s", "customer.solo", "100000"), stlapi.ReservationReserved)
	e := w.rdOrder("order.e", "customer.2", "80000")
	w.decE = reserve(w.eve, "res.e", e, stlapi.StatusDecisionOpened).DecisionID
	if r, err := w.decide(w.officer, w.decE, 1, stlapi.DecisionRelease); err != nil || r.Status != stlapi.DecisionReleased {
		t.Fatalf("release dec.e: %+v %v", r, err)
	}
	if r := reserve(w.eve, "res.e", e, stlapi.ReservationReserved); r.Basis != stlapi.BasisCreditDecision {
		t.Fatalf("res.e on the decision %+v", r)
	}
	w.decX = reserve(w.lead, "res.x", w.rdOrder("order.x", "customer.1", "2000000"), stlapi.StatusDecisionOpened).DecisionID
	w.decR = reserve(w.solo, "res.r", w.rdOrder("order.r", "customer.solo", "500000"), stlapi.StatusDecisionOpened).DecisionID
	if r, err := w.decide(w.manager1, w.decR, 1, stlapi.DecisionReject); err != nil || r.Status != stlapi.DecisionRejected {
		t.Fatalf("reject dec.r: %+v %v", r, err)
	}
	if r, err := w.decide(w.manager1, w.decX, 1, stlapi.DecisionRelease); err != nil || r.Status != stlapi.DecisionOpen || r.RowVersion != 2 {
		t.Fatalf("the first approval of dec.x: %+v %v", r, err)
	}
	return w
}

// rdOrder gives TRD's stand-in a draft order of customer, its one stage of amountMinor USD due 30 days after shipment
// and on credit.
func (w *rdCreditFixture) rdOrder(id, customer, amountMinor string) stl.Order {
	portion, _ := new(big.Int).SetString(amountMinor, 10)
	o := stl.Order{Binding: stl.OrderBinding{OrderID: id, OrderRevision: 1, OrderHash: orderHashOf(id, 1)}, Status: stl.OrderDraft,
		CustomerID: customer, Currency: stl.CurrencyRef{ID: w.usd.ConfigID, Revision: w.usd.Revision}, CreditPortionMinor: portion.String(),
		Stages: []stl.OrderStage{{StageID: "P2", Trigger: "after_shipment", Days: 30, Percent: "100", AmountMinor: amountMinor, OnCredit: true}}}
	w.orders.put(o)
	return o
}

// callers are the callers the credit lists are checked for: the three owners, the two team readers, another company,
// the credit officer and manager, and the AI, system and other-tenant callers.
func (w *rdCreditFixture) callers() []listCaller {
	return append([]listCaller{{"the lead", w.lead}, {"the east owner", w.eve}, {"an own-scope owner", w.solo}, {"the east team", w.ann},
		{"the lead's team", w.mate}, {"another company", w.outside}, {"the credit officer", w.officer}, {"the credit manager", w.manager1}},
		otherCallers(w.world, "rd", rdReaders)...)
}

// refusedAndAudited fails t unless n refused queries of command and at least one answered one are in STL's audit trail.
func (w *rdCreditFixture) refusedAndAudited(t *testing.T, command string, n int) {
	t.Helper()
	trail, err := w.stl.Audit(w.lead)
	rdMust(t, err)
	refused, read := 0, 0
	for _, e := range trail {
		switch {
		case e.Command == command && e.Code == kernel.CodeSchemaInvalid:
			refused++
		case e.Command == command && e.Outcome == "read":
			read++
		}
	}
	if refused != n || read == 0 {
		t.Errorf("%s: %d refused and %d answered entries in the audit trail, want %d refused", command, refused, read, n)
	}
}

// rdPaged reads a list page by page, size entries at a time, calling between after the first page, and returns the
// IDs in the order met.
func rdPaged(t *testing.T, size int, page func(after string, limit int) ([]string, string, error), between func()) []string {
	t.Helper()
	var met []string
	after := ""
	for n := 0; ; n++ {
		ids, next, err := page(after, size)
		if err != nil {
			t.Fatalf("page %d after %q: %v", n, after, err)
		}
		if len(ids) > size || (next != "" && len(ids) == 0) {
			t.Fatalf("page %d after %q holds %v, next %q", n, after, ids, next)
		}
		met = append(met, ids...)
		if next == "" {
			return met
		}
		if n == 0 && between != nil {
			between()
		}
		after = next
	}
}

func rdIDs[E any](entries []E, id func(E) string) []string {
	out := []string{}
	for _, e := range entries {
		out = append(out, id(e))
	}
	return out
}

func rdCustomerIDs(p stlapi.CustomerCreditPage) []string {
	return rdIDs(p.CustomerCredits, func(e stlapi.CustomerCreditSummary) string { return e.PartyID })
}

func rdRequestIDs(p stlapi.LimitRequestPage) []string {
	return rdIDs(p.LimitRequests, func(e stlapi.LimitRequestDetail) string { return e.RequestID })
}

func rdReservationIDs(p stlapi.ReservationPage) []string {
	return rdIDs(p.Reservations, func(e stlapi.ReservationView) string { return e.ReservationID })
}

func rdDecisionIDs(p stlapi.DecisionPage) []string {
	return rdIDs(p.Decisions, func(e stlapi.DecisionView) string { return e.DecisionID })
}

// The lists of the page 客户信用 (customer_credit.list, credit_limit_request.list, credit_reservation.list,
// credit_decision.list; owner 2026-12-21, ui-reads-d) follow their reads by ID: an object is listed to a caller exactly
// when its read by ID shows it — a customer's credit to every reader of the company, a limit request, a reservation
// and a decision when its owner is within the caller's data scope (the company, the team, the owner, another company,
// another tenant, an AI actor and the system alike) — and an entry is what the read by ID shows (a limit request as
// the customer's credit lists it and as credit_limit_request.get answers it). The order is the last change of the row;
// an approval that does not decide (the first of two) does not move a request or a decision. Each filter narrows and
// never widens; the cursor pages to the end while rows change; a refused query is audited; a caller without stl.read
// is refused.
func TestRdCreditListsFollowTheReadsByID(t *testing.T) {
	w := newRdCreditFixture(t)
	callers := w.callers()

	customers := func(ctx context.Context, q stlapi.CustomerCreditListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListCustomerCredits, q, rdCustomerIDs)
	}
	requests := func(ctx context.Context, q stlapi.LimitRequestListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListLimitRequests, q, rdRequestIDs)
	}
	reservations := func(ctx context.Context, q stlapi.ReservationListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListReservations, q, rdReservationIDs)
	}
	decisions := func(ctx context.Context, q stlapi.DecisionListQuery) []string {
		t.Helper()
		return scListedIDs(t, ctx, w.stl.ListDecisions, q, rdDecisionIDs)
	}

	t.Run("customer credit", func(t *testing.T) {
		all := func(ctx context.Context) []string { return customers(ctx, stlapi.CustomerCreditListQuery{}) }
		sameSight(t, "customer credit", callers, []string{"customer.1", "customer.2", "customer.solo"}, all, func(ctx context.Context, id string) error {
			_, err := w.stl.GetCustomerCredit(ctx, id)
			return err
		})
		// The customer whose latest limit version was published last first (customer.solo's req.solo after customer.1's
		// req.lead), then those without one (customer.2) — not by the root's last change, which moves with commands on
		// reservations and decisions a reader may not see (review of ui-reads-d).
		whole := []string{"customer.solo", "customer.1", "customer.2"}
		scExpectLists(t, "customers", callers, all, map[string][]string{
			"the lead": whole, "an own-scope owner": whole, "the east team": whole, "the lead's team": whole, "a system actor": whole,
			"an AI actor of the east team": whole, "another company": {}, "another tenant": {},
		})
		// Each entry is the root as customer_credit.get shows it to the caller: the limit in force, and a pending
		// request only among the requests the caller sees.
		for _, c := range callers[:5] {
			page, err := w.stl.ListCustomerCredits(c.ctx, stlapi.CustomerCreditListQuery{})
			rdMust(t, err)
			if page.CheckedAt.IsZero() || page.Next != "" {
				t.Errorf("%s: checked at %v, next %q", c.name, page.CheckedAt, page.Next)
			}
			for _, e := range page.CustomerCredits {
				v, err := w.stl.GetCustomerCredit(c.ctx, e.PartyID)
				rdMust(t, err)
				pending := slices.ContainsFunc(v.Requests, func(r stlapi.LimitRequestView) bool { return r.Status == stlapi.RequestRequested })
				if e.RowVersion != v.RowVersion || e.LimitVersions != int64(len(v.Versions)) || !reflect.DeepEqual(e.LimitInForce, v.LimitInForce) ||
					e.LimitRequestPending != pending || !e.LatestPublishedAt.Equal(rdLatestPublished(v)) {
					t.Errorf("%s: %s is listed %+v; the read by ID shows %+v", c.name, e.PartyID, e, v)
				}
			}
		}
		page, err := w.stl.ListCustomerCredits(w.lead, stlapi.CustomerCreditListQuery{})
		rdMust(t, err)
		byID := map[string]stlapi.CustomerCreditSummary{}
		for _, e := range page.CustomerCredits {
			byID[e.PartyID] = e
		}
		if e := byID["customer.1"]; e.LimitInForce == nil || e.LimitInForce.Version != 1 || e.LimitInForce.AmountMinor != "1000000" ||
			e.LimitInForce.RequestID != "req.lead" || !e.LimitInForce.InForce || e.LimitVersions != 1 || e.LimitRequestPending ||
			!e.LatestPublishedAt.Equal(e.LimitInForce.PublishedAt) {
			t.Errorf("customer.1 is listed %+v", e)
		}
		if e := byID["customer.2"]; e.LimitInForce != nil || e.LimitVersions != 0 || !e.LimitRequestPending || !e.LatestPublishedAt.IsZero() {
			t.Errorf("customer.2 is listed %+v", e)
		}
		// A pending request counts for a caller who sees it.
		scExpectLists(t, "customers with a request pending", callers, func(ctx context.Context) []string {
			return customers(ctx, stlapi.CustomerCreditListQuery{RequestPending: true})
		}, map[string][]string{"the lead": {"customer.solo", "customer.2"}, "the east team": {"customer.2"}, "the lead's team": {},
			"an own-scope owner": {"customer.solo"}, "an AI actor of the east team": {"customer.2"}})
		for _, c := range []struct {
			q    stlapi.CustomerCreditListQuery
			want []string
		}{
			{stlapi.CustomerCreditListQuery{PartyID: "customer.2"}, []string{"customer.2"}},
			{stlapi.CustomerCreditListQuery{PartyID: "customer.none"}, []string{}},
			{stlapi.CustomerCreditListQuery{LimitStatus: stlapi.LimitStatusInForce}, []string{"customer.solo", "customer.1"}},
			{stlapi.CustomerCreditListQuery{LimitStatus: stlapi.LimitStatusNone}, []string{"customer.2"}},
			{stlapi.CustomerCreditListQuery{LimitStatus: stlapi.LimitStatusNone, RequestPending: true}, []string{"customer.2"}},
			{stlapi.CustomerCreditListQuery{LimitStatus: stlapi.LimitStatusInForce, RequestPending: true}, []string{"customer.solo"}},
			{stlapi.CustomerCreditListQuery{Search: "SOLO"}, []string{"customer.solo"}},
			{stlapi.CustomerCreditListQuery{Search: "customer_"}, []string{}},
			{stlapi.CustomerCreditListQuery{PartyID: "customer.1", LimitStatus: stlapi.LimitStatusInForce, Search: "1"}, []string{"customer.1"}},
		} {
			if got := customers(w.lead, c.q); !slices.Equal(got, c.want) {
				t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
			}
		}
		if got := customers(w.outside, stlapi.CustomerCreditListQuery{PartyID: "customer.1"}); len(got) != 0 {
			t.Errorf("another company lists customer.1: %v", got)
		}
		bad := []stlapi.CustomerCreditListQuery{{PartyID: "a b"}, {LimitStatus: "expired"}, {Search: "\t"}, {After: "x"}, {Limit: kernel.MaxListPage + 1}}
		for _, q := range bad {
			if _, err := w.stl.ListCustomerCredits(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
				t.Errorf("%+v: %s", q, code(err))
			}
		}
		_, err = w.stl.ListCustomerCredits(w.none, stlapi.CustomerCreditListQuery{})
		rdWant(t, err, kernel.CodePermissionDenied)
		w.refusedAndAudited(t, stlapi.CommandListCustomerCredits, len(bad))
	})

	t.Run("limit requests", func(t *testing.T) {
		all := func(ctx context.Context) []string { return requests(ctx, stlapi.LimitRequestListQuery{}) }
		get := func(ctx context.Context, id string) error {
			_, err := w.stl.GetLimitRequest(ctx, id)
			return err
		}
		universe := []string{"req.lead", "req.solo", "req.rej", "req.eve", "req.half", "req.solo2"}
		sameSight(t, "limit request", callers, universe, all, get)
		// req.half's first approval came after req.solo2 and did not move it.
		whole := []string{"req.solo2", "req.half", "req.eve", "req.rej", "req.solo", "req.lead"}
		scExpectLists(t, "limit requests", callers, all, map[string][]string{
			"the lead": whole, "the credit manager": whole, "a system actor": whole,
			"an own-scope owner": {"req.solo2", "req.solo"}, "the east team": {"req.half", "req.eve"}, "the lead's team": {"req.rej", "req.lead"},
			"an AI actor of the east team": {"req.half", "req.eve"}, "another company": {}, "another tenant": {},
		})
		// The read by ID is the request as the customer's credit lists it, with its customer; each entry is the read
		// by ID; a request the caller does not see is answered as one that does not exist.
		for _, c := range callers[:5] {
			page, err := w.stl.ListLimitRequests(c.ctx, stlapi.LimitRequestListQuery{})
			rdMust(t, err)
			for _, e := range page.LimitRequests {
				v, err := w.stl.GetLimitRequest(c.ctx, e.RequestID)
				rdMust(t, err)
				credit, err := w.stl.GetCustomerCredit(c.ctx, v.PartyID)
				rdMust(t, err)
				i := slices.IndexFunc(credit.Requests, func(r stlapi.LimitRequestView) bool { return r.RequestID == e.RequestID })
				if !reflect.DeepEqual(e, v) || i < 0 || !reflect.DeepEqual(credit.Requests[i], v.LimitRequestView) {
					t.Errorf("%s: %s is listed %+v; the read by ID answers %+v", c.name, e.RequestID, e, v)
				}
			}
		}
		half, err := w.stl.GetLimitRequest(w.eve, "req.half")
		rdMust(t, err)
		if half.PartyID != "customer.2" || half.Status != stlapi.RequestRequested || half.Version != 2 || len(half.Approvals) != 1 ||
			half.Approvals[0].Approver.ID != "manager.1" || half.AmountMinor != "800000" || half.Currency != "USD" || !half.DecidedAt.IsZero() {
			t.Errorf("req.half %+v", half)
		}
		lead, err := w.stl.GetLimitRequest(w.lead, "req.lead")
		rdMust(t, err)
		if lead.Status != stlapi.RequestPublished || lead.Version != 3 || len(lead.Approvals) != 2 || lead.LimitVersion != 1 || lead.DecidedBy.ID != "manager.2" ||
			len(lead.Sources) != 1 || lead.Sources[0].EvidenceIDs[0] != "assessment.1" {
			t.Errorf("req.lead %+v", lead)
		}
		_, err = w.stl.GetLimitRequest(w.ann, "req.lead")
		wantRefused(t, "a request the caller does not see", err, kernel.CodeNotFound, "/id")
		_, err = w.stl.GetLimitRequest(w.lead, "req.none")
		wantRefused(t, "a request that does not exist", err, kernel.CodeNotFound, "/id")
		_, err = w.stl.GetLimitRequest(w.lead, "a b")
		wantRefused(t, "a malformed ID", err, kernel.CodeSchemaInvalid, "/id")
		_, err = w.stl.GetLimitRequest(w.none, "req.lead")
		rdWant(t, err, kernel.CodePermissionDenied)

		requested := kernel.FormatTimestamp(half.RequestedAt)
		for _, c := range []struct {
			q    stlapi.LimitRequestListQuery
			want []string
		}{
			{stlapi.LimitRequestListQuery{PartyID: "customer.1"}, []string{"req.rej", "req.lead"}},
			{stlapi.LimitRequestListQuery{PartyID: "customer.none"}, []string{}},
			{stlapi.LimitRequestListQuery{Status: stlapi.RequestRequested}, []string{"req.solo2", "req.half", "req.eve"}},
			{stlapi.LimitRequestListQuery{Status: stlapi.RequestPublished}, []string{"req.solo", "req.lead"}},
			{stlapi.LimitRequestListQuery{Status: stlapi.RequestRejected}, []string{"req.rej"}},
			{stlapi.LimitRequestListQuery{From: requested}, []string{"req.solo2", "req.half"}},
			{stlapi.LimitRequestListQuery{Until: requested}, []string{"req.eve", "req.rej", "req.solo", "req.lead"}},
			{stlapi.LimitRequestListQuery{From: requested, Until: kernel.FormatTimestamp(half.RequestedAt.Add(time.Microsecond))}, []string{"req.half"}},
			{stlapi.LimitRequestListQuery{Until: "0001-01-01T00:00:00Z"}, []string{}},
			{stlapi.LimitRequestListQuery{Search: "SOLO"}, []string{"req.solo2", "req.solo"}},
			{stlapi.LimitRequestListQuery{Search: "req_"}, []string{}},
			{stlapi.LimitRequestListQuery{PartyID: "customer.2", Status: stlapi.RequestRequested, From: requested, Search: "half"}, []string{"req.half"}},
		} {
			if got := requests(w.lead, c.q); !slices.Equal(got, c.want) {
				t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
			}
		}
		if got := requests(w.ann, stlapi.LimitRequestListQuery{PartyID: "customer.1"}); len(got) != 0 {
			t.Errorf("the east team lists customer.1's requests: %v", got)
		}
		bad := []stlapi.LimitRequestListQuery{{PartyID: "-c"}, {Status: "decided"}, {From: "2026-12-01"}, {From: requested, Until: requested},
			{Search: " "}, {After: "x"}, {Limit: -1}}
		for _, q := range bad {
			if _, err := w.stl.ListLimitRequests(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
				t.Errorf("%+v: %s", q, code(err))
			}
		}
		_, err = w.stl.ListLimitRequests(w.none, stlapi.LimitRequestListQuery{})
		rdWant(t, err, kernel.CodePermissionDenied)
		w.refusedAndAudited(t, stlapi.CommandListLimitRequests, len(bad))
	})

	t.Run("reservations", func(t *testing.T) {
		all := func(ctx context.Context) []string { return reservations(ctx, stlapi.ReservationListQuery{}) }
		universe := []string{"res.a", "res.b", "res.c", "res.s", "res.e"}
		sameSight(t, "reservation", callers, universe, all, func(ctx context.Context, id string) error {
			_, err := w.stl.GetReservation(ctx, id)
			return err
		})
		whole := []string{"res.e", "res.s", "res.c", "res.b", "res.a"}
		scExpectLists(t, "reservations", callers, all, map[string][]string{
			"the lead": whole, "the credit officer": whole, "a system actor": whole,
			"an own-scope owner": {"res.s"}, "the east team": {"res.e", "res.c"}, "the lead's team": {"res.b", "res.a"},
			"an AI actor of the east team": {"res.e", "res.c"}, "another company": {}, "another tenant": {},
		})
		for _, c := range callers[:5] {
			page, err := w.stl.ListReservations(c.ctx, stlapi.ReservationListQuery{})
			rdMust(t, err)
			for _, e := range page.Reservations {
				v, err := w.stl.GetReservation(c.ctx, e.ReservationID)
				rdMust(t, err)
				e.CheckedAt, v.CheckedAt = time.Time{}, time.Time{}
				if !reflect.DeepEqual(e, v) {
					t.Errorf("%s: %s is listed %+v; the read by ID answers %+v", c.name, e.ReservationID, e, v)
				}
			}
		}
		page, err := w.stl.ListReservations(w.lead, stlapi.ReservationListQuery{})
		rdMust(t, err)
		byID := map[string]stlapi.ReservationView{}
		for _, e := range page.Reservations {
			byID[e.ReservationID] = e
		}
		if e := byID["res.b"]; e.Status != stlapi.ReservationConsumed || e.Version != 2 || e.ConsumedBy.Kind != kernel.ActorSystem || e.PortionMinor != "50000" {
			t.Errorf("res.b %+v", e)
		}
		if e := byID["res.c"]; e.Status != stlapi.ReservationReleased || e.ReleaseCause != stlapi.CauseAbandoned || e.ReleasedBy.ID != "rd.eve" {
			t.Errorf("res.c %+v", e)
		}
		if e := byID["res.e"]; e.Basis != stlapi.BasisCreditDecision || e.DecisionID != w.decE || e.PartyID != "customer.2" || e.State != stlapi.ReservationReserved {
			t.Errorf("res.e %+v", e)
		}
		reserved := kernel.FormatTimestamp(byID["res.c"].ReservedAt)
		for _, c := range []struct {
			q    stlapi.ReservationListQuery
			want []string
		}{
			{stlapi.ReservationListQuery{PartyID: "customer.1"}, []string{"res.c", "res.b", "res.a"}},
			{stlapi.ReservationListQuery{PartyID: "customer.none"}, []string{}},
			{stlapi.ReservationListQuery{OrderID: "order.e"}, []string{"res.e"}},
			{stlapi.ReservationListQuery{OrderID: "order.x"}, []string{}},
			{stlapi.ReservationListQuery{Status: stlapi.ReservationReserved}, []string{"res.e", "res.s", "res.a"}},
			{stlapi.ReservationListQuery{Status: stlapi.ReservationConsumed}, []string{"res.b"}},
			{stlapi.ReservationListQuery{Status: stlapi.ReservationReleased}, []string{"res.c"}},
			{stlapi.ReservationListQuery{From: reserved}, []string{"res.e", "res.s", "res.c"}},
			{stlapi.ReservationListQuery{Until: reserved}, []string{"res.b", "res.a"}},
			{stlapi.ReservationListQuery{Search: "RES.S"}, []string{"res.s"}},
			{stlapi.ReservationListQuery{Search: "res%"}, []string{}},
			{stlapi.ReservationListQuery{PartyID: "customer.1", OrderID: "order.c", Status: stlapi.ReservationReleased, From: reserved, Search: "c"},
				[]string{"res.c"}},
		} {
			if got := reservations(w.lead, c.q); !slices.Equal(got, c.want) {
				t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
			}
		}
		if got := reservations(w.solo, stlapi.ReservationListQuery{PartyID: "customer.1"}); len(got) != 0 {
			t.Errorf("an own-scope actor lists customer.1's reservations: %v", got)
		}
		bad := []stlapi.ReservationListQuery{{PartyID: "c/1"}, {OrderID: "o 1"}, {Status: stlapi.StateExpired}, {Until: "soon"},
			{From: reserved, Until: reserved}, {After: "x"}, {Limit: kernel.MaxListPage + 1}}
		for _, q := range bad {
			if _, err := w.stl.ListReservations(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
				t.Errorf("%+v: %s", q, code(err))
			}
		}
		_, err = w.stl.ListReservations(w.none, stlapi.ReservationListQuery{})
		rdWant(t, err, kernel.CodePermissionDenied)
		w.refusedAndAudited(t, stlapi.CommandListReservations, len(bad))
	})

	t.Run("decisions", func(t *testing.T) {
		all := func(ctx context.Context) []string { return decisions(ctx, stlapi.DecisionListQuery{}) }
		universe := []string{w.decE, w.decX, w.decR}
		sameSight(t, "decision", callers, universe, all, func(ctx context.Context, id string) error {
			_, err := w.stl.GetDecision(ctx, id)
			return err
		})
		// dec.x's first approval came after dec.r's rejection and did not move it.
		whole := []string{w.decR, w.decX, w.decE}
		scExpectLists(t, "decisions", callers, all, map[string][]string{
			"the lead": whole, "the credit manager": whole, "a system actor": whole,
			"an own-scope owner": {w.decR}, "the east team": {w.decE}, "the lead's team": {w.decX}, "an AI actor of the east team": {w.decE},
			"another company": {}, "another tenant": {},
		})
		for _, c := range callers[:5] {
			page, err := w.stl.ListDecisions(c.ctx, stlapi.DecisionListQuery{})
			rdMust(t, err)
			for _, e := range page.Decisions {
				v, err := w.stl.GetDecision(c.ctx, e.DecisionID)
				rdMust(t, err)
				e.CheckedAt, v.CheckedAt = time.Time{}, time.Time{}
				if !reflect.DeepEqual(e, v) {
					t.Errorf("%s: %s is listed %+v; the read by ID answers %+v", c.name, e.DecisionID, e, v)
				}
			}
		}
		x, err := w.stl.GetDecision(w.lead, w.decX)
		rdMust(t, err)
		if x.Status != stlapi.DecisionOpen || x.Version != 2 || len(x.Approvals) != 1 || x.PartyID != "customer.1" || x.OrderID != "order.x" ||
			x.OpenedBy.ID != "rd.lead" || x.ReservationID != "" {
			t.Errorf("dec.x %+v", x)
		}
		e, err := w.stl.GetDecision(w.eve, w.decE)
		rdMust(t, err)
		if e.Status != stlapi.DecisionReleased || e.ReservationID != "res.e" || e.DecidedBy.ID != "officer.1" || len(e.Approvals) != 1 {
			t.Errorf("dec.e %+v", e)
		}
		opened := kernel.FormatTimestamp(x.OpenedAt)
		for _, c := range []struct {
			q    stlapi.DecisionListQuery
			want []string
		}{
			{stlapi.DecisionListQuery{PartyID: "customer.solo"}, []string{w.decR}},
			{stlapi.DecisionListQuery{OrderID: "order.e"}, []string{w.decE}},
			{stlapi.DecisionListQuery{OrderID: "order.a"}, []string{}},
			{stlapi.DecisionListQuery{Status: stlapi.DecisionOpen}, []string{w.decX}},
			{stlapi.DecisionListQuery{Status: stlapi.DecisionReleased}, []string{w.decE}},
			{stlapi.DecisionListQuery{Status: stlapi.DecisionRejected}, []string{w.decR}},
			{stlapi.DecisionListQuery{From: opened}, []string{w.decR, w.decX}},
			{stlapi.DecisionListQuery{Until: opened}, []string{w.decE}},
			{stlapi.DecisionListQuery{Search: w.decX}, []string{w.decX}},
			{stlapi.DecisionListQuery{Search: "%"}, []string{}},
			{stlapi.DecisionListQuery{PartyID: "customer.1", OrderID: "order.x", Status: stlapi.DecisionOpen, From: opened, Search: w.decX[2:]},
				[]string{w.decX}},
		} {
			if got := decisions(w.lead, c.q); !slices.Equal(got, c.want) {
				t.Errorf("%+v lists %v, want %v", c.q, got, c.want)
			}
		}
		if got := decisions(w.mate, stlapi.DecisionListQuery{OrderID: "order.e"}); len(got) != 0 {
			t.Errorf("the lead's team lists order.e's decision: %v", got)
		}
		bad := []stlapi.DecisionListQuery{{PartyID: "c 1"}, {OrderID: "-o"}, {Status: stlapi.StateExpired}, {From: "2026-12-01"},
			{From: opened, Until: opened}, {Search: "\n"}, {After: "x"}}
		for _, q := range bad {
			if _, err := w.stl.ListDecisions(w.lead, q); code(err) != kernel.CodeSchemaInvalid {
				t.Errorf("%+v: %s", q, code(err))
			}
		}
		_, err = w.stl.ListDecisions(w.none, stlapi.DecisionListQuery{})
		rdWant(t, err, kernel.CodePermissionDenied)
		w.refusedAndAudited(t, stlapi.CommandListDecisions, len(bad))
	})

	// Paging to the end, one and two at a time, while a row not yet met changes (it moves to the front and is not
	// met again in this pass) and a new one is made (before the first page): no row twice, none of the others missed.
	t.Run("paging", func(t *testing.T) {
		met := rdPaged(t, 2, func(after string, limit int) ([]string, string, error) {
			p, err := w.stl.ListReservations(w.lead, stlapi.ReservationListQuery{After: after, Limit: limit})
			return rdReservationIDs(p), p.Next, err
		}, func() {
			_, err := w.release(w.lead, "res.a", 1) // res.a, the last, changes
			rdMust(t, err)
			_, err = w.reserve(w.lead, "res.n", w.rdOrder("order.n", "customer.1", "10000"))
			rdMust(t, err)
		})
		if want := []string{"res.e", "res.s", "res.c", "res.b"}; !slices.Equal(met, want) {
			t.Errorf("paging the reservations met %v, want %v", met, want)
		}
		if got := reservations(w.lead, stlapi.ReservationListQuery{}); !slices.Equal(got, []string{"res.n", "res.a", "res.e", "res.s", "res.c", "res.b"}) {
			t.Errorf("after the change the reservations are %v", got)
		}
		met = rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
			p, err := w.stl.ListDecisions(w.lead, stlapi.DecisionListQuery{After: after, Limit: limit})
			return rdDecisionIDs(p), p.Next, err
		}, func() {
			_, err := w.decide(w.manager2, w.decX, 2, stlapi.DecisionRelease) // dec.x, not yet met, is decided
			rdMust(t, err)
		})
		if want := []string{w.decR, w.decE}; !slices.Equal(met, want) {
			t.Errorf("paging the decisions met %v, want %v", met, want)
		}
		met = rdPaged(t, 2, func(after string, limit int) ([]string, string, error) {
			p, err := w.stl.ListLimitRequests(w.lead, stlapi.LimitRequestListQuery{After: after, Limit: limit})
			return rdRequestIDs(p), p.Next, err
		}, func() {
			_, err := w.publish(w.manager2, "req.half", 2, stlapi.DecisionPublish) // req.half, already met, is published
			rdMust(t, err)
		})
		if want := []string{"req.solo2", "req.half", "req.eve", "req.rej", "req.solo", "req.lead"}; !slices.Equal(met, want) {
			t.Errorf("paging the limit requests met %v, want %v", met, want)
		}
		met = rdPaged(t, 1, func(after string, limit int) ([]string, string, error) {
			p, err := w.stl.ListCustomerCredits(w.ann, stlapi.CustomerCreditListQuery{After: after, Limit: limit})
			return rdCustomerIDs(p), p.Next, err
		}, nil)
		// customer.2's limit is in force now: req.half was published last.
		if want := []string{"customer.2", "customer.solo", "customer.1"}; !slices.Equal(met, want) {
			t.Errorf("paging the customers met %v, want %v", met, want)
		}
	})
}

// rdWant fails t (a subtest's own) unless err has code.
func rdWant(t *testing.T, err error, wantCode string) {
	t.Helper()
	if got := code(err); got != wantCode {
		t.Fatalf("want %s, got %s", wantCode, got)
	}
}

// rdLatestPublished is when the latest limit version customer_credit.get shows was published, zero when none was.
func rdLatestPublished(v stlapi.CustomerCreditView) time.Time {
	if n := len(v.Versions); n > 0 {
		return v.Versions[n-1].PublishedAt
	}
	return time.Time{}
}
