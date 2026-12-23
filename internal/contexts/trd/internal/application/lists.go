package application

import (
	"context"
	"errors"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list queries (api/lists.go). Each is an audited read under trd.read; a query that fails
// validation is refused and audited, as readQuote does.

// listRead runs the audited list read command. fetch returns up to limit+1 rows of the caller's
// sight; listRead reports how many of them are the page and whether more follow.
func (s Service) listRead(ctx context.Context, command string, validation error, after string, limit int,
	fetch func(ctx context.Context, exec bentopg.Executor, sight postgres.Sight) (int, error)) (size int, more bool, err error) {
	if validation != nil {
		if rej, ok := kernel.AsRejection(validation); ok {
			if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
				return 0, false, errors.Join(validation, aerr)
			}
		}
		return 0, false, validation
	}
	pos, _ := kernel.ListPosition(after, limit) // validation accepted it
	size = kernel.ListSize(limit)
	err = s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		n, err := fetch(ctx, exec, postgres.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		more = n > size
		return err
	})
	return size, more, err
}

// ListQuotes returns a page of the quotes the caller sees, audited as quote.list.
func (s Service) ListQuotes(ctx context.Context, q api.QuoteListQuery) (api.QuotePage, error) {
	var rows []postgres.QuoteListRow
	var now time.Time
	size, more, err := s.listRead(ctx, api.QueryQuoteList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight postgres.Sight) (int, error) {
			var err error
			now = kernel.Instant(s.Clock.Now())
			f := postgres.QuoteFilter{Status: q.Status, CustomerID: q.CustomerID, RfqID: q.RfqID, Number: q.QuoteNumber, Unanswered: q.AwaitingResponse,
				Awaiting: q.AwaitingDecision, Now: now}
			if q.ActiveExpired {
				f.ExpiredAt = now // the instant the entries are judged at, so the filter and they agree
			}
			rows, err = postgres.ListQuotes(ctx, exec, scope(ctx), f, sight)
			return len(rows), err
		})
	if err != nil {
		return api.QuotePage{}, err
	}
	out := api.QuotePage{Quotes: []api.QuoteSummary{}, CheckedAt: now}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
	}
	currencies, err := currenciesOf(ctx, s, rows, func(r postgres.QuoteListRow) *postgres.Amount { return r.Amount })
	if err != nil {
		return api.QuotePage{}, err
	}
	for _, r := range rows {
		sum := api.QuoteSummary{QuoteID: r.ID, RootVersion: r.RootVersion, LastRevision: r.LastRevision,
			Status: r.Status, ActiveRevision: r.ActiveRevision, OpenReviewID: r.OpenReview, AwaitingResponse: r.Unanswered,
			CustomerID: r.CustomerID, RfqID: r.RfqID,
			DocumentProfile: r.DocumentProfile, ControlState: r.ControlState, OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt}
		if r.ActiveExpiresAt != nil {
			sum.ActiveExpiresAt = kernel.Instant(*r.ActiveExpiresAt)
			sum.ActiveExpired = !now.Before(sum.ActiveExpiresAt) // as readiness judges CheckValidity
		}
		if d := r.Due; d.ReviewID != "" {
			sum.AwaitingDecision = &api.QuoteDecisionDue{ReviewID: d.ReviewID, RequestedBy: actor(d.RequestedKind, d.RequestedID),
				RequestedAt: d.RequestedAt, MarginExceptionRequired: d.Margin, ExceptionOnly: d.ExceptionOnly, CallerInvolved: d.Involved}
		}
		if sum.Currency, sum.PayableMinor, sum.MinorUnits = stated(r.Amount, currencies); sum.MinorUnits != nil {
			sum.AmountRevision = &r.Amount.Revision
		}
		if n := r.Number; n != nil {
			sum.QuoteNumber, sum.QuoteNumberRevision = n.Number, &n.Revision
		}
		out.Quotes = append(out.Quotes, sum)
	}
	return out, nil
}

// ListOrders returns a page of the orders the caller sees, audited as order.list.
func (s Service) ListOrders(ctx context.Context, q api.OrderListQuery) (api.OrderPage, error) {
	var rows []postgres.OrderListRow
	size, more, err := s.listRead(ctx, api.QueryOrderList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight postgres.Sight) (int, error) {
			var err error
			rows, err = postgres.ListOrders(ctx, exec, scope(ctx), q.Status, q.QuoteID, q.CustomerID, q.OrderNumber, q.OldNumber,
				q.OpenReview, sight)
			return len(rows), err
		})
	if err != nil {
		return api.OrderPage{}, err
	}
	out := api.OrderPage{Orders: []api.OrderSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
	}
	currencies, err := currenciesOf(ctx, s, rows, func(r postgres.OrderListRow) *postgres.Amount { return r.Amount })
	if err != nil {
		return api.OrderPage{}, err
	}
	for _, r := range rows {
		sum := api.OrderSummary{OrderID: r.ID, OrderNumber: r.OrderNumber, QuoteID: r.QuoteID, QuoteNumber: r.Number, CustomerID: r.CustomerID,
			Status: r.Status, RowVersion: r.RowVersion, OrderRevision: r.OrderRevision, Number: r.Number, OpenReviewID: r.OpenReview, DocumentProfile: r.DocumentProfile,
			ActivatedAt: r.ActivatedAt, UpdatedAt: r.UpdatedAt}
		if r.OldNumber != "" {
			sum.Origin, sum.OldNumber, sum.CutoffAt = api.OriginOpening, r.OldNumber, r.CutoffAt
		}
		sum.Currency, sum.PayableMinor, sum.MinorUnits = stated(r.Amount, currencies)
		if d := r.Due; d.ReviewID != "" {
			sum.AwaitingDecision = &api.OrderDecisionDue{ReviewID: d.ReviewID, RequestedBy: actor(d.RequestedKind, d.RequestedID),
				RequestedAt: d.RequestedAt, CallerInvolved: d.Involved}
		}
		out.Orders = append(out.Orders, sum)
	}
	return out, nil
}

// currenciesOf resolves, after the list's own read and once for the page, the currencies of the amounts
// its rows have (nil: none).
func currenciesOf[R any](ctx context.Context, s Service, rows []R, amount func(R) *postgres.Amount) (map[api.ConfigRef]polapi.Currency, error) {
	var refs []api.ConfigRef
	for _, r := range rows {
		if a := amount(r); a != nil {
			refs = append(refs, apiRef(a.Currency))
		}
	}
	return configsOf(ctx, s, refs, func(d polapi.ConfigData) *polapi.Currency { return d.Currency })
}

// stated is amount a with the code and the decimal places of its currency: an amount is stated with
// them or not at all.
func stated(a *postgres.Amount, currencies map[api.ConfigRef]polapi.Currency) (currency, payable string, minorUnits *int) {
	if a == nil {
		return "", "", nil
	}
	c, ok := currencies[apiRef(a.Currency)]
	if !ok {
		return "", "", nil
	}
	return c.Code, a.PayableMinor, &c.MinorUnits
}

func actor(kind, id string) kernel.ActorRef {
	return kernel.ActorRef{Kind: kernel.ActorKind(kind), ID: id}
}

// actorOf is actor for someone who may not have acted yet: nil then.
func actorOf(kind, id string) *kernel.ActorRef {
	if id == "" {
		return nil
	}
	a := actor(kind, id)
	return &a
}

// ListAmendments returns a page of the amendments of the orders the caller sees, audited as
// order.amendment.list.
func (s Service) ListAmendments(ctx context.Context, q api.AmendmentListQuery) (api.AmendmentPage, error) {
	var rows []postgres.AmendmentListRow
	size, more, err := s.listRead(ctx, api.QueryAmendmentList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight postgres.Sight) (int, error) {
			var err error
			rows, err = postgres.ListAmendments(ctx, exec, scope(ctx), q.Status, q.OrderID, q.Number, sight)
			return len(rows), err
		})
	if err != nil {
		return api.AmendmentPage{}, err
	}
	out := api.AmendmentPage{Amendments: []api.AmendmentSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].CreatedAt, ID: rows[size-1].Key}.String()
	}
	for _, r := range rows {
		out.Amendments = append(out.Amendments, api.AmendmentSummary{OrderID: r.OrderID, AmendmentID: r.ID, OrderNumber: r.OrderNumber,
			OrderStatus: r.OrderStatus, OrderRevision: r.OrderRevision, Number: r.Number, Version: r.Version, Status: r.Status,
			BaseRevision: r.BaseRevision, Stale: r.Stale, SubmittedBy: actorOf(r.SubmittedKind, r.SubmittedID), SubmittedAt: r.SubmittedAt,
			DecidedBy: actorOf(r.DecidedKind, r.DecidedID), DecidedAt: r.DecidedAt, AppliedAt: r.AppliedAt, CallerInvolved: r.Involved,
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// ListResponses returns a page of the customer responses the caller sees, audited as
// quote.response.list. A summary carries nothing of what the customer wrote.
func (s Service) ListResponses(ctx context.Context, q api.ResponseListQuery) (api.ResponsePage, error) {
	var rows []postgres.ResponseListRow
	size, more, err := s.listRead(ctx, api.QueryResponseList, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight postgres.Sight) (int, error) {
			var err error
			rows, err = postgres.ListResponses(ctx, exec, scope(ctx), q.QuoteID, q.Classification, q.Unverified, sight)
			return len(rows), err
		})
	if err != nil {
		return api.ResponsePage{}, err
	}
	out := api.ResponsePage{Responses: []api.ResponseSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].RecordedAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		v := api.ResponseSummary{ResponseID: r.ID, QuoteID: r.QuoteID, QuoteNumber: r.QuoteNumber, BusinessRevision: r.Revision, Classification: r.Classification,
			Verified: r.Verified, RecordedByID: r.RecordedBy, RecordedAt: r.RecordedAt}
		if r.ReceivedAt != nil {
			v.ReceivedAt = *r.ReceivedAt
		}
		out.Responses = append(out.Responses, v)
	}
	return out, nil
}

// RfqCoverage says which of the asked RFQs have a live quote the caller sees, audited as
// quote.rfq_coverage.
func (s Service) RfqCoverage(ctx context.Context, q api.RfqCoverageQuery) (api.RfqCoverage, error) {
	out := api.RfqCoverage{Covered: []api.CoveredRfq{}}
	_, _, err := s.listRead(ctx, api.QueryRfqCoverage, q.Validate(), "", 0,
		func(ctx context.Context, exec bentopg.Executor, sight postgres.Sight) (int, error) {
			rows, err := postgres.RfqCoverage(ctx, exec, scope(ctx), q.RfqIDs, sight)
			for _, r := range rows {
				out.Covered = append(out.Covered, api.CoveredRfq{RfqID: r.RfqID, Quotes: r.Quotes, LatestQuoteID: r.LatestQuoteID})
			}
			return 0, err
		})
	if err != nil {
		return api.RfqCoverage{}, err
	}
	return out, nil
}
