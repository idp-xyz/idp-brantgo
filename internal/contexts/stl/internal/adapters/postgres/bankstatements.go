package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	bs "go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/bankstatement"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Bank statements, their lines and what recorded them (migrations/stl/000023_stl_bank_statements.sql).

// BankStatement is a statement without its lines, with how many of them are open and the statement of the account before it.
type BankStatement struct {
	bs.Statement
	Open      int
	Before    *bs.Before
	UpdatedAt time.Time
}

// ordered is the order of the statements of an account: by the days they cover, then by number.
func ordered(alias, direction string) string {
	return strings.ReplaceAll(strings.Join([]string{"x.last_day", "x.first_day", "char_length(coalesce(x.number, ''))", "coalesce(x.number, '')",
		"x.statement_id"}, direction+", ")+direction, "x.", alias+".")
}

const bankStatementColumns = `s.statement_id, s.status, s.version, s.bank_account_id, s.bank_account_revision, s.currency, s.minor_units, s.time_zone,
	s.file_id, s.file_sha256, s.format, coalesce(s.layout_id, ''), coalesce(s.layout_revision, 0), s.account_stated, coalesce(s.number, ''),
	s.first_day, s.last_day, s.opening_minor::text, s.closing_minor::text, s.line_count, s.imported_by_kind, s.imported_by_id, s.import_epoch,
	s.imported_at, s.discarded_by_kind, s.discarded_by_id, s.discard_epoch, s.discarded_at, s.discard_reason, s.updated_at,
	(SELECT count(*) FROM brant_stl.bank_statement_line l WHERE l.tenant_id = s.tenant_id AND l.company_id = s.company_id
		AND l.statement_id = s.statement_id AND l.state = 'open'), p.statement_id, p.closing_minor::text`

// bankStatementFrom joins the statement before, p, to a standing statement, s.
var bankStatementFrom = `brant_stl.bank_statement s LEFT JOIN LATERAL (SELECT b.statement_id, b.closing_minor FROM brant_stl.bank_statement b
	WHERE b.tenant_id = s.tenant_id AND b.company_id = s.company_id AND b.bank_account_id = s.bank_account_id AND b.currency = s.currency
		AND b.status = 'imported' AND s.status = 'imported' AND (` + ordered("b", "") + `) < (` + ordered("s", "") + `)
	ORDER BY ` + ordered("b", " DESC") + ` LIMIT 1) p ON true`

func scanBankStatement(row pgx.CollectableRow) (BankStatement, error) {
	var x BankStatement
	var code, zone, kind, by string
	var units int16
	var opening, closing, discardKind, discardBy, reason, before, beforeClosing *string
	var epoch int64
	var discardEpoch *int64
	var imported time.Time
	var discarded *time.Time
	if err := row.Scan(&x.ID, &x.Status, &x.Version, &x.AccountID, &x.AccountRevision, &code, &units, &zone, &x.FileID, &x.FileSHA256, &x.Format,
		&x.LayoutID, &x.LayoutRevision, &x.AccountStated, &x.Number, &x.From, &x.Until, &opening, &closing, &x.LineCount, &kind, &by, &epoch,
		&imported, &discardKind, &discardBy, &discardEpoch, &discarded, &reason, listquery.At(&x.UpdatedAt), &x.Open, &before, &beforeClosing); err != nil {
		return x, err
	}
	x.Imported = frAct(kind, by, epoch, imported, "")
	if discardKind != nil {
		a := frAct(*discardKind, *discardBy, *discardEpoch, *discarded, *reason)
		x.Discarded = &a
	}
	var err error
	if x.Currency, err = currency(code, units); err != nil {
		return x, err
	}
	if x.Zone, err = time.LoadLocation(zone); err != nil {
		return x, err
	}
	if x.Opening, err = optMoney(x.Currency, opening); err != nil {
		return x, err
	}
	if x.Closing, err = optMoney(x.Currency, closing); err != nil || before == nil {
		return x, err
	}
	x.Before = &bs.Before{StatementID: *before}
	x.Before.Closing, err = optMoney(x.Currency, beforeClosing)
	return x, err
}

func optMoney(c kernel.Currency, minor *string) (*kernel.Money, error) {
	if minor == nil {
		return nil, nil
	}
	m, err := money(c, *minor)
	return &m, err
}

// LoadBankStatement returns statement id without its lines, or nil. With forUpdate its row is locked first, so that its
// lines are what the transactions before this one left.
func LoadBankStatement(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, forUpdate bool) (*BankStatement, error) {
	if forUpdate {
		t, c := ts(sc)
		if _, err := exec.Exec(ctx, `SELECT 1 FROM brant_stl.bank_statement WHERE tenant_id = $1 AND company_id = $2 AND statement_id = $3 FOR UPDATE`,
			t, c, id); err != nil {
			return nil, err
		}
	}
	var w listquery.Where
	w.Scope("s", sc)
	w.Is("s.statement_id", id)
	rows, err := exec.Query(ctx, `SELECT `+bankStatementColumns+` FROM `+bankStatementFrom+` WHERE `+w.SQL(), w.Args...)
	if err != nil {
		return nil, err
	}
	return one(pgx.CollectRows(rows, scanBankStatement))
}

// ListBankStatements returns the page of q.
func ListBankStatements(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.BankStatementListQuery, s listquery.Sight) ([]BankStatement, error) {
	var w listquery.Where
	w.Scope("s", sc)
	w.Is("s.bank_account_id", q.BankAccountID)
	if q.State == api.BankStatementDiscarded {
		w.Add("s.status = 'discarded'")
	} else if q.State != "" {
		not := map[string]string{api.BankStatementOpen: "", api.BankStatementDone: "NOT "}[q.State]
		w.Add(`s.status = 'imported' AND ` + not + `EXISTS (SELECT 1 FROM brant_stl.bank_statement_line l WHERE l.tenant_id = s.tenant_id
			AND l.company_id = s.company_id AND l.statement_id = s.statement_id AND l.state = 'open')`)
	}
	if q.Gap == api.BankGapFound {
		w.Add("s.opening_minor <> p.closing_minor")
	}
	if q.From != "" {
		w.Add("s.last_day >= " + w.Arg(q.From) + "::date")
	}
	if q.Until != "" {
		w.Add("s.first_day <= " + w.Arg(q.Until) + "::date")
	}
	w.Contains(q.Search, "s.statement_id", "s.number")
	return listquery.Rows(ctx, exec, &w, s, bankStatementColumns, bankStatementFrom, "s.updated_at", "s.statement_id", scanBankStatement)
}

// SameBankStatement returns the statement that stands with the file of s, or with its number and period, "" for none.
func SameBankStatement(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, s *bs.Statement) (string, error) {
	t, c := ts(sc)
	var id string
	err := exec.QueryRow(ctx, `SELECT coalesce(min(statement_id), '') FROM brant_stl.bank_statement WHERE tenant_id = $1 AND company_id = $2
		AND bank_account_id = $3 AND status = 'imported' AND (file_sha256 = $4 AND coalesce(number, '') = $5
			OR number = $5 AND first_day = $6 AND last_day = $7)`, t, c, s.AccountID, s.FileSHA256, s.Number, s.From, s.Until).Scan(&id)
	return id, err
}

// StandingBankLines returns the lines of s, which is not imported yet, that stand in statements of its account.
func StandingBankLines(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, s *bs.Statement) ([]bs.Standing, error) {
	t, c := ts(sc)
	keys := make([]string, len(s.Lines))
	for i := range s.Lines {
		keys[i] = s.Lines[i].Key
	}
	rows, err := exec.Query(ctx, `SELECT k.no, l.statement_id FROM unnest($4::text[]) WITH ORDINALITY AS k(line_key, no)
		JOIN brant_stl.bank_statement_line l ON l.tenant_id = $1 AND l.company_id = $2 AND l.bank_account_id = $3 AND l.line_key = k.line_key
			AND l.state <> 'discarded' ORDER BY k.no`, t, c, s.AccountID, keys)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (bs.Standing, error) {
		var x bs.Standing
		err := row.Scan(&x.No, &x.StatementID)
		return x, err
	})
}

func optMinor(m *kernel.Money) *string {
	if m == nil {
		return nil
	}
	s := m.MinorString()
	return &s
}

// InsertBankStatement writes an imported statement with its lines.
func InsertBankStatement(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, s *bs.Statement) error {
	t, c := ts(sc)
	kind, by, epoch, at := fact(s.Imported)
	if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.bank_statement (tenant_id, company_id, statement_id, status, version, bank_account_id,
		bank_account_revision, currency, minor_units, time_zone, file_id, file_sha256, format, layout_id, layout_revision, account_stated, number,
		first_day, last_day, opening_minor, closing_minor, line_count, imported_by_kind, imported_by_id, import_epoch, imported_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20::text::numeric, $21::text::numeric, $22,
		$23, $24, $25, $26, $26)`, t, c, s.ID, s.Status, s.Version, s.AccountID, s.AccountRevision, s.Currency.Code(), int16(s.Currency.MinorUnits()),
		s.Zone.String(), s.FileID, s.FileSHA256, s.Format, nullable(s.LayoutID), optInt64(s.LayoutRevision), s.AccountStated, nullable(s.Number),
		s.From, s.Until, optMinor(s.Opening), optMinor(s.Closing), s.LineCount, kind, by, epoch, at); err != nil {
		return err
	}
	n := len(s.Lines)
	booked, valued := make([]time.Time, n), make([]time.Time, n)
	direction, amount, key := make([]string, n), make([]string, n), make([]string, n)
	balance, bank, owner, record, name, end, details := make([]*string, n), make([]*string, n), make([]*string, n), make([]*string, n),
		make([]*string, n), make([]*string, n), make([]*string, n)
	for i := range s.Lines {
		l := &s.Lines[i]
		booked[i], valued[i], direction[i], amount[i], key[i] = l.Booked, l.Value, l.Direction, l.Amount.MinorString(), l.Key
		balance[i], bank[i], owner[i], record[i] = optMinor(l.Balance), nullable(l.BankReference), nullable(l.OwnerReference), nullable(l.RecordReference())
		name[i], end[i], details[i] = nullable(l.CounterpartyName), nullable(l.CounterpartyEnd), nullable(l.Text)
	}
	_, err := exec.Exec(ctx, `INSERT INTO brant_stl.bank_statement_line (tenant_id, company_id, statement_id, line_no, line_id, bank_account_id,
		booking_date, value_date, direction, amount_minor, balance_minor, bank_reference, owner_reference, record_reference, counterparty,
		counterparty_end, details, line_key, state, version, updated_at)
		SELECT $1, $2, $3, x.no, $3::text || ':' || to_char(x.no, 'FM0000'), $4, x.booked, x.valued, x.direction, x.amount::numeric, x.balance::numeric,
			x.bank, x.owner, x.record, x.name, x.ending, x.details, x.line_key, 'open', 1, $5
		FROM unnest($6::date[], $7::date[], $8::text[], $9::text[], $10::text[], $11::text[], $12::text[], $13::text[], $14::text[], $15::text[],
			$16::text[], $17::text[]) WITH ORDINALITY
			AS x(booked, valued, direction, amount, balance, bank, owner, record, name, ending, details, line_key, no)`,
		t, c, s.ID, s.AccountID, at, booked, valued, direction, amount, balance, bank, owner, record, name, end, details, key)
	return err
}

// DiscardBankStatement writes the discarding of s and of its lines.
func DiscardBankStatement(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, s *bs.Statement) error {
	t, c := ts(sc)
	kind, by, epoch, at := fact(*s.Discarded)
	tag, err := exec.Exec(ctx, `UPDATE brant_stl.bank_statement SET status = $4, version = $5, discarded_by_kind = $6, discarded_by_id = $7,
		discard_epoch = $8, discarded_at = $9, discard_reason = $10, updated_at = greatest(updated_at, $9)
		WHERE tenant_id = $1 AND company_id = $2 AND statement_id = $3 AND version = $5 - 1`, t, c, s.ID, s.Status, s.Version, kind, by, epoch, at,
		s.Discarded.Reason)
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrConflict
	}
	if err != nil {
		return err
	}
	_, err = exec.Exec(ctx, `UPDATE brant_stl.bank_statement_line SET state = 'discarded', updated_at = greatest(updated_at, $4)
		WHERE tenant_id = $1 AND company_id = $2 AND statement_id = $3`, t, c, s.ID, at)
	return err
}

// BankLine is a line of a statement with what a reader has to know of that and the decisions on it, the last one standing.
type BankLine struct {
	bs.Line
	ID        string
	Statement *bs.Statement // its ID, account, currency and time zone
	Decisions []bs.Decision
	UpdatedAt time.Time
}

const bankLineColumns = `l.line_id, l.line_no, l.booking_date, l.value_date, l.direction, l.amount_minor::text, l.balance_minor::text,
	coalesce(l.bank_reference, ''), coalesce(l.owner_reference, ''), coalesce(l.counterparty, ''), coalesce(l.counterparty_end, ''),
	coalesce(l.details, ''), l.line_key, l.state, l.version, l.updated_at, s.statement_id, s.bank_account_id, s.currency, s.minor_units, s.time_zone`

const bankLineFrom = `brant_stl.bank_statement_line l JOIN brant_stl.bank_statement s
	ON (s.tenant_id, s.company_id, s.statement_id) = (l.tenant_id, l.company_id, l.statement_id)`

func scanBankLine(row pgx.CollectableRow) (BankLine, error) {
	x := BankLine{Statement: &bs.Statement{}}
	var amount, code, zone string
	var balance *string
	var units int16
	if err := row.Scan(&x.ID, &x.No, &x.Booked, &x.Value, &x.Direction, &amount, &balance, &x.BankReference, &x.OwnerReference, &x.CounterpartyName,
		&x.CounterpartyEnd, &x.Text, &x.Key, &x.State, &x.Version, listquery.At(&x.UpdatedAt), &x.Statement.ID, &x.Statement.AccountID, &code, &units,
		&zone); err != nil {
		return x, err
	}
	var err error
	if x.Statement.Currency, err = currency(code, units); err != nil {
		return x, err
	}
	if x.Statement.Zone, err = time.LoadLocation(zone); err != nil {
		return x, err
	}
	if x.Amount, err = money(x.Statement.Currency, amount); err != nil {
		return x, err
	}
	x.Balance, err = optMoney(x.Statement.Currency, balance)
	return x, err
}

// LoadBankLine returns line no of statement id without its decisions, or nil.
func LoadBankLine(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string, no int) (*BankLine, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT `+bankLineColumns+` FROM `+bankLineFrom+` WHERE l.tenant_id = $1 AND l.company_id = $2
		AND l.statement_id = $3 AND l.line_no = $4`, t, c, id, no)
	if err != nil {
		return nil, err
	}
	return one(pgx.CollectRows(rows, scanBankLine))
}

// BankLines returns the lines of statement id in the order of the file, with their decisions.
func BankLines(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) ([]BankLine, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT `+bankLineColumns+` FROM `+bankLineFrom+` WHERE l.tenant_id = $1 AND l.company_id = $2
		AND l.statement_id = $3 ORDER BY l.line_no`, t, c, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanBankLine)
	if err != nil {
		return nil, err
	}
	return out, decisionsOf(ctx, exec, sc, out)
}

// ListBankLines returns the page of q, each line with its decisions.
func ListBankLines(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, q api.BankLineListQuery, s listquery.Sight) ([]BankLine, error) {
	var w listquery.Where
	w.Scope("l", sc)
	w.Is("l.bank_account_id", q.BankAccountID)
	w.Is("l.statement_id", q.StatementID)
	w.Is("l.state", q.State)
	w.Is("l.direction", q.Direction)
	if q.From != "" {
		w.Add("l.value_date >= " + w.Arg(q.From) + "::date")
	}
	if q.Until != "" {
		w.Add("l.value_date <= " + w.Arg(q.Until) + "::date")
	}
	w.Contains(q.Search, "l.statement_id", "l.bank_reference", "l.owner_reference", "l.counterparty", "l.details")
	out, err := listquery.Rows(ctx, exec, &w, s, bankLineColumns, bankLineFrom, "l.updated_at", "l.line_id", scanBankLine)
	if err != nil {
		return nil, err
	}
	return out, decisionsOf(ctx, exec, sc, out)
}

// OpenBankLines returns at most limit open lines of an account valued from the day from until the day until, the earliest
// first.
func OpenBankLines(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, account string, from, until time.Time, limit int) ([]BankLine, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT `+bankLineColumns+` FROM `+bankLineFrom+` WHERE l.tenant_id = $1 AND l.company_id = $2
		AND l.bank_account_id = $3 AND l.value_date BETWEEN $4 AND $5 AND l.state = 'open' ORDER BY l.value_date, l.line_id LIMIT $6`,
		t, c, account, from, until, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanBankLine)
}

// decisionsOf puts the decisions on the lines into them, in their order, with the fund records of a match.
func decisionsOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, lines []BankLine) error {
	t, c := ts(sc)
	at := make(map[string]*BankLine, len(lines))
	ids := make([]string, len(lines))
	for i := range lines {
		ids[i], at[lines[i].ID] = lines[i].ID, &lines[i]
	}
	rows, err := exec.Query(ctx, `SELECT l.line_id, d.version, d.kind, coalesce(d.category, ''), coalesce(d.note, ''), coalesce(d.fund_record_id, ''),
		d.decided_by_kind, d.decided_by_id, d.decide_epoch, d.decided_at, coalesce(m.records, '{}'), coalesce(m.sides, '{}'), coalesce(m.amounts, '{}')
		FROM brant_stl.bank_statement_line l JOIN brant_stl.bank_statement_decision d
			ON (d.tenant_id, d.company_id, d.statement_id, d.line_no) = (l.tenant_id, l.company_id, l.statement_id, l.line_no)
		LEFT JOIN LATERAL (SELECT array_agg(x.fund_record_id ORDER BY x.fund_record_id) AS records, array_agg(x.side ORDER BY x.fund_record_id) AS sides,
				array_agg(x.amount_minor::text ORDER BY x.fund_record_id) AS amounts FROM brant_stl.bank_statement_match x
			WHERE (x.tenant_id, x.company_id, x.statement_id, x.line_no, x.version)
				= (d.tenant_id, d.company_id, d.statement_id, d.line_no, d.version)) m ON true
		WHERE l.tenant_id = $1 AND l.company_id = $2 AND l.line_id = ANY($3) ORDER BY l.line_id, d.version`, t, c, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d bs.Decision
		var line, note, kind, by string
		var epoch int64
		var decided time.Time
		var records, sides, amounts []string
		if err = rows.Scan(&line, &d.Version, &d.Kind, &d.Category, &note, &d.FundRecordID, &kind, &by, &epoch, &decided, &records, &sides,
			&amounts); err != nil {
			return err
		}
		d.By = frAct(kind, by, epoch, decided, note)
		l := at[line]
		for i := range records {
			m := bs.Movement{FundRecordID: records[i], Side: sides[i], AccountID: l.Statement.AccountID, Direction: l.Direction}
			if m.Amount, err = money(l.Statement.Currency, amounts[i]); err != nil {
				return err
			}
			d.Records = append(d.Records, m)
		}
		l.Decisions = append(l.Decisions, d)
	}
	return rows.Err()
}

// SaveBankDecision writes decision d, which brought line l to its version, and what it does to the fund records matched
// with it.
func SaveBankDecision(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, statementID string, l *bs.Line, d bs.Decision) error {
	t, c := ts(sc)
	kind, by, epoch, at := fact(d.By)
	if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.bank_statement_decision (tenant_id, company_id, statement_id, line_no, version, kind, category,
		note, fund_record_id, decided_by_kind, decided_by_id, decide_epoch, decided_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		t, c, statementID, l.No, d.Version, d.Kind, nullable(d.Category), nullable(d.By.Reason), nullable(d.FundRecordID), kind, by, epoch, at); err != nil {
		return err
	}
	for _, m := range d.Records {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_stl.bank_statement_match (tenant_id, company_id, statement_id, line_no, version, fund_record_id,
			side, amount_minor) VALUES ($1, $2, $3, $4, $5, $6, $7, $8::text::numeric)`, t, c, statementID, l.No, d.Version, m.FundRecordID, m.Side,
			m.Amount.MinorString()); err != nil {
			return err
		}
	}
	if l.State == bs.LineOpen {
		if _, err := exec.Exec(ctx, `UPDATE brant_stl.bank_statement_match SET released_version = $5 WHERE tenant_id = $1 AND company_id = $2
			AND statement_id = $3 AND line_no = $4 AND released_version IS NULL`, t, c, statementID, l.No, d.Version); err != nil {
			return err
		}
	}
	tag, err := exec.Exec(ctx, `UPDATE brant_stl.bank_statement_line SET state = $5, version = $6, updated_at = greatest(updated_at, $7)
		WHERE tenant_id = $1 AND company_id = $2 AND statement_id = $3 AND line_no = $4 AND version = $6 - 1`, t, c, statementID, l.No, l.State, l.Version, at)
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrConflict
	}
	if err != nil {
		return err
	}
	_, err = exec.Exec(ctx, `UPDATE brant_stl.bank_statement SET updated_at = greatest(updated_at, $4) WHERE tenant_id = $1 AND company_id = $2
		AND statement_id = $3`, t, c, statementID, at)
	return err
}

// FundLine is a line of a bank statement a fund record is matched with now, by its side.
type FundLine struct {
	StatementID string
	No          int
	LineID      string
	FileID      string
	Side        string
}

// FundLines returns the lines fund record id is matched with now, in the order of their statements.
func FundLines(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) ([]FundLine, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT l.statement_id, l.line_no, l.line_id, s.file_id, m.side FROM `+bankLineFrom+`
		JOIN brant_stl.bank_statement_match m ON (m.tenant_id, m.company_id, m.statement_id, m.line_no) = (l.tenant_id, l.company_id, l.statement_id, l.line_no)
		WHERE m.tenant_id = $1 AND m.company_id = $2 AND m.fund_record_id = $3 AND m.released_version IS NULL ORDER BY l.line_id`, t, c, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (FundLine, error) {
		var x FundLine
		err := row.Scan(&x.StatementID, &x.No, &x.LineID, &x.FileID, &x.Side)
		return x, err
	})
}

// BankFileOf returns the file of statement id.
func BankFileOf(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, id string) (string, error) {
	t, c := ts(sc)
	var file string
	err := exec.QueryRow(ctx, `SELECT file_id FROM brant_stl.bank_statement WHERE tenant_id = $1 AND company_id = $2 AND statement_id = $3`, t, c, id).Scan(&file)
	return file, err
}

// BankMovement is what a standing fund record moved on a bank account and no line is matched with.
type BankMovement struct {
	bs.Movement
	Number         string
	Kind           string
	Valued         time.Time
	Reference      string
	CounterpartyID string
}

// bankMovements is what the standing fund records moved on bank accounts $3: each on its own, a conversion also on the
// account it sold from. free says that no line is matched with it.
const bankMovements = `(SELECT x.*, NOT EXISTS (SELECT 1 FROM brant_stl.bank_statement_match m WHERE m.tenant_id = $1 AND m.company_id = $2
		AND m.fund_record_id = x.fund_record_id AND m.side = x.side AND m.released_version IS NULL) AS free
	FROM (SELECT f.fund_record_id, 'account' AS side, f.bank_account_id, f.direction, f.currency, f.minor_units, f.received_minor AS amount_minor,
			f.number, f.kind, f.value_date, f.bank_reference, f.counterparty_id
		FROM brant_stl.fund_record f WHERE f.tenant_id = $1 AND f.company_id = $2 AND f.bank_account_id = ANY($3) AND f.status <> 'reversed'
		UNION ALL
		SELECT f.fund_record_id, 'sold', o.bank_account_id, 'out', f.sold_currency, f.sold_minor_units, f.sold_minor, f.number, f.kind, f.value_date,
			f.bank_reference, f.counterparty_id
		FROM brant_stl.fund_record f JOIN brant_stl.fund_record o
			ON (o.tenant_id, o.company_id, o.fund_record_id) = (f.tenant_id, f.company_id, f.source_fund_record_id)
		WHERE f.tenant_id = $1 AND f.company_id = $2 AND f.kind = 'fx_conversion' AND o.bank_account_id = ANY($3) AND f.status <> 'reversed') x) v`

// freeMovements returns the free movements that condition keeps, in the order of tail; args follow $3.
func freeMovements(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, accounts []string, condition string, args ...any) ([]BankMovement, error) {
	t, c := ts(sc)
	rows, err := exec.Query(ctx, `SELECT v.fund_record_id, v.side, v.bank_account_id, v.direction, v.currency, v.minor_units, v.amount_minor::text,
		coalesce(v.number, ''), v.kind, v.value_date, v.bank_reference, coalesce(v.counterparty_id, '')
		FROM `+bankMovements+` WHERE v.free AND `+condition, append([]any{t, c, accounts}, args...)...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BankMovement, error) {
		var x BankMovement
		var code, amount string
		var units int16
		if err := row.Scan(&x.FundRecordID, &x.Side, &x.AccountID, &x.Direction, &code, &units, &amount, &x.Number, &x.Kind, listquery.At(&x.Valued),
			&x.Reference, &x.CounterpartyID); err != nil {
			return x, err
		}
		cur, err := currency(code, units)
		if err != nil {
			return x, err
		}
		x.Amount, err = money(cur, amount)
		return x, err
	})
}

// MovementsLike returns what may have recorded open lines: the free movements on their accounts with one of their
// references, or with one of their amounts and valued from from until until.
func MovementsLike(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, accounts, references, minor []string, from, until time.Time) ([]BankMovement, error) {
	return freeMovements(ctx, exec, sc, accounts, `(v.bank_reference = ANY($4)
		OR v.amount_minor = ANY($5::text[]::numeric[]) AND v.value_date >= $6 AND v.value_date < $7) ORDER BY v.fund_record_id, v.side`,
		references, minor, from, until)
}

// OpenBankMovements returns at most limit free movements on an account valued from from until until, the earliest first.
func OpenBankMovements(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, account string, from, until time.Time, limit int) ([]BankMovement, error) {
	return freeMovements(ctx, exec, sc, []string{account}, `v.value_date >= $4 AND v.value_date < $5
		ORDER BY v.value_date, v.fund_record_id, v.side LIMIT $6`, from, until, limit)
}

// BankTotal is one way of an account's money in one currency: of its lines or of its fund records. Matched and SetAside are
// of lines only.
type BankTotal struct {
	Direction         string
	Currency          kernel.Currency
	Count, OpenCount  int
	Total, Open       kernel.Money
	Matched, SetAside kernel.Money
}

func bankTotals(ctx context.Context, exec bentopg.Executor, sql string, args ...any) ([]BankTotal, error) {
	rows, err := exec.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BankTotal, error) {
		var x BankTotal
		var code string
		var units int16
		var total, open, matched, aside string
		if err := row.Scan(&code, &units, &x.Direction, &x.Count, &total, &x.OpenCount, &open, &matched, &aside); err != nil {
			return x, err
		}
		var err error
		if x.Currency, err = currency(code, units); err != nil {
			return x, err
		}
		for _, m := range []struct {
			minor string
			to    *kernel.Money
		}{{total, &x.Total}, {open, &x.Open}, {matched, &x.Matched}, {aside, &x.SetAside}} {
			if *m.to, err = money(x.Currency, m.minor); err != nil {
				return x, err
			}
		}
		return x, nil
	})
}

// BankLineTotals adds up the lines of an account valued from the day from until the day until, by currency and direction.
func BankLineTotals(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, account string, from, until time.Time) ([]BankTotal, error) {
	t, c := ts(sc)
	return bankTotals(ctx, exec, `SELECT s.currency, s.minor_units, l.direction, count(*), sum(l.amount_minor)::text, count(*) FILTER (WHERE l.state = 'open'),
		coalesce(sum(l.amount_minor) FILTER (WHERE l.state = 'open'), 0)::text, coalesce(sum(l.amount_minor) FILTER (WHERE l.state = 'matched'), 0)::text,
		coalesce(sum(l.amount_minor) FILTER (WHERE l.state = 'set_aside'), 0)::text
		FROM `+bankLineFrom+` WHERE l.tenant_id = $1 AND l.company_id = $2 AND l.bank_account_id = $3 AND l.value_date BETWEEN $4 AND $5
			AND l.state <> 'discarded' GROUP BY s.currency, s.minor_units, l.direction ORDER BY s.currency, l.direction`, t, c, account, from, until)
}

// BankMovementTotals adds up what standing fund records moved on an account, valued from from until until, by currency and
// direction.
func BankMovementTotals(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, account string, from, until time.Time) ([]BankTotal, error) {
	t, c := ts(sc)
	return bankTotals(ctx, exec, `SELECT v.currency, v.minor_units, v.direction, count(*), sum(v.amount_minor)::text, count(*) FILTER (WHERE v.free),
		coalesce(sum(v.amount_minor) FILTER (WHERE v.free), 0)::text, '0', '0' FROM `+bankMovements+` WHERE v.value_date >= $4 AND v.value_date < $5
		GROUP BY v.currency, v.minor_units, v.direction ORDER BY v.currency, v.direction`, t, c, []string{account}, from, until)
}
