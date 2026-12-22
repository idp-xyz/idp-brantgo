package api

import (
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list queries (S7-06 read models): a page of the supplier RFQs, the supplier offers or the
// purchase terms the caller sees, most recently changed first (kernel.ListCursor), audited under sup.read. Each is
// seen as its read by ID decides it; the data scope is applied in the query. The first two are
// what a comparison of the offers made for one customer RFQ is built from.

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits
// and hyphens, not starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// SupplierRfqStatuses are the statuses a SupplierRfqQuery may name.
var SupplierRfqStatuses = []string{StatusDraft, StatusIssued, StatusClosed}

// OfferStatuses are the revision statuses an OfferQuery may name.
var OfferStatuses = []string{StatusDraft, StatusActive, StatusSuperseded, StatusWithdrawn, StatusDiscarded}

// PurchaseTermsStatuses are the revision statuses a PurchaseTermsQuery may name.
var PurchaseTermsStatuses = []string{StatusDraft, StatusActive, StatusSuperseded, StatusRetired, StatusDiscarded}

// SupplierRfqQuery asks for a page of supplier RFQs. RfqID narrows to the ones sent for one
// customer RFQ, SupplierID to one supplier's, Number to the one that has this formal number (S7-12).
// After is the Next of the previous page, empty for the first. Limit is 0 (kernel.DefaultListPage)
// to kernel.MaxListPage.
type SupplierRfqQuery struct {
	RfqID      string
	SupplierID string
	Status     string
	Number     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q SupplierRfqQuery) Validate() error {
	switch {
	case q.RfqID != "" && !kernel.ValidIdentifier(q.RfqID):
		return schema("/rfq_id")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.Status != "" && !slices.Contains(SupplierRfqStatuses, q.Status):
		return schema("/status")
	case q.Number != "" && !documentNumber.MatchString(q.Number):
		return schema("/number")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// SupplierRfqSummary is one supplier RFQ of a list. Lines is the number of customer RFQ lines it
// asks about. Number is its formal number, empty until it has one (SupplierRfqView).
type SupplierRfqSummary struct {
	SupplierRfqID string
	Number        string
	Status        string `enum:"draft,issued,closed"`
	RowVersion    int64
	RfqID         string
	SupplierID    string
	Lines         int
	OwnerActorID  string
	UpdatedAt     time.Time
}

// SupplierRfqPage is a page of a SupplierRfqQuery. Next is the After of the following page, empty on the last.
type SupplierRfqPage struct {
	SupplierRfqs []SupplierRfqSummary
	Next         string
}

// OfferQuery asks for a page of supplier offers. Status is the status of the offer's latest
// revision; RfqID and SupplierID are the customer RFQ and the supplier that revision names.
type OfferQuery struct {
	RfqID      string
	SupplierID string
	Status     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q OfferQuery) Validate() error {
	switch {
	case q.RfqID != "" && !kernel.ValidIdentifier(q.RfqID):
		return schema("/rfq_id")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.Status != "" && !slices.Contains(OfferStatuses, q.Status):
		return schema("/status")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// OfferSummary is one supplier offer of a list. Status, RfqID, SupplierID, SupplierRfqID, the
// validity and Lines are those of the latest revision (LastRevision); ActiveRevision is the
// revision in force, 0 when none is. What the offer prices is in supplier_offer.get.
type OfferSummary struct {
	OfferID        string
	RootVersion    int64
	LastRevision   int64
	Status         string `enum:"draft,active,superseded,withdrawn,discarded"`
	ActiveRevision int64
	RfqID          string
	SupplierID     string
	SupplierRfqID  string
	ValidFrom      time.Time
	ValidUntil     time.Time
	Lines          int
	OwnerActorID   string
	UpdatedAt      time.Time
}

// OfferPage is a page of an OfferQuery. Next is the After of the following page, empty on the last.
type OfferPage struct {
	Offers []OfferSummary
	Next   string
}

// PurchaseTermsQuery asks for a page of purchase terms. Status is the status of the terms' latest
// revision; SupplierID is the supplier that revision names. Purchase terms name no customer RFQ.
type PurchaseTermsQuery struct {
	SupplierID string
	Status     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q PurchaseTermsQuery) Validate() error {
	switch {
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.Status != "" && !slices.Contains(PurchaseTermsStatuses, q.Status):
		return schema("/status")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// PurchaseTermsSummary is one set of purchase terms of a list. Status, SupplierID, the source
// offer, the validity with its mode and Lines are those of the latest revision (LastRevision);
// ActiveRevision is the revision in force, 0 when none is. What a draft does not state yet is
// empty. What the terms price is in purchase_terms.get.
type PurchaseTermsSummary struct {
	TermsID             string
	RootVersion         int64
	LastRevision        int64
	Status              string `enum:"draft,active,superseded,retired,discarded"`
	ActiveRevision      int64
	SupplierID          string
	SourceOfferID       string
	SourceOfferRevision int64
	ValidityMode        string `enum:"independent_validity,dependent_validity"`
	ValidFrom           time.Time
	ValidUntil          time.Time
	Lines               int
	OwnerActorID        string
	UpdatedAt           time.Time
}

// PurchaseTermsPage is a page of a PurchaseTermsQuery. Next is the After of the following page, empty on the last.
type PurchaseTermsPage struct {
	PurchaseTerms []PurchaseTermsSummary
	Next          string
}

// LogisticsOfferStatuses are the revision statuses a LogisticsOfferQuery may name.
var LogisticsOfferStatuses = OfferStatuses

// LogisticsOfferQuery asks for a page of logistics offers. Status is the status of the offer's latest revision;
// SupplierID is the forwarder, the party whose service role that revision names. Search keeps the offers whose ID,
// service code, origin or destination contains the text.
type LogisticsOfferQuery struct {
	SupplierID string
	Status     string
	Search     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q LogisticsOfferQuery) Validate() error {
	return kernel.CheckList(q.After, q.Limit, kernel.Filter(q.SupplierID, "/supplier_id", kernel.ValidIdentifier),
		kernel.Filter(q.Status, "/status", kernel.OneOf(LogisticsOfferStatuses...)),
		kernel.Filter(q.Search, "/q", kernel.ValidSearchText))
}

// LogisticsOfferSummary is one logistics offer of a list. Status, the forwarder with its service role, the service, the
// route (UN/LOCODE), the validity, Charges and Currencies are those of the latest revision (LastRevision);
// ActiveRevision is the revision in force, 0 when none is. Currencies are the codes of the currencies its charges are
// in, each once. What a draft does not state yet is empty. The charges are in logistics_offer.get.
type LogisticsOfferSummary struct {
	OfferID        string
	RootVersion    int64
	LastRevision   int64
	Status         string `enum:"draft,active,superseded,withdrawn,discarded"`
	ActiveRevision int64
	SupplierID     string
	ServiceRoleID  string
	ServiceCode    string
	Mode           string `enum:"sea,air,road,rail,courier"`
	Origin         string
	Destination    string
	ValidFrom      time.Time
	ValidUntil     time.Time
	Charges        int
	Currencies     []string
	OwnerActorID   string
	UpdatedAt      time.Time
}

// LogisticsOfferPage is a page of a LogisticsOfferQuery. Next is the After of the following page, empty on the last.
type LogisticsOfferPage struct {
	LogisticsOffers []LogisticsOfferSummary
	Next            string
}
