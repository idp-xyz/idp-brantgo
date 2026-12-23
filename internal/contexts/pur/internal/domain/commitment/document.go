package commitment

import (
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// RevisionHash returns the hash of what the commitment buys at the revision in force: the draft's at revision 1, the
// applied change's document's after; "" once it is cancelled, which buys nothing.
func (c *Commitment) RevisionHash() string {
	if r := c.Current(); r != nil {
		return r.DocumentHash
	}
	return c.DraftHash
}

// Sendable reports whether the paper of the revision in force may be sent at instant now: the order is issued or
// confirmed, or approved with its approval still valid.
func (c *Commitment) Sendable(now time.Time) bool {
	return IsOpen(c.Status) || c.Status == StatusApproved && c.State(kernel.Instant(now)) == StatusApproved
}

// Documentable decides whether a document of revision may be made of the commitment at instant now, before anything
// upstream is asked, in this order: a cancelled commitment has no more documents (INVALID_STATE); the revision is the
// one in force (REFERENCE_STALE); the draft is the bound one (REFERENCE_INVALID); and one that is not issued yet could
// be issued now (Issuable: the paper leaves the house before anybody records that it was sent).
func (c *Commitment) Documentable(revision int64, d Draft, now time.Time, qualified bool) error {
	switch {
	case c.Status == StatusCancelled:
		return fail(kernel.CodeInvalidState, "/args/commitment_id", "The purchase order is cancelled; its documents are read only")
	case revision != c.Revision:
		return fail(CodeReferenceStale, "/args/revision", "The commitment is at revision "+itoa(c.Revision))
	case IsOpen(c.Status):
		return c.intact(d)
	}
	return c.Issuable(c.RowVersion, d, now, qualified)
}

// CameIntoForce is when revision of the commitment began to count for the supplier: when the order was sent, for
// revision 1, and when its change was applied after; zero for one that did not.
func (c *Commitment) CameIntoForce(revision int64) time.Time {
	if revision == 1 && c.Issue != nil {
		return c.Issue.SentAt
	}
	for _, r := range c.Revisions {
		if r.Number == revision {
			return r.At
		}
	}
	return time.Time{}
}
