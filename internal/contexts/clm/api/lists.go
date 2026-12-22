package api

import (
	"context"
	"regexp"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list of claims (S7-12 follow-up, ADR-BR-NUM-007): a page of the claims the caller sees,
// audited as claim.list under clm.read. A claim is seen as claim.get decides it — its owner within
// the caller's data scope — and the data scope is applied in the query. The page is ordered by the
// claim's opening, most recent first (kernel.ListCursor on (opened at, ID)): the claim row stores no
// time of a later change before it is closed, and its opening never changes, so a claim that moves
// on keeps its place. An entry states what the stored rows hold and computes nothing.

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits
// and hyphens, not starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// ClaimListQuery asks for a page of claims. Status is open or closed (SM-CLM-CLAIM). OrderID narrows
// to the claims on one sales order, CustomerID to one customer's, ShipmentID to those on one
// shipment, Number to the claim that has this formal number. Search keeps those whose ID or number
// contains the text, whatever its case. After is the Next of the previous page, empty for the first.
// Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type ClaimListQuery struct {
	Status     string
	OrderID    string
	CustomerID string
	ShipmentID string
	Number     string
	Search     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q ClaimListQuery) Validate() error {
	switch {
	case q.Status != "" && q.Status != StatusOpen && q.Status != StatusClosed:
		return schema("/status")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.CustomerID != "" && !kernel.ValidIdentifier(q.CustomerID):
		return schema("/customer_id")
	case q.ShipmentID != "" && !kernel.ValidIdentifier(q.ShipmentID):
		return schema("/shipment_id")
	case q.Number != "" && !documentNumber.MatchString(q.Number):
		return schema("/number")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ClaimSummary is one claim of a list: the claim as claim.get shows it, without its evidence, its
// returns and the remedy's reason. Number is its formal number, empty for a claim opened before
// claims were numbered. RemedyKind and RemedyAmountMinor (integer minor units of Currency, which has
// MinorUnits; "0" for a kind that moves no money) are the remedy decided, empty while none is. ClosedAt is empty while the
// claim is open. OpenedAt is the order of the list.
type ClaimSummary struct {
	ClaimID           string
	Number            string
	Status            string `enum:"open,closed"`
	RowVersion        int64
	OrderID           string
	CustomerID        string
	ShipmentID        string
	ShipmentLineID    string
	OrderLineID       string
	SkuID             string
	ShippedQuantity   string
	UnitID            string
	Currency          string
	MinorUnits        int
	Reason            string
	RemedyKind        string `enum:"credit_note,refund,reject,reshipment_ref,rework_ref"`
	RemedyAmountMinor string
	OpenedBy          kernel.ActorRef
	OwnerActorID      string
	OpenedAt          time.Time
	ClosedAt          time.Time
}

// ClaimPage is a page of a ClaimListQuery. Next is the After of the following page, empty on the
// last.
type ClaimPage struct {
	Claims []ClaimSummary
	Next   string
}

// ListQueries are CLM's audited list reads (clm.read).
type ListQueries interface {
	// ListClaims is audited as claim.list.
	ListClaims(ctx context.Context, q ClaimListQuery) (ClaimPage, error)
}
