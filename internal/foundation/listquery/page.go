package listquery

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Page runs the audited list read command of a context whose query decides by itself which rows the caller sees.
// valid is what the query's contract says of it: a query it refuses is audited and refused. rows returns the rows of
// sight that follow sight.After, at most sight.Limit of them — one more than the page holds; it may run again when the
// transaction does. Page returns the page's rows and the After of the following page, empty on the last.
func Page[R any](ctx context.Context, ledger *action.Ledger, command string, valid error, after string, limit int,
	rows func(ctx context.Context, exec bentopg.Executor, sight Sight) ([]R, error), key func(R) kernel.ListCursor) ([]R, string, error) {
	if valid != nil {
		return nil, "", Refuse(ctx, ledger, command, valid)
	}
	pos, _ := kernel.ListPosition(after, limit) // the contract accepted it
	size := kernel.ListSize(limit)
	var page []R
	var next string
	err := ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		var err error
		if page, err = rows(ctx, exec, SightOf(d, pos, size+1)); err != nil {
			return err
		}
		next = ""
		if len(page) > size {
			page = page[:size]
			next = key(page[size-1]).String()
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return page, next, nil
}

// Rows runs the query of a page of s: columns of from, the rows w keeps that follow the page boundary, in the list's
// order — at and id, both descending — and at most s.Limit of them.
func Rows[R any](ctx context.Context, exec bentopg.Executor, w *Where, s Sight, columns, from, at, id string, scan pgx.RowToFunc[R]) ([]R, error) {
	w.After(s, at, id)
	rows, err := exec.Query(ctx, "SELECT "+columns+" FROM "+from+" WHERE "+w.SQL()+" ORDER BY "+at+" DESC, "+id+" DESC LIMIT "+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// Asked runs the query of a read of several objects by ID: columns of from, the rows w keeps whose id is one of ids, in
// the order of their IDs.
func Asked[R any](ctx context.Context, exec bentopg.Executor, w *Where, columns, from, id string, ids []string, scan pgx.RowToFunc[R]) ([]R, error) {
	w.Add(id + " = ANY(" + w.Arg(ids) + "::text[])")
	rows, err := exec.Query(ctx, "SELECT "+columns+" FROM "+from+" WHERE "+w.SQL()+" ORDER BY "+id, w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// At scans a timestamp column into t as an answer states it (kernel.Instant); NULL leaves t zero, which an answer omits.
func At(t *time.Time) any { return (*instant)(t) }

type instant time.Time

func (i *instant) Scan(src any) error {
	at, ok := src.(time.Time)
	if !ok && src != nil {
		return fmt.Errorf("listquery: %T is not a timestamp", src)
	}
	*i = instant(kernel.Instant(at))
	return nil
}

// Refuse audits that the contract of a query of command refused it (err), and returns err.
func Refuse(ctx context.Context, ledger *action.Ledger, command string, err error) error {
	if rej, ok := kernel.AsRejection(err); ok {
		if aerr := ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
			return errors.Join(err, aerr)
		}
	}
	return err
}
