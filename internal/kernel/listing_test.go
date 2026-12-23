package kernel

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestListCursorRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 26, 3, 4, 5, 123456789, time.FixedZone("x", 8*3600))
	c := ListCursor{At: at, ID: "rfq.2026-0001"}
	got, err := ParseListCursor(c.String())
	if err != nil {
		t.Fatal(err)
	}
	// Stored instants are UTC microseconds, so the cursor carries exactly that.
	if !got.At.Equal(Instant(at)) || got.ID != c.ID || got.String() != c.String() {
		t.Fatalf("round trip %+v, want %+v", got, c)
	}
}

func TestParseListCursorRefusesWhatItDidNotIssue(t *testing.T) {
	valid := ListCursor{At: time.Unix(1, 0), ID: "a"}.String()
	for _, s := range []string{"", "!", "YQ", valid + "A", valid[:len(valid)-1],
		ListCursor{At: time.Unix(1, 0), ID: "has space"}.String()} {
		if _, err := ParseListCursor(s); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

func TestListSize(t *testing.T) {
	if ListSize(0) != DefaultListPage || ListSize(7) != 7 {
		t.Fatal("list size")
	}
}

// A cursor whose time is outside the years 1 to 9999 was not issued for a stored row: it is refused
// here, where the query would otherwise fail in the database (review of the list reads, 2026-12-16).
func TestParseListCursorRefusesATimeNoRowHas(t *testing.T) {
	for _, at := range []time.Time{time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(294277, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(0, 12, 31, 23, 59, 59, 0, time.UTC), time.Date(-4800, 1, 1, 0, 0, 0, 0, time.UTC), time.UnixMicro(1<<62 + 1)} {
		forged := ListCursor{At: at, ID: "a"}.String()
		if _, err := ParseListCursor(forged); !errors.Is(err, ErrInvalidCursor) {
			t.Errorf("%s (%v): %v", forged, at, err)
		}
		if pos, field := ListPosition(forged, 0); pos != nil || field != "after" {
			t.Errorf("ListPosition(%v) = %v, %q", at, pos, field)
		}
	}
	for _, at := range []time.Time{time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(9999, 12, 31, 23, 59, 59, 999999000, time.UTC)} {
		if c, err := ParseListCursor(ListCursor{At: at, ID: "a"}.String()); err != nil || !c.At.Equal(at) {
			t.Errorf("%v: %v %v", at, c, err)
		}
	}
}

// A read of several objects by ID takes 1 to its most identifiers, each once: a request that asks for nothing, for too
// many or for one twice is a client's mistake, and its answer says at which parameter and what is taken.
func TestCheckAsked(t *testing.T) {
	ids := make([]string, MaxAsked+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("party.%d", i)
	}
	for _, asked := range [][]string{ids[:1], ids[:MaxAsked]} {
		if err := CheckAsked(asked, MaxAsked, "/id"); err != nil {
			t.Errorf("%d IDs: %v", len(asked), err)
		}
	}
	for _, asked := range [][]string{nil, ids, {"a", ""}, {"a", "b c"}, {"a", "b", "a"}} {
		rej, ok := AsRejection(CheckAsked(asked, MaxAsked, "/id"))
		if !ok || rej.Code != CodeSchemaInvalid || rej.Fields[0].Path != "/id" || rej.Fields[0].Reason != "1 to 100 IDs, each once" {
			t.Errorf("%d IDs %.3v: %+v", len(asked), asked, rej)
		}
	}
}
