package listquery

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// SightOf is d as a list query applies it.
func SightOf(d authorization.Decision, after *kernel.ListCursor, limit int) Sight {
	return Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: after, Limit: limit}
}

// The steps of a list read whose rows are judged outside its own query (Scan), on a context's
// ledger. The rows are scanned in unaudited lookups that already ask for the list's own
// permission, so a caller without it costs no query and no question to another context; the
// questions are asked between those transactions; and the page is read again by ID in the audited
// read, under the decision that is audited: a row that left the caller's sight or the filter in
// between is not in the answer, and one that is no longer the row that was judged is restricted.

// Read is one list read whose rows are judged outside its query (Scan): its audited command, the page asked for, and how its rows are
// listed (ids nil: the rows that follow the sight's position; otherwise the rows with these IDs),
// judged (whether the read by ID would show each, none when one decided refusal holds for every row
// the caller could be shown, and an error when a question could not be asked, which fails the read:
// asked between transactions), told apart (same:
// the row the audited read finds is still the one that was judged) and placed (key).
type Read[R any] struct {
	Command  string
	Size     int
	After    *kernel.ListCursor
	Filtered bool
	List     func(ctx context.Context, exec bentopg.Executor, sight Sight, ids []string) ([]R, error)
	Judge    func(ctx context.Context, rows []R) (full []bool, none bool, err error)
	Same     func(judged, now R) bool
	Key      func(R) kernel.ListCursor
}

// Listed is a row of the answer and whether it is listed in full.
type Listed[R any] struct {
	Row  R
	Full bool
}

// Run reads the page of l and returns its rows as the audited read found them, and the After
// of the following page.
func Run[R any](ctx context.Context, ledger *action.Ledger, l Read[R]) ([]Listed[R], string, error) {
	scan := Scan[R]{Size: l.Size, After: l.After, Filtered: l.Filtered, Key: l.Key,
		Fetch: func(after *kernel.ListCursor, limit int) ([]R, error) {
			var rows []R
			err := ledger.Lookup(ctx, l.Command, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
				var err error
				rows, err = l.List(ctx, exec, SightOf(d, after, limit), nil)
				return err
			})
			return rows, err
		},
		Judge: func(rows []R) ([]bool, bool, error) {
			if len(rows) == 0 {
				return nil, false, nil
			}
			full, none, err := l.Judge(ctx, rows)
			if err == nil {
				err = ctx.Err()
			}
			return full, none, err
		}}
	page, err := scan.Run()
	var denied error
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
		// The audited read refuses the caller too, and records it.
		page, denied, err = Scanned[R]{}, err, nil
	}
	if err != nil {
		return nil, "", err
	}
	var out []Listed[R]
	err = ledger.Read(ctx, l.Command, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		out = nil
		if len(page.Rows) == 0 {
			return nil
		}
		ids := make([]string, len(page.Rows))
		for i, r := range page.Rows {
			ids[i] = l.Key(r).ID
		}
		rows, err := l.List(ctx, exec, SightOf(d, nil, len(ids)), ids)
		if err != nil {
			return err
		}
		now := map[string]R{}
		for _, r := range rows {
			now[l.Key(r).ID] = r
		}
		for i, judged := range page.Rows {
			r, seen := now[ids[i]]
			if !seen {
				continue
			}
			full := page.Full[i] && l.Same(judged, r)
			if full || !l.Filtered {
				out = append(out, Listed[R]{r, full})
			}
		}
		return nil
	})
	if err == nil && denied != nil {
		err = denied // the permission arrived between the two: the caller asks again
	}
	if err != nil {
		return nil, "", err
	}
	return out, page.Next, nil
}
