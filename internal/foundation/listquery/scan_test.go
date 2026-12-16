package listquery

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// scanned records what a scan asked for: the limit of each fetch and how many rows were judged.
type scanned struct {
	fetches []int
	judged  int
}

// scanOf is a scan over the rows n..1 in list order (most recent first); a row is readable unless
// refused says otherwise; none, when not nil, is what Judge answers for "no row can be shown".
func scanOf(n, size int, filtered bool, refused func(int) bool, after *kernel.ListCursor, log *scanned) Scan[int] {
	key := func(r int) kernel.ListCursor {
		return kernel.ListCursor{At: time.Unix(int64(r), 0), ID: "r" + strconv.Itoa(r)}
	}
	return Scan[int]{Size: size, After: after, Filtered: filtered, Key: key,
		Fetch: func(after *kernel.ListCursor, limit int) ([]int, error) {
			log.fetches = append(log.fetches, limit)
			from := n
			if after != nil {
				from = int(after.At.Unix()) - 1
			}
			var out []int
			for r := from; r >= 1 && len(out) < limit; r-- {
				out = append(out, r)
			}
			return out, nil
		},
		Judge: func(rows []int) ([]bool, bool, error) {
			log.judged += len(rows)
			out := make([]bool, len(rows))
			for i, r := range rows {
				out[i] = !refused(r)
			}
			return out, false, nil
		}}
}

func position(t *testing.T, next string) *kernel.ListCursor {
	t.Helper()
	c, err := kernel.ParseListCursor(next)
	if err != nil {
		t.Fatalf("next %q: %v", next, err)
	}
	return &c
}

// Without a filter a page is the next rows of the sight, refused ones marked; with a filter the
// refused rows are left out and the page is filled from further rows, Next naming its last entry
// and absent when no further readable row exists. A filtered page whose rows are all listed costs
// one round: the row read beyond the page says whether an entry follows.
func TestScanFillsAFilteredPagePastTheRowsItLeavesOut(t *testing.T) {
	even := func(r int) bool { return r%2 == 0 }
	none := func(int) bool { return false }
	var log scanned
	p, err := scanOf(10, 3, false, even, nil, &log).Run()
	if err != nil || !slices.Equal(p.Rows, []int{10, 9, 8}) || !slices.Equal(p.Full, []bool{false, true, false}) || position(t, p.Next).ID != "r8" ||
		!slices.Equal(log.fetches, []int{4}) {
		t.Fatalf("unfiltered: %+v %v after %+v", p, err, log)
	}
	// Every row listed: one round of the page and one row, Next names the page's last entry.
	log = scanned{}
	p, err = scanOf(10, 3, true, none, nil, &log).Run()
	if err != nil || !slices.Equal(p.Rows, []int{10, 9, 8}) || position(t, p.Next).ID != "r8" || !slices.Equal(log.fetches, []int{5}) || log.judged != 4 {
		t.Fatalf("filtered, every row listed: %+v %v after %+v", p, err, log)
	}
	// 9, 7, 5 fill the page; 3 follows, so Next names 5.
	p, err = scanOf(10, 3, true, even, nil, &log).Run()
	if err != nil || !slices.Equal(p.Rows, []int{9, 7, 5}) || !slices.Equal(p.Full, []bool{true, true, true}) || position(t, p.Next).ID != "r5" {
		t.Fatalf("filtered: %+v %v", p, err)
	}
	// The following page holds what is left and has no Next: nothing readable follows.
	p, err = scanOf(10, 3, true, even, position(t, p.Next), &log).Run()
	if err != nil || !slices.Equal(p.Rows, []int{3, 1}) || p.Next != "" {
		t.Fatalf("the last page: %+v %v", p, err)
	}
	// A full page whose remaining rows are all left out has no Next either: the rows left out do
	// not show as a further page.
	p, err = scanOf(10, 3, true, func(r int) bool { return r < 8 }, nil, &log).Run()
	if err != nil || !slices.Equal(p.Rows, []int{10, 9, 8}) || p.Next != "" {
		t.Fatalf("a page followed only by rows left out: %+v %v", p, err)
	}
	// Nothing readable at all, within the bound: an empty page without a Next, whatever the limit —
	// the bound does not follow the page size, so a page of one scans as far as a page of 200.
	for _, size := range []int{1, 3, kernel.MaxListPage} {
		log = scanned{}
		p, err = scanOf(ScanRows-1, size, true, func(int) bool { return true }, nil, &log).Run()
		if err != nil || len(p.Rows) != 0 || p.Next != "" || log.judged != ScanRows-1 {
			t.Fatalf("limit %d, %d rows all left out: %+v %v after %+v", size, ScanRows-1, p, err, log)
		}
	}
}

// The bound is absolute: a filtered scan gives up only after ScanRows rows, whatever the page size
// (a test sets a smaller bound and batch to see it). A page it could not fill is returned as it is
// with a Next that names its last entry, so that the next read goes on from there; a scan that
// found no readable row names the last row it scanned, and the reads that follow reach the readable
// rows beyond it without ever repeating or missing one.
func TestScanIsBoundedByRowsNotByThePageSize(t *testing.T) {
	// The real bound: 2,000 rows that match and are all left out, asked for one at a time.
	var log scanned
	p, err := scanOf(2*ScanRows, 1, true, func(int) bool { return true }, nil, &log).Run()
	if err != nil || len(p.Rows) != 0 || p.Next == "" || log.judged < ScanRows || log.judged > ScanRows+kernel.MaxListPage ||
		len(log.fetches) != 1+ScanRows/kernel.MaxListPage || log.fetches[0] != 3 || log.fetches[1] != kernel.MaxListPage+1 {
		t.Fatalf("a scan of rows all left out: %+v %v, judged %d in fetches %v", p, err, log.judged, log.fetches)
	}
	// A small bound, to walk a list to its end: rows 100..1, readable 95 and 3, 2, 1.
	const size, n, bound, batch = 2, 100, 10, 4
	refused := func(r int) bool { return r != 95 && r > 3 }
	small := func(after *kernel.ListCursor) Scan[int] {
		s := scanOf(n, size, true, refused, after, &log)
		s.Rows, s.Batch = bound, batch
		return s
	}
	log = scanned{}
	p, err = small(nil).Run()
	if err != nil || !slices.Equal(p.Rows, []int{95}) || position(t, p.Next).ID != "r95" || log.judged < bound || log.judged >= bound+batch {
		t.Fatalf("the first read: %+v %v, judged %d", p, err, log.judged)
	}
	got, reads := slices.Clone(p.Rows), 1
	for p.Next != "" {
		log = scanned{}
		before := position(t, p.Next)
		if p, err = small(before).Run(); err != nil || log.judged >= bound+batch {
			t.Fatalf("read %d: %v, judged %d", reads, err, log.judged)
		}
		if len(p.Rows) == 0 && p.Next != "" && position(t, p.Next).At.Unix() != before.At.Unix()-int64(log.judged) {
			t.Fatalf("an empty bounded scan from %s judged %d rows and names %s", before.ID, log.judged, position(t, p.Next).ID)
		}
		got = append(got, p.Rows...)
		if reads++; reads > n {
			t.Fatal("the reads do not end")
		}
	}
	if !slices.Equal(got, []int{95, 3, 2, 1}) {
		t.Fatalf("the reads returned %v", got)
	}
}

// When one refusal decides for every row the caller could be shown, a filtered read answers at
// once: one round, no Next, nothing scanned to be left out. Without a filter the rows are listed,
// restricted, as ever.
func TestScanStopsWhenNoRowCanBeShown(t *testing.T) {
	var log scanned
	refusedForAll := func(filtered bool) Scan[int] {
		s := scanOf(5000, 1, filtered, func(int) bool { return true }, nil, &log)
		judge := s.Judge
		s.Judge = func(rows []int) ([]bool, bool, error) {
			full, _, err := judge(rows)
			return full, true, err
		}
		return s
	}
	p, err := refusedForAll(true).Run()
	if err != nil || len(p.Rows) != 0 || p.Next != "" || len(log.fetches) != 1 || log.judged != 2 {
		t.Fatalf("filtered: %+v %v after %+v", p, err, log)
	}
	log = scanned{}
	p, err = refusedForAll(false).Run()
	if err != nil || !slices.Equal(p.Rows, []int{5000}) || p.Full[0] || position(t, p.Next).ID != "r5000" || len(log.fetches) != 1 {
		t.Fatalf("unfiltered: %+v %v after %+v", p, err, log)
	}
}

// A refusal for every row that arrives with rows already judged readable keeps them: the page as
// it is, its Next naming its last entry.
func TestScanKeepsWhatItJudgedReadableWhenTheRestIsRefused(t *testing.T) {
	var log scanned
	s := scanOf(100, 3, true, func(r int) bool { return r != 99 }, nil, &log)
	judge := s.Judge
	s.Judge = func(rows []int) ([]bool, bool, error) {
		full, _, err := judge(rows)
		return full, true, err
	}
	p, err := s.Run()
	if err != nil || !slices.Equal(p.Rows, []int{99}) || position(t, p.Next).ID != "r99" || len(log.fetches) != 1 {
		t.Fatalf("%+v %v after %+v", p, err, log)
	}
}

// A question that could not be asked fails the scan, filtered or not: it is not a page, empty or
// restricted (a failure to ask is not a refusal).
func TestScanFailsWhenARowCouldNotBeJudged(t *testing.T) {
	down := errors.New("synthetic: the other context is down")
	for _, filtered := range []bool{true, false} {
		var log scanned
		s := scanOf(10, 3, filtered, func(int) bool { return false }, nil, &log)
		s.Judge = func(rows []int) ([]bool, bool, error) { return nil, false, down }
		if p, err := s.Run(); !errors.Is(err, down) || len(p.Rows) != 0 || p.Next != "" {
			t.Fatalf("filtered %v: %+v %v", filtered, p, err)
		}
	}
}
