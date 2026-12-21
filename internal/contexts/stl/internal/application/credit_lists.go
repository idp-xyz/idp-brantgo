package application

import (
	"context"
	"encoding/json"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	cc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/customercredit"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of the pages 客户信用 and 订单损益 (api/credit_lists.go). The credit lists apply in their query the sight
// their reads by ID apply — every root of the company, the owner of a limit request, reservation or decision within the
// caller's data scope — and show each object with the view its read by ID shows it with. The order results' sight is
// TRD's (order_result.get answers NOT_FOUND for an order TRD does not show the caller): the orders the caller reads are
// asked of TRD before the audited read and put into the list's query (review of ui-reads-d: judged after the rows were
// read, a scan that found nothing to list named in its cursor a result the caller could not read).

// ListCustomerCredits returns a page of the customers' credit (customer_credit.list).
func (s Service) ListCustomerCredits(ctx context.Context, q api.CustomerCreditListQuery) (api.CustomerCreditPage, error) {
	now := kernel.Instant(s.Clock.Now())
	out := api.CustomerCreditPage{}
	f := postgres.CustomerCreditFilter{PartyID: q.PartyID, LimitStatus: q.LimitStatus, RequestPending: q.RequestPending, Search: q.Search, At: now}
	next, err := listed(ctx, s, api.CommandListCustomerCredits, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.CustomerCreditListRow, error) {
			return postgres.ListCustomerCredits(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.CustomerCreditListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.LatestPublishedAt, ID: r.PartyID}
		},
		func(ctx context.Context, exec bentopg.Executor, page []postgres.CustomerCreditListRow) error {
			parties := make([]string, 0, len(page))
			for _, r := range page {
				parties = append(parties, r.PartyID)
			}
			versions, err := postgres.VersionsOf(ctx, exec, scope(ctx), parties)
			if err != nil {
				return err
			}
			out.CustomerCredits = []api.CustomerCreditSummary{}
			for _, r := range page {
				e := api.CustomerCreditSummary{PartyID: r.PartyID, RowVersion: r.RowVersion, LimitVersions: r.LimitVersion,
					LimitRequestPending: r.RequestPending}
				if r.LimitVersion > 0 {
					e.LatestPublishedAt = r.LatestPublishedAt
				}
				// The version in force as customer_credit.get judges it, at the instant the query's limit_status was.
				if in := cc.LimitInForce(versions[r.PartyID], now); in != nil {
					v := versionView(in, now)
					e.LimitInForce = &v
				}
				out.CustomerCredits = append(out.CustomerCredits, e)
			}
			return nil
		})
	if err != nil {
		return api.CustomerCreditPage{}, err
	}
	out.CheckedAt, out.Next = now, next
	return out, nil
}

func creditFilter(party, order, status, search string) postgres.CreditFilter {
	return postgres.CreditFilter{PartyID: party, OrderID: order, Status: status, Search: search}
}

// ListLimitRequests returns a page of the limit requests the caller sees (credit_limit_request.list).
func (s Service) ListLimitRequests(ctx context.Context, q api.LimitRequestListQuery) (api.LimitRequestPage, error) {
	out := api.LimitRequestPage{}
	f := creditFilter(q.PartyID, "", q.Status, q.Search)
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandListLimitRequests, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]cc.LimitRequest, error) {
			return postgres.ListRequests(ctx, exec, scope(ctx), f, sight)
		}, func(r cc.LimitRequest) kernel.ListCursor {
			return kernel.ListCursor{At: postgres.RequestChanged(r), ID: r.ID}
		},
		func(_ context.Context, _ bentopg.Executor, page []cc.LimitRequest) error {
			out.LimitRequests = []api.LimitRequestDetail{}
			for i := range page {
				out.LimitRequests = append(out.LimitRequests, api.LimitRequestDetail{PartyID: page[i].PartyID, LimitRequestView: requestView(&page[i])})
			}
			return nil
		})
	if err != nil {
		return api.LimitRequestPage{}, err
	}
	out.Next = next
	return out, nil
}

// GetLimitRequest returns a limit request (credit_limit_request.get): as customer_credit.get lists it among the
// customer's requests, NOT_FOUND when its owner is outside the caller's data scope.
func (s Service) GetLimitRequest(ctx context.Context, id string) (api.LimitRequestDetail, error) {
	var v api.LimitRequestDetail
	err := s.read(ctx, api.CommandGetLimitRequest, id, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		r, err := postgres.LoadRequest(ctx, exec, scope(ctx), id)
		if err != nil {
			return err
		}
		if r == nil || !d.Sees(r.OwnerActor, r.OwnerTeam) {
			return kernel.Reject(kernel.CodeNotFound, "/id", "")
		}
		v = api.LimitRequestDetail{PartyID: r.PartyID, LimitRequestView: requestView(r)}
		return nil
	})
	return v, err
}

// ListReservations returns a page of the credit reservations the caller sees (credit_reservation.list), each as
// credit_reservation.get shows it, its state judged when the page was read.
func (s Service) ListReservations(ctx context.Context, q api.ReservationListQuery) (api.ReservationPage, error) {
	out := api.ReservationPage{}
	f := creditFilter(q.PartyID, q.OrderID, q.Status, q.Search)
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandListReservations, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]cc.Reservation, error) {
			return postgres.ListReservations(ctx, exec, scope(ctx), f, sight)
		}, func(r cc.Reservation) kernel.ListCursor {
			return kernel.ListCursor{At: postgres.ReservationChanged(r), ID: r.ID}
		},
		func(_ context.Context, _ bentopg.Executor, page []cc.Reservation) error {
			now := kernel.Instant(s.Clock.Now())
			out.Reservations = []api.ReservationView{}
			for i := range page {
				out.Reservations = append(out.Reservations, reservationView(&page[i], now))
			}
			return nil
		})
	if err != nil {
		return api.ReservationPage{}, err
	}
	out.Next = next
	return out, nil
}

// ListDecisions returns a page of the credit decisions the caller sees (credit_decision.list), each as
// credit_decision.get shows it, its state judged when the page was read.
func (s Service) ListDecisions(ctx context.Context, q api.DecisionListQuery) (api.DecisionPage, error) {
	out := api.DecisionPage{}
	f := creditFilter(q.PartyID, q.OrderID, q.Status, q.Search)
	f.From, f.Until = q.Period()
	next, err := listed(ctx, s, api.CommandListDecisions, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]cc.Decision, error) {
			return postgres.ListDecisions(ctx, exec, scope(ctx), f, sight)
		}, func(d cc.Decision) kernel.ListCursor {
			return kernel.ListCursor{At: postgres.DecisionChanged(d), ID: d.ID}
		},
		func(_ context.Context, _ bentopg.Executor, page []cc.Decision) error {
			now := kernel.Instant(s.Clock.Now())
			out.Decisions = []api.DecisionView{}
			for i := range page {
				out.Decisions = append(out.Decisions, decisionView(&page[i], now))
			}
			return nil
		})
	if err != nil {
		return api.DecisionPage{}, err
	}
	out.Next = next
	return out, nil
}

// readableOrderSet asks TRD, before STL's audited read, for every order the caller reads (OrderSightSet: an active
// grant, the order's quote within the caller's data scope, the rule order_result.get applies through ResolveOrders).
// TRD refusing the caller (a rejection) is no order at all. A port without the set, or a question that could not be
// asked, is an error: the list does not answer rather than read rows it would have to judge after.
func (s Service) readableOrderSet(ctx context.Context) (OrderSet, error) {
	sight, ok := s.Upstream.Orders.(OrderSightSet)
	if !ok {
		return OrderSet{}, errNoOrderSightSet
	}
	set, err := sight.ReadableOrderSet(ctx)
	if _, refused := kernel.AsRejection(err); refused {
		return OrderSet{}, nil
	}
	return set, err
}

// errNoOrderSightSet is order_result.list's failure when STL's port to TRD gives no readable order set.
var errNoOrderSightSet = errors.New("stl: order_result.list needs TRD's readable order set (OrderSightSet), which the port does not give")

// ListOrderResults returns a page of the order results whose orders TRD shows the caller (order_result.list).
// TRD's sight goes into the list's own query: the orders the caller reads are asked of TRD before the audited read —
// after an unaudited check of the list's permission, so that a caller without stl.read costs no question to TRD —
// and the query holds the results of those orders only (all of the company's for a company-scope reader). No row of
// an order the caller does not read is read, counted, or named in a cursor; the page is an ordinary keyset page.
func (s Service) ListOrderResults(ctx context.Context, q api.OrderResultListQuery) (api.OrderResultPage, error) {
	valid := q.Validate()
	f := postgres.ResultFilter{OrderID: q.OrderID, Status: q.Status, Search: q.Search}
	f.ClosedFrom, f.ClosedUntil = q.Period()
	if valid == nil {
		err := s.Ledger.Lookup(ctx, api.CommandListOrderResults, func(context.Context, bentopg.Executor, authorization.Decision) error { return nil })
		if rej, ok := kernel.AsRejection(err); !ok || rej.Code != kernel.CodePermissionDenied {
			if err != nil {
				return api.OrderResultPage{}, err
			}
			set, err := s.readableOrderSet(ctx)
			if err != nil {
				return api.OrderResultPage{}, err
			}
			f.AllOrders, f.Orders = set.All, set.OrderIDs
		} // refused: the audited read refuses the caller too, and records it
	}
	out := api.OrderResultPage{}
	next, err := listed(ctx, s, api.CommandListOrderResults, valid, q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]postgres.ResultListRow, error) {
			return postgres.ListResults(ctx, exec, scope(ctx), f, sight)
		}, func(r postgres.ResultListRow) kernel.ListCursor {
			return kernel.ListCursor{At: r.ChangedAt, ID: r.OrderID}
		},
		func(ctx context.Context, exec bentopg.Executor, page []postgres.ResultListRow) error {
			if err := postgres.LastOfResults(ctx, exec, scope(ctx), page); err != nil {
				return err
			}
			out.OrderResults = []api.OrderResultSummary{}
			for _, r := range page {
				e, err := resultSummary(r)
				if err != nil {
					return err
				}
				out.OrderResults = append(out.OrderResults, e)
			}
			return nil
		})
	if err != nil {
		return api.OrderResultPage{}, err
	}
	out.Next = next
	return out, nil
}

// resultSummary is r as an entry: its last review as order_result.get shows its reviews, its last closing with the
// confirmed figures its snapshot's content holds, as order_result.get shows its snapshots.
func resultSummary(r postgres.ResultListRow) (api.OrderResultSummary, error) {
	e := api.OrderResultSummary{OrderID: r.OrderID, Status: r.Status, Version: r.Version, UpdatedAt: r.UpdatedAt}
	if rv := r.LastReview; rv != nil {
		e.LastReview = &api.ReviewView{Seq: rv.Seq, OrderRevision: rv.OrderRevision, SummarySHA256: rv.SummarySHA256, Note: rv.Note,
			ReviewedBy: actorRef(rv.ReviewedKind, rv.Reviewer), ReviewedAt: rv.ReviewedAt}
	}
	if sn := r.LastClosing; sn != nil {
		var c api.SnapshotContent
		if err := json.Unmarshal([]byte(sn.Content), &c); err != nil {
			return e, err
		}
		f := c.Figures.Confirmed
		e.LastClosing = &api.ClosingSummary{Seq: sn.Seq, OrderRevision: sn.OrderRevision, Currency: c.Figures.Currency, MinorUnits: c.Figures.MinorUnits,
			NetSalesMinor: f.NetSalesMinor, CreditsMinor: f.CreditsMinor, PurchaseCostMinor: f.PurchaseCostMinor, DirectChargesMinor: f.DirectChargesMinor,
			ResultMinor: f.ResultMinor, Margin: f.Margin, Cancelled: c.Figures.Cancelled, Reason: sn.Reason,
			ClosedBy: actorRef(sn.ClosedKind, sn.Closer), ClosedAt: sn.ClosedAt, Reopened: sn.Reopened}
	}
	return e, nil
}
