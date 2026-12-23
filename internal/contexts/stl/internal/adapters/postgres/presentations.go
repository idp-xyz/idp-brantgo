package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	lc "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/lettercredit"
	oa "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/orderaccount"
	pr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/presentation"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The presentations of documents (migrations/stl/000020_stl_letters_of_credit.sql).

const presentationColumns = `p.presentation_id, p.status, p.row_version, p.instrument, coalesce(p.letter_of_credit_id, ''), coalesce(p.letter_revision, 0),
	p.collection, p.shipment_id, p.order_id, p.order_revision, p.currency, p.minor_units, p.amount_minor::text, coalesce(p.shipped_on::text, ''),
	coalesce(p.last_day::text, ''), p.owner_actor_id, p.owner_team_id, p.prepared_by_kind, p.prepared_by_id, p.prepare_epoch, p.prepared_at,
	p.presented_on::text, p.bank_reference, p.presented_evidence_ids, p.presented_by_kind, p.presented_by_id, p.present_epoch, p.presented_at,
	p.answered_on::text, coalesce(p.matures_on::text, ''), p.answer_evidence_ids, p.answered_by_kind, p.answered_by_id, p.answer_epoch, p.answered_at,
	p.answer_reason, p.cancelled_by_kind, p.cancelled_by_id, p.cancel_epoch, p.cancelled_at, p.cancel_reason`

// scanPresentation reads a presentation without its documents, discrepancies and answers, and the columns after
// presentationColumns into more.
func scanPresentation(row pgx.Row, more ...any) (*pr.Presentation, error) {
	var p pr.Presentation
	var code, amount, kind, by, matures string
	var units int16
	var epoch int64
	var at time.Time
	var handedOn, reference, answeredOn *string
	var handed, answers []string
	var presented, answered, cancelled optional
	into := []any{&p.ID, &p.Status, &p.Version, &p.Instrument, &p.LetterID, &p.LetterRevision, &p.Collection, &p.ShipmentID, &p.OrderID, &p.OrderRevision,
		&code, &units, &amount, &p.ShippedOn, &p.LastDay, &p.OwnerActor, &p.OwnerTeam, &kind, &by, &epoch, &at, &handedOn, &reference, &handed,
		&presented.kind, &presented.id, &presented.epoch, &presented.at, &answeredOn, &matures, &answers}
	into = append(append(into, answered.into()...), cancelled.into()...)
	if err := row.Scan(append(into, more...)...); err != nil {
		return nil, err
	}
	if err := amounts(code, units, []string{amount}, &p.Amount); err != nil {
		return nil, err
	}
	p.Prepared = frAct(kind, by, epoch, at, "")
	if handedOn != nil {
		p.Handover = &pr.Handover{On: *handedOn, Reference: *reference, Evidence: handed, Recorded: *presented.act()}
	}
	if answeredOn != nil {
		p.Undertaking = &pr.Undertaking{Outcome: p.Status, AnsweredOn: *answeredOn, MaturesOn: matures, Evidence: answers, Recorded: *answered.act()}
	}
	p.Cancelled = cancelled.act()
	return &p, nil
}

// LoadPresentation returns presentation id with its documents, discrepancies and answers, or nil; forUpdate locks it.
func LoadPresentation(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, forUpdate bool) (*pr.Presentation, error) {
	t, c := ts(sc)
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE"
	}
	p, err := scanPresentation(exec.QueryRow(ctx, `SELECT `+presentationColumns+` FROM brant_stl.presentation p WHERE p.tenant_id = $1 AND p.company_id = $2
		AND p.presentation_id = $3`+lock, t, c, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := exec.Query(ctx, `SELECT kind, version, number, sha256, source_id, originals, copies, states, added_by_kind, added_by_id, add_epoch, added_at,
		replaced FROM brant_stl.presentation_document WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3 ORDER BY seq`, t, c, id)
	if err != nil {
		return nil, err
	}
	if p.Documents, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (pr.Document, error) {
		var d pr.Document
		var kind, by string
		var epoch int64
		var at time.Time
		err := row.Scan(&d.Kind, &d.Version, &d.Number, &d.SHA256, &d.SourceID, &d.Originals, &d.Copies, &d.States, &kind, &by, &epoch, &at, &d.Replaced)
		d.Added = frAct(kind, by, epoch, at, "")
		return d, err
	}); err != nil {
		return nil, err
	}
	if rows, err = exec.Query(ctx, `SELECT discrepancy, code, source, stated, found, detail, status, raised_by_kind, raised_by_id, raise_epoch, raised_at,
		coalesce(resolution, ''), coalesce(corrected_on::text, ''), evidence_ids, resolved_by_kind, resolved_by_id, resolve_epoch, resolved_at, resolve_reason
		FROM brant_stl.presentation_discrepancy WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3 ORDER BY discrepancy`, t, c, id); err != nil {
		return nil, err
	}
	if p.Discrepancies, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (pr.Discrepancy, error) {
		var d pr.Discrepancy
		var kind, by string
		var epoch int64
		var at time.Time
		var resolved optional
		err := row.Scan(append([]any{&d.No, &d.Code, &d.Source, &d.Stated, &d.Found, &d.Text, &d.Status, &kind, &by, &epoch, &at, &d.Resolution, &d.CorrectedOn,
			&d.Evidence}, resolved.into()...)...)
		d.Raised, d.Resolved = frAct(kind, by, epoch, at, ""), resolved.act()
		return d, err
	}); err != nil {
		return nil, err
	}
	if rows, err = exec.Query(ctx, `SELECT response, outcome, received_on::text, evidence_ids, recorded_by_kind, recorded_by_id, record_epoch, recorded_at
		FROM brant_stl.presentation_response WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3 ORDER BY response`, t, c, id); err != nil {
		return nil, err
	}
	p.Responses, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (pr.Response, error) {
		var r pr.Response
		var kind, by string
		var epoch int64
		var at time.Time
		err := row.Scan(&r.No, &r.Outcome, &r.ReceivedOn, &r.Evidence, &kind, &by, &epoch, &at)
		r.Recorded = frAct(kind, by, epoch, at, "")
		return r, err
	})
	return p, err
}

// LetterOfPresentation returns the letter of credit presentation id is under, which never changes; "" for a collection or no
// presentation.
func LetterOfPresentation(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) (string, error) {
	t, c := ts(sc)
	var letter string
	err := exec.QueryRow(ctx, `SELECT coalesce(letter_of_credit_id, '') FROM brant_stl.presentation WHERE tenant_id = $1 AND company_id = $2
		AND presentation_id = $3`, t, c, id).Scan(&letter)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return letter, err
}

// StandingPresentation returns the presentation of shipment that stands under letter ("" for a collection by instrument), ""
// when there is none.
func StandingPresentation(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, shipment, instrument, letter string) (string, error) {
	t, c := ts(sc)
	var id string
	err := exec.QueryRow(ctx, `SELECT presentation_id FROM brant_stl.presentation WHERE tenant_id = $1 AND company_id = $2 AND shipment_id = $3
		AND instrument = $4 AND coalesce(letter_of_credit_id, '') = $5 AND status NOT IN ('refused', 'cancelled')`, t, c, shipment, instrument, letter).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SavePresentation writes what a command made of the presentation: the root from version from (0: new), and the entries it
// added or decided.
func SavePresentation(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, p *pr.Presentation, from int64, now time.Time) error {
	t, c := ts(sc)
	if from == 0 {
		var letter *string
		var revision *int
		var collection *string
		if p.LetterID != "" {
			letter, revision = &p.LetterID, &p.LetterRevision
		} else {
			b, err := json.Marshal(p.Collection)
			if err != nil {
				return err
			}
			s := string(b)
			collection = &s
		}
		kind, by, epoch, at := fact(p.Prepared)
		if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.presentation (tenant_id, company_id, presentation_id, status, row_version, instrument,
			letter_of_credit_id, letter_revision, collection, shipment_id, order_id, order_revision, currency, minor_units, amount_minor, shipped_on, last_day,
			owner_actor_id, owner_team_id, prepared_by_kind, prepared_by_id, prepare_epoch, prepared_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::text::jsonb, $10, $11, $12, $13, $14, $15::text::numeric, $16::text::date, $17::text::date, $18, $19, $20,
			$21, $22, $23, $23)`, t, c, p.ID, p.Status, p.Version, p.Instrument, letter, revision, collection, p.ShipmentID, p.OrderID, p.OrderRevision,
			p.Amount.Currency().Code(), int16(p.Amount.Currency().MinorUnits()), p.Amount.MinorString(), nullable(p.ShippedOn), nullable(p.LastDay), p.OwnerActor,
			p.OwnerTeam, kind, by, epoch, at); err != nil {
			return err
		}
	} else if err := movePresentation(ctx, exec, sc, p, from, now); err != nil {
		return err
	}
	stored, err := storedEntries(ctx, exec, sc, p.ID, `SELECT 'document', seq, replaced::text FROM brant_stl.presentation_document
		WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3
		UNION ALL SELECT 'discrepancy', discrepancy, status FROM brant_stl.presentation_discrepancy WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3
		UNION ALL SELECT 'response', response, '' FROM brant_stl.presentation_response WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3`)
	if err != nil {
		return err
	}
	// A document is replaced before the one that takes its place is added: one of a kind is presented at a time.
	for _, added := range []bool{false, true} {
		for i := range p.Documents {
			if was, ok := stored[entry{"document", i + 1}]; ok != added {
				if err = saveDocument(ctx, exec, sc, p.ID, i+1, &p.Documents[i], was); err != nil {
					return err
				}
			}
		}
	}
	for i := range p.Discrepancies {
		if err = saveDiscrepancy(ctx, exec, sc, p.ID, &p.Discrepancies[i], stored[entry{"discrepancy", p.Discrepancies[i].No}]); err != nil {
			return err
		}
	}
	for _, r := range p.Responses {
		if _, ok := stored[entry{"response", r.No}]; ok {
			continue
		}
		kind, by, epoch, at := fact(r.Recorded)
		if _, err = exec.Exec(ctx, `INSERT INTO brant_stl.presentation_response (tenant_id, company_id, presentation_id, response, outcome, received_on,
			evidence_ids, recorded_by_kind, recorded_by_id, record_epoch, recorded_at) VALUES ($1, $2, $3, $4, $5, $6::text::date, $7, $8, $9, $10, $11)`,
			t, c, p.ID, r.No, r.Outcome, r.ReceivedOn, r.Evidence, kind, by, epoch, at); err != nil {
			return err
		}
	}
	return nil
}

func movePresentation(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, p *pr.Presentation, from int64, now time.Time) error {
	t, c := ts(sc)
	args := []any{t, c, p.ID, from, p.Status, p.Version, nullable(p.ShippedOn), nullable(p.LastDay), kernel.Instant(now)}
	if h := p.Handover; h != nil {
		args = append(append(args, h.On, h.Reference, list(h.Evidence)), optionalOf(&h.Recorded)[:4]...)
	} else {
		args = append(args, nil, nil, nil, nil, nil, nil, nil)
	}
	if u := p.Undertaking; u != nil {
		args = append(append(args, u.AnsweredOn, nullable(u.MaturesOn), list(u.Evidence)), optionalOf(&u.Recorded)...)
	} else {
		args = append(append(args, nil, nil, nil), optionalOf(nil)...)
	}
	tag, err := exec.Exec(ctx, `UPDATE brant_stl.presentation SET status = $5, row_version = $6, shipped_on = $7::text::date, last_day = $8::text::date,
		updated_at = $9, presented_on = $10::text::date, bank_reference = $11, presented_evidence_ids = $12, presented_by_kind = $13, presented_by_id = $14,
		present_epoch = $15, presented_at = $16, answered_on = $17::text::date, matures_on = $18::text::date, answer_evidence_ids = $19, answered_by_kind = $20,
		answered_by_id = $21, answer_epoch = $22, answered_at = $23, answer_reason = $24, cancelled_by_kind = $25, cancelled_by_id = $26, cancel_epoch = $27,
		cancelled_at = $28, cancel_reason = $29 WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3 AND row_version = $4`,
		append(args, optionalOf(p.Cancelled)...)...)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}

// saveDocument writes document seq of presentation id; was says whether the stored one was replaced, "" when it is new.
func saveDocument(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, seq int, d *pr.Document, was string) error {
	t, c := ts(sc)
	if was == strconv.FormatBool(d.Replaced) {
		return nil
	}
	if was != "" {
		_, err := exec.Exec(ctx, `UPDATE brant_stl.presentation_document SET replaced = $5 WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3
			AND seq = $4`, t, c, id, seq, d.Replaced)
		return err
	}
	states, err := json.Marshal(d.States)
	if err != nil {
		return err
	}
	kind, by, epoch, at := fact(d.Added)
	_, err = exec.Exec(ctx, `INSERT INTO brant_stl.presentation_document (tenant_id, company_id, presentation_id, seq, kind, version, number, sha256, source_id,
		originals, copies, states, added_by_kind, added_by_id, add_epoch, added_at, replaced)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::text::jsonb, $13, $14, $15, $16, $17)`, t, c, id, seq, d.Kind, d.Version, d.Number, d.SHA256,
		d.SourceID, d.Originals, d.Copies, string(states), kind, by, epoch, at, d.Replaced)
	return err
}

// saveDiscrepancy writes discrepancy d of presentation id, whose stored state is was ("" when it is new).
func saveDiscrepancy(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, d *pr.Discrepancy, was string) error {
	t, c := ts(sc)
	if was == "" {
		kind, by, epoch, at := fact(d.Raised)
		_, err := exec.Exec(ctx, `INSERT INTO brant_stl.presentation_discrepancy (tenant_id, company_id, presentation_id, discrepancy, code, source, stated,
			found, detail, status, raised_by_kind, raised_by_id, raise_epoch, raised_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
			t, c, id, d.No, d.Code, d.Source, d.Stated, d.Found, d.Text, d.Status, kind, by, epoch, at)
		return err
	}
	if was == d.Status {
		return nil
	}
	_, err := exec.Exec(ctx, `UPDATE brant_stl.presentation_discrepancy SET status = $5, resolution = $6, corrected_on = $7::text::date, evidence_ids = $8,
		resolved_by_kind = $9, resolved_by_id = $10, resolve_epoch = $11, resolved_at = $12, resolve_reason = $13
		WHERE tenant_id = $1 AND company_id = $2 AND presentation_id = $3 AND discrepancy = $4`,
		append([]any{t, c, id, d.No, d.Status, d.Resolution, nullable(d.CorrectedOn), list(d.Evidence)}, optionalOf(d.Resolved)...)...)
	return err
}

// Drawn is what the presentations that stand under a letter of credit draw: in all and how many they are, Open one the bank
// has not answered for good and Prepared one it has not got yet, "" when there is none.
type Drawn struct {
	Total    kernel.Money
	Count    int
	Open     string
	Prepared string
}

// DrawnUnder returns what the presentations of letter of credit l draw, presentation except left out.
func DrawnUnder(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, l *lc.Letter, except string) (Drawn, error) {
	t, c := ts(sc)
	var d Drawn
	var total string
	err := exec.QueryRow(ctx, `SELECT coalesce(sum(amount_minor), 0)::text, count(*), coalesce(min(presentation_id) FILTER (WHERE status IN ('prepared', 'presented')), ''),
			coalesce(min(presentation_id) FILTER (WHERE status = 'prepared'), '')
		FROM brant_stl.presentation WHERE tenant_id = $1 AND company_id = $2 AND letter_of_credit_id = $3 AND presentation_id <> $4
			AND status NOT IN ('refused', 'cancelled')`, t, c, l.ID, except).Scan(&total, &d.Count, &d.Open, &d.Prepared)
	if err != nil {
		return d, err
	}
	d.Total, err = money(l.Counts().Terms.Amount().Currency(), total)
	return d, err
}

// DrawnBefore returns what the presentations that stand, are of p's order by p's instrument and were prepared before p draw in
// the currency of a, the order's account.
func DrawnBefore(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, a *oa.Account, p *pr.Presentation) (kernel.Money, error) {
	t, c := ts(sc)
	var total string
	if err := exec.QueryRow(ctx, `SELECT coalesce(sum(amount_minor), 0)::text FROM brant_stl.presentation WHERE tenant_id = $1 AND company_id = $2 AND order_id = $3
		AND instrument = $4 AND currency = $5 AND (prepared_at, presentation_id) < ($6, $7) AND status NOT IN ('refused', 'cancelled')`, t, c, a.OrderID,
		p.Instrument, a.Currency().Code(), p.Prepared.At, p.ID).Scan(&total); err != nil {
		return kernel.Money{}, err
	}
	return money(a.Currency(), total)
}

// DrawnByOrder returns what the presentations that stand under letter of credit id draw for each order, in minor units.
func DrawnByOrder(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) (map[string]string, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT order_id, sum(amount_minor)::text FROM brant_stl.presentation WHERE tenant_id = $1 AND company_id = $2
		AND letter_of_credit_id = $3 AND status NOT IN ('refused', 'cancelled') GROUP BY order_id`, t, c, id)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var order, drawn string
	_, err = pgx.ForEachRow(rows, []any{&order, &drawn}, func() error {
		out[order] = drawn
		return nil
	})
	return out, err
}

// PresentationRow is a presentation, without its entries, with how many of its discrepancies are open.
type PresentationRow struct {
	pr.Presentation
	Discrepant int
	UpdatedAt  time.Time
}

// ListPresentations returns the presentations q keeps — with id, that one — that sight sees, by who prepared it or by its order's
// account, the last changed first. What has to be presented by a day was not presented yet.
func ListPresentations(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, q api.PresentationListQuery, sight listquery.Sight) ([]PresentationRow, error) {
	var w listquery.Where
	w.Scope("p", sc)
	w.Is("p.presentation_id", id)
	w.Is("p.status", q.Status)
	w.Is("p.order_id", q.OrderID)
	w.Is("p.shipment_id", q.ShipmentID)
	w.Is("p.letter_of_credit_id", q.LetterOfCreditID)
	if q.LastDayBefore != "" {
		w.Is("p.status", pr.StatusPrepared)
		before(&w, "p.last_day", q.LastDayBefore)
	}
	if q.Discrepancy != "" {
		w.Add("d.discrepant > 0 AND p.status NOT IN ('refused', 'cancelled')")
	}
	w.Contains(q.Search, "p.presentation_id", "p.bank_reference")
	if own := w.SeesClause(sight, "p.owner_actor_id", "p.owner_team_id"); own != "" {
		w.Add("(" + own + ` OR EXISTS (SELECT 1 FROM brant_stl.order_account a WHERE a.tenant_id = p.tenant_id AND a.company_id = p.company_id
			AND a.order_id = p.order_id AND ` + w.SeesClause(sight, "a.owner_actor_id", "a.owner_team_id") + "))")
	}
	return listquery.Rows(ctx, exec, &w, sight, presentationColumns+`, d.discrepant, p.updated_at`, `brant_stl.presentation p
		CROSS JOIN LATERAL (SELECT count(*) AS discrepant FROM brant_stl.presentation_discrepancy x WHERE x.tenant_id = p.tenant_id AND x.company_id = p.company_id
			AND x.presentation_id = p.presentation_id AND x.status = 'open') d`,
		"p.updated_at", "p.presentation_id", func(row pgx.CollectableRow) (PresentationRow, error) {
			var r PresentationRow
			p, err := scanPresentation(row, &r.Discrepant, listquery.At(&r.UpdatedAt))
			if err == nil {
				r.Presentation = *p
			}
			return r, err
		})
}
