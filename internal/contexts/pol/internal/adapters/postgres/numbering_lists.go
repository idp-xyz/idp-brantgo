package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/config"
	"go.idp.xyz/idp-brant/internal/contexts/pol/internal/domain/numbering"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of the numbering page (S7-11): the company's rows, without locks.

// SequenceRoot is a number_sequence configuration with the revisions that say what it is now: its
// active revision, its working revision and its latest revision (which may be one of the two).
type SequenceRoot struct {
	ID           string
	RootVersion  int64
	LastRevision int64
	Active       *config.Revision
	Working      *config.Revision
	Last         *config.Revision
}

// NumberSequences returns every number_sequence configuration of the company, in ID order, each
// with its active, its working and its latest revision: one statement for all of them.
func NumberSequences(ctx context.Context, exec bentopg.Executor, scope kernel.Scope) ([]SequenceRoot, error) {
	rows, err := exec.Query(ctx, `SELECT r.root_version, r.last_revision, `+qualified("v", revisionColumns)+`
		FROM brant_pol.config_root r
		JOIN brant_pol.config_revision v ON v.tenant_id = r.tenant_id AND v.company_id = r.company_id AND v.kind = r.kind
			AND v.config_id = r.config_id AND (v.status IN ('active', 'working') OR v.revision = r.last_revision)
		WHERE r.tenant_id = $1 AND r.company_id = $2 AND r.kind = 'number_sequence'
		ORDER BY r.config_id, v.revision`, string(scope.Tenant), string(scope.Company))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SequenceRoot
	for rows.Next() {
		var version, last int64
		stored, err := scanRevision(prefixed{rows, []any{&version, &last}})
		if err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].ID != stored.Key.ConfigID {
			out = append(out, SequenceRoot{ID: stored.Key.ConfigID, RootVersion: version, LastRevision: last})
		}
		root := &out[len(out)-1]
		switch stored.Rev.Status {
		case config.Active:
			root.Active = stored.Rev
		case config.Working:
			root.Working = stored.Rev
		}
		if stored.Rev.Number == last {
			root.Last = stored.Rev
		}
	}
	return out, rows.Err()
}

// qualified returns the comma-separated columns each with the table alias.
func qualified(alias, columns string) string {
	parts := strings.Split(columns, ",")
	for i, c := range parts {
		parts[i] = alias + "." + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// prefixed scans a row whose first columns go to first and whose remaining columns are a revision's.
type prefixed struct {
	row   pgx.Row
	first []any
}

func (p prefixed) Scan(dest ...any) error { return p.row.Scan(append(p.first, dest...)...) }

// CounterKey names a counter: a document type and a period.
type CounterKey struct{ DocumentType, Period string }

// CounterValues returns the last value of each of the counters keys names, in one statement; a
// counter without a number yet is not in the answer.
func CounterValues(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, keys []CounterKey) (map[CounterKey]int64, error) {
	out := map[CounterKey]int64{}
	if len(keys) == 0 {
		return out, nil
	}
	types, periods := make([]string, len(keys)), make([]string, len(keys))
	for i, k := range keys {
		types[i], periods[i] = k.DocumentType, k.Period
	}
	rows, err := exec.Query(ctx, `SELECT document_type, period, last_value FROM brant_pol.number_counter
		WHERE tenant_id = $1 AND company_id = $2 AND (document_type, period) IN (SELECT * FROM unnest($3::text[], $4::text[]))`,
		string(scope.Tenant), string(scope.Company), types, periods)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k CounterKey
		var last int64
		if err := rows.Scan(&k.DocumentType, &k.Period, &last); err != nil {
			return nil, err
		}
		out[k] = last
	}
	return out, rows.Err()
}

// IssuedNumbers returns those of numbers that are issued, by their text, in one statement.
func IssuedNumbers(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, numbers []string) (map[string]*numbering.Issued, error) {
	out := map[string]*numbering.Issued{}
	if len(numbers) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT `+issuedColumns+` FROM brant_pol.issued_number
		WHERE tenant_id = $1 AND company_id = $2 AND document_number = ANY($3::text[])`, string(scope.Tenant), string(scope.Company), numbers)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		n, err := scanIssued(rows)
		if err != nil {
			return nil, err
		}
		out[n.Number] = n
	}
	return out, rows.Err()
}

// CounterRow is the counter of a document type in a period.
type CounterRow struct {
	DocumentType, Period string
	LastValue            int64
	UpdatedAt            time.Time
}

// counterID is the identifier of a counter in a list: its document type, ':' and its period.
const counterID = "document_type || ':' || period"

// ListCounters returns the company's counters in (updated_at, document type and period) descending
// order. A company has one counter per document type and period, so the list is read by its key.
func ListCounters(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, documentType string, s listquery.Sight) ([]CounterRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	if documentType != "" {
		w.Add("document_type = " + w.Arg(documentType))
	}
	w.After(s, "updated_at", "("+counterID+")")
	rows, err := exec.Query(ctx, `SELECT document_type, period, last_value, updated_at FROM brant_pol.number_counter
		WHERE `+w.SQL()+` ORDER BY updated_at DESC, (`+counterID+`) DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (CounterRow, error) {
		var c CounterRow
		return c, row.Scan(&c.DocumentType, &c.Period, &c.LastValue, &c.UpdatedAt)
	})
}

// IssuedRow is the record of an issued number.
type IssuedRow struct {
	Number, DocumentType, Period string
	Value                        int64
	BusinessRef, SequenceID      string
	SequenceRevision             int64
	IssuedByKind, IssuedByID     string
	AuthorityEpoch               int64
	IssuedAt                     time.Time
}

// IssuedFilter narrows a list of issued numbers; an empty member is not a condition.
type IssuedFilter struct {
	Number, DocumentType, BusinessRef, Period, SequenceID string
}

// ListIssued returns the company's issued numbers in (issued_at, document_number) descending order
// (index issued_number_listing). A number is found by the table's key, a business reference of a
// document type by its unique key.
func ListIssued(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f IssuedFilter, s listquery.Sight) ([]IssuedRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	for _, c := range [][2]string{{"document_number", f.Number}, {"document_type", f.DocumentType}, {"business_ref", f.BusinessRef},
		{"period", f.Period}, {"sequence_config_id", f.SequenceID}} {
		if c[1] != "" {
			w.Add(c[0] + " = " + w.Arg(c[1]))
		}
	}
	w.After(s, "issued_at", "document_number")
	rows, err := exec.Query(ctx, `SELECT document_number, document_type, period, sequence_value, business_ref, sequence_config_id,
			sequence_revision, issued_by_kind, issued_by_id, authority_epoch, issued_at
		FROM brant_pol.issued_number
		WHERE `+w.SQL()+` ORDER BY issued_at DESC, document_number DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (IssuedRow, error) {
		var n IssuedRow
		return n, row.Scan(&n.Number, &n.DocumentType, &n.Period, &n.Value, &n.BusinessRef, &n.SequenceID, &n.SequenceRevision, &n.IssuedByKind,
			&n.IssuedByID, &n.AuthorityEpoch, &n.IssuedAt)
	})
}

// DocumentNumbers returns the numbers of docs, in one statement: each document by the table's unique key of document
// type and business reference, in the order of that key. A quote that is not in the table as it was asked is looked for
// as <reference>:<revision>, newest first, with the same key: row level security keeps an index on a part of the
// reference from being used.
func DocumentNumbers(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, docs []api.NumberedDocument) ([]api.DocumentNumber, error) {
	types, refs := make([]string, len(docs)), make([]string, len(docs))
	for i, d := range docs {
		types[i], refs[i] = d.DocumentType, d.BusinessRef
	}
	rows, err := exec.Query(ctx, `WITH asked AS (SELECT * FROM unnest($3::text[], $4::text[]) AS a(document_type, business_ref)),
		found AS (SELECT n.document_type, n.business_ref, n.document_number, n.issued_at FROM asked a
			JOIN brant_pol.issued_number n USING (document_type, business_ref) WHERE n.tenant_id = $1 AND n.company_id = $2)
		SELECT * FROM found
		UNION ALL
		(SELECT DISTINCT ON (a.business_ref) a.document_type, a.business_ref, n.document_number, n.issued_at
			FROM asked a CROSS JOIN generate_series(1, $6::int) r(revision)
			JOIN brant_pol.issued_number n ON n.tenant_id = $1 AND n.company_id = $2 AND n.document_type = $5
				AND n.business_ref = a.business_ref || ':' || r.revision
			WHERE a.document_type = $5 AND NOT EXISTS (SELECT FROM found f WHERE f.document_type = $5 AND f.business_ref = a.business_ref)
			ORDER BY a.business_ref, r.revision DESC)
		ORDER BY 1, 2`, string(scope.Tenant), string(scope.Company), types, refs, api.DocumentTypeQuote, api.LastAskedRevision)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.DocumentNumber, error) {
		var n api.DocumentNumber
		err := row.Scan(&n.DocumentType, &n.BusinessRef, &n.Number, listquery.At(&n.IssuedAt))
		return n, err
	})
}
