package listquery

import "go.idp.xyz/idp-brant/internal/kernel"

// ScanRounds is the most rounds of Size rows one filtered list read scans to fill its page: the
// work of a read is bounded by the page it was asked for (at most ScanRounds × kernel.MaxListPage
// rows and the questions about them), however many rows of the caller's sight its read by ID
// refuses.
const ScanRounds = 5

// Scan reads a page of a list whose rows are listed in full only when their read by ID would show
// them, and that is not decided in the list's own query (the read by ID asks another context).
//
// Without a filter the page is the next Size rows of the caller's sight, each with its verdict: a
// row the read by ID would refuse is listed restricted, with nothing but what identifies it.
//
// With a filter such a row is not listed at all: it matches no filter, because being returned for
// a filter value would tell the caller that value of a row it may not read. The page is filled by
// reading further, so that it is as long as the rows the caller reads allow, and Next names its
// last entry. The reading is bounded by ScanRounds rounds. When the bound is reached the page is
// returned as it is with a Next, and that is the one thing a filtered answer still says of the
// rows it leaves out: a page shorter than its limit that has a Next means that many matching rows
// were left out — a number, never a row. Only when a whole bounded scan found no row the caller
// reads does Next name the last row scanned, which was left out: the cursor is not secret, so a
// caller that decodes it learns the ID and the ordering time of that one row (what the unfiltered
// list shows of it) and that it matched the filter.
type Scan[R any] struct {
	Size     int                // entries of a page
	After    *kernel.ListCursor // the position the page follows, nil for the first
	Filtered bool
	// Fetch returns up to limit rows of the caller's sight that follow after, in the list's order.
	Fetch func(after *kernel.ListCursor, limit int) ([]R, error)
	// Judge says of each row whether its read by ID would show it. A row it cannot judge is false.
	Judge func(rows []R) ([]bool, error)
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
		full, err := s.Judge(rows)
		out.Rows, out.Full = rows, full
		return out, err
	}
	after := s.After
	for range ScanRounds {
		rows, err := s.Fetch(after, s.Size+1)
		if err != nil {
			return Scanned[R]{}, err
		}
		more := len(rows) > s.Size
		if more {
			rows = rows[:s.Size]
		}
		full, err := s.Judge(rows)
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
		last := s.Key(rows[len(rows)-1])
		after = &last
	}
	// The bound: the page as it is. Next names its last entry, and the rows after it are scanned
	// again by the next read; with no entry at all it names the last row scanned.
	if n := len(out.Rows); n > 0 {
		out.Next = s.Key(out.Rows[n-1]).String()
	} else {
		out.Next = after.String()
	}
	return out, nil
}
