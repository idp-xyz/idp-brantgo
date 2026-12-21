package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	cc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/customercredit"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads of the pages 客户信用 and 订单损益 (api/credit_lists.go; indexes of migrations/stl/000014): the
// customers' credit, the limit requests, the reservations and the decisions of the scope — a limit request, a
// reservation and a decision only when its own owner is within the caller's data scope, as the reads by ID decide —
// and the order results of the scope (whose sight is TRD's, judged outside the query). Each is read in the order of
// the instant its row last changed, descending, then its ID descending, without locks. A filter member narrows when
// it is set.

// The instants a row of a credit object last changed at: its last transition, each of which records its time. The
// list orders by them and the indexes of 000014 are on the same expressions.
const (
	requestChanged     = `coalesce(decided_at, requested_at)`
	reservationChanged = `coalesce(released_at, consumed_at, reserved_at)`
	decisionChanged    = `coalesce(d.decided_at, d.opened_at)`
)

// CustomerCreditFilter narrows a list of customers' credit: LimitStatus "in_force" keeps the customers with a limit
// version in force at At, "none" those without; RequestPending those with a limit request the caller sees that awaits
// its decision.
type CustomerCreditFilter struct {
	PartyID, LimitStatus, Search string
	RequestPending               bool
	At                           time.Time
}

// CustomerCreditListRow is a customer's credit root, when its latest limit version was published (zero when none
// was), and whether a limit request the caller sees awaits its decision.
type CustomerCreditListRow struct {
	PartyID                  string
	RowVersion, LimitVersion int64
	LatestPublishedAt        time.Time
	RequestPending           bool
}

// CustomerPublished is the instant a customer's credit is listed at: the publication of its latest limit version
// (the version the root counts up to, read by the version's primary key), the Unix epoch for a customer without one.
// Limit versions are shown to every reader of customer_credit.get; the root's updated_at is not (it moves with
// commands on objects the reader may not see). No index serves it: the roots of the company are read and sorted, as
// many as the company has customers with credit.
const customerPublished = `coalesce(v.published_at, to_timestamp(0))`

// ListCustomerCredits returns the customers' credit roots of the scope that a command made (row version above 0), the
// customer whose latest limit version was published most recently first, then those without a version, each by
// party ID descending. Every holder of stl.read sees every root; the pending request is one of those the caller sees
// (credit_limit_request_party, 000001).
func ListCustomerCredits(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f CustomerCreditFilter, s listquery.Sight) (
	[]CustomerCreditListRow, error) {
	var w listquery.Where
	w.Scope("c", scope)
	w.Add("c.row_version > 0")
	equals(&w, [2]string{"c.party_id", f.PartyID})
	pending := `EXISTS (SELECT 1 FROM brant_stl.credit_limit_request q WHERE q.tenant_id = c.tenant_id AND q.company_id = c.company_id
		AND q.party_id = c.party_id AND q.status = 'requested'`
	if sees := w.SeesClause(s, "q.owner_actor_id", "q.owner_team_id"); sees != "" {
		pending += ` AND ` + sees
	}
	pending += `)`
	if f.RequestPending {
		w.Add(pending)
	}
	if f.LimitStatus != "" {
		inForce := `EXISTS (SELECT 1 FROM brant_stl.credit_limit_version v WHERE v.tenant_id = c.tenant_id AND v.company_id = c.company_id
			AND v.party_id = c.party_id AND v.valid_from <= ` + w.Arg(kernel.Instant(f.At)) + ` AND v.valid_until > ` + w.Arg(kernel.Instant(f.At)) + `)`
		if f.LimitStatus == "none" {
			inForce = `NOT ` + inForce
		}
		w.Add(inForce)
	}
	if f.Search != "" {
		w.Contains(f.Search, "c.party_id")
	}
	w.After(s, customerPublished, "c.party_id")
	rows, err := exec.Query(ctx, `SELECT c.party_id, c.row_version, c.limit_version, `+pending+`, `+customerPublished+`
		FROM brant_stl.customer_credit c LEFT JOIN brant_stl.credit_limit_version v ON v.tenant_id = c.tenant_id AND v.company_id = c.company_id
			AND v.party_id = c.party_id AND v.version = c.limit_version
		WHERE `+w.SQL()+` ORDER BY `+customerPublished+` DESC, c.party_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CustomerCreditListRow, error) {
		var r CustomerCreditListRow
		err := row.Scan(&r.PartyID, &r.RowVersion, &r.LimitVersion, &r.RequestPending, &r.LatestPublishedAt)
		r.LatestPublishedAt = kernel.Instant(r.LatestPublishedAt)
		return r, err
	})
}

// VersionsOf returns the limit versions of the customers parties, oldest first, by customer.
func VersionsOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, parties []string) (map[string][]cc.LimitVersion, error) {
	out := map[string][]cc.LimitVersion{}
	if len(parties) == 0 {
		return out, nil
	}
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT `+versionColumns+` FROM brant_stl.credit_limit_version
		WHERE tenant_id = $1 AND company_id = $2 AND party_id = ANY($3) ORDER BY party_id, version`, t, c, parties)
	if err != nil {
		return nil, err
	}
	versions, err := pgx.CollectRows(rows, scanVersion)
	for _, v := range versions {
		out[v.PartyID] = append(out[v.PartyID], v)
	}
	return out, err
}

// CreditFilter narrows a list of limit requests, reservations or decisions: the customer, the order (not of a limit
// request), the stored status, the period of the request, reservation or opening, a search on the ID.
type CreditFilter struct {
	PartyID, OrderID, Status, Search string
	From, Until                      *time.Time
}

// creditWhere is the condition of a list of a credit object: the scope, the filters on its columns (party, order,
// status, the period on column at, the search on column id), the caller's sight of its owner and the page boundary
// on the instant changed.
func creditWhere(scope kernel.Scope, alias string, f CreditFilter, s listquery.Sight, at, id, changed string) *listquery.Where {
	var w listquery.Where
	w.Scope(alias, scope)
	if alias != "" {
		alias += "."
	}
	equals(&w, [2]string{alias + "party_id", f.PartyID}, [2]string{alias + "order_id", f.OrderID}, [2]string{alias + "status", f.Status})
	within(&w, alias+at, f.From, f.Until)
	if f.Search != "" {
		w.Contains(f.Search, alias+id)
	}
	w.Sees(s, alias+"owner_actor_id", alias+"owner_team_id")
	w.After(s, changed, alias+id)
	return &w
}

// RequestChanged is when limit request r last changed: its decision, else its request.
func RequestChanged(r cc.LimitRequest) time.Time {
	if r.Decided != nil {
		return r.Decided.At
	}
	return r.Requested.At
}

// ListRequests returns the limit requests of the scope the caller sees, most recently decided or requested first
// (index credit_limit_request_listing), with their approvals.
func ListRequests(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, f CreditFilter, s listquery.Sight) ([]cc.LimitRequest, error) {
	w := creditWhere(sc, "", f, s, "requested_at", "request_id", requestChanged)
	rows, err := exec.Query(ctx, `SELECT `+requestColumns+` FROM brant_stl.credit_limit_request WHERE `+w.SQL()+`
		ORDER BY `+requestChanged+` DESC, request_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cc.LimitRequest, error) {
		r, err := scanRequest(row)
		if err != nil {
			return cc.LimitRequest{}, err
		}
		return *r, nil
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	currencies := map[string]kernel.Currency{}
	for _, r := range out {
		currencies[r.ID] = r.Currency
	}
	approvals, err := approvalsOf(ctx, exec, sc, SubjectLimitRequest, currencies)
	for i := range out {
		out[i].Approvals = approvals[out[i].ID]
	}
	return out, err
}

// ReservationChanged is when reservation r last changed: its release, else its consumption, else its reservation.
func ReservationChanged(r cc.Reservation) time.Time {
	switch {
	case r.Released != nil:
		return r.Released.At
	case r.Consumed != nil:
		return r.Consumed.At
	}
	return r.Reserved.At
}

// ListReservations returns the reservations of the scope the caller sees, most recently released, consumed or
// reserved first (index credit_reservation_listing). An order's reservations, of every state, are found through
// credit_reservation_order (000014).
func ListReservations(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, f CreditFilter, s listquery.Sight) ([]cc.Reservation, error) {
	w := creditWhere(sc, "", f, s, "reserved_at", "reservation_id", reservationChanged)
	rows, err := exec.Query(ctx, `SELECT `+reservationColumns+` FROM brant_stl.credit_reservation WHERE `+w.SQL()+`
		ORDER BY `+reservationChanged+` DESC, reservation_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (cc.Reservation, error) {
		r, err := scanReservation(row)
		if err != nil {
			return cc.Reservation{}, err
		}
		return *r, nil
	})
}

// DecisionChanged is when decision d last changed: its decision, else its opening.
func DecisionChanged(d cc.Decision) time.Time {
	if d.Decided != nil {
		return d.Decided.At
	}
	return d.Opened.At
}

// ListDecisions returns the decisions of the scope the caller sees, most recently decided or opened first (index
// credit_decision_listing), with their approvals and the reservation each allowed. An order's decisions are found
// through credit_decision_order (000001).
func ListDecisions(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, f CreditFilter, s listquery.Sight) ([]cc.Decision, error) {
	w := creditWhere(sc, "d", f, s, "opened_at", "decision_id", decisionChanged)
	rows, err := exec.Query(ctx, `SELECT `+decisionColumns+` FROM brant_stl.credit_decision d WHERE `+w.SQL()+`
		ORDER BY `+decisionChanged+` DESC, d.decision_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cc.Decision, error) {
		d, err := scanDecision(row)
		if err != nil {
			return cc.Decision{}, err
		}
		return *d, nil
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	currencies := map[string]kernel.Currency{}
	for _, d := range out {
		currencies[d.ID] = d.Limit.Currency()
	}
	approvals, err := approvalsOf(ctx, exec, sc, SubjectDecision, currencies)
	for i := range out {
		out[i].Approvals = approvals[out[i].ID]
	}
	return out, err
}

// approvalsOf returns the approvals of the subjects whose IDs are the keys of currencies, each in the order they were
// given (as loadApprovals reads them), its tier's amount in that subject's currency.
func approvalsOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, subject string, currencies map[string]kernel.Currency) (
	map[string][]cc.Approval, error) {
	ids := make([]string, 0, len(currencies))
	for id := range currencies {
		ids = append(ids, id)
	}
	t, co := ts(sc)
	rows, err := exec.Query(ctx, `SELECT subject_id, approver_kind, approver_id, tier_level, tier_max_minor::text, approval_epoch, approved_at
		FROM brant_stl.credit_approval WHERE tenant_id = $1 AND company_id = $2 AND subject = $3 AND subject_id = ANY($4)
		ORDER BY subject_id, approved_at, approver_id`, t, co, subject, ids)
	if err != nil {
		return nil, err
	}
	out := map[string][]cc.Approval{}
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		var a cc.Approval
		var id, kind, maxMinor string
		if err := row.Scan(&id, &kind, &a.Approver.ID, &a.Level, &maxMinor, &a.Epoch, &a.At); err != nil {
			return struct{}{}, err
		}
		a.Approver.Kind, a.At = kernel.ActorKind(kind), kernel.Instant(a.At)
		var err error
		if a.Max, err = money(currencies[id], maxMinor); err == nil {
			out[id] = append(out[id], a)
		}
		return struct{}{}, err
	})
	return out, err
}
