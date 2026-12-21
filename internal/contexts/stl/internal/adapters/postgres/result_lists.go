package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ResultFilter narrows a list of order results: the order, the stored status, the period of the last closing, a
// search on the order ID. IDs, when set, reads the results of those orders only (the audited read of a page), with
// their last review and last closing.
type ResultFilter struct {
	OrderID, Status, Search string
	ClosedFrom, ClosedUntil *time.Time
	IDs                     []string
}

// ResultReviewRow is an order result's review as stored, without its summary.
type ResultReviewRow struct {
	Seq                    int
	OrderRevision          int64
	SummarySHA256, Note    string
	ReviewedKind, Reviewer string
	ReviewedAt             time.Time
}

// ResultClosingRow is an order result's closing snapshot as stored, and whether a reopening of it followed.
type ResultClosingRow struct {
	Seq                int
	OrderRevision      int64
	Content, Reason    string
	ClosedKind, Closer string
	ClosedAt           time.Time
	Reopened           bool
}

// ResultListRow is an order result's row; LastReview and LastClosing are read with the rows of an IDs filter only.
type ResultListRow struct {
	OrderID, Status      string
	Version              int64
	CreatedAt, UpdatedAt time.Time
	LastReview           *ResultReviewRow
	LastClosing          *ResultClosingRow
}

// ListResults returns the order results of the scope in (updated_at, order_id) descending order (index
// order_result_listing). Which of them the caller sees is TRD's sight of their orders, judged outside this query:
// s gives the page boundary and size only. The period bounds the last closing (the snapshot of the highest number).
func ListResults(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, f ResultFilter, s listquery.Sight) ([]ResultListRow, error) {
	var w listquery.Where
	w.Scope("r", sc)
	equals(&w, [2]string{"r.order_id", f.OrderID}, [2]string{"r.status", f.Status})
	if f.ClosedFrom != nil || f.ClosedUntil != nil {
		// The results whose last closing (the snapshot no later one follows) falls in the period, found from the closings
		// of the period (order_result_snapshot_closed, 000014): a semi-join that starts from the few snapshots the period
		// holds, its tenant and company named by arguments of their own (lists.go). Asked per result instead, the last
		// closing cost 155 ms on 100,000 results of which 50,000 closed, against 15 ms.
		closings := `SELECT sn.order_id FROM brant_stl.order_result_snapshot sn WHERE sn.tenant_id = ` + w.Arg(string(sc.Tenant)) + `
			AND sn.company_id = ` + w.Arg(string(sc.Company))
		if f.ClosedFrom != nil {
			closings += ` AND sn.closed_at >= ` + w.Arg(*f.ClosedFrom)
		}
		if f.ClosedUntil != nil {
			closings += ` AND sn.closed_at < ` + w.Arg(*f.ClosedUntil)
		}
		closings += ` AND NOT EXISTS (SELECT 1 FROM brant_stl.order_result_snapshot later WHERE later.tenant_id = sn.tenant_id
			AND later.company_id = sn.company_id AND later.order_id = sn.order_id AND later.seq > sn.seq)`
		w.Add(`r.order_id IN (` + closings + `)`)
	}
	if f.Search != "" {
		w.Contains(f.Search, "r.order_id")
	}
	if f.IDs != nil {
		w.Add("r.order_id = ANY(" + w.Arg(f.IDs) + ")")
	}
	w.After(s, "r.updated_at", "r.order_id")
	rows, err := exec.Query(ctx, `SELECT r.order_id, r.status, r.version, r.created_at, r.updated_at FROM brant_stl.order_result r
		WHERE `+w.SQL()+` ORDER BY r.updated_at DESC, r.order_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ResultListRow, error) {
		var r ResultListRow
		err := row.Scan(&r.OrderID, &r.Status, &r.Version, &r.CreatedAt, &r.UpdatedAt)
		r.CreatedAt, r.UpdatedAt = kernel.Instant(r.CreatedAt), kernel.Instant(r.UpdatedAt)
		return r, err
	})
	if err != nil || f.IDs == nil || len(out) == 0 {
		return out, err
	}
	return out, lastOfResults(ctx, exec, sc, out)
}

// lastOfResults reads the last review and the last closing of each result of rows, by their primary keys.
func lastOfResults(ctx context.Context, exec bentopg.Executor, sc kernel.Scope, rows []ResultListRow) error {
	t, c := ts(sc)
	ids := make([]string, len(rows))
	at := map[string]*ResultListRow{}
	for i := range rows {
		ids[i], at[rows[i].OrderID] = rows[i].OrderID, &rows[i]
	}
	reviews, err := exec.Query(ctx, `SELECT DISTINCT ON (order_id) order_id, seq, order_revision, summary_sha256, coalesce(note, ''),
		reviewed_by_kind, reviewed_by_id, reviewed_at FROM brant_stl.order_result_review WHERE tenant_id = $1 AND company_id = $2
		AND order_id = ANY($3) ORDER BY order_id, seq DESC`, t, c, ids)
	if err != nil {
		return err
	}
	if _, err = pgx.CollectRows(reviews, func(row pgx.CollectableRow) (struct{}, error) {
		var id string
		var v ResultReviewRow
		if err := row.Scan(&id, &v.Seq, &v.OrderRevision, &v.SummarySHA256, &v.Note, &v.ReviewedKind, &v.Reviewer, &v.ReviewedAt); err != nil {
			return struct{}{}, err
		}
		v.ReviewedAt = kernel.Instant(v.ReviewedAt)
		at[id].LastReview = &v
		return struct{}{}, nil
	}); err != nil {
		return err
	}
	closings, err := exec.Query(ctx, `SELECT DISTINCT ON (sn.order_id) sn.order_id, sn.seq, sn.order_revision, sn.content::text,
		coalesce(sn.reason, ''), sn.closed_by_kind, sn.closed_by_id, sn.closed_at,
		EXISTS (SELECT 1 FROM brant_stl.order_result_reopening ro WHERE ro.tenant_id = sn.tenant_id AND ro.company_id = sn.company_id
			AND ro.order_id = sn.order_id AND ro.seq = sn.seq)
		FROM brant_stl.order_result_snapshot sn WHERE sn.tenant_id = $1 AND sn.company_id = $2 AND sn.order_id = ANY($3)
		ORDER BY sn.order_id, sn.seq DESC`, t, c, ids)
	if err != nil {
		return err
	}
	_, err = pgx.CollectRows(closings, func(row pgx.CollectableRow) (struct{}, error) {
		var id string
		var v ResultClosingRow
		if err := row.Scan(&id, &v.Seq, &v.OrderRevision, &v.Content, &v.Reason, &v.ClosedKind, &v.Closer, &v.ClosedAt, &v.Reopened); err != nil {
			return struct{}{}, err
		}
		v.ClosedAt = kernel.Instant(v.ClosedAt)
		at[id].LastClosing = &v
		return struct{}{}, nil
	})
	return err
}
