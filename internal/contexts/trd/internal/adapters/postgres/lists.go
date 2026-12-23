package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/trd/internal/domain/quote"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Sight is the caller's sight and page of a list query (listquery.Sight).
type Sight = listquery.Sight

// QuoteListRow is one quote of a list: the root, its latest revision, and the number and validity
// end of its active revision (ActiveExpiresAt is nil when none is active).
type QuoteListRow struct {
	ID, Status, OpenReview, CustomerID, RfqID, DocumentProfile, ControlState, OwnerActor string
	RootVersion, LastRevision, ActiveRevision                                            int64
	Unanswered                                                                           bool
	ActiveExpiresAt                                                                      *time.Time
	UpdatedAt                                                                            time.Time
	Due                                                                                  Due
	Amount                                                                               *Amount // nil while no revision has a calculation
	Number                                                                               *Number // nil while no revision has a formal document
}

// Number is the formal number of revision Revision of a quote.
type Number struct {
	Number   string `json:"number"`
	Revision int64  `json:"revision"`
}

// Amount is the payable total a stored document states, in minor units of the currency revision it
// binds. Revision is the quote revision whose document it is; an order's is of its current revision.
type Amount struct {
	Revision     int64     `json:"revision"`
	PayableMinor string    `json:"payable_minor"`
	Currency     quote.Ref `json:"currency_ref"`
}

// Due is the review of a list row that waits for a decision; ReviewID is empty when none does.
// Involved says the caller may not decide it: the caller made or submitted what it reviews.
type Due struct {
	ReviewID, RequestedKind, RequestedID string
	RequestedAt                          time.Time
	Margin, ExceptionOnly, Involved      bool
}

const (
	// liveStatuses are the revision statuses of a quote that is still in play.
	liveStatuses = `('working', 'frozen', 'pending_approval', 'active')`
	// unanswered holds for a quote root q whose active revision no customer response answers.
	unanswered = `EXISTS (SELECT 1 FROM brant_trd.quote_revision a WHERE a.tenant_id = q.tenant_id AND a.company_id = q.company_id
			AND a.quote_id = q.quote_id AND a.status = 'active'
			AND NOT EXISTS (SELECT 1 FROM brant_trd.customer_response c WHERE c.tenant_id = a.tenant_id AND c.company_id = a.company_id
				AND c.quote_id = a.quote_id AND c.revision = a.revision))`
	// quoteNumber is the Number of the revision of quote root q that became active last: a formal
	// document, its commit evidence and the activation are one transaction, which supersedes the
	// revision that was active.
	quoteNumber = `(SELECT jsonb_build_object('number', e.number, 'revision', e.revision) FROM brant_trd.quote_commit_evidence e
		WHERE e.tenant_id = q.tenant_id AND e.company_id = q.company_id AND e.quote_id = q.quote_id ORDER BY e.root_version DESC LIMIT 1)`
	// quoteAmount is the Amount of the latest revision of quote root q with a calculation, and
	// orderAmount that of the current revision of order o: the snapshot is revision 1. OFFSET 0 has a
	// document parsed once. In a select list they are computed for the rows of the page alone.
	quoteAmount = `(SELECT jsonb_build_object('revision', x.revision, 'payable_minor', d.doc #> '{calculation,payable_minor}',
			'currency_ref', d.doc #> '{data,currency_ref}')
		FROM brant_trd.quote_revision x CROSS JOIN LATERAL (SELECT x.commercial::jsonb AS doc OFFSET 0) d
		WHERE x.tenant_id = q.tenant_id AND x.company_id = q.company_id AND x.quote_id = q.quote_id
			AND d.doc #> '{calculation,payable_minor}' IS NOT NULL
		ORDER BY x.revision DESC LIMIT 1)`
	orderAmount = `(SELECT jsonb_build_object('payable_minor', coalesce(d.doc #> '{amounts,payable_minor}', d.doc #> '{calculation,payable_minor}'),
			'currency_ref', d.doc -> 'currency_ref')
		FROM (SELECT (CASE o.order_revision WHEN 1 THEN o.snapshot ELSE (SELECT n.document FROM brant_trd.sales_order_revision n
			WHERE n.tenant_id = o.tenant_id AND n.company_id = o.company_id AND n.order_id = o.order_id
				AND n.order_revision = o.order_revision) END)::jsonb AS doc OFFSET 0) d)`
)

// QuoteFilter narrows a quote list by the latest revision (Status, CustomerID, RfqID) and, with
// Unanswered, to the roots whose active revision no customer response answers; with ExpiredAt, to
// those whose active revision's validity had ended at that instant (zero: no such filter); with
// Awaiting, to those with a review that waits for a decision; with Number, to the root a revision of
// which has this formal number. Now is the instant approvals are judged at.
type QuoteFilter struct {
	Status, CustomerID, RfqID, Number string
	Unanswered, Awaiting              bool
	ExpiredAt, Now                    time.Time
}

// quoteDue is the review of quote root q that quote.review.decide can still take a decision on: the
// open one, or an approved one whose margin exception is missing while its approval stands
// (domain/quote DecideReview). me and now are placeholders; involved is quote.authors.
func quoteDue(me, now string) string {
	return `LEFT JOIN LATERAL (SELECT v.review_id, v.requested_by_kind, v.requested_by_id, v.requested_at, v.margin_exception_required,
			v.status = 'approved' AS exception_only,
			(` + me + ` = v.requested_by_id OR ` + me + ` = ANY (x.contributors) OR ` + me + ` = coalesce(x.frozen_by_id, '')) AS involved
		FROM brant_trd.quote_review v
		JOIN brant_trd.quote_revision x ON x.tenant_id = v.tenant_id AND x.company_id = v.company_id AND x.quote_id = v.quote_id
			AND x.revision = v.revision
		WHERE v.tenant_id = q.tenant_id AND v.company_id = q.company_id AND v.quote_id = q.quote_id
			AND (v.status = 'open' OR (v.status = 'approved' AND v.margin_exception_required AND x.status = 'pending_approval'
				AND EXISTS (SELECT 1 FROM brant_trd.quote_approval p WHERE p.tenant_id = v.tenant_id AND p.company_id = v.company_id
					AND p.quote_id = v.quote_id AND p.review_id = v.review_id AND p.effectivity = 'valid' AND p.expires_at > ` + now + `
					AND NOT EXISTS (SELECT 1 FROM brant_trd.quote_margin_exception e WHERE e.tenant_id = p.tenant_id
						AND e.company_id = p.company_id AND e.quote_id = p.quote_id AND e.approval_id = p.approval_id))))
		ORDER BY v.requested_at DESC, v.review_id DESC LIMIT 1) w ON true`
}

// ListQuotes returns the quote roots of the scope the caller sees, in (updated_at, quote_id)
// descending order (index quote_root_listing; by customer or RFQ quote_revision_of_customer and
// quote_revision_of_rfq), without locks.
func ListQuotes(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f QuoteFilter, s Sight) ([]QuoteListRow, error) {
	var w listquery.Where
	w.Add("q.tenant_id = " + w.Arg(string(scope.Tenant)))
	w.Add("q.company_id = " + w.Arg(string(scope.Company)))
	if f.Status != "" {
		w.Add("r.status = " + w.Arg(f.Status))
	}
	if f.CustomerID != "" {
		w.Add("r.customer_party_id = " + w.Arg(f.CustomerID))
	}
	if f.RfqID != "" {
		w.Add("r.rfq_id = " + w.Arg(f.RfqID))
	}
	if f.Unanswered {
		w.Add(unanswered)
	}
	if !f.ExpiredAt.IsZero() {
		w.Add(`EXISTS (SELECT 1 FROM brant_trd.quote_revision a WHERE a.tenant_id = q.tenant_id AND a.company_id = q.company_id
			AND a.quote_id = q.quote_id AND a.status = 'active' AND a.expires_at <= ` + w.Arg(f.ExpiredAt) + `)`)
	}
	if f.Awaiting {
		w.Add("w.review_id IS NOT NULL")
	}
	if f.Number != "" {
		w.Add(`EXISTS (SELECT 1 FROM brant_trd.quote_document n WHERE n.tenant_id = q.tenant_id AND n.company_id = q.company_id
			AND n.quote_id = q.quote_id AND n.number = ` + w.Arg(f.Number) + `)`)
	}
	due := quoteDue(w.Arg(s.ActorID), w.Arg(f.Now))
	w.Sees(s, "q.owner_actor_id", "q.owner_team_id")
	w.After(s, "q.updated_at", "q.quote_id")
	rows, err := exec.Query(ctx, `SELECT q.quote_id, q.root_version, q.last_revision, r.status,
		coalesce((SELECT a.revision FROM brant_trd.quote_revision a WHERE a.tenant_id = q.tenant_id AND a.company_id = q.company_id
			AND a.quote_id = q.quote_id AND a.status = 'active'), 0),
		(SELECT a.expires_at FROM brant_trd.quote_revision a WHERE a.tenant_id = q.tenant_id AND a.company_id = q.company_id
			AND a.quote_id = q.quote_id AND a.status = 'active'),
		coalesce((SELECT v.review_id FROM brant_trd.quote_review v WHERE v.tenant_id = q.tenant_id AND v.company_id = q.company_id
			AND v.quote_id = q.quote_id AND v.status = 'open'), ''),
		coalesce(r.customer_party_id, ''), coalesce(r.rfq_id, ''), `+unanswered+`,
		q.document_profile, q.control_state, q.owner_actor_id, q.updated_at, coalesce(w.review_id, ''), coalesce(w.requested_by_kind, ''),
		coalesce(w.requested_by_id, ''), w.requested_at, coalesce(w.margin_exception_required, false), coalesce(w.exception_only, false),
		coalesce(w.involved, false), `+quoteAmount+`, `+quoteNumber+`
		FROM brant_trd.quote_root q
		JOIN brant_trd.quote_revision r ON r.tenant_id = q.tenant_id AND r.company_id = q.company_id AND r.quote_id = q.quote_id
			AND r.revision = q.last_revision
		`+due+`
		WHERE `+w.SQL()+`
		ORDER BY q.updated_at DESC, q.quote_id DESC
		LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuoteListRow
	for rows.Next() {
		var r QuoteListRow
		var requested *time.Time
		if err := rows.Scan(&r.ID, &r.RootVersion, &r.LastRevision, &r.Status, &r.ActiveRevision, &r.ActiveExpiresAt, &r.OpenReview, &r.CustomerID, &r.RfqID,
			&r.Unanswered, &r.DocumentProfile, &r.ControlState, &r.OwnerActor, &r.UpdatedAt, &r.Due.ReviewID, &r.Due.RequestedKind,
			&r.Due.RequestedID, &requested, &r.Due.Margin, &r.Due.ExceptionOnly, &r.Due.Involved, &r.Amount,
			&r.Number); err != nil {
			return nil, err
		}
		r.Due.RequestedAt = instant(requested)
		out = append(out, r)
	}
	return out, rows.Err()
}

// RfqCoverageRow says how many live quotes the caller sees for an RFQ and which changed last.
type RfqCoverageRow struct {
	RfqID, LatestQuoteID string
	Quotes               int
}

// RfqCoverage returns, for each of rfqs that has one, the live quotes of the scope the caller sees
// whose latest revision cites it: a quote whose latest revision is working, frozen, pending
// approval or active (index quote_revision_of_rfq).
func RfqCoverage(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, rfqs []string, s Sight) ([]RfqCoverageRow, error) {
	var w listquery.Where
	w.Add("q.tenant_id = " + w.Arg(string(scope.Tenant)))
	w.Add("q.company_id = " + w.Arg(string(scope.Company)))
	w.Add("r.rfq_id = ANY(" + w.Arg(rfqs) + "::text[])")
	w.Add("r.status IN " + liveStatuses)
	w.Sees(s, "q.owner_actor_id", "q.owner_team_id")
	rows, err := exec.Query(ctx, `SELECT r.rfq_id, count(*),
		(array_agg(q.quote_id ORDER BY q.updated_at DESC, q.quote_id DESC))[1]
		FROM brant_trd.quote_root q
		JOIN brant_trd.quote_revision r ON r.tenant_id = q.tenant_id AND r.company_id = q.company_id AND r.quote_id = q.quote_id
			AND r.revision = q.last_revision
		WHERE `+w.SQL()+`
		GROUP BY 1 ORDER BY 1`, w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RfqCoverageRow
	for rows.Next() {
		var r RfqCoverageRow
		if err := rows.Scan(&r.RfqID, &r.Quotes, &r.LatestQuoteID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ResponseListRow is one customer response of a list: what identifies it, never what it says.
type ResponseListRow struct {
	ID, QuoteID, QuoteNumber, Classification, RecordedBy string
	Revision                                             int64
	Verified                                             bool
	ReceivedAt                                           *time.Time
	RecordedAt                                           time.Time
}

// ListResponses returns the customer responses of the scope whose quote root the caller sees, in
// (recorded_at, response_id) descending order (index customer_response_listing), without locks.
// unverified narrows to the responses quote.response.verify can still take: full_unconditional,
// answering the revision that is active now, with no acceptance made from them, and whose
// revision has no valid or disputed acceptance from another reply.
func ListResponses(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, quote, classification string, unverified bool, s Sight) ([]ResponseListRow, error) {
	const verified = `EXISTS (SELECT 1 FROM brant_trd.acceptance x WHERE x.tenant_id = c.tenant_id AND x.company_id = c.company_id
			AND x.response_id = c.response_id)`
	var w listquery.Where
	w.Add("c.tenant_id = " + w.Arg(string(scope.Tenant)))
	w.Add("c.company_id = " + w.Arg(string(scope.Company)))
	if quote != "" {
		w.Add("c.quote_id = " + w.Arg(quote))
	}
	if classification != "" {
		w.Add("c.classification = " + w.Arg(classification))
	}
	if unverified {
		w.Add("c.classification = 'full_unconditional'")
		w.Add("NOT " + verified)
		w.Add(`EXISTS (SELECT 1 FROM brant_trd.quote_revision a WHERE a.tenant_id = c.tenant_id AND a.company_id = c.company_id
			AND a.quote_id = c.quote_id AND a.revision = c.revision AND a.status = 'active')`)
		// A revision takes one live acceptance (index acceptance_valid_revision, and a disputed one
		// still stands in its way): once it has one, its other replies can no longer be verified.
		w.Add(`NOT EXISTS (SELECT 1 FROM brant_trd.acceptance x WHERE x.tenant_id = c.tenant_id AND x.company_id = c.company_id
			AND x.quote_id = c.quote_id AND x.revision = c.revision AND x.effectivity IN ('valid', 'disputed'))`)
	}
	w.Sees(s, "q.owner_actor_id", "q.owner_team_id")
	w.After(s, "c.recorded_at", "c.response_id")
	rows, err := exec.Query(ctx, `SELECT c.response_id, c.quote_id, c.revision, c.classification, c.recorded_by_id, `+verified+`,
		c.received_at, c.recorded_at, coalesce((SELECT n.number FROM brant_trd.quote_document n WHERE n.tenant_id = c.tenant_id
			AND n.company_id = c.company_id AND n.quote_id = c.quote_id AND n.revision = c.revision), '')
		FROM brant_trd.customer_response c
		JOIN brant_trd.quote_root q ON q.tenant_id = c.tenant_id AND q.company_id = c.company_id AND q.quote_id = c.quote_id
		WHERE `+w.SQL()+`
		ORDER BY c.recorded_at DESC, c.response_id DESC
		LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ResponseListRow
	for rows.Next() {
		var r ResponseListRow
		if err := rows.Scan(&r.ID, &r.QuoteID, &r.Revision, &r.Classification, &r.RecordedBy, &r.Verified, &r.ReceivedAt, &r.RecordedAt,
			&r.QuoteNumber); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// OrderListRow is one order of a list.
type OrderListRow struct {
	ID, QuoteID, Status, Number, OpenReview, DocumentProfile string
	OrderNumber                                              string // the order's own number; Number is the quote's
	OldNumber                                                string // an opening order's number in the old system
	CutoffAt                                                 time.Time
	CustomerID                                               string
	RowVersion, OrderRevision                                int64
	ActivatedAt, UpdatedAt                                   time.Time
	Due                                                      Due
	Amount                                                   *Amount
}

// ListOrders returns the orders of the scope whose quote root the caller sees, in (updated_at,
// order_id) descending order (index sales_order_listing), without locks. status and quote narrow
// when not empty, openReview to the orders with a review waiting for a decision.
//
// number narrows to the order that has this number of its own (index sales_order_order_number), old to
// the opening orders that had this one in the old system. A row's Number is the number of the quote the
// order converts and OrderNumber the order's own; an opening order's row has OldNumber and CutoffAt and no
// quote.
//
// The customer is read from the acceptance the order was prepared from, which verification made name
// the quote revision's customer, or from the opening order; customer narrows to its orders (indexes
// acceptance_of_customer and sales_order_of_acceptance).
func ListOrders(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, status, quote, customer, number, old string, openReview bool,
	s Sight) ([]OrderListRow, error) {
	var w listquery.Where
	w.Add("o.tenant_id = " + w.Arg(string(scope.Tenant)))
	w.Add("o.company_id = " + w.Arg(string(scope.Company)))
	if status != "" {
		w.Add("o.status = " + w.Arg(status))
	}
	if quote != "" {
		w.Add("o.quote_id = " + w.Arg(quote))
	}
	if customer != "" {
		// Each arm has an index of its own (acceptance_of_customer, sales_order_opening).
		n, scoped := w.Arg(customer), ` AND s.tenant_id = $1 AND s.company_id = $2`
		w.Add(`o.order_id IN (SELECT s.order_id FROM brant_trd.sales_order s
			JOIN brant_trd.acceptance x ON x.tenant_id = s.tenant_id AND x.company_id = s.company_id AND x.acceptance_id = s.acceptance_id
			WHERE x.customer_party_id = ` + n + scoped + `
			UNION ALL SELECT s.order_id FROM brant_trd.sales_order s WHERE s.slot = 'opening' AND s.opening_customer_id = ` + n + scoped + `)`)
	}
	if number != "" {
		w.Add("o.order_number = " + w.Arg(number))
	}
	if old != "" {
		w.Add("o.slot = 'opening' AND upper(o.opening_number) = upper(" + w.Arg(old) + ")")
	}
	if openReview {
		w.Add(`EXISTS (SELECT 1 FROM brant_trd.sales_order_review v WHERE v.tenant_id = o.tenant_id AND v.company_id = o.company_id
			AND v.order_id = o.order_id AND v.status = 'open')`)
	}
	w.Sees(s, "q.owner_actor_id", "q.owner_team_id")
	w.After(s, "o.updated_at", "o.order_id")
	me := w.Arg(s.ActorID)
	rows, err := exec.Query(ctx, `SELECT o.order_id, CASE o.slot WHEN 'opening' THEN '' ELSE o.quote_id END, o.status, o.row_version,
		o.order_revision, coalesce(o.number, ''),
		coalesce(v.review_id, ''), o.document_profile, o.updated_at, coalesce(o.order_number, ''), coalesce(v.requested_by_kind, ''),
		coalesce(v.requested_by_id, ''), v.requested_at, coalesce(v.requested_by_id = `+me+` OR o.prepared_by_id = `+me+`, false),
		coalesce(c.customer_party_id, o.opening_customer_id), coalesce(o.opening_number, ''), o.opening_cutoff_at, (SELECT min(e.committed_at) FROM brant_trd.sales_order_commit_evidence e WHERE e.tenant_id = o.tenant_id
			AND e.company_id = o.company_id AND e.order_id = o.order_id), `+orderAmount+`
		FROM brant_trd.sales_order o
		JOIN brant_trd.quote_root q ON q.tenant_id = o.tenant_id AND q.company_id = o.company_id AND q.quote_id = o.quote_id
		LEFT JOIN brant_trd.acceptance c ON c.tenant_id = o.tenant_id AND c.company_id = o.company_id AND c.acceptance_id = o.acceptance_id
		LEFT JOIN LATERAL (SELECT v.review_id, v.requested_by_kind, v.requested_by_id, v.requested_at FROM brant_trd.sales_order_review v
			WHERE v.tenant_id = o.tenant_id AND v.company_id = o.company_id AND v.order_id = o.order_id AND v.status = 'open'
			ORDER BY v.requested_at DESC, v.review_id DESC LIMIT 1) v ON true
		WHERE `+w.SQL()+`
		ORDER BY o.updated_at DESC, o.order_id DESC
		LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrderListRow
	for rows.Next() {
		var r OrderListRow
		var requested, activated, cutoff *time.Time
		if err := rows.Scan(&r.ID, &r.QuoteID, &r.Status, &r.RowVersion, &r.OrderRevision, &r.Number, &r.OpenReview, &r.DocumentProfile,
			&r.UpdatedAt, &r.OrderNumber, &r.Due.RequestedKind, &r.Due.RequestedID, &requested, &r.Due.Involved, &r.CustomerID,
			&r.OldNumber, &cutoff, &activated, &r.Amount); err != nil {
			return nil, err
		}
		r.CutoffAt = instant(cutoff)
		r.Due.ReviewID, r.Due.RequestedAt, r.ActivatedAt = r.OpenReview, instant(requested), instant(activated)
		out = append(out, r)
	}
	return out, rows.Err()
}

func instant(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return kernel.Instant(*t)
}

// AmendmentListRow is one order amendment of a list with its order's number, status and revision.
// Key orders it among those created at the same instant: an amendment ID is unique within its order
// only.
type AmendmentListRow struct {
	Key, OrderID, ID, OrderNumber, OrderStatus, Number, Status string
	SubmittedKind, SubmittedID, DecidedKind, DecidedID         string
	OrderRevision, Version, BaseRevision                       int64
	Stale, Involved                                            bool
	SubmittedAt, DecidedAt, AppliedAt, CreatedAt, UpdatedAt    time.Time
}

// amendmentKey identifies an amendment in the scope: / is in no identifier.
const amendmentKey = `md5(a.order_id || '/' || a.amendment_id)`

// ListAmendments returns the amendments of the orders of the scope whose quote root the caller sees,
// in (created_at, key) descending order, without locks. status, order and number narrow when not
// empty (the order by the primary key, the number by sales_order_amendment_number).
func ListAmendments(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, status, order, number string, s Sight) ([]AmendmentListRow, error) {
	var w listquery.Where
	w.Scope("a", scope)
	for _, c := range [][2]string{{"a.status", status}, {"a.order_id", order}, {"a.number", number}} {
		if c[1] != "" {
			w.Add(c[0] + " = " + w.Arg(c[1]))
		}
	}
	w.Sees(s, "q.owner_actor_id", "q.owner_team_id")
	w.After(s, "a.created_at", amendmentKey)
	me := w.Arg(s.ActorID)
	rows, err := exec.Query(ctx, `SELECT `+amendmentKey+`, a.order_id, a.amendment_id, coalesce(o.order_number, ''), o.status, o.order_revision,
		coalesce(a.number, ''), a.version, a.status, a.base_revision,
		a.status IN ('draft', 'pending_approval', 'approved') AND (a.base_revision, a.base_hash) <> (o.order_revision, o.order_hash),
		coalesce(a.submitted_by_kind, ''), coalesce(a.submitted_by_id, ''), a.submitted_at, coalesce(a.decided_by_kind, ''),
		coalesce(a.decided_by_id, ''), a.decided_at, a.applied_at,
		coalesce(a.submitted_by_id, '') = `+me+` OR EXISTS (SELECT 1 FROM jsonb_array_elements(a.preparations::jsonb) p WHERE p ->> 'by_id' = `+me+`),
		a.created_at, a.updated_at
		FROM brant_trd.sales_order_amendment a
		JOIN brant_trd.sales_order o ON o.tenant_id = a.tenant_id AND o.company_id = a.company_id AND o.order_id = a.order_id
		JOIN brant_trd.quote_root q ON q.tenant_id = o.tenant_id AND q.company_id = o.company_id AND q.quote_id = o.quote_id
		WHERE `+w.SQL()+`
		ORDER BY a.created_at DESC, `+amendmentKey+` DESC
		LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AmendmentListRow, error) {
		var r AmendmentListRow
		var submitted, decided, applied *time.Time
		err := row.Scan(&r.Key, &r.OrderID, &r.ID, &r.OrderNumber, &r.OrderStatus, &r.OrderRevision, &r.Number, &r.Version, &r.Status,
			&r.BaseRevision, &r.Stale, &r.SubmittedKind, &r.SubmittedID, &submitted, &r.DecidedKind, &r.DecidedID, &decided, &applied,
			&r.Involved, &r.CreatedAt, &r.UpdatedAt)
		r.SubmittedAt, r.DecidedAt, r.AppliedAt = instant(submitted), instant(decided), instant(applied)
		r.CreatedAt, r.UpdatedAt = kernel.Instant(r.CreatedAt), kernel.Instant(r.UpdatedAt)
		return r, err
	})
}

// QuoteOwner is the owner of a quote: the actor and the team it had when it took ownership.
type QuoteOwner struct{ Actor, Team string }

// OrdersOfQuoteOwners returns, in ID order, the orders of the scope whose quote's owner is within sight:
// the caller's own and, for a team-scope caller, its team's (listquery.Where.Sees, the rule of
// authorization.Decision.Sees). A company-scope caller reads every order; ReadableOrderSet does not ask.
func OrdersOfQuoteOwners(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, sight Sight) ([]string, error) {
	var w listquery.Where
	w.Scope("o", scope)
	w.Sees(sight, "q.owner_actor_id", "q.owner_team_id")
	rows, err := exec.Query(ctx, `SELECT o.order_id FROM brant_trd.sales_order o
		JOIN brant_trd.quote_root q ON q.tenant_id = o.tenant_id AND q.company_id = o.company_id AND q.quote_id = o.quote_id
		WHERE `+w.SQL()+` ORDER BY o.order_id`, w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// OrderQuoteOwners returns, for each of the orders ids that exists in the scope, the owner of the
// quote it converts: what decides who reads the order (the sight of ResolveActiveOrders).
func OrderQuoteOwners(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string]QuoteOwner, error) {
	rows, err := exec.Query(ctx, `SELECT o.order_id, q.owner_actor_id, coalesce(q.owner_team_id, '')
		FROM brant_trd.sales_order o
		JOIN brant_trd.quote_root q ON q.tenant_id = o.tenant_id AND q.company_id = o.company_id AND q.quote_id = o.quote_id
		WHERE o.tenant_id = $1 AND o.company_id = $2 AND o.order_id = ANY($3)`, string(scope.Tenant), string(scope.Company), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]QuoteOwner{}
	for rows.Next() {
		var id string
		var o QuoteOwner
		if err = rows.Scan(&id, &o.Actor, &o.Team); err != nil {
			return nil, err
		}
		out[id] = o
	}
	return out, rows.Err()
}
