package listquery

import "go.idp.xyz/idp-brant/internal/kernel"

// ScanRows is about how many matching rows of the caller's sight a filtered list read scans before
// it gives up filling its page, whatever the page size asked for. It is an absolute number so that
// what a filtered answer can still say of the rows it leaves out (Scan) needs hundreds of refused
// rows that match the filter — a bound that followed the page size would be five rows at limit=1.
// It is five rounds of kernel.MaxListPage rows, which bounds the work of one read.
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
// The reading is bounded: the scan stops when it has read about ScanRows matching rows (the page
// and one row, then rounds of kernel.MaxListPage) without finding Size+1 rows to list, and returns
// the page as it is, with a Next. What a filtered answer can still say of the rows it leaves out
// follows from that bound and from the work a row costs, and is not closed here (open items: it
// takes cursors that are sealed and bound to their query, and judging that costs the same whatever
// it finds):
//
//   - The threshold. Reaching the bound takes about ScanRows+1-Size matching rows of the caller's
//     sight that are refused — not necessarily consecutive, and so about 800 at the largest page.
//     A page shorter than its limit that has a Next then says that there are that many. At that
//     threshold a read may also start at any well-formed cursor: moving the start past one refused
//     row moves the far end of the window exactly when that row matches the filter, so whether it
//     matches can be inferred from the page's last entry.
//   - The cursor. When the whole scan found no row to list, Next names the last row scanned, which
//     was left out; the cursor is not secret, so a caller that decodes it learns the ID and ordering
//     time of that row (what the unfiltered list shows of it) and that it matched the filter.
//   - Timing. A filter that matches a refused row costs the questions about that row, and one that
//     matches nothing costs none, while both answer the same empty page: with the row's ID as the
//     search text and one more filter, the difference was measured in process at about 8 ms against
//     5 ms for a commitment and 12 ms against 5 ms for an inspection.
//
// All of it concerns rows inside the caller's own data scope, which the unfiltered list already
// names.
//
// A refusal and a failure are told apart. When one decided refusal holds for every row the caller
// could be shown — the caller may not read what every row rests on — Judge says so (none), and a
// filtered read answers at once with what it has: nothing is scanned to be left out. When a
// question could not be asked at all (the other context failed or timed out), Judge returns the
// error and the read fails, filtered or not: an empty page would say that there is nothing, which
// nobody decided.
type Scan[R any] struct {
	Size     int                // entries of a page
	After    *kernel.ListCursor // the position the page follows, nil for the first
	Filtered bool
	// Rows is the bound of a filtered scan, ScanRows when 0; Batch is how many rows a round after the
	// first reads, kernel.MaxListPage when 0. They are set by tests.
	Rows, Batch int
	// Fetch returns up to limit rows of the caller's sight that follow after, in the list's order.
	Fetch func(after *kernel.ListCursor, limit int) ([]R, error)
	// Judge says of each row whether its read by ID would show it: false for a row the other context
	// decided not to show, or answered a refusal about. none says that one such refusal holds for
	// every row, whatever the row. An error is a question that could not be asked: the read fails.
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
		if err != nil {
			return Scanned[R]{}, err
		}
		out.Rows, out.Full = rows, full
		return out, nil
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
		if none {
			refused = true // nothing further can be listed: the page as it is
			continue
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
