package listquery

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// rows n..1 in list order (most recent first); a row is readable unless its number is in refused.
func scanOf(n, size int, filtered bool, refused func(int) bool, after *kernel.ListCursor, fetched *int) Scan[int] {
	key := func(r int) kernel.ListCursor {
		return kernel.ListCursor{At: time.Unix(int64(r), 0), ID: "r" + strconv.Itoa(r)}
	}
	return Scan[int]{Size: size, After: after, Filtered: filtered, Key: key,
		Fetch: func(after *kernel.ListCursor, limit int) ([]int, error) {
			*fetched++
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
		Judge: func(rows []int) ([]bool, error) {
			out := make([]bool, len(rows))
			for i, r := range rows {
				out[i] = !refused(r)
			}
			return out, nil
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
// and absent when no further readable row exists; the scan stops after ScanRounds rounds.
func TestScanFillsAFilteredPagePastTheRowsItLeavesOut(t *testing.T) {
	even := func(r int) bool { return r%2 == 0 }
	fetched := 0
	p, err := scanOf(10, 3, false, even, nil, &fetched).Run()
	if err != nil || !slices.Equal(p.Rows, []int{10, 9, 8}) || !slices.Equal(p.Full, []bool{false, true, false}) || position(t, p.Next).ID != "r8" || fetched != 1 {
		t.Fatalf("unfiltered: %+v %v after %d fetches", p, err, fetched)
	}
	// Filtered: 9, 7, 5 fill the page; 3 follows, so Next names 5.
	p, err = scanOf(10, 3, true, even, nil, &fetched).Run()
	if err != nil || !slices.Equal(p.Rows, []int{9, 7, 5}) || !slices.Equal(p.Full, []bool{true, true, true}) || position(t, p.Next).ID != "r5" {
		t.Fatalf("filtered: %+v %v", p, err)
	}
	// The following page holds what is left and has no Next: nothing readable follows.
	p, err = scanOf(10, 3, true, even, position(t, p.Next), &fetched).Run()
	if err != nil || !slices.Equal(p.Rows, []int{3, 1}) || p.Next != "" {
		t.Fatalf("the last page: %+v %v", p, err)
	}
	// A full page whose remaining rows are all left out has no Next either: the rows left out do
	// not show as a further page.
	p, err = scanOf(10, 3, true, func(r int) bool { return r < 8 }, nil, &fetched).Run()
	if err != nil || !slices.Equal(p.Rows, []int{10, 9, 8}) || p.Next != "" {
		t.Fatalf("a page followed only by rows left out: %+v %v", p, err)
	}
	// Nothing readable at all, within the bound: an empty page without a Next.
	p, err = scanOf(10, 3, true, func(int) bool { return true }, nil, &fetched).Run()
	if err != nil || len(p.Rows) != 0 || p.Next != "" {
		t.Fatalf("nothing readable: %+v %v", p, err)
	}
}

// The bound: a scan reads at most ScanRounds rounds of Size rows. A page it could not fill is
// returned as it is with a Next that names its last entry, so that the next read goes on from
// there; a scan that found no readable row names the last row it scanned, and the reads that
// follow reach the readable rows beyond it without ever repeating or missing one.
func TestScanIsBounded(t *testing.T) {
	const size, n = 2, 100
	readable := func(r int) bool { return r == 95 || r <= 3 } // 95, then nothing until 3, 2, 1
	refused := func(r int) bool { return !readable(r) }
	fetched := 0
	p, err := scanOf(n, size, true, refused, nil, &fetched).Run()
	if err != nil || !slices.Equal(p.Rows, []int{95}) || position(t, p.Next).ID != "r95" || fetched != ScanRounds {
		t.Fatalf("the first read: %+v %v after %d fetches", p, err, fetched)
	}
	got, reads := slices.Clone(p.Rows), 1
	for p.Next != "" {
		fetched = 0
		before := p.Next
		if p, err = scanOf(n, size, true, refused, position(t, p.Next), &fetched).Run(); err != nil || fetched > ScanRounds {
			t.Fatalf("read %d: %v after %d fetches", reads, err, fetched)
		}
		if len(p.Rows) == 0 && p.Next != "" && position(t, p.Next).At.Unix() != position(t, before).At.Unix()-int64(ScanRounds*size) {
			t.Fatalf("an empty bounded scan moved from %s to %s", position(t, before).ID, position(t, p.Next).ID)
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
