package postgres

import (
	"errors"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// readOn fills a page past the rows a filter leaves out, and is bounded: it first asks for what the page needs, then
// reads on a batch at a time until the page is full or the list ends, and never reads more than its bound of rows in
// one call — then it returns what it kept and where it stopped, and the pages that follow from there meet every kept
// row once. The list here is the numbers n down to 1; a row's position is its number.
func TestReadOnFillsAPageAndStopsAtItsBound(t *testing.T) {
	at := func(n int) kernel.ListCursor { return kernel.ListCursor{At: time.Unix(int64(n), 0).UTC(), ID: "row"} }
	list := func(total int, asked *[]int) func(after *kernel.ListCursor, n int) ([]int, error) {
		return func(after *kernel.ListCursor, n int) ([]int, error) {
			*asked = append(*asked, n)
			from := total
			if after != nil {
				from = int(after.At.Unix()) - 1
			}
			var out []int
			for i := from; i >= 1 && len(out) < n; i-- {
				out = append(out, i)
			}
			return out, nil
		}
	}
	every := func(k int) func(int) bool { return func(n int) bool { return n%k == 0 } }
	for _, c := range []struct {
		name        string
		total, want int
		batch, most int
		keep        func(int) bool
		kept        []int
		resume      int // the row the walk stopped at, 0 for none
		asked       []int
	}{
		{"nothing left out: one read answers", 10, 3, 4, 100, every(1), []int{10, 9, 8}, 0, []int{3}},
		{"the list ends within the first read", 2, 3, 4, 100, every(1), []int{2, 1}, 0, []int{3}},
		{"an empty list", 0, 3, 4, 100, every(1), nil, 0, []int{3}},
		{"a row left out: the rows after it fill the page", 10, 2, 4, 100, every(2), []int{10, 8}, 0, []int{2, 4}},
		{"the page is cut to what was asked", 10, 2, 4, 100, func(n int) bool { return n <= 8 }, []int{8, 7}, 0, []int{2, 4}},
		{"read on to the end of the list", 9, 3, 4, 100, every(5), []int{5}, 0, []int{3, 4, 4}},
		{"the bound: nothing kept, and where to go on", 100, 3, 4, 10, every(70), nil, 91, []int{3, 4, 3}},
		{"the bound with some rows kept", 100, 3, 4, 10, every(95), []int{95}, 91, []int{3, 4, 3}},
		{"the bound met at the last row still names where to go on", 10, 3, 4, 10, every(50), nil, 1, []int{3, 4, 3}},
		{"a bound below the page", 100, 5, 4, 2, every(1), []int{100, 99}, 99, []int{2}},
	} {
		var asked []int
		kept, resume, err := readOn(c.want, c.batch, c.most, nil, list(c.total, &asked), c.keep, at)
		stopped := 0
		if resume != nil {
			stopped = int(resume.At.Unix())
		}
		if err != nil || !slices.Equal(kept, c.kept) || stopped != c.resume || !slices.Equal(asked, c.asked) {
			t.Errorf("%s: kept %v, stopped at %d after reads of %v (%v); want %v, %d, %v", c.name, kept, stopped, asked, err, c.kept, c.resume, c.asked)
		}
	}

	// Pages of two over 2,500 rows of which every 700th is kept, bounded at 1,000 rows a call: every kept row is met
	// once, in order, and no call reads more than 1 + 1000/200 times.
	var met []int
	var after *kernel.ListCursor
	for calls := 0; ; calls++ {
		var asked []int
		kept, resume, err := readOn(3, 200, 1000, after, list(2500, &asked), every(700), at)
		if err != nil || len(asked) > 6 || calls > 10 {
			t.Fatalf("call %d: reads %v (%v)", calls, asked, err)
		}
		page := kept
		switch {
		case len(kept) > 2: // one more than the page: the next page starts after its last entry
			page = kept[:2]
			position := at(page[1])
			after = &position
		case resume != nil:
			after = resume
		default:
			after = nil
		}
		met = append(met, page...)
		if after == nil {
			break
		}
	}
	if !slices.Equal(met, []int{2100, 1400, 700}) {
		t.Errorf("the pages met %v", met)
	}

	failed := errors.New("read failed")
	if _, _, err := readOn(3, 4, 100, nil, func(*kernel.ListCursor, int) ([]int, error) { return nil, failed }, every(1), at); !errors.Is(err, failed) {
		t.Errorf("a failed read answers %v", err)
	}
}

// The bounds the certificate list reads on with, and the three cases of a certificate it does not verify.
func TestCertificateListBoundsAndCases(t *testing.T) {
	if certificateBatch != 200 || certificateWalk != 1000 {
		t.Fatalf("batches of %d up to %d rows", certificateBatch, certificateWalk)
	}
	if !(CertificateFilter{Market: "DE"}).byRevision() || !(CertificateFilter{ObjectKind: "shipment"}).byRevision() ||
		!(CertificateFilter{ObjectID: "lot.1"}).byRevision() || (CertificateFilter{Kind: "certificate_of_origin", Number: "N", Search: "q"}).byRevision() {
		t.Fatal("market, object kind and object ID are what a revision states; kind, number and search the certificate's own row")
	}
}
