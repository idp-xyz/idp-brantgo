package glexport

import (
	"fmt"
	"testing"
	"time"

	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/fundrecord"
	"go.idp.xyz/idp-brant/internal/kernel"
)

func by(id string, at time.Time) fundrecord.Act {
	return fundrecord.Act{By: kernel.ActorRef{Kind: kernel.ActorHuman, ID: id}, Epoch: 1, At: at}
}

func receipts(t *testing.T, n int) []Fact {
	t.Helper()
	var out []Fact
	for i := range n {
		out = append(out, recorded(SourceFund, fmt.Sprintf("FR-%05d", i), day, Movement{Kind: MoveReceipt, Party: "customer.a", BankAccount: "bank.cny",
			Amount: money(t, cny, "1.00")}))
	}
	return out
}

func prepared(t *testing.T, n int) *Batch {
	t.Helper()
	b, err := Prepare("GL-1", shanghai(t), everyAccount(), nil, day, day.AddDate(0, 1, 0), receipts(t, n), nil, by("human.treasury", day.AddDate(0, 1, 1)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// gl_export.prepare: an empty period and one with more than MaxVouchers are refused; the vouchers are numbered within
// the batch and hashed.
func TestPrepare(t *testing.T) {
	for n, want := range map[int]string{0: "GL_PERIOD_EMPTY /args/from", MaxVouchers + 1: "INVALID_KNOWN_VALUE /args/until"} {
		_, err := Prepare("GL-1", shanghai(t), everyAccount(), nil, day, day.AddDate(0, 1, 0), receipts(t, n), nil, by("human.treasury", day))
		if got := refused(err); got != want {
			t.Errorf("%d facts: %s, want %s", n, got, want)
		}
	}
	b := prepared(t, 3)
	if b.Status != StatusPrepared || b.Version != 1 || len(b.Vouchers) != 3 || b.Vouchers[2].ID != "GL-1:0003" || len(b.ContentHash) != 64 {
		t.Fatalf("%+v", b)
	}
	again, other := prepared(t, 3), prepared(t, 2)
	if again.ContentHash != b.ContentHash || other.ContentHash == b.ContentHash {
		t.Fatal("the content hash is of the vouchers")
	}
	again.Vouchers[1].Lines[0].Missing = []string{DimensionOrder}
	if h, err := ContentHash(again.Vouchers); err != nil || h == b.ContentHash {
		t.Fatalf("a changed line hashes alike (%v)", err)
	}
}

// SM-STL-GL-EXPORT: a prepared batch is discarded, or released by someone other than its preparer; a released one takes
// the ledger's numbers and is posted with the last.
func TestBatchStates(t *testing.T) {
	later := day.AddDate(0, 1, 2)
	b := prepared(t, 1)
	if got := refused(b.Release(by("human.treasury", later))); got != "INDEPENDENT_REVIEW_REQUIRED /args/batch_id" {
		t.Fatal(got)
	}
	if _, err := b.RecordPosted([]Numbered{{"GL-1:0001", "记-1", "2026-12-31"}}, by("human.treasury", later)); refused(err) != "INVALID_STATE /args/batch_id" {
		t.Fatal(err)
	}
	if err := b.Discard(by("human.treasury", later)); err != nil || b.Status != StatusDiscarded || b.Version != 2 || b.Discarded == nil {
		t.Fatalf("%v %+v", err, b)
	}
	if got := refused(b.Release(by("human.credit", later))); got != "INVALID_STATE /args/batch_id" {
		t.Fatal(got)
	}
	b = prepared(t, 1)
	if err := b.Release(by("human.credit", later)); err != nil || b.Status != StatusReleased || b.Version != 2 || b.Released == nil {
		t.Fatalf("%v %+v", err, b)
	}
	if got := refused(b.Discard(by("human.treasury", later))); got != "INVALID_STATE /args/batch_id" {
		t.Fatal(got)
	}
}

// gl_export.record_posted: each voucher takes the ledger's number once; the same number again changes nothing, another
// is refused, and so are a voucher of another batch and a date in the future (in the profile's time zone).
func TestRecordPosted(t *testing.T) {
	at := time.Date(2027, 1, 4, 17, 0, 0, 0, time.UTC) // the 5th in Shanghai
	b := prepared(t, 2)
	if err := b.Release(by("human.credit", at)); err != nil {
		t.Fatal(err)
	}
	record := func(in ...Numbered) (int, string) {
		vs, err := b.RecordPosted(in, by("human.treasury", at))
		if err != nil {
			return 0, refused(err)
		}
		return len(vs), fmt.Sprint(b.Status, " ", b.Version, " ", b.PostedCount())
	}
	for i, c := range []struct {
		in   []Numbered
		n    int
		want string
	}{
		{[]Numbered{{"GL-1:0001", "记-1", "2026-12-31"}}, 1, "released 3 1"},
		{[]Numbered{{"GL-1:0001", "记-1", "2026-12-31"}}, 0, "released 3 1"},
		{[]Numbered{{"GL-1:0001", "记-2", "2026-12-31"}}, 0, "INVALID_STATE /args/vouchers/0/external_number"},
		{[]Numbered{{"GL-1:0001", "记-1", "2026-12-30"}}, 0, "INVALID_STATE /args/vouchers/0/external_number"},
		{[]Numbered{{"GL-1:0002", "记-2", "2027-01-06"}}, 0, "INVALID_KNOWN_VALUE /args/vouchers/0/posted_on"},
		{[]Numbered{{"GL-2:0002", "记-2", "2026-12-31"}}, 0, "REFERENCE_INVALID /args/vouchers/0/voucher_id"},
		{[]Numbered{{"GL-1:0001", "记-1", "2026-12-31"}, {"GL-1:0002", "记-1", "2027-01-05"}}, 1, "posted 4 2"},
		{[]Numbered{{"GL-1:0002", "记-1", "2027-01-05"}}, 0, "posted 4 2"},
	} {
		if n, got := record(c.in...); n != c.n || got != c.want {
			t.Errorf("%d %v: %d %s, want %d %s", i, c.in, n, got, c.n, c.want)
		}
	}
	if h, err := ContentHash(b.Vouchers); err != nil || h != b.ContentHash || b.Posted == nil {
		t.Fatalf("the ledger's numbers are no content: %v %+v", err, b.Posted)
	}
}
