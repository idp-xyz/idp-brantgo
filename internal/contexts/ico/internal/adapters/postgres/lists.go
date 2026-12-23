package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists, read without locks (indexes *_listing). Table x is the one whose rows are the company's.

func in(scope kernel.Scope) *listquery.Where {
	w := &listquery.Where{}
	w.Scope("x", scope)
	return w
}

// first is the row of a read by ID, nil when there is none.
func first[R any](page []R, err error) (*R, error) {
	if err != nil || len(page) == 0 {
		return nil, err
	}
	return &page[0], nil
}

// ListCounterparts returns the registrations q keeps, the most recently changed first.
func ListCounterparts(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.CounterpartListQuery, s listquery.Sight) ([]api.CounterpartSummary, error) {
	w := in(scope)
	w.Is("x.state", q.State)
	return counterpartRows(ctx, exec, w, s)
}

// CounterpartSummary returns the registration of company as the list states it.
func CounterpartSummary(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, company string) (*api.CounterpartSummary, error) {
	w := in(scope)
	w.Is("x.counterpart_company_id", company)
	return first(counterpartRows(ctx, exec, w, listquery.Sight{Limit: 1}))
}

func counterpartRows(ctx context.Context, exec bentopg.Executor, w *listquery.Where, s listquery.Sight) ([]api.CounterpartSummary, error) {
	return listquery.Rows(ctx, exec, w, s, `x.counterpart_company_id, x.state, x.version, x.party_id, x.side, coalesce(x.their_state, ''), coalesce(x.their_side, ''),
		x.state = 'open' AND coalesce(x.their_state, '') = 'open', x.sent, x.received, x.updated_at,
		(SELECT count(*) FROM brant_ico.outgoing_message m WHERE m.tenant_id = x.tenant_id AND m.company_id = x.company_id
			AND m.counterpart_company_id = x.counterpart_company_id AND m.state <> 'delivered')`,
		`brant_ico.counterpart x`, "x.updated_at", "x.counterpart_company_id", func(row pgx.CollectableRow) (api.CounterpartSummary, error) {
			var c api.CounterpartSummary
			err := row.Scan(&c.CounterpartCompanyID, &c.State, &c.RowVersion, &c.PartyID, &c.Side, &c.TheirState, &c.TheirSide, &c.Open, &c.Sent, &c.Received,
				listquery.At(&c.UpdatedAt), &c.Waiting)
			return c, err
		})
}

// ListAgreements returns the agreements q keeps, the most recently changed first.
func ListAgreements(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.AgreementListQuery, s listquery.Sight) ([]api.AgreementSummary, error) {
	w := in(scope)
	w.Is("x.state", q.State)
	w.Is("x.counterpart_company_id", q.CounterpartCompanyID)
	w.Is("x.side", q.Side)
	if q.ToSign {
		w.Add("x.to_sign")
	}
	w.Contains(q.Search, "x.agreement_id", "x.number")
	return listquery.Rows(ctx, exec, w, s, `x.agreement_id, x.number, x.state, x.row_version, x.counterpart_company_id, x.side, x.version, x.currency,
		x.price_rule, x.valid_from, x.valid_until, x.ends_at, x.waiting_version, x.to_sign, x.updated_at`, `brant_ico.agreement x`, "x.updated_at", "x.agreement_id",
		func(row pgx.CollectableRow) (api.AgreementSummary, error) {
			var a api.AgreementSummary
			err := row.Scan(&a.AgreementID, &a.Number, &a.State, &a.RowVersion, &a.CounterpartCompanyID, &a.Side, &a.Version, &a.Currency, &a.PriceRule,
				listquery.At(&a.ValidFrom), listquery.At(&a.ValidUntil), listquery.At(&a.EndsAt), &a.WaitingVersion, &a.ToSign, listquery.At(&a.UpdatedAt))
			return a, err
		})
}

// settlementOf joins the settlement of internal order x, which has one while it is accepted.
const settlementOf = ` brant_ico.internal_settlement s ON s.tenant_id = x.tenant_id AND s.company_id = x.company_id AND s.internal_order_id = x.internal_order_id
	AND x.state = 'accepted'`

// ListOrders returns the internal orders q keeps, the most recently changed first.
func ListOrders(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.InternalOrderListQuery, s listquery.Sight) ([]api.InternalOrderSummary, error) {
	w := in(scope)
	w.Is("x.state", q.State)
	w.Is("x.counterpart_company_id", q.CounterpartCompanyID)
	w.Is("x.side", q.Side)
	w.Is("x.agreement_id", q.AgreementID)
	w.Is("x.order_id", q.OrderID)
	if q.ToAnswer {
		w.Add("CASE x.side WHEN 'sells' THEN x.waiting_version > 0 ELSE x.cancel_requested END")
	}
	if q.ToBind {
		w.Add("(x.state = 'accepted' AND x.waiting_version = 0 AND NOT x.cancel_requested AND CASE x.side WHEN 'sells' THEN x.seller_binding ELSE x.buyer_binding END IS NULL)")
	}
	if q.Deviating {
		w.Add("(x.seller_binding = 'deviating' OR x.buyer_binding = 'deviating')")
	}
	w.Contains(q.Search, "x.internal_order_id")
	return listquery.Rows(ctx, exec, w, s, `x.internal_order_id, x.state, x.row_version, x.counterpart_company_id, x.side, x.agreement_id, coalesce(x.order_id, ''),
		x.currency, x.minor_units, x.total_minor::text, x.current_version, x.waiting_version, x.cancel_requested, x.seller_binding IS NOT NULL, x.buyer_binding IS NOT NULL,
		coalesce(x.seller_binding = 'deviating', false) OR coalesce(x.buyer_binding = 'deviating', false), coalesce(s.state, ''), x.updated_at`,
		`brant_ico.internal_order x LEFT JOIN`+settlementOf, "x.updated_at", "x.internal_order_id", func(row pgx.CollectableRow) (api.InternalOrderSummary, error) {
			var o api.InternalOrderSummary
			err := row.Scan(&o.InternalOrderID, &o.State, &o.RowVersion, &o.CounterpartCompanyID, &o.Side, &o.AgreementID, &o.OrderID, &o.Currency, &o.MinorUnits,
				&o.TotalMinor, &o.CurrentVersion, &o.WaitingVersion, &o.CancelRequested, &o.SellerBound, &o.BuyerBound, &o.Deviating, &o.SettlementState, listquery.At(&o.UpdatedAt))
			return o, err
		})
}

const settled = `brant_ico.internal_order x JOIN` + settlementOf

// ListSettlements returns the settlements q keeps at now, the most recently changed first.
func ListSettlements(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.SettlementListQuery, now time.Time, s listquery.Sight) ([]api.SettlementSummary, error) {
	w := in(scope)
	w.Is("s.state", q.State)
	w.Is("x.counterpart_company_id", q.CounterpartCompanyID)
	if q.Unaccepted {
		w.Add("(s.state = 'differing' AND (s.accepted_until IS NULL OR s.accepted_until <= " + w.Arg(now) + "))")
	}
	return listquery.Rows(ctx, exec, w, s, `x.internal_order_id, s.state, x.row_version, x.counterpart_company_id, x.side, x.currency, x.minor_units,
		coalesce(s.internal_sale_minor::text, ''), coalesce(s.internal_purchase_minor::text, ''), s.differences, s.accepted_until, s.updated_at`,
		settled, "s.updated_at", "s.internal_order_id", func(row pgx.CollectableRow) (api.SettlementSummary, error) {
			var o api.SettlementSummary
			err := row.Scan(&o.InternalOrderID, &o.State, &o.RowVersion, &o.CounterpartCompanyID, &o.Side, &o.Currency, &o.MinorUnits, &o.InternalSaleMinor,
				&o.InternalPurchaseMinor, &o.Differences, listquery.At(&o.AcceptedUntil), listquery.At(&o.UpdatedAt))
			return o, err
		})
}

// ListMessages returns the messages of both directions q keeps, the one that last changed first.
func ListMessages(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.MessageListQuery, s listquery.Sight) ([]api.MessageView, error) {
	w := in(scope)
	w.Is("x.state", q.State)
	w.Is("x.kind", q.Kind)
	w.Is("x.direction", q.Direction)
	w.Is("x.counterpart_company_id", q.CounterpartCompanyID)
	w.Is("x.object_id", q.ObjectID)
	return messageRows(ctx, exec, w, s)
}

// MessageView returns message id as the list states it.
func MessageView(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*api.MessageView, error) {
	w := in(scope)
	w.Is("x.message_id", id)
	return first(messageRows(ctx, exec, w, listquery.Sight{Limit: 1}))
}

func messageRows(ctx context.Context, exec bentopg.Executor, w *listquery.Where, s listquery.Sight) ([]api.MessageView, error) {
	const both = `tenant_id, company_id, message_id, counterpart_company_id, sequence, kind, object_id, content_sha256, sealed_by_kind, sealed_by_id, sealed_at`
	return listquery.Rows(ctx, exec, w, s, `x.message_id, x.direction, x.state, x.row_version, x.counterpart_company_id, x.sequence, x.kind, x.object_id,
		x.content_sha256, x.sealed_by_company, x.sealed_by_kind, x.sealed_by_id, x.sealed_at, x.attempts, x.refusal_code, x.refusal_reason, x.updated_at`,
		`(SELECT `+both+`, 'out' AS direction, company_id AS sealed_by_company, state, row_version, attempts, coalesce(refusal_code, '') AS refusal_code,
			coalesce(refusal_reason, '') AS refusal_reason, updated_at FROM brant_ico.outgoing_message
		UNION ALL SELECT `+both+`, 'in', counterpart_company_id, 'received', 1, 1, '', '', received_at FROM brant_ico.incoming_message) x`,
		"x.updated_at", "x.message_id", func(row pgx.CollectableRow) (api.MessageView, error) {
			var m api.MessageView
			err := row.Scan(&m.MessageID, &m.Direction, &m.State, &m.RowVersion, &m.CounterpartCompanyID, &m.Sequence, &m.Kind, &m.ObjectID, &m.ContentSHA256,
				&m.Sealed.CompanyID, &m.Sealed.Actor.Kind, &m.Sealed.Actor.ID, listquery.At(&m.Sealed.At), &m.Attempts, &m.RefusalCode, &m.RefusalReason,
				listquery.At(&m.UpdatedAt))
			return m, err
		})
}

// margins are the conditions of the group's margins q keeps.
func margins(scope kernel.Scope, q api.GroupMarginListQuery) *listquery.Where {
	w := in(scope)
	w.Is("x.counterpart_company_id", q.CounterpartCompanyID)
	w.During("s.accepted_at", q.From, q.Until)
	return w
}

// ListGroupMargins returns what the group earned on the internal orders q keeps, the one stated last first.
func ListGroupMargins(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.GroupMarginListQuery, s listquery.Sight) ([]api.GroupMarginSummary, error) {
	return listquery.Rows(ctx, exec, margins(scope, q), s, `x.internal_order_id, x.counterpart_company_id, x.side, x.external_order_id, s.accepted_at, s.group_currency,
		s.group_minor_units, coalesce(s.revenue_minor::text, ''), coalesce(s.buyer_costs_minor::text, ''), coalesce(s.seller_costs_minor::text, ''),
		coalesce(s.held_minor::text, ''), coalesce(s.unrealised_minor::text, ''), coalesce(s.margin_minor::text, ''), s.open, s.updated_at`,
		settled, "s.updated_at", "s.internal_order_id", func(row pgx.CollectableRow) (api.GroupMarginSummary, error) {
			var g api.GroupMarginSummary
			err := row.Scan(&g.InternalOrderID, &g.CounterpartCompanyID, &g.Side, &g.ExternalOrderID, listquery.At(&g.AcceptedAt), &g.Currency, &g.MinorUnits,
				&g.RevenueMinor, &g.BuyerCostsMinor, &g.SellerCostsMinor, &g.HeldMinor, &g.UnrealisedProfitMinor, &g.MarginMinor, &g.Open, listquery.At(&g.UpdatedAt))
			return g, err
		})
}

// GroupMarginTotals sums what ListGroupMargins lists over all its pages, by group currency.
func GroupMarginTotals(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.GroupMarginListQuery) ([]api.GroupMarginTotal, error) {
	w := margins(scope, q)
	sum := func(column string) string {
		return `, coalesce(sum(s.` + column + `) FILTER (WHERE s.margin_minor IS NOT NULL), 0)::text`
	}
	rows, err := exec.Query(ctx, `SELECT s.group_currency, s.group_minor_units, count(*), count(*) FILTER (WHERE s.margin_minor IS NULL)`+
		sum("revenue_minor")+sum("buyer_costs_minor")+sum("seller_costs_minor")+sum("held_minor")+sum("unrealised_minor")+sum("margin_minor")+
		` FROM `+settled+` WHERE `+w.SQL()+` GROUP BY s.group_currency, s.group_minor_units ORDER BY s.group_currency, s.group_minor_units`, w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.GroupMarginTotal])
}
