package listquery

import "go.idp.xyz/idp-brant/internal/kernel"

// ScanRows is how many rows of the caller's sight a filtered list read scans before it gives up
// filling its page, whatever the page size asked for. It is an absolute number so that the one
// thing a filtered answer can still say of the rows it leaves out (Scan) needs that many
// consecutive rows that match the filter and that the caller may not read — not a handful: a bound
// that followed the page size would be five rows at limit=1. It is five rounds of
// kernel.MaxListPage rows, which bounds the work of one read.
const ScanRows = 1000

// Scan reads a page of a list whose rows are listed in full only when their read by ID would show
// them, and that is not decided in the list's own query (the read by ID asks another context).
//
// Without a filter the page is the next Size rows of the caller's sight, each with its verdict: a
// row the read by ID would refuse is listed restricted, with nothing but what identifies it.
//
// With a filter such a row is not listed at all: it matches no filter, because being returned for
// a filter value would tell the caller that value of a row it may not read. The page is filled by
// reading further, so that it is as long as the rows the caller reads allow, and Next names its
// last entry (a row is read beyond the page to learn whether one follows).
//
// The reading is bounded: after ScanRows rows the page is returned as it is, with a Next. That is
// what a filtered answer can still say of the rows it leaves out, and it takes ScanRows consecutive
// rows of the caller's sight that match the filter and are all refused: a page shorter than its
// limit that has a Next then says that there are that many; and when the whole scan found no row
// to list, Next names the last row scanned, which was left out. The cursor is not secret and a
// read may start at any well-formed cursor, so a caller in that position can decode it, learn the
// ID and ordering time of that row (what the unfiltered list shows of it) and that it matched the
// filter, and by moving the start of the scan row by row learn which rows of such a run match.
// Closing that altogether takes cursors that are sealed and bound to their query.
//
// When one refusal decides for every row the caller could be shown — the caller may not read what
// every row rests on, or the context that must be asked does not answer — Judge says so (none),
// and a filtered read answers at once with what it has: nothing is scanned to be left out.
type Scan[R any] struct {
	Size     int                // entries of a page
	After    *kernel.ListCursor // the position the page follows, nil for the first
	Filtered bool
	// Rows is the bound of a filtered scan, ScanRows when 0; Batch is how many rows a round after the
	// first reads, kernel.MaxListPage when 0. They are set by tests.
	Rows, Batch int
	// Fetch returns up to limit rows of the caller's sight that follow after, in the list's order.
	Fetch func(after *kernel.ListCursor, limit int) ([]R, error)
	// Judge says of each row whether its read by ID would show it. A row it cannot judge is false.
	// none says that no row can be shown to this caller, whatever the row.
	Judge func(rows []R) (full []bool, none bool, err error)
	// Key is a row's position in the list.
	Key func(R) kernel.ListCursor
}

// Scanned is the page Scan read: Full[i] says whether Rows[i] is listed in full (always, with a
// filter); Next is the After of the following page, empty on the last.
type Scanned[R any] struct {
	Rows []R
	Full []bool
	Next string
}

// Run reads the page.
func (s Scan[R]) Run() (Scanned[R], error) {
	var out Scanned[R]
	if !s.Filtered {
		rows, err := s.Fetch(s.After, s.Size+1)
		if err != nil {
			return out, err
		}
		if len(rows) > s.Size {
			rows = rows[:s.Size]
			out.Next = s.Key(rows[s.Size-1]).String()
		}
		full, _, err := s.Judge(rows)
		out.Rows, out.Full = rows, full
		return out, err
	}
	bound, batch := s.Rows, s.Batch
	if bound == 0 {
		bound = ScanRows
	}
	if batch == 0 {
		batch = kernel.MaxListPage
	}
	// The first round reads the page and one row more, which says whether an entry follows the page
	// when every row is listed; the rounds after it read a batch each.
	after, round, refused := s.After, s.Size+1, false
	for scanned := 0; scanned < bound && !refused; round = batch {
		rows, err := s.Fetch(after, round+1)
		if err != nil {
			return Scanned[R]{}, err
		}
		more := len(rows) > round
		if more {
			rows = rows[:round]
		}
		scanned += len(rows)
		full, none, err := s.Judge(rows)
		if err != nil {
			return Scanned[R]{}, err
		}
		if none {
			refused = true // nothing further can be listed: the page as it is
			continue
		}
		for i, r := range rows {
			if !full[i] {
				continue
			}
			if len(out.Rows) == s.Size {
				// A further entry exists: the page ends at its last entry.
				out.Next = s.Key(out.Rows[s.Size-1]).String()
				return out, nil
			}
			out.Rows, out.Full = append(out.Rows, r), append(out.Full, true)
		}
		if !more {
			return out, nil // the end of the caller's sight
		}
		last := s.Key(rows[len(rows)-1])
		after = &last
	}
	// The bound, or a refusal that decides for every row: the page as it is. Next names its last
	// entry, and the rows after it are scanned again by the next read. With no entry at all a scan
	// that reached its bound names the last row scanned; one that learnt nothing can be listed has
	// no Next: there is nothing to go on to.
	if n := len(out.Rows); n > 0 {
		out.Next = s.Key(out.Rows[n-1]).String()
	} else if !refused {
		out.Next = after.String()
	}
	return out, nil
}
