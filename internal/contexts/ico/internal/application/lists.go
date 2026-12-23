package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// listOf runs the audited list read command for query q: rows are the page's in the company of the caller, who sees none
// without the company's data scope.
func listOf[Q interface{ Validate() error }, R any](ctx context.Context, s Service, command string, q Q, after string, limit int,
	rows func(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q Q, sight listquery.Sight) ([]R, error), key func(R) kernel.ListCursor) ([]R, string, error) {
	return listquery.Page(ctx, s.Ledger, command, q.Validate(), after, limit, func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]R, error) {
		p, err := identity.FromContext(ctx)
		if err != nil || sight.DataScope != string(authorization.DataScopeCompany) {
			return nil, err
		}
		return rows(ctx, exec, p.Scope, q, sight)
	}, key)
}

// ListCounterparts returns a page of the registrations (counterpart.list).
func (s Service) ListCounterparts(ctx context.Context, q api.CounterpartListQuery) (p api.CounterpartPage, err error) {
	p.Counterparts, p.Next, err = listOf(ctx, s, api.CommandListCounterparts, q, q.After, q.Limit, postgres.ListCounterparts,
		func(c api.CounterpartSummary) kernel.ListCursor {
			return kernel.ListCursor{At: c.UpdatedAt, ID: c.CounterpartCompanyID}
		})
	return p, err
}

// ListAgreements returns a page of the agreements (internal_agreement.list).
func (s Service) ListAgreements(ctx context.Context, q api.AgreementListQuery) (p api.AgreementPage, err error) {
	p.Agreements, p.Next, err = listOf(ctx, s, api.CommandListAgreements, q, q.After, q.Limit, postgres.ListAgreements,
		func(a api.AgreementSummary) kernel.ListCursor {
			return kernel.ListCursor{At: a.UpdatedAt, ID: a.AgreementID}
		})
	return p, err
}

// ListOrders returns a page of the internal orders (internal_order.list).
func (s Service) ListOrders(ctx context.Context, q api.InternalOrderListQuery) (p api.InternalOrderPage, err error) {
	p.InternalOrders, p.Next, err = listOf(ctx, s, api.CommandListOrders, q, q.After, q.Limit, postgres.ListOrders,
		func(o api.InternalOrderSummary) kernel.ListCursor {
			return kernel.ListCursor{At: o.UpdatedAt, ID: o.InternalOrderID}
		})
	return p, err
}

// ListSettlements returns a page of the settlements (internal_settlement.list).
func (s Service) ListSettlements(ctx context.Context, q api.SettlementListQuery) (p api.SettlementPage, err error) {
	p.Settlements, p.Next, err = listOf(ctx, s, api.CommandListSettlements, q, q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.SettlementListQuery, sight listquery.Sight) ([]api.SettlementSummary, error) {
			return postgres.ListSettlements(ctx, exec, scope, q, s.Clock.Now(), sight)
		}, func(o api.SettlementSummary) kernel.ListCursor {
			return kernel.ListCursor{At: o.UpdatedAt, ID: o.InternalOrderID}
		})
	return p, err
}

// ListMessages returns a page of the channel's messages (channel_message.list).
func (s Service) ListMessages(ctx context.Context, q api.MessageListQuery) (p api.MessagePage, err error) {
	p.Messages, p.Next, err = listOf(ctx, s, api.CommandListMessages, q, q.After, q.Limit, postgres.ListMessages,
		func(m api.MessageView) kernel.ListCursor { return kernel.ListCursor{At: m.UpdatedAt, ID: m.MessageID} })
	return p, err
}

// ListGroupMargins returns a page of the group's margin by internal order, with the totals of the whole query
// (group_margin.list).
func (s Service) ListGroupMargins(ctx context.Context, q api.GroupMarginListQuery) (p api.GroupMarginPage, err error) {
	p.Margins, p.Next, err = listOf(ctx, s, api.CommandListGroupMargins, q, q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.GroupMarginListQuery, sight listquery.Sight) (page []api.GroupMarginSummary, err error) {
			if p.Totals, err = postgres.GroupMarginTotals(ctx, exec, scope, q); err != nil {
				return nil, err
			}
			return postgres.ListGroupMargins(ctx, exec, scope, q, sight)
		}, func(g api.GroupMarginSummary) kernel.ListCursor {
			return kernel.ListCursor{At: g.UpdatedAt, ID: g.InternalOrderID}
		})
	return p, err
}
