package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	fr "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/glexport"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The batches of posting vouchers (migrations/stl/000015_stl_gl_export.sql).

// voucherRow and lineRow are a voucher and its line as InsertGLExport passes them to jsonb_to_recordset.
type voucherRow struct {
	VoucherID string `json:"voucher_id"`
	Seq       int    `json:"seq"`
	Source    string `json:"source"`
	SourceID  string `json:"source_id"`
	SourceSeq int    `json:"source_seq"`
	Event     string `json:"event"`
	Number    string `json:"source_number,omitempty"`
	Date      string `json:"voucher_date"`
	Business  string `json:"business_date"`
	Summary   string `json:"summary"`
	Reverses  string `json:"reverses,omitempty"`
	LineCount int    `json:"line_count"`
}

type lineRow struct {
	VoucherID string   `json:"voucher_id"`
	Seq       int      `json:"seq"`
	Side      string   `json:"side"`
	Role      string   `json:"role"`
	Account   string   `json:"account_code"`
	Currency  string   `json:"currency"`
	Units     int      `json:"minor_units"`
	Amount    string   `json:"amount_minor"`
	Book      string   `json:"book_minor"`
	Customer  string   `json:"customer_id,omitempty"`
	Supplier  string   `json:"supplier_id,omitempty"`
	Order     string   `json:"order_id,omitempty"`
	Missing   []string `json:"missing"`
}

// InsertGLExport writes a prepared batch with its rates, vouchers and lines. The vouchers go in the order the facts were
// recorded in, so that two batches waiting for each other's facts wait in one direction.
func InsertGLExport(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, b *glexport.Batch) error {
	t, c := ts(sc)
	kind, id, epoch, at := fact(b.Prepared)
	if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.gl_export_batch (tenant_id, company_id, batch_id, status, version, posting_profile_id,
		posting_profile_revision, posting_profile_hash, target_system, voucher_word, time_zone, book_currency, book_minor_units, period_from, period_until,
		voucher_count, content_sha256, prepared_by_kind, prepared_by_id, prepare_epoch, prepared_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11,
		$12, $13, $14, $15, $16, $17, $18, $19, $20, $21)`, t, c, b.ID, b.Status, b.Version, b.Profile.ID, b.Profile.Revision, b.Profile.Hash,
		b.Profile.TargetSystem, b.Profile.VoucherWord, b.Profile.Zone.String(), b.Profile.Book.Code(), int16(b.Profile.Book.MinorUnits()), b.From, b.Until,
		len(b.Vouchers), b.ContentHash, kind, id, epoch, at); err != nil {
		return err
	}
	for _, r := range b.Rates {
		from := r.Value.From()
		if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.gl_export_rate (tenant_id, company_id, batch_id, currency, minor_units, fx_rate_id,
			fx_rate_revision, fx_rate_hash, rate) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::text::numeric)`, t, c, b.ID, from.Code(),
			int16(from.MinorUnits()), r.ID, r.Revision, r.Hash, r.Value.Rate().String()); err != nil {
			return err
		}
	}
	vouchers := make([]voucherRow, len(b.Vouchers))
	var lines []lineRow
	for i, v := range b.Vouchers {
		vouchers[i] = voucherRow{v.ID, v.Seq, v.Key.Source, v.Key.ID, v.Key.Seq, v.Key.Event, v.Number, v.Date, v.BusinessDate, v.Summary, v.Reverses,
			len(v.Lines)}
		for _, l := range v.Lines {
			missing := l.Missing
			if missing == nil {
				missing = []string{}
			}
			lines = append(lines, lineRow{v.ID, l.Seq, l.Side, l.Role, l.Account, l.Amount.Currency().Code(), l.Amount.Currency().MinorUnits(),
				l.Amount.MinorString(), l.Book.MinorString(), l.Customer, l.Supplier, l.Order, missing})
		}
	}
	rows, err := json.Marshal(vouchers)
	if err != nil {
		return err
	}
	if _, err = exec.Exec(ctx, `INSERT INTO brant_stl.gl_voucher (tenant_id, company_id, batch_id, standing, voucher_id, seq, source, source_id,
		source_seq, event, source_number, voucher_date, business_date, summary, reverses, line_count)
		SELECT $1, $2, $3, true, x.* FROM jsonb_to_recordset($4::text::jsonb) AS x(voucher_id text, seq integer, source text, source_id text,
			source_seq integer, event text, source_number text, voucher_date date, business_date date, summary text, reverses text, line_count integer)
		ORDER BY x.seq`, t, c, b.ID, string(rows)); err != nil {
		return err
	}
	if rows, err = json.Marshal(lines); err != nil {
		return err
	}
	_, err = exec.Exec(ctx, `INSERT INTO brant_stl.gl_voucher_line (tenant_id, company_id, voucher_id, seq, side, role, account_code, currency,
		minor_units, amount_minor, book_minor, customer_id, supplier_id, order_id, missing)
		SELECT $1, $2, x.* FROM jsonb_to_recordset($3::text::jsonb) AS x(voucher_id text, seq integer, side text, role text, account_code text,
			currency text, minor_units smallint, amount_minor numeric, book_minor numeric, customer_id text, supplier_id text, order_id text,
			missing text[])`, t, c, string(rows))
	return err
}

const glExportColumns = `b.batch_id, b.status, b.version, b.posting_profile_id, b.posting_profile_revision, b.posting_profile_hash, b.target_system,
	b.voucher_word, b.time_zone, b.book_currency, b.book_minor_units, b.period_from, b.period_until, b.content_sha256, b.prepared_by_kind,
	b.prepared_by_id, b.prepare_epoch, b.prepared_at, b.discarded_by_kind, b.discarded_by_id, b.discard_epoch, b.discarded_at, b.discard_reason,
	b.released_by_kind, b.released_by_id, b.release_epoch, b.released_at, b.posted_by_kind, b.posted_by_id, b.post_epoch, b.posted_at`

// scanGLExport reads a batch without its rates and vouchers, and the columns after glExportColumns into more.
func scanGLExport(row pgx.Row, more ...any) (*glexport.Batch, error) {
	var b glexport.Batch
	var zone, code, kind, id string
	var units int16
	var epoch int64
	var at time.Time
	type opt struct {
		kind, id *string
		epoch    *int64
		at       *time.Time
		reason   *string
	}
	var discarded, released, posted opt
	if err := row.Scan(append([]any{&b.ID, &b.Status, &b.Version, &b.Profile.ID, &b.Profile.Revision, &b.Profile.Hash, &b.Profile.TargetSystem,
		&b.Profile.VoucherWord, &zone, &code, &units, &b.From, &b.Until, &b.ContentHash, &kind, &id, &epoch, &at, &discarded.kind, &discarded.id,
		&discarded.epoch, &discarded.at, &discarded.reason, &released.kind, &released.id, &released.epoch, &released.at, &posted.kind, &posted.id,
		&posted.epoch, &posted.at}, more...)...); err != nil {
		return nil, err
	}
	var err error
	if b.Profile.Zone, err = time.LoadLocation(zone); err != nil {
		return nil, err
	}
	if b.Profile.Book, err = currency(code, units); err != nil {
		return nil, err
	}
	b.From, b.Until, b.Prepared = kernel.Instant(b.From), kernel.Instant(b.Until), frAct(kind, id, epoch, at, "")
	for _, x := range []struct {
		from opt
		to   **fr.Act
	}{{discarded, &b.Discarded}, {released, &b.Released}, {posted, &b.Posted}} {
		if a := optAct(x.from.kind, x.from.id, x.from.epoch, x.from.at, x.from.reason); a != nil {
			*x.to = &fr.Act{By: a.By, Epoch: a.Epoch, At: a.At, Reason: a.Reason}
		}
	}
	return &b, nil
}

// LoadGLExport returns batch id with its rates, vouchers and lines, or nil; forUpdate locks its row.
func LoadGLExport(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, forUpdate bool) (*glexport.Batch, error) {
	t, c := ts(sc)
	lock := ""
	if forUpdate {
		lock = " FOR UPDATE"
	}
	b, err := scanGLExport(exec.QueryRow(ctx, `SELECT `+glExportColumns+` FROM brant_stl.gl_export_batch b WHERE b.tenant_id = $1 AND b.company_id = $2
		AND b.batch_id = $3`+lock, t, c, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := exec.Query(ctx, `SELECT currency, minor_units, fx_rate_id, fx_rate_revision, fx_rate_hash, rate::text FROM brant_stl.gl_export_rate
		WHERE tenant_id = $1 AND company_id = $2 AND batch_id = $3 ORDER BY currency`, t, c, id)
	if err != nil {
		return nil, err
	}
	if b.Rates, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (glexport.Rate, error) {
		var r glexport.Rate
		var code, rate string
		var units int16
		if err := row.Scan(&code, &units, &r.ID, &r.Revision, &r.Hash, &rate); err != nil {
			return r, err
		}
		from, err := currency(code, units)
		if err == nil {
			r.Value, err = kernel.ParseExchangeRate(from, b.Profile.Book, rate)
		}
		return r, err
	}); err != nil {
		return nil, err
	}
	b.Vouchers, err = loadVouchers(ctx, exec, sc, b.Profile.Book, `v.batch_id = $3`, id)
	return b, err
}

// loadVouchers returns the vouchers where holds of, by batch and sequence, with their lines, the ledger's own numbers and
// those of the vouchers they reverse.
func loadVouchers(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, book kernel.Currency, where string, arg any) ([]glexport.Voucher, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT v.voucher_id, v.seq, v.source, v.source_id, v.source_seq, v.event, coalesce(v.source_number, ''),
		v.voucher_date::text, v.business_date::text, v.summary, coalesce(v.reverses, ''), n.external_number, n.posted_on::text, n.recorded_by_kind,
		n.recorded_by_id, n.record_epoch, n.recorded_at, o.external_number, o.posted_on::text, o.recorded_by_kind, o.recorded_by_id, o.record_epoch,
		o.recorded_at
		FROM brant_stl.gl_voucher v
		LEFT JOIN brant_stl.gl_voucher_number n ON n.tenant_id = v.tenant_id AND n.company_id = v.company_id AND n.voucher_id = v.voucher_id
		LEFT JOIN brant_stl.gl_voucher_number o ON o.tenant_id = v.tenant_id AND o.company_id = v.company_id AND o.voucher_id = v.reverses
		WHERE v.tenant_id = $1 AND v.company_id = $2 AND `+where+` ORDER BY v.batch_id, v.seq`, t, c, arg)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	vouchers, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (glexport.Voucher, error) {
		var v glexport.Voucher
		var own, original postedRow
		err := row.Scan(&v.ID, &v.Seq, &v.Key.Source, &v.Key.ID, &v.Key.Seq, &v.Key.Event, &v.Number, &v.Date, &v.BusinessDate, &v.Summary, &v.Reverses,
			&own.number, &own.on, &own.kind, &own.id, &own.epoch, &own.at, &original.number, &original.on, &original.kind, &original.id, &original.epoch,
			&original.at)
		v.Posted, v.ReversesPosted = own.posted(), original.posted()
		at[v.ID] = len(at)
		return v, err
	})
	if err != nil {
		return nil, err
	}
	rows, err = exec.Query(ctx, `SELECT l.voucher_id, l.seq, l.side, l.role, l.account_code, l.currency, l.minor_units, l.amount_minor::text,
		l.book_minor::text, coalesce(l.customer_id, ''), coalesce(l.supplier_id, ''), coalesce(l.order_id, ''), l.missing
		FROM brant_stl.gl_voucher v
		JOIN brant_stl.gl_voucher_line l ON l.tenant_id = v.tenant_id AND l.company_id = v.company_id AND l.voucher_id = v.voucher_id
		WHERE v.tenant_id = $1 AND v.company_id = $2 AND `+where+` ORDER BY v.batch_id, v.seq, l.seq`, t, c, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l glexport.Line
		var id, code, amount, booked string
		var units int16
		if err = rows.Scan(&id, &l.Seq, &l.Side, &l.Role, &l.Account, &code, &units, &amount, &booked, &l.Customer, &l.Supplier, &l.Order,
			&l.Missing); err != nil {
			return nil, err
		}
		if err = amounts(code, units, []string{amount}, &l.Amount); err != nil {
			return nil, err
		}
		if l.Book, err = money(book, booked); err != nil {
			return nil, err
		}
		if len(l.Missing) == 0 {
			l.Missing = nil
		}
		vouchers[at[id]].Lines = append(vouchers[at[id]].Lines, l)
	}
	return vouchers, rows.Err()
}

// postedRow is a row of gl_voucher_number that may not be there.
type postedRow struct {
	number, on, kind, id *string
	epoch                *int64
	at                   *time.Time
}

func (p postedRow) posted() *glexport.Posted {
	if p.number == nil {
		return nil
	}
	return &glexport.Posted{Number: *p.number, On: *p.on, By: frAct(*p.kind, *p.id, *p.epoch, *p.at, "")}
}

// ExportedVouchers returns the vouchers that standing batches of posting profile profileID hold for the recorded events
// of keys, and locks those batches FOR SHARE: none is discarded before a voucher that reverses one of theirs commits.
func ExportedVouchers(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, profileID string, book kernel.Currency, keys []glexport.Key) (map[glexport.Key]glexport.Voucher, error) {
	t, c := ts(sc)
	sources, ids, seqs := make([]string, len(keys)), make([]string, len(keys)), make([]int32, len(keys))
	for i, k := range keys {
		sources[i], ids[i], seqs[i] = k.Source, k.ID, int32(k.Seq)
	}
	rows, err := exec.Query(ctx, `SELECT v.voucher_id FROM brant_stl.gl_voucher v
		JOIN unnest($3::text[], $4::text[], $5::integer[]) AS k(source, id, seq) ON v.source = k.source AND v.source_id = k.id AND v.source_seq = k.seq
		JOIN brant_stl.gl_export_batch b ON b.tenant_id = v.tenant_id AND b.company_id = v.company_id AND b.batch_id = v.batch_id
		WHERE v.tenant_id = $1 AND v.company_id = $2 AND v.event = 'recorded' AND v.standing AND b.status <> 'discarded' AND b.posting_profile_id = $6
		ORDER BY b.batch_id FOR SHARE OF b`, t, c, sources, ids, seqs, profileID)
	if err != nil {
		return nil, err
	}
	exported, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(exported) == 0 {
		return nil, err
	}
	vouchers, err := loadVouchers(ctx, exec, sc, book, `v.voucher_id = ANY($3)`, exported)
	if err != nil {
		return nil, err
	}
	out := make(map[glexport.Key]glexport.Voucher, len(vouchers))
	for _, v := range vouchers {
		out[v.Key] = v
	}
	return out, nil
}

// OpenOriginalOf returns a voucher the batch reverses whose own batch is prepared and not released, "" when there is none.
func OpenOriginalOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, batchID string) (string, error) {
	return firstOf(ctx, exec, sc, `SELECT o.voucher_id FROM brant_stl.gl_voucher v
		JOIN brant_stl.gl_voucher o ON o.tenant_id = v.tenant_id AND o.company_id = v.company_id AND o.voucher_id = v.reverses
		JOIN brant_stl.gl_export_batch b ON b.tenant_id = o.tenant_id AND b.company_id = o.company_id AND b.batch_id = o.batch_id
		WHERE v.tenant_id = $1 AND v.company_id = $2 AND v.batch_id = $3 AND o.batch_id <> v.batch_id AND b.status = 'prepared'
		ORDER BY o.voucher_id LIMIT 1`, batchID)
}

// ReverseVoucherOf returns a standing voucher of another batch that reverses one of the batch's, "" when there is none.
func ReverseVoucherOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, batchID string) (string, error) {
	return firstOf(ctx, exec, sc, `SELECT r.voucher_id FROM brant_stl.gl_voucher v
		JOIN brant_stl.gl_voucher r ON r.tenant_id = v.tenant_id AND r.company_id = v.company_id AND r.reverses = v.voucher_id
		WHERE v.tenant_id = $1 AND v.company_id = $2 AND v.batch_id = $3 AND r.batch_id <> v.batch_id AND r.standing
		ORDER BY r.voucher_id LIMIT 1`, batchID)
}

func firstOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, sql, batchID string) (string, error) {
	t, c := ts(sc)
	var id string
	err := exec.QueryRow(ctx, sql, t, c, batchID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// SaveGLExport writes the state a command moved the batch to from version from.
func SaveGLExport(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, b *glexport.Batch, from int64) error {
	t, c := ts(sc)
	args := []any{t, c, b.ID, from, b.Status, b.Version}
	for _, a := range []*fr.Act{b.Discarded, b.Released, b.Posted} {
		var kind, id *string
		var epoch *int64
		var at *time.Time
		if a != nil {
			k, i, e, instant := fact(*a)
			kind, id, epoch, at = &k, &i, &e, &instant
		}
		args = append(args, kind, id, epoch, at)
	}
	var reason *string
	if b.Discarded != nil {
		reason = &b.Discarded.Reason
	}
	tag, err := exec.Exec(ctx, `UPDATE brant_stl.gl_export_batch SET status = $5, version = $6, discarded_by_kind = $7, discarded_by_id = $8,
		discard_epoch = $9, discarded_at = $10, released_by_kind = $11, released_by_id = $12, release_epoch = $13, released_at = $14, posted_by_kind = $15,
		posted_by_id = $16, post_epoch = $17, posted_at = $18, discard_reason = $19
		WHERE tenant_id = $1 AND company_id = $2 AND batch_id = $3 AND version = $4`, append(args, reason)...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	if b.Status == glexport.StatusDiscarded {
		_, err = exec.Exec(ctx, `UPDATE brant_stl.gl_voucher SET standing = false WHERE tenant_id = $1 AND company_id = $2 AND batch_id = $3`, t, c, b.ID)
	}
	return err
}

// InsertGLFiles writes the files of a batch that was just released.
func InsertGLFiles(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, batchID string, files []glexport.File) error {
	t, c := ts(sc)
	for _, f := range files {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.gl_export_file (tenant_id, company_id, batch_id, format, file_name, media_type, content, sha256)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, t, c, batchID, f.Format, f.Name, f.MediaType, f.Content, f.SHA256); err != nil {
			return err
		}
	}
	return nil
}

// InsertGLNumbers writes the ledger's numbers of vouchers that had none.
func InsertGLNumbers(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, vouchers []glexport.Voucher, by fr.Act) error {
	t, c := ts(sc)
	ids, numbers, days := make([]string, len(vouchers)), make([]string, len(vouchers)), make([]string, len(vouchers))
	for i, v := range vouchers {
		ids[i], numbers[i], days[i] = v.ID, v.Posted.Number, v.Posted.On
	}
	kind, id, epoch, at := fact(by)
	_, err := exec.Exec(ctx, `INSERT INTO brant_stl.gl_voucher_number (tenant_id, company_id, voucher_id, external_number, posted_on, recorded_by_kind,
		recorded_by_id, record_epoch, recorded_at) SELECT $1, $2, x.id, x.number, x.day::date, $6, $7, $8, $9
		FROM unnest($3::text[], $4::text[], $5::text[]) AS x(id, number, day)`, t, c, ids, numbers, days, kind, id, epoch, at)
	return err
}

// GLFile returns the batch's file of format, or nil.
func GLFile(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, batchID, format string) (*glexport.File, error) {
	t, c := ts(sc)
	f := glexport.File{Format: format}
	err := exec.QueryRow(ctx, `SELECT file_name, media_type, content, sha256 FROM brant_stl.gl_export_file WHERE tenant_id = $1 AND company_id = $2
		AND batch_id = $3 AND format = $4`, t, c, batchID, format).Scan(&f.Name, &f.MediaType, &f.Content, &f.SHA256)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &f, err
}

// GLFileRow is a file of a batch without its bytes.
type GLFileRow struct {
	Format, Name, SHA256 string
	Size                 int
}

// ListGLFiles returns the batch's files, by format.
func ListGLFiles(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, batchID string) ([]GLFileRow, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT format, file_name, sha256, octet_length(content) FROM brant_stl.gl_export_file WHERE tenant_id = $1
		AND company_id = $2 AND batch_id = $3 ORDER BY format`, t, c, batchID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (GLFileRow, error) {
		var f GLFileRow
		err := row.Scan(&f.Format, &f.Name, &f.SHA256, &f.Size)
		return f, err
	})
}

// GLExportFilter narrows gl_export.list.
type GLExportFilter struct {
	Status, Search string
	From, Until    *time.Time
}

// GLExportListRow is a batch in a list: without its rates and vouchers, with how many it has and how many the ledger's
// number.
type GLExportListRow struct {
	glexport.Batch
	VoucherCount, NumberedCount int
}

// ListGLExports returns the batches of the company, the last prepared first.
func ListGLExports(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, f GLExportFilter, s listquery.Sight) ([]GLExportListRow, error) {
	var w listquery.Where
	w.Scope("b", sc)
	equals(&w, [2]string{"b.status", f.Status})
	if f.From != nil {
		w.Add("b.period_until > " + w.Arg(*f.From))
	}
	if f.Until != nil {
		w.Add("b.period_from < " + w.Arg(*f.Until))
	}
	if f.Search != "" {
		var in listquery.Where
		in.Args = w.Args
		in.Contains(f.Search, "b.batch_id", "v.source_id", "v.source_number", "n.external_number")
		w.Args = in.Args
		w.Add(`EXISTS (SELECT 1 FROM brant_stl.gl_voucher v
			LEFT JOIN brant_stl.gl_voucher_number n ON n.tenant_id = v.tenant_id AND n.company_id = v.company_id AND n.voucher_id = v.voucher_id
			WHERE v.tenant_id = b.tenant_id AND v.company_id = b.company_id AND v.batch_id = b.batch_id AND ` + in.SQL() + `)`)
	}
	w.After(s, "b.prepared_at", "b.batch_id")
	rows, err := exec.Query(ctx, `SELECT `+glExportColumns+`, b.voucher_count, (SELECT count(*) FROM brant_stl.gl_voucher v
			JOIN brant_stl.gl_voucher_number n ON n.tenant_id = v.tenant_id AND n.company_id = v.company_id AND n.voucher_id = v.voucher_id
			WHERE v.tenant_id = b.tenant_id AND v.company_id = b.company_id AND v.batch_id = b.batch_id)
		FROM brant_stl.gl_export_batch b WHERE `+w.SQL()+` ORDER BY b.prepared_at DESC, b.batch_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (GLExportListRow, error) {
		var r GLExportListRow
		b, err := scanGLExport(row, &r.VoucherCount, &r.NumberedCount)
		if err == nil {
			r.Batch = *b
		}
		return r, err
	})
}
