package kernel

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A list query returns the objects a caller sees, most recently changed first, a page at a time.
// The order is (changed at, ID), both descending, and a page's cursor names the last entry it
// returned: the next page holds the entries strictly after it in that order. An object that
// changes between two pages moves to the front, so a reader that pages through a changing list
// may meet it twice or miss it; a list is a worklist, not a snapshot.
const (
	DefaultListPage = 50  // entries of a page when the query names no limit
	MaxListPage     = 200 // most entries of one page
)

// ErrInvalidCursor reports a list cursor this package did not issue.
var ErrInvalidCursor = errors.New("kernel: invalid list cursor")

// ListCursor is a position in a list: the entry changed at At with identifier ID.
type ListCursor struct {
	At time.Time
	ID string
}

// String is the cursor as a query parameter: opaque to the caller, URL-safe.
func (c ListCursor) String() string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(Instant(c.At).UnixMicro(), 10) + ":" + c.ID))
}

// ParseListCursor reads a cursor String returned. The empty string is not a cursor: a query
// without one starts at the first entry.
func ParseListCursor(s string) (ListCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return ListCursor{}, ErrInvalidCursor
	}
	micros, id, found := strings.Cut(string(raw), ":")
	at, err := strconv.ParseInt(micros, 10, 64)
	if !found || err != nil || !ValidIdentifier(id) {
		return ListCursor{}, ErrInvalidCursor
	}
	c := ListCursor{At: time.UnixMicro(at).UTC(), ID: id}
	// A time no stored row can have is not a position: the years 1 to 9999 are what a contract's
	// timestamp can say, and what the database compares without an error.
	if y := c.At.Year(); y < 1 || y > 9999 {
		return ListCursor{}, ErrInvalidCursor
	}
	if c.String() != s {
		return ListCursor{}, ErrInvalidCursor
	}
	return c, nil
}

// ListSize is the number of entries a page with this limit holds: the limit, or DefaultListPage
// when it is 0. A valid limit is 0 to MaxListPage.
func ListSize(limit int) int {
	if limit == 0 {
		return DefaultListPage
	}
	return limit
}

// ListPosition checks the paging of a list query and returns the position after names, nil when
// after is empty. field is the offending member, "after" or "limit", when the paging is not valid.
func ListPosition(after string, limit int) (pos *ListCursor, field string) {
	if limit < 0 || limit > MaxListPage {
		return nil, "limit"
	}
	if after == "" {
		return nil, ""
	}
	c, err := ParseListCursor(after)
	if err != nil {
		return nil, "after"
	}
	return &c, ""
}

// MaxSearchText is the most characters a list query's search text holds.
const MaxSearchText = 64

// ValidSearchText reports whether s can be a list query's search text: 1 to MaxSearchText
// characters, none of them a control character, with something other than space.
func ValidSearchText(s string) bool {
	n := 0
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
		n++
	}
	return n >= 1 && n <= MaxSearchText && strings.TrimSpace(s) != ""
}

// ListFilter is one text filter of a list query: its value, the member it is refused at, and what a value must be.
type ListFilter struct {
	Value, Path string
	OK          func(string) bool
}

// Filter returns the filter that is refused at path when value is set and not ok.
func Filter(value, path string, ok func(string) bool) ListFilter {
	return ListFilter{Value: value, Path: path, OK: ok}
}

// OneOf is the check of a filter that takes one of a closed set.
func OneOf(values ...string) func(string) bool {
	return func(s string) bool { return slices.Contains(values, s) }
}

// CheckList checks the filters of a list query that are set, then its paging, and refuses the first that is not
// valid at its member (SCHEMA_INVALID).
func CheckList(after string, limit int, filters ...ListFilter) error {
	for _, f := range filters {
		if f.Value != "" && !f.OK(f.Value) {
			return Reject(CodeSchemaInvalid, f.Path, "")
		}
	}
	if _, field := ListPosition(after, limit); field != "" {
		return Reject(CodeSchemaInvalid, "/"+field, "")
	}
	return nil
}

// ListPeriod reads the bounds of a list query's period, UTC timestamps: from (included) and until (excluded), nil
// when not set. A bound that is no timestamp is refused at its member, a period that holds nothing at until.
func ListPeriod(from, until string) (f, u *time.Time, err error) {
	for _, b := range []struct {
		text, path string
		at         **time.Time
	}{{from, "/from", &f}, {until, "/until", &u}} {
		if b.text == "" {
			continue
		}
		t, err := ParseTimestamp(b.text)
		if err != nil {
			return nil, nil, Reject(CodeSchemaInvalid, b.path, "UTC timestamp")
		}
		t = Instant(t)
		*b.at = &t
	}
	if f != nil && u != nil && !f.Before(*u) {
		return nil, nil, Reject(CodeSchemaInvalid, "/until", "after from")
	}
	return f, u, nil
}

// MaxAsked is the most objects a read of names or numbers is asked for at once.
const MaxAsked = 100

// CheckAsked checks the IDs of a read that is asked for several objects at once: 1 to most identifiers, none of them
// twice. Anything else is refused at path (SCHEMA_INVALID).
func CheckAsked(ids []string, most int, path string) error {
	ok := len(ids) >= 1 && len(ids) <= most
	for i := 0; ok && i < len(ids); i++ {
		ok = ValidIdentifier(ids[i]) && !slices.Contains(ids[:i], ids[i])
	}
	if !ok {
		return Reject(CodeSchemaInvalid, path, fmt.Sprintf("1 to %d IDs, each once", most))
	}
	return nil
}
