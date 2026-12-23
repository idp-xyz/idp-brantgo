package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	lc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/lettercredit"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The letters of credit (migrations/stl/000020_stl_letters_of_credit.sql).

// optional is an act a row may not have yet.
type optional struct {
	kind, id *string
	epoch    *int64
	at       *time.Time
	reason   *string
}

func (o *optional) into() []any { return []any{&o.kind, &o.id, &o.epoch, &o.at, &o.reason} }

func (o *optional) act() *lc.Act { return optFrAct(o.kind, o.id, o.epoch, o.at, o.reason) }

// optionalOf returns a's columns, NULL for none.
func optionalOf(a *lc.Act) []any {
	if a == nil {
		return []any{nil, nil, nil, nil, nil}
	}
	kind, id, epoch, at := fact(*a)
	return []any{kind, id, epoch, at, a.Reason}
}

// LoadLetter returns letter of credit id with its history, or nil; forUpdate locks it.
func LoadLetter(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, forUpdate bool) (*lc.Letter, error) {
	t, c := ts(sc)
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE"
	}
	l := lc.Letter{ID: id}
	var outcome, unused *string
	var evidence []string
	var closed optional
	err := exec.QueryRow(ctx, `SELECT status, row_version, owner_actor_id, owner_team_id, outcome, unused_minor::text, close_evidence_ids, closed_by_kind,
		closed_by_id, close_epoch, closed_at, close_reason FROM brant_stl.letter_of_credit
		WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3`+lock, t, c, id).Scan(append([]any{&l.Status, &l.Version, &l.OwnerActor, &l.OwnerTeam,
		&outcome, &unused, &evidence}, closed.into()...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if l.Revisions, err = letterRevisions(ctx, exec, sc, id); err != nil {
		return nil, err
	}
	if outcome != nil {
		terms := l.Counts().Terms
		l.Closing = &lc.Closing{Outcome: *outcome, Unused: lc.Money(terms.Currency, terms.MinorUnits, *unused), Evidence: evidence, Closed: *closed.act()}
	}
	rows, err := exec.Query(ctx, `SELECT finding, revision, source, code, order_id, must_amend, stated, expected, detail, status, found_by_kind, found_by_id,
		find_epoch, found_at, settled_by_kind, settled_by_id, settle_epoch, settled_at, settle_reason FROM brant_stl.letter_of_credit_finding
		WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3 ORDER BY finding`, t, c, id)
	if err != nil {
		return nil, err
	}
	if l.Findings, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (lc.Finding, error) {
		var f lc.Finding
		var kind, by string
		var epoch int64
		var at time.Time
		var settled optional
		err := row.Scan(append([]any{&f.No, &f.Revision, &f.Source, &f.Code, &f.OrderID, &f.MustAmend, &f.Stated, &f.Expected, &f.Text, &f.Status, &kind, &by,
			&epoch, &at}, settled.into()...)...)
		f.Found, f.Settled = frAct(kind, by, epoch, at, ""), settled.act()
		return f, err
	}); err != nil {
		return nil, err
	}
	if rows, err = exec.Query(ctx, `SELECT review, revision, orders, reviewed_by_kind, reviewed_by_id, review_epoch, reviewed_at
		FROM brant_stl.letter_of_credit_review WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3 ORDER BY review`, t, c, id); err != nil {
		return nil, err
	}
	if l.Reviews, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (lc.Review, error) {
		var r lc.Review
		var kind, by string
		var epoch int64
		var at time.Time
		err := row.Scan(&r.No, &r.Revision, &r.Orders, &kind, &by, &epoch, &at)
		r.Reviewed = frAct(kind, by, epoch, at, "")
		return r, err
	}); err != nil {
		return nil, err
	}
	if rows, err = exec.Query(ctx, `SELECT request, revision, findings, detail, requested_by_kind, requested_by_id, request_epoch, requested_at,
		coalesce(answered_by, 0) FROM brant_stl.letter_of_credit_request WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3
		ORDER BY request`, t, c, id); err != nil {
		return nil, err
	}
	l.Requests, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (lc.Request, error) {
		var r lc.Request
		var kind, by string
		var epoch int64
		var at time.Time
		err := row.Scan(&r.No, &r.Revision, &r.Findings, &r.Text, &kind, &by, &epoch, &at, &r.Answered)
		r.Requested = frAct(kind, by, epoch, at, "")
		return r, err
	})
	return &l, err
}

func letterRevisions(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) ([]lc.Revision, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT revision, kind, amendment_no, received_on::text, terms, terms_sha256, evidence_ids, status, recorded_by_kind,
		recorded_by_id, record_epoch, recorded_at, decided_by_kind, decided_by_id, decide_epoch, decided_at, decision_reason
		FROM brant_stl.letter_of_credit_revision WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3 ORDER BY revision`, t, c, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (lc.Revision, error) {
		var r lc.Revision
		var terms, kind, by string
		var epoch int64
		var at time.Time
		var decided optional
		if err := row.Scan(append([]any{&r.No, &r.Kind, &r.AmendmentNo, &r.ReceivedOn, &terms, &r.Hash, &r.Evidence, &r.Status, &kind, &by, &epoch, &at},
			decided.into()...)...); err != nil {
			return r, err
		}
		r.Recorded, r.Decided = frAct(kind, by, epoch, at, ""), decided.act()
		if err := json.Unmarshal([]byte(terms), &r.Terms); err != nil {
			return r, fmt.Errorf("stl: stored terms of letter of credit %s revision %d: %w", id, r.No, err)
		}
		return r, nil
	})
}

// SaveLetter writes what a command made of the letter of credit: the root from version from (0: new), and the entries it
// added or decided.
func SaveLetter(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, l *lc.Letter, from int64, now time.Time) error {
	t, c := ts(sc)
	counts := l.Counts()
	closing := []any{nil, nil, nil}
	var closed *lc.Act
	if x := l.Closing; x != nil {
		closing, closed = []any{x.Outcome, x.Unused.MinorString(), list(x.Evidence)}, &x.Closed
	}
	if from == 0 {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.letter_of_credit (tenant_id, company_id, letter_of_credit_id, status, row_version, revision, number,
			issuing_bic, owner_actor_id, owner_team_id, recorded_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)`, t, c, l.ID, l.Status,
			l.Version, counts.No, counts.Terms.Number, counts.Terms.IssuingBank.BIC, l.OwnerActor, l.OwnerTeam, kernel.Instant(now)); err != nil {
			return err
		}
	} else {
		args := append([]any{t, c, l.ID, from, l.Status, l.Version, counts.No, counts.Terms.Number, counts.Terms.IssuingBank.BIC, kernel.Instant(now)}, closing...)
		tag, err := exec.Exec(ctx, `UPDATE brant_stl.letter_of_credit SET status = $5, row_version = $6, revision = $7, number = $8, issuing_bic = $9,
			updated_at = $10, outcome = $11, unused_minor = $12::text::numeric, close_evidence_ids = $13, closed_by_kind = $14, closed_by_id = $15, close_epoch = $16,
			closed_at = $17, close_reason = $18 WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3 AND row_version = $4`,
			append(args, optionalOf(closed)...)...)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
	}
	stored, err := storedEntries(ctx, exec, sc, l.ID, `SELECT 'revision', revision, status FROM brant_stl.letter_of_credit_revision
		WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3
		UNION ALL SELECT 'finding', finding, status FROM brant_stl.letter_of_credit_finding WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3
		UNION ALL SELECT 'review', review, '' FROM brant_stl.letter_of_credit_review WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3
		UNION ALL SELECT 'request', request, coalesce(answered_by, 0)::text FROM brant_stl.letter_of_credit_request
			WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3`)
	if err != nil {
		return err
	}
	// The accepted revision is superseded before the one that takes its place is accepted: one is accepted at a time.
	for _, accepted := range []bool{false, true} {
		for i := range l.Revisions {
			if r := &l.Revisions[i]; (r.Status == lc.RevisionAccepted) == accepted {
				if err = saveRevision(ctx, exec, sc, l.ID, r, stored[entry{"revision", r.No}]); err != nil {
					return err
				}
			}
		}
	}
	for i := range l.Findings {
		if err = saveFinding(ctx, exec, sc, l.ID, &l.Findings[i], stored[entry{"finding", l.Findings[i].No}]); err != nil {
			return err
		}
	}
	for _, r := range l.Reviews {
		if _, ok := stored[entry{"review", r.No}]; ok {
			continue
		}
		orders, err := json.Marshal(r.Orders)
		if err != nil {
			return err
		}
		kind, by, epoch, at := fact(r.Reviewed)
		if _, err = exec.Exec(ctx, `INSERT INTO brant_stl.letter_of_credit_review (tenant_id, company_id, letter_of_credit_id, review, revision, orders,
			reviewed_by_kind, reviewed_by_id, review_epoch, reviewed_at) VALUES ($1, $2, $3, $4, $5, $6::text::jsonb, $7, $8, $9, $10)`, t, c, l.ID, r.No, r.Revision,
			string(orders), kind, by, epoch, at); err != nil {
			return err
		}
	}
	for _, r := range l.Requests {
		switch was, ok := stored[entry{"request", r.No}]; {
		case !ok:
			kind, by, epoch, at := fact(r.Requested)
			_, err = exec.Exec(ctx, `INSERT INTO brant_stl.letter_of_credit_request (tenant_id, company_id, letter_of_credit_id, request, revision, findings, detail,
				requested_by_kind, requested_by_id, request_epoch, requested_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, t, c, l.ID, r.No, r.Revision,
				r.Findings, r.Text, kind, by, epoch, at)
		case was == "0" && r.Answered > 0:
			_, err = exec.Exec(ctx, `UPDATE brant_stl.letter_of_credit_request SET answered_by = $5 WHERE tenant_id = $1 AND company_id = $2
				AND letter_of_credit_id = $3 AND request = $4`, t, c, l.ID, r.No, r.Answered)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// entry names an entry of a letter of credit or a presentation.
type entry struct {
	kind string
	no   int
}

// storedEntries returns the state of each entry sql reads of root id: kind, number, state.
func storedEntries(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id, sql string) (map[entry]string, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, sql, t, c, id)
	if err != nil {
		return nil, err
	}
	out := map[entry]string{}
	var e entry
	var state string
	_, err = pgx.ForEachRow(rows, []any{&e.kind, &e.no, &state}, func() error {
		out[e] = state
		return nil
	})
	return out, err
}

func list(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// saveRevision writes revision r of letter of credit id, whose stored state is was ("" when it is new).
func saveRevision(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, r *lc.Revision, was string) error {
	t, c := ts(sc)
	if was == "" {
		terms, err := json.Marshal(r.Terms)
		if err != nil {
			return err
		}
		kind, by, epoch, at := fact(r.Recorded)
		if _, err = exec.Exec(ctx, `INSERT INTO brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id, revision, kind, amendment_no,
			received_on, terms, terms_sha256, applicant_id, currency, minor_units, amount_minor, latest_shipment_on, expires_on, evidence_ids, status,
			recorded_by_kind, recorded_by_id, record_epoch, recorded_at) VALUES ($1, $2, $3, $4, $5, $6, $7::text::date, $8, $9, $10, $11, $12, $13::text::numeric,
			$14::text::date, $15::text::date, $16, $17, $18, $19, $20, $21)`, t, c, id, r.No, r.Kind, r.AmendmentNo, r.ReceivedOn, string(terms), r.Hash,
			r.Terms.ApplicantID, r.Terms.Currency, int16(r.Terms.MinorUnits), r.Terms.AmountMinor, nullable(r.Terms.LatestShipment), r.Terms.ExpiresOn,
			r.Evidence, r.Status, kind, by, epoch, at); err != nil {
			return err
		}
		for _, o := range r.Terms.Orders {
			if _, err = exec.Exec(ctx, `INSERT INTO brant_stl.letter_of_credit_order (tenant_id, company_id, letter_of_credit_id, revision, order_id, amount_minor)
				VALUES ($1, $2, $3, $4, $5, $6::text::numeric)`, t, c, id, r.No, o.OrderID, o.AmountMinor); err != nil {
				return err
			}
		}
		return nil
	}
	if was == r.Status {
		return nil
	}
	_, err := exec.Exec(ctx, `UPDATE brant_stl.letter_of_credit_revision SET status = $5, decided_by_kind = $6, decided_by_id = $7, decide_epoch = $8,
		decided_at = $9, decision_reason = $10 WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3 AND revision = $4`,
		append([]any{t, c, id, r.No, r.Status}, optionalOf(r.Decided)...)...)
	return err
}

func saveFinding(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, f *lc.Finding, was string) error {
	t, c := ts(sc)
	if was == "" {
		kind, by, epoch, at := fact(f.Found)
		_, err := exec.Exec(ctx, `INSERT INTO brant_stl.letter_of_credit_finding (tenant_id, company_id, letter_of_credit_id, finding, revision, source, code,
			order_id, must_amend, stated, expected, detail, status, found_by_kind, found_by_id, find_epoch, found_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`, t, c, id, f.No, f.Revision, f.Source, f.Code, f.OrderID,
			f.MustAmend, f.Stated, f.Expected, f.Text, f.Status, kind, by, epoch, at)
		return err
	}
	if was == f.Status {
		return nil
	}
	_, err := exec.Exec(ctx, `UPDATE brant_stl.letter_of_credit_finding SET status = $5, settled_by_kind = $6, settled_by_id = $7, settle_epoch = $8,
		settled_at = $9, settle_reason = $10 WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3 AND finding = $4`,
		append([]any{t, c, id, f.No, f.Status}, optionalOf(f.Settled)...)...)
	return err
}

// LetterOfNumber returns the standing letter of credit with the number of the bank with bic, "" when there is none.
func LetterOfNumber(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, bic, number string) (string, error) {
	t, c := ts(sc)
	var id string
	err := exec.QueryRow(ctx, `SELECT letter_of_credit_id FROM brant_stl.letter_of_credit WHERE tenant_id = $1 AND company_id = $2 AND issuing_bic = $3
		AND number = $4 AND status <> 'closed'`, t, c, bic, number).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// Given is what an order's other letters of credit give it: what accepted ones cover it for, and what was drawn for it under
// closed ones, in Currency.
type Given struct {
	OrderID  string
	Currency string
	Minor    string
}

// OtherLetters returns what other letters of credit than id give the orders.
func OtherLetters(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, orders []string) ([]Given, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT x.order_id, x.currency, sum(x.amount_minor)::text FROM (
			SELECT o.order_id, r.currency, o.amount_minor FROM brant_stl.letter_of_credit l
			JOIN brant_stl.letter_of_credit_revision r ON r.tenant_id = l.tenant_id AND r.company_id = l.company_id AND r.letter_of_credit_id = l.letter_of_credit_id
				AND r.revision = l.revision
			JOIN brant_stl.letter_of_credit_order o ON o.tenant_id = l.tenant_id AND o.company_id = l.company_id AND o.letter_of_credit_id = l.letter_of_credit_id
				AND o.revision = l.revision
			WHERE l.tenant_id = $1 AND l.company_id = $2 AND l.letter_of_credit_id <> $3 AND l.status = 'accepted' AND o.order_id = ANY($4)
			UNION ALL
			SELECT p.order_id, p.currency, p.amount_minor FROM brant_stl.presentation p
			JOIN brant_stl.letter_of_credit l ON l.tenant_id = p.tenant_id AND l.company_id = p.company_id AND l.letter_of_credit_id = p.letter_of_credit_id
			WHERE p.tenant_id = $1 AND p.company_id = $2 AND p.letter_of_credit_id <> $3 AND l.status = 'closed' AND p.order_id = ANY($4)
				AND p.status NOT IN ('refused', 'cancelled')) x
		GROUP BY x.order_id, x.currency`, t, c, id, orders)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Given])
}

// SeesOrders reports whether the sight sees the order account of every one of orders.
func SeesOrders(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, sight listquery.Sight, orders []string) (bool, error) {
	var w listquery.Where
	w.Scope("a", sc)
	w.Add("a.order_id = ANY(" + w.Arg(orders) + ")")
	w.Sees(sight, "a.owner_actor_id", "a.owner_team_id")
	var seen int
	err := exec.QueryRow(ctx, `SELECT count(*) FROM brant_stl.order_account a WHERE `+w.SQL(), w.Args...).Scan(&seen)
	return seen == len(orders), err
}

// LetterRow is a letter of credit as the lists show it: the terms that count, what presentations that stand draw under it,
// where its amendment stands, how many findings have to be amended, and whether the account of an order the last review
// compared has moved to a later revision.
type LetterRow struct {
	ID           string
	Status       string
	Version      int64
	Revision     int
	Terms        lc.Terms
	Drawn        string
	Amendment    string
	Waiting      int
	Reviewed     bool
	MustAmend    int
	OrderChanged bool
	Outcome      string
	Recorded     lc.Act
	UpdatedAt    time.Time
}

// letterAmendment is received while an amendment of letter l waits for our decision, else requested while one we asked for has
// not come, else empty; letterUndecided is the revision we neither accepted nor refused, an amendment or the letter as issued, 0
// for none.
const (
	letterAmendment = `CASE WHEN EXISTS (SELECT 1 FROM brant_stl.letter_of_credit_revision x WHERE x.tenant_id = l.tenant_id AND x.company_id = l.company_id
				AND x.letter_of_credit_id = l.letter_of_credit_id AND x.kind = 'amendment' AND x.status = 'received') THEN 'received'
			WHEN EXISTS (SELECT 1 FROM brant_stl.letter_of_credit_request q WHERE q.tenant_id = l.tenant_id AND q.company_id = l.company_id
				AND q.letter_of_credit_id = l.letter_of_credit_id AND q.answered_by IS NULL) THEN 'requested' ELSE '' END`
	letterUndecided = `CASE WHEN l.status = 'closed' THEN 0 ELSE (SELECT coalesce(max(x.revision), 0) FROM brant_stl.letter_of_credit_revision x
			WHERE x.tenant_id = l.tenant_id AND x.company_id = l.company_id AND x.letter_of_credit_id = l.letter_of_credit_id AND x.status = 'received') END`
)

// ListLetters returns the letters of credit q keeps — with id, that one — that sight sees, by who recorded it or by the account
// of every order a revision of it covers, the last changed first. Goods leave by the expiry where the terms state no latest
// shipment date.
func ListLetters(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, q api.LetterListQuery, sight listquery.Sight) ([]LetterRow, error) {
	var w listquery.Where
	w.Scope("l", sc)
	w.Is("l.letter_of_credit_id", id)
	w.Is("l.status", q.Status)
	w.Is("r.applicant_id", q.CustomerID)
	if q.OrderID != "" {
		w.Add(`EXISTS (SELECT 1 FROM brant_stl.letter_of_credit_order o WHERE o.tenant_id = l.tenant_id AND o.company_id = l.company_id
			AND o.letter_of_credit_id = l.letter_of_credit_id AND o.revision = l.revision AND o.order_id = ` + w.Arg(q.OrderID) + ")")
	}
	before(&w, "r.expires_on", q.ExpiresBefore)
	before(&w, "coalesce(r.latest_shipment_on, r.expires_on)", q.LatestShipmentBefore)
	if q.Amendment != "" {
		w.Add("l.status <> 'closed' AND " + letterAmendment + " = " + w.Arg(q.Amendment))
	}
	if q.Waiting {
		w.Add("l.status <> 'closed' AND CASE " + letterAmendment + " WHEN 'received' THEN true WHEN 'requested' THEN false ELSE l.status = 'received' END")
	}
	w.Contains(q.Search, "l.letter_of_credit_id", "l.number")
	if own := w.SeesClause(sight, "l.owner_actor_id", "l.owner_team_id"); own != "" {
		w.Add("(" + own + ` OR NOT EXISTS (SELECT 1 FROM brant_stl.letter_of_credit_order o LEFT JOIN brant_stl.order_account a
			ON a.tenant_id = o.tenant_id AND a.company_id = o.company_id AND a.order_id = o.order_id AND ` +
			w.SeesClause(sight, "a.owner_actor_id", "a.owner_team_id") + ` WHERE o.tenant_id = l.tenant_id AND o.company_id = l.company_id
			AND o.letter_of_credit_id = l.letter_of_credit_id AND a.order_id IS NULL))`)
	}
	return listquery.Rows(ctx, exec, &w, sight, `l.letter_of_credit_id, l.status, l.row_version, l.revision, r.terms,
		(SELECT coalesce(sum(p.amount_minor), 0)::text FROM brant_stl.presentation p WHERE p.tenant_id = l.tenant_id AND p.company_id = l.company_id
			AND p.letter_of_credit_id = l.letter_of_credit_id AND p.status NOT IN ('refused', 'cancelled')),
		`+letterAmendment+`, w.revision, EXISTS (SELECT 1 FROM brant_stl.letter_of_credit_review v WHERE v.tenant_id = l.tenant_id AND v.company_id = l.company_id
			AND v.letter_of_credit_id = l.letter_of_credit_id AND v.revision = w.revision),
		(SELECT count(*) FROM brant_stl.letter_of_credit_finding f WHERE f.tenant_id = l.tenant_id AND f.company_id = l.company_id
			AND f.letter_of_credit_id = l.letter_of_credit_id AND f.status = 'open' AND f.must_amend),
		l.status <> 'closed' AND EXISTS (SELECT 1 FROM (SELECT v.orders FROM brant_stl.letter_of_credit_review v WHERE v.tenant_id = l.tenant_id
				AND v.company_id = l.company_id AND v.letter_of_credit_id = l.letter_of_credit_id ORDER BY v.review DESC LIMIT 1) v
			CROSS JOIN LATERAL jsonb_to_recordset(v.orders) AS b(order_id text, order_revision bigint)
			JOIN brant_stl.order_account a ON a.tenant_id = l.tenant_id AND a.company_id = l.company_id AND a.order_id = b.order_id
				AND a.order_revision > b.order_revision),
		coalesce(l.outcome, ''), i.recorded_by_kind, i.recorded_by_id, i.record_epoch, i.recorded_at, l.updated_at`,
		`brant_stl.letter_of_credit l
		JOIN brant_stl.letter_of_credit_revision r ON r.tenant_id = l.tenant_id AND r.company_id = l.company_id
			AND r.letter_of_credit_id = l.letter_of_credit_id AND r.revision = l.revision
		JOIN brant_stl.letter_of_credit_revision i ON i.tenant_id = l.tenant_id AND i.company_id = l.company_id
			AND i.letter_of_credit_id = l.letter_of_credit_id AND i.revision = 1
		CROSS JOIN LATERAL (SELECT `+letterUndecided+` AS revision) w`,
		"l.updated_at", "l.letter_of_credit_id", func(row pgx.CollectableRow) (LetterRow, error) {
			var r LetterRow
			var terms, kind, by string
			var epoch int64
			var at time.Time
			if err := row.Scan(&r.ID, &r.Status, &r.Version, &r.Revision, &terms, &r.Drawn, &r.Amendment, &r.Waiting, &r.Reviewed, &r.MustAmend, &r.OrderChanged, &r.Outcome, &kind, &by,
				&epoch, &at, listquery.At(&r.UpdatedAt)); err != nil {
				return r, err
			}
			r.Recorded = frAct(kind, by, epoch, at, "")
			return r, json.Unmarshal([]byte(terms), &r.Terms)
		})
}

// before adds that the date in column lies before the day s (YYYY-MM-DD), when it is set.
func before(w *listquery.Where, column, s string) {
	if s != "" {
		w.Add(column + " < " + w.Arg(s) + "::text::date")
	}
}

// OrderLetter is a letter of credit as an order it covers sees it: what the terms that count cover the order for and what was
// drawn for it.
type OrderLetter struct {
	ID             string
	Number         string
	Status         string
	Currency       string
	Covered        string
	Drawn          string
	LatestShipment string
	ExpiresOn      string
}

// OrderLetters returns the letters of credit that cover order orderID, by ID.
func OrderLetters(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, orderID string) ([]OrderLetter, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT l.letter_of_credit_id, l.number, l.status, r.currency, o.amount_minor::text,
		(SELECT coalesce(sum(p.amount_minor), 0)::text FROM brant_stl.presentation p WHERE p.tenant_id = l.tenant_id AND p.company_id = l.company_id
			AND p.letter_of_credit_id = l.letter_of_credit_id AND p.order_id = o.order_id AND p.status NOT IN ('refused', 'cancelled')),
		coalesce(r.latest_shipment_on::text, ''), r.expires_on::text
		FROM brant_stl.letter_of_credit_order o
		JOIN brant_stl.letter_of_credit l ON l.tenant_id = o.tenant_id AND l.company_id = o.company_id AND l.letter_of_credit_id = o.letter_of_credit_id
			AND l.revision = o.revision
		JOIN brant_stl.letter_of_credit_revision r ON r.tenant_id = o.tenant_id AND r.company_id = o.company_id AND r.letter_of_credit_id = o.letter_of_credit_id
			AND r.revision = o.revision
		WHERE o.tenant_id = $1 AND o.company_id = $2 AND o.order_id = $3 ORDER BY l.letter_of_credit_id`, t, c, orderID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[OrderLetter])
}
