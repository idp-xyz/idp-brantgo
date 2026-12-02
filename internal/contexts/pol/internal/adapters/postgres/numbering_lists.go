package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The reads of the numbering page (S7-11): the company's rows, without locks.

// SequenceRow is a number_sequence configuration with one of its revisions that is active or
// working; a configuration with neither has one row with Revision 0.
type SequenceRow struct {
	ID           string
	RootVersion  int64
	Revision     int64
	Status       string
	DocumentType string
	ValidFrom    *time.Time
	ValidUntil   *time.Time
}

// NumberSequences returns every number_sequence configuration of the company with its active and
// its working revision, in ID order. Of a revision it reads the document type, not the rule.
func NumberSequences(ctx context.Context, exec bentopg.Executor, scope kernel.Scope) ([]SequenceRow, error) {
	rows, err := exec.Query(ctx, `SELECT r.config_id, r.root_version, coalesce(v.revision, 0), coalesce(v.status, ''),
			coalesce(v.data->>'document_type', ''), v.valid_from, v.valid_until
		FROM brant_pol.config_root r
		LEFT JOIN brant_pol.config_revision v ON v.tenant_id = r.tenant_id AND v.company_id = r.company_id AND v.kind = r.kind
			AND v.config_id = r.config_id AND v.status IN ('active', 'working')
		WHERE r.tenant_id = $1 AND r.company_id = $2 AND r.kind = 'number_sequence'
		ORDER BY r.config_id, v.revision`, string(scope.Tenant), string(scope.Company))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SequenceRow, error) {
		var s SequenceRow
		return s, row.Scan(&s.ID, &s.RootVersion, &s.Revision, &s.Status, &s.DocumentType, &s.ValidFrom, &s.ValidUntil)
	})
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
