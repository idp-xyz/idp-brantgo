//go:build integration

package bootstrap_test

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"go.idp.xyz/idp-brant/internal/bootstrap"
	cstapi "go.idp.xyz/idp-brant/internal/contexts/cst/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists behind the page 待我审批 (owner 2026-12-22): what waits for a decision across quotes, orders,
// order amendments, purchase commitments and their changes and dispositions, commercial releases and
// material substitutions. Each entry says who submitted it and when, and whether the caller took part
// in it — exactly when the decision command refuses the caller for its independence.

func humanOf(w *world, id string, ds authorization.DataScope, team string, permissions []string) context.Context {
	return w.provision(bootstrap.Grant{Scope: w.scope("company.A"), Actor: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id},
		Permissions: permissions, DataScope: ds, Team: team})
}

func tookPart(p *bool) bool { return p != nil && *p }

// answers reads path of route over HTTP as the actor, requires an answer its schema describes, and
// returns the entries of member.
func answers(w *world, actorID, route, query, member string) []map[string]any {
	w.t.Helper()
	const api = "/api/brant/v1"
	out := documentProbe(w.t, w.platform, w.tenant, actorID).get(api+route, api+route+query)
	var es []map[string]any
	list, _ := out[member].([]any)
	for _, e := range list {
		es = append(es, e.(map[string]any))
	}
	if len(es) == 0 {
		w.t.Errorf("GET %s%s as %s lists nothing: %v", route, query, actorID, out)
	}
	return es
}

func TestQuotesSayWhatWaitsForADecision(t *testing.T) {
	q := newTrdWorld(t)
	due := func(ctx context.Context) map[string]trdapi.QuoteDecisionDue {
		t.Helper()
		p, err := q.c.TRD.ListQuotes(ctx, trdapi.QuoteListQuery{AwaitingDecision: true})
		q.must(err)
		all, err := q.c.TRD.ListQuotes(ctx, trdapi.QuoteListQuery{})
		q.must(err)
		out, waiting := map[string]trdapi.QuoteDecisionDue{}, 0
		for _, e := range all.Quotes {
			if e.AwaitingDecision != nil {
				waiting++
			}
		}
		for _, e := range p.Quotes {
			out[e.QuoteID] = *e.AwaitingDecision
		}
		if len(out) != waiting {
			t.Errorf("the filter keeps %d quotes, %d wait", len(out), waiting)
		}
		return out
	}
	q.frozenQuote("quote.frozen")
	d := q.data()
	d.Lines[0].UnitPrice = "6.00"
	_, err := q.saveQuote(q.author, "quote.1", 0, d)
	q.must(err)
	f, err := q.freezeQuote(q.author, "quote.1", 1, 1)
	q.must(err)
	_, err = q.submit(q.author, "quote.1", f.RowVersion, 1, "review.1")
	q.must(err)
	approver := q.regrant("approver", "company", allPermissions)
	outsider := q.regrant("own.only", "own", allPermissions)

	mine, theirs := due(q.author), due(approver)
	e := theirs["quote.1"]
	if len(theirs) != 1 || e.ReviewID != "review.1" || e.RequestedBy != actorRef("human", mine["quote.1"].RequestedBy.ID) || e.RequestedBy.ID == "" ||
		e.RequestedAt.IsZero() || !e.MarginExceptionRequired || e.ExceptionOnly || e.CallerInvolved {
		t.Fatalf("open %+v", theirs)
	}
	if !mine["quote.1"].CallerInvolved {
		t.Error("the author is not told that the decision is someone else's")
	}
	answers(q.world, "approver", "/trd/quotes", "?awaiting_decision=true", "quotes")
	if got := due(outsider); len(got) != 0 {
		t.Errorf("a caller who does not see the quote lists %v", got)
	}

	// Approved without its margin exception: it still waits, for the exception alone.
	plain := q.regrant("plain.reviewer", "company", without(allPermissions, trdapi.PermissionMarginException))
	ordinary := q.approval("quote.1", 3, "review.1", f.BusinessHash, "approval.1")
	a, err := q.c.TRD.DecideReview(plain, ordinary)
	q.must(err)
	if e = due(approver)["quote.1"]; !e.ExceptionOnly || !e.MarginExceptionRequired || e.ReviewID != "review.1" || e.CallerInvolved {
		t.Fatalf("only the exception is missing: %+v", e)
	}
	_, err = q.c.TRD.DecideReview(approver, trdapi.DecideReview{IdempotencyKey: q.key(), QuoteID: "quote.1", ExpectedVersion: a.RowVersion,
		ReviewRequestID: "review.1", BusinessHash: f.BusinessHash, Decision: trdapi.DecisionApprove, ApprovalID: "approval.1",
		ExpiresAt: ordinary.ExpiresAt, MarginException: &trdapi.MarginException{PricingPolicyRef: tref(q.policy), MinimumMargin: "0.1",
			Shortfall: "12", Reason: "战略客户首单，经营决策", Evidence: q.proof}})
	q.must(err)
	if got := due(approver); len(got) != 0 {
		t.Errorf("decided, and still waiting: %+v", got)
	}
}

func TestOrdersAndAmendmentsSayWhatWaitsForADecision(t *testing.T) {
	q := newOrderWorld(t)
	order := func(ctx context.Context, id string) trdapi.OrderSummary {
		t.Helper()
		p, err := q.c.TRD.ListOrders(ctx, trdapi.OrderListQuery{})
		q.must(err)
		for _, e := range p.Orders {
			if e.OrderID == id {
				return e
			}
		}
		t.Fatalf("%s is not listed", id)
		return trdapi.OrderSummary{}
	}
	drafted, err := q.c.TRD.PrepareOrder(q.author, q.prepareCmd("order.draft", q.acceptedOn("draft", q.data())))
	q.must(err)
	if e := order(q.reviewer, "order.draft"); e.AwaitingDecision != nil {
		t.Fatalf("nothing asked yet: %+v", e)
	}
	_, err = q.c.TRD.RequestOrderReview(q.author, q.requestCmd("order.draft", drafted.RowVersion, "oreview.1"))
	q.must(err)
	theirs, mine := order(q.reviewer, "order.draft"), order(q.author, "order.draft")
	if e := theirs.AwaitingDecision; e == nil || e.ReviewID != "oreview.1" || theirs.OpenReviewID != "oreview.1" || e.RequestedBy.ID == "" ||
		e.RequestedAt.IsZero() || e.CallerInvolved || !mine.AwaitingDecision.CallerInvolved {
		t.Fatalf("the review: %+v, to its author %+v", theirs, mine)
	}

	// Amendments of two orders, with the same amendment ID: an ID is unique within its order.
	amend := func(quote, id string) trdapi.AmendmentReceipt {
		t.Helper()
		o := q.activeOrder(quote)
		p, err := q.c.TRD.PrepareAmendment(q.author, q.amendCmd(o.ObjectID, id, 0, 1, o.OrderHash, "100"))
		q.must(err)
		return p
	}
	first := amend("one", "amendment.1")
	amend("two", "amendment.1")
	one, two := "order.one", "order.two"
	s, err := q.c.TRD.SubmitAmendment(q.author, trdapi.SubmitAmendment{IdempotencyKey: q.key(), OrderID: one, AmendmentID: "amendment.1",
		ExpectedVersion: first.RowVersion})
	q.must(err)

	lead := humanOf(q.world, "am.lead", authorization.DataScopeCompany, "", allPermissions)
	mate := humanOf(q.world, "am.mate", authorization.DataScopeTeam, "trade", allPermissions)
	solo := humanOf(q.world, "am.solo", "own", "west", allPermissions)
	list := func(ctx context.Context, query trdapi.AmendmentListQuery) []trdapi.AmendmentSummary {
		t.Helper()
		p, err := q.c.TRD.ListAmendments(ctx, query)
		q.must(err)
		return p.Amendments
	}
	orders := func(es []trdapi.AmendmentSummary) []string {
		out := []string{}
		for _, e := range es {
			out = append(out, e.OrderID)
		}
		return out
	}
	callers := append([]listCaller{{"the author", q.author}, {"a company reader", lead}, {"the author's team", mate}, {"an own-scope actor", solo}},
		otherCallers(q.world, "am", allPermissions)...)
	sameSight(t, "amendment of", callers, []string{one, two}, func(ctx context.Context) []string { return orders(list(ctx, trdapi.AmendmentListQuery{})) },
		func(ctx context.Context, id string) error { _, err := q.c.TRD.GetOrder(ctx, id); return err })

	pending := list(q.reviewer, trdapi.AmendmentListQuery{Status: "pending_approval"})
	if len(pending) != 1 {
		t.Fatalf("pending %+v", pending)
	}
	e, v := pending[0], q.getOrder(one).Amendments[0]
	if e.OrderID != one || e.AmendmentID != v.AmendmentID || e.Status != v.Status || e.Version != v.Version || e.Version != s.RowVersion ||
		e.BaseRevision != v.BaseRevision || e.Stale || e.SubmittedBy == nil || *e.SubmittedBy != v.SubmittedBy || !e.SubmittedAt.Equal(v.SubmittedAt) ||
		e.DecidedBy != nil || e.OrderStatus != "active" || e.OrderRevision != 1 || e.CallerInvolved {
		t.Fatalf("the entry %+v is not what the order shows: %+v", e, v)
	}
	answers(q.world, "am.lead", "/trd/order_amendments", "", "amendments")
	answers(q.world, "am.lead", "/trd/orders", "?open_review=true", "orders")
	for _, e := range list(q.author, trdapi.AmendmentListQuery{}) {
		if !e.CallerInvolved {
			t.Errorf("its author is not told that the decision is someone else's: %+v", e)
		}
	}
	if got := orders(list(lead, trdapi.AmendmentListQuery{OrderID: two})); !slices.Equal(got, []string{two}) {
		t.Errorf("of one order: %v", got)
	}
	// Two amendments with one ID are told apart by their orders, and the cursor passes both.
	var got []string
	for after := ""; ; {
		p, err := q.c.TRD.ListAmendments(lead, trdapi.AmendmentListQuery{Limit: 1, After: after})
		q.must(err)
		got = append(got, orders(p.Amendments)...)
		if after = p.Next; after == "" {
			break
		}
	}
	if !slices.Equal(got, []string{two, one}) {
		t.Errorf("paged: %v", got)
	}

	// Decided, it no longer waits.
	_, err = q.c.TRD.DecideAmendment(q.author, trdapi.DecideAmendment{IdempotencyKey: q.key(), OrderID: one, AmendmentID: "amendment.1",
		ExpectedVersion: s.RowVersion, AmendmentHash: s.AmendmentHash, Decision: trdapi.DecisionApprove, Reason: "自批"})
	if code(err) == "OK" {
		t.Error("the author decided what the list says is someone else's")
	}
	_, err = q.c.TRD.DecideAmendment(q.reviewer, trdapi.DecideAmendment{IdempotencyKey: q.key(), OrderID: one, AmendmentID: "amendment.1",
		ExpectedVersion: s.RowVersion, AmendmentHash: s.AmendmentHash, Decision: trdapi.DecisionApprove, Reason: "客户书面确认"})
	q.must(err)
	if got := list(lead, trdapi.AmendmentListQuery{Status: "pending_approval"}); len(got) != 0 {
		t.Errorf("decided and still pending: %+v", got)
	}
	if e = list(lead, trdapi.AmendmentListQuery{OrderID: one})[0]; e.DecidedBy == nil || e.DecidedBy.ID != "reviewer" || e.DecidedAt.IsZero() {
		t.Errorf("decided: %+v", e)
	}

	_, err = q.c.TRD.ListAmendments(lead, trdapi.AmendmentListQuery{Status: "open"})
	refusedAt(t, "a status amendments do not have", err, kernel.CodeSchemaInvalid, "/status")
	_, err = q.c.TRD.ListAmendments(humanOf(q.world, "am.none", authorization.DataScopeCompany, "", []string{"pur.read"}), trdapi.AmendmentListQuery{})
	q.want(err, kernel.CodePermissionDenied)
}

func TestCommitmentChangesAndDispositionsFollowTheirCommitment(t *testing.T) {
	w := newGoodsFlow(t)
	m := w.c.PUR
	change := func(ctx context.Context, id, commitment string) {
		t.Helper()
		v, err := m.GetCommitment(ctx, commitment)
		w.must(err)
		draft, err := m.GetDraft(w.reviewer, v.DraftID)
		w.must(err)
		offer := draft.Lines[0].Source.ID
		_, err = m.PrepareCommitmentChange(ctx, purapi.PrepareCommitmentChange{IdempotencyKey: w.key(), ChangeID: id, CommitmentID: commitment,
			Revision: v.Revision, Reason: "合成：工厂确认延期", Evidence: purChangeEvidence,
			Lines: []purapi.ChangeLine{changeLine("40", offer, "2027-01-20")}})
		w.must(err)
	}
	change(w.author, "ch.a", "c.a")
	change(w.buyer, "ch.b", "c.b")
	_, err := m.DisposeCommitment(w.buyer, purapi.DisposeCommitment{IdempotencyKey: w.key(), DispositionID: "dp.a", CommitmentID: "c.a", OrderLineID: "L1",
		Disposition: purapi.DispositionWriteOff, Quantity: "2", Reason: "合成：受潮报废"})
	w.must(err)

	humanOf(w.world, "gf.lead2", authorization.DataScopeCompany, "", goodsReaders)
	callers := append([]listCaller{{"the author", w.author}, {"the buyer", w.buyer}, {"east", w.east}, {"the author's team", w.mate},
		{"the buyer's team", w.buyMate}, {"east's team", w.eastMate}, {"an own-scope actor", w.solo}, {"another company", w.outside}},
		otherCallers(w.world, "ap", goodsReaders)...)
	changes := func(ctx context.Context, q purapi.ChangeListQuery) []purapi.ChangeSummary {
		t.Helper()
		p, err := m.ListChanges(ctx, q)
		w.must(err)
		return p.Changes
	}
	dispositions := func(ctx context.Context, q purapi.DispositionListQuery) []purapi.DispositionSummary {
		t.Helper()
		p, err := m.ListDispositions(ctx, q)
		w.must(err)
		return p.Dispositions
	}
	followsRead(t, "change", callers, []string{"ch.a", "ch.b"}, func(ctx context.Context) map[string]bool {
		out := map[string]bool{}
		for _, e := range changes(ctx, purapi.ChangeListQuery{}) {
			out[e.ChangeID] = e.Restricted
		}
		return out
	}, func(ctx context.Context, id string) error { _, err := m.GetCommitmentChange(ctx, id); return err })
	followsRead(t, "disposition", callers, []string{"dp.a"}, func(ctx context.Context) map[string]bool {
		out := map[string]bool{}
		for _, e := range dispositions(ctx, purapi.DispositionListQuery{}) {
			out[e.DispositionID] = e.Restricted
		}
		return out
	}, func(ctx context.Context, _ string) error { _, err := m.GetCommitment(ctx, "c.a"); return err })

	// The buyer's team sees the buyer's commitment and does not read its order: nothing but what
	// identifies the change, and not even that under a filter.
	es := changes(w.buyMate, purapi.ChangeListQuery{})
	if len(es) != 1 || !reflect.DeepEqual(es[0], purapi.ChangeSummary{ChangeID: "ch.b", Restricted: true, OwnerActorID: "gf.buyer", PreparedAt: es[0].PreparedAt}) {
		t.Errorf("restricted: %+v", es)
	}
	if es = changes(w.buyMate, purapi.ChangeListQuery{Status: purapi.ChangeDraft}); len(es) != 0 {
		t.Errorf("a filter tells of a change the caller does not read: %+v", es)
	}
	for _, e := range answers(w.world, "gf.buymate", "/pur/purchase_commitment_changes", "", "changes") {
		if len(e) != 4 || e["restricted"] != true || e["owner_actor_id"] == nil {
			t.Errorf("the restricted change over HTTP %v", e)
		}
	}
	answers(w.world, "gf.lead2", "/pur/purchase_commitment_changes", "?status=draft", "changes")
	answers(w.world, "gf.lead2", "/pur/purchase_commitment_dispositions", "", "dispositions")

	for _, e := range changes(w.reviewer, purapi.ChangeListQuery{Status: purapi.ChangeDraft}) {
		v, err := m.GetCommitmentChange(w.reviewer, e.ChangeID)
		w.must(err)
		c, err := m.GetCommitment(w.reviewer, e.CommitmentID)
		w.must(err)
		if e.CommitmentID != v.CommitmentID || e.PONumber != c.PONumber || e.PONumber == "" || e.Status != v.Status || deref(e.RowVersion) != v.RowVersion ||
			deref(e.BaseRevision) != v.BaseRevision || e.OrderID != v.OrderID || e.SupplierID != v.SupplierID || e.Currency != v.Currency ||
			e.Reason != v.Reason || e.PreparedBy == nil || *e.PreparedBy != v.PreparedBy || !e.PreparedAt.Equal(v.PreparedAt) || e.DecidedBy != nil || tookPart(e.CallerInvolved) {
			t.Errorf("the entry %+v is not what the read by ID shows: %+v", e, v)
		}
	}
	involved := func(ctx context.Context) (out []string) {
		for _, e := range changes(ctx, purapi.ChangeListQuery{}) {
			if tookPart(e.CallerInvolved) {
				out = append(out, e.ChangeID)
			}
		}
		for _, e := range dispositions(ctx, purapi.DispositionListQuery{}) {
			if tookPart(e.CallerInvolved) {
				out = append(out, e.DispositionID)
			}
		}
		return out
	}
	if a, b, r := involved(w.author), involved(w.buyer), involved(w.reviewer); !slices.Equal(a, []string{"ch.a"}) || !slices.Equal(b, []string{"ch.b", "dp.a"}) || r != nil {
		t.Errorf("involved: the author %v, the buyer %v, the reviewer %v", a, b, r)
	}
	for id, want := range map[string]string{"c.a": "ch.a", "c.b": "ch.b"} {
		if es := changes(w.author, purapi.ChangeListQuery{CommitmentID: id}); len(es) != 1 || es[0].ChangeID != want {
			t.Errorf("changes of %s: %+v", id, es)
		}
	}

	ds := dispositions(w.reviewer, purapi.DispositionListQuery{Status: purapi.DispositionRequested, OrderID: w.order.ObjectID})
	if len(ds) != 1 || ds[0].CommitmentID != "c.a" || ds[0].Disposition != purapi.DispositionWriteOff || ds[0].Quantity != "2" || ds[0].OrderLineID != "L1" ||
		ds[0].UnitID == "" || deref(ds[0].RowVersion) != 1 || ds[0].PONumber == "" || ds[0].SupplierID == "" || ds[0].RequestedBy == nil ||
		ds[0].RequestedBy.ID != "gf.buyer" || ds[0].RequestedAt.IsZero() || ds[0].DecidedBy != nil || tookPart(ds[0].CallerInvolved) {
		t.Fatalf("requested %+v", ds)
	}
	_, err = m.DecideDisposition(w.reviewer, purapi.DecideDisposition{IdempotencyKey: w.key(), DispositionID: "dp.a", ExpectedVersion: 1, Decision: purapi.DecisionApprove})
	w.must(err)
	if ds = dispositions(w.reviewer, purapi.DispositionListQuery{Status: purapi.DispositionRequested}); len(ds) != 0 {
		t.Errorf("decided and still requested: %+v", ds)
	}
	if ds = dispositions(w.reviewer, purapi.DispositionListQuery{}); len(ds) != 1 || ds[0].DecidedBy == nil || ds[0].DecidedBy.ID != "reviewer" || ds[0].DecidedAt.IsZero() {
		t.Errorf("decided: %+v", ds)
	}

	// The commitment list says who asked, and whether the caller did or prepared the draft.
	p, err := m.ListCommitments(w.east, purapi.CommitmentListQuery{Status: purapi.CommitmentRequested})
	w.must(err)
	if len(p.Commitments) != 1 || p.Commitments[0].RequestedBy == nil || p.Commitments[0].RequestedBy.ID != "gf.east" || !tookPart(p.Commitments[0].CallerInvolved) {
		t.Errorf("east's own request: %+v", p.Commitments)
	}
	p, err = m.ListCommitments(w.reviewer, purapi.CommitmentListQuery{Status: purapi.CommitmentRequested})
	w.must(err)
	if len(p.Commitments) != 1 || tookPart(p.Commitments[0].CallerInvolved) {
		t.Errorf("east's request, to the reviewer: %+v", p.Commitments)
	}
	_, err = m.ListDispositions(w.none, purapi.DispositionListQuery{})
	w.want(err, kernel.CodePermissionDenied)
	_, err = m.ListDispositions(w.author, purapi.DispositionListQuery{Status: "draft"})
	refusedAt(t, "a status dispositions do not have", err, kernel.CodeSchemaInvalid, "/status")
}

func TestReleasesBlockedByThePaymentConditionAreListed(t *testing.T) {
	w := newFulWorld(t)
	w.shortOrder("quote.bt13", "shipment.bt13")
	r, err := w.evaluateRelease(w.ful, "shipment.bt13", fulapi.ScopeShipment)
	w.must(err)
	list := func(ctx context.Context, q fulapi.ReleaseListQuery) []fulapi.ReleaseSummary {
		t.Helper()
		p, err := w.ful.ListReleases(ctx, q)
		w.must(err)
		return p.Releases
	}
	readers := []string{fulapi.PermissionRead, "trd.read"}
	callers := append([]listCaller{{"documentation", w.doc}, {"the merchandiser", w.merch}, {"the credit manager", w.manager},
		{"a company reader", humanOf(w.world, "rl.lead", authorization.DataScopeCompany, "", readers)},
		{"an own-scope reader", humanOf(w.world, "rl.solo", "own", "west", readers)}}, otherCallers(w.world, "rl", readers)...)
	sameSight(t, "release", callers, []string{r.ReleaseID}, func(ctx context.Context) []string {
		ids := []string{}
		for _, e := range list(ctx, fulapi.ReleaseListQuery{}) {
			ids = append(ids, e.ReleaseID)
		}
		return ids
	}, func(ctx context.Context, id string) error { _, err := w.ful.GetRelease(ctx, id); return err })

	waiting := list(w.manager, fulapi.ReleaseListQuery{PaymentBlocked: true})
	v := w.releaseView(r.ReleaseID)
	last := v.Evaluations[len(v.Evaluations)-1]
	if len(waiting) != 1 {
		t.Fatalf("waiting %+v", waiting)
	}
	if e := waiting[0]; !e.PaymentBlocked || e.Payment == nil || e.Payment.ShortfallMinor != "100" || e.Payment.Currency != "USD" || e.Payment.StageID == "" ||
		e.Payment.StageID != last.Bindings.Payment.StageID || e.Payment.Reason != last.Bindings.Payment.Reason || e.Guard != fulapi.GuardPaymentCondition ||
		e.Code != last.Code || e.Reason != last.Reason || e.EvaluatedBy != last.EvaluatedBy || !e.EvaluatedAt.Equal(last.EvaluatedAt) ||
		e.Status != v.Status || e.RowVersion != v.RowVersion || e.ShipmentID != "shipment.bt13" || e.CustomerID == "" || e.OrderID != v.Order.OrderID ||
		e.Scope != fulapi.ScopeShipment || e.CallerInvolved {
		t.Fatalf("the entry %+v is not what the read by ID shows: %+v", e, v)
	}
	answers(w.world, "rl.lead", "/ful/commercial_releases", "?payment_blocked=true", "releases")
	if e := list(w.doc, fulapi.ReleaseListQuery{}); len(e) != 1 || !e[0].CallerInvolved {
		t.Errorf("who evaluated it is not told that the exception is someone else's: %+v", e)
	}
	// Blocked by another guard, no exception can be granted: it is listed and does not wait for one.
	w.must(func() error {
		_, err := w.qlt.RevokeRelease(w.qc, qltapi.RevokeRelease{IdempotencyKey: w.key(), ReleaseID: "rel.commitment.bt13", Reason: "复检发现色差，撤回放行"})
		return err
	}())
	_, err = w.evaluateRelease(w.ful, "shipment.bt13", fulapi.ScopeShipment)
	w.must(err)
	if e := list(w.manager, fulapi.ReleaseListQuery{PaymentBlocked: true}); len(e) != 0 {
		t.Errorf("blocked by quality, and waiting for a payment exception: %+v", e)
	}
	byQuality := list(w.manager, fulapi.ReleaseListQuery{Status: fulapi.ReleaseBlocked, ShipmentID: "shipment.bt13"})
	if e := byQuality; len(e) != 1 || e[0].PaymentBlocked || e[0].Payment != nil || e[0].Guard != fulapi.GuardQualityRelease {
		t.Fatalf("blocked by quality: %+v", e)
	}
	// Every guard says how it answered, in the entry as in the evaluation: the payment is short too, though quality refused first.
	v = w.releaseView(r.ReleaseID)
	gates := map[string]fulapi.ReleaseGate{}
	for _, g := range v.Evaluations[1].Gates {
		gates[g.Guard] = g
	}
	q, pay := gates[fulapi.GuardQualityRelease], gates[fulapi.GuardPaymentCondition]
	if !slices.Equal(byQuality[0].Gates, v.Evaluations[1].Gates) || len(gates) != 11 || q.Verdict != fulapi.GateRefused || q.Code != v.Evaluations[1].Code ||
		q.Reason != v.Evaluations[1].Reason || pay.Verdict != fulapi.GateRefused || pay.Code != fulapi.CodeCommercialReleaseBlocked ||
		pay.Reason != v.Evaluations[0].Reason || gates[fulapi.GuardOrder].Verdict != fulapi.GatePassed ||
		gates[fulapi.GuardExportLicense] != (fulapi.ReleaseGate{Guard: fulapi.GuardExportLicense, Verdict: fulapi.GateNotAsked}) {
		t.Errorf("the gates %+v of %+v", byQuality[0].Gates, v.Evaluations[1])
	}
	// An evaluation recorded before the gates were kept has none.
	w.asMigrator(`ALTER TABLE brant_ful.commercial_release_evaluation DISABLE TRIGGER USER`, `UPDATE brant_ful.commercial_release_evaluation SET gates = NULL`,
		`ALTER TABLE brant_ful.commercial_release_evaluation ENABLE TRIGGER USER`)
	if e := list(w.manager, fulapi.ReleaseListQuery{}); len(e) != 1 || e[0].Gates != nil || e[0].Guard != fulapi.GuardQualityRelease ||
		w.releaseView(r.ReleaseID).Evaluations[0].Gates != nil {
		t.Errorf("an evaluation from before: %+v", e)
	}
	_, err = w.ful.ListReleases(w.doc, fulapi.ReleaseListQuery{Scope: "order"})
	refusedAt(t, "a scope releases do not have", err, kernel.CodeSchemaInvalid, "/scope")
}

func TestSubstitutionsAreListedAcrossCostBOMs(t *testing.T) {
	w := newWorld(t)
	drafter := humanOf(w, "bom.drafter", authorization.DataScopeCompany, "trade", allPermissions)
	checker := humanOf(w, "bom.checker", authorization.DataScopeCompany, "", allPermissions)
	mate := humanOf(w, "bom.mate", authorization.DataScopeTeam, "trade", allPermissions)
	solo := humanOf(w, "bom.solo", "own", "west", allPermissions)
	for i, id := range []string{"bom.a", "bom.b"} {
		grades := []cstapi.SizeGrade{{SizeCode: "S", ConsumptionPerUnit: "1.45"}}
		s, err := w.c.CST.SaveCostBOM(drafter, bomDraft(id, "apparel", true, cstapi.GradingSized, grades))
		w.must(err)
		_, err = w.c.CST.VerifyCostBOM(checker, cstapi.VerifyCostBOM{IdempotencyKey: w.key(), BomID: id, ExpectedVersion: s.RowVersion, Revision: 1})
		w.must(err)
		req := substitution(id, []string{"sub.a", "sub.b"}[i], s.RowVersion+1)
		_, err = w.c.CST.RequestSubstitution(drafter, req)
		w.must(err)
	}
	list := func(ctx context.Context, q cstapi.SubstitutionListQuery) []cstapi.SubstitutionSummary {
		t.Helper()
		p, err := w.c.CST.ListSubstitutions(ctx, q)
		w.must(err)
		return p.Substitutions
	}
	boms := func(ctx context.Context) []string {
		ids := []string{}
		for _, e := range list(ctx, cstapi.SubstitutionListQuery{}) {
			ids = append(ids, e.BomID)
		}
		return ids
	}
	callers := append([]listCaller{{"the drafter", drafter}, {"the checker", checker}, {"the drafter's team", mate}, {"an own-scope actor", solo}},
		otherCallers(w, "sb", allPermissions)...)
	sameSight(t, "substitution of", callers, []string{"bom.a", "bom.b"}, boms,
		func(ctx context.Context, id string) error { _, err := w.c.CST.GetCostBOM(ctx, id); return err })
	if got := boms(checker); !slices.Equal(got, []string{"bom.b", "bom.a"}) {
		t.Fatalf("most recently requested first: %v", got)
	}
	v, err := w.c.CST.GetCostBOM(checker, "bom.a")
	w.must(err)
	es := list(checker, cstapi.SubstitutionListQuery{Status: "requested", BomID: "bom.a"})
	if len(es) != 1 || !reflect.DeepEqual(es[0].SubstitutionView, v.Substitutions[0]) || es[0].ItemID != v.ItemID || es[0].SkuID != v.SkuID || es[0].CallerInvolved {
		t.Fatalf("the entry %+v is not what the cost BOM shows: %+v", es, v.Substitutions)
	}
	answers(w, "bom.checker", "/cst/cost_bom_substitutions", "?status=requested", "substitutions")
	for _, e := range list(drafter, cstapi.SubstitutionListQuery{}) {
		if !e.CallerInvolved {
			t.Errorf("the requester is not told that the decision is someone else's: %+v", e)
		}
	}
	_, err = w.c.CST.DecideSubstitution(checker, cstapi.DecideSubstitution{IdempotencyKey: w.key(), BomID: "bom.a", ExpectedVersion: v.RootVersion,
		SubstitutionID: "sub.a", Decision: cstapi.DecisionReject})
	w.must(err)
	if es = list(checker, cstapi.SubstitutionListQuery{Status: "requested"}); len(es) != 1 || es[0].SubstitutionID != "sub.b" {
		t.Errorf("one decided: %+v", es)
	}
	p, err := w.c.CST.ListSubstitutions(checker, cstapi.SubstitutionListQuery{Limit: 1})
	w.must(err)
	next, err := w.c.CST.ListSubstitutions(checker, cstapi.SubstitutionListQuery{Limit: 1, After: p.Next})
	w.must(err)
	if len(p.Substitutions) != 1 || len(next.Substitutions) != 1 || p.Substitutions[0].BomID != "bom.b" || next.Substitutions[0].BomID != "bom.a" || next.Next != "" {
		t.Errorf("paged: %+v then %+v", p, next)
	}
	_, err = w.c.CST.ListSubstitutions(checker, cstapi.SubstitutionListQuery{Status: "draft"})
	refusedAt(t, "a status substitutions do not have", err, kernel.CodeSchemaInvalid, "/status")
}
