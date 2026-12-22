// Package registration is what a company says of another company of its group: that it trades with it, and which side
// it takes (S8-02, ICO-AGG-Counterpart, SM-ICO-COUNTERPART, ICO-INV-001).
package registration

// Kinds of the messages about a registration. The object is the company that is registered.
const (
	KindRegistered = "counterpart.registered" // Said: it was opened, or opened again with another side
	KindClosed     = "counterpart.closed"     // Said
)

// Kinds are all of them. They are said while the other company has not registered this one, or no longer: nothing else
// is.
var Kinds = []string{KindRegistered, KindClosed}

// States of a registration (SM-ICO-COUNTERPART).
const (
	Open   = "open"
	Closed = "closed"
)

// Sides a company takes with a counterpart.
const (
	Sells = "sells" // it sells to the counterpart
	Buys  = "buys"  // it buys from it
	Both  = "both"
)

// Said is what a company tells its counterpart of its registration: how many times it changed, and its side.
type Said struct {
	Version int64  `json:"version"`
	Side    string `json:"side"`
}

// Opposite returns what the counterpart does when a company does side: sells or buys.
func Opposite(side string) string {
	if side == Sells {
		return Buys
	}
	return Sells
}

// Does reports whether a registration of side covers act: sells or buys.
func Does(side, act string) bool { return side == act || side == Both }
