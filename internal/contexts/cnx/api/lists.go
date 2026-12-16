package api

import (
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of declaration cases, document bundles and certificate results (the workbench's page 报关; owner
// 2026-12-15): a page of the company's objects, audited under cnx.read as declaration_case.list,
// document_bundle.list and certificate.list. Until then each returned every object of the company at once.
//
// These three objects are company-wide, as their reads by ID are: every holder of cnx.read in the company reads
// them, whatever its data scope, so a page is narrowed by the company alone. A page is ordered by the time the
// object's row last changed, most recent first (kernel.ListCursor on (updated at, ID)): a declaration case changes
// with every version, confirmation, submission and receipt, a bundle with every check and reconciliation, a
// certificate with every revision. An entry states what the stored rows hold; a certificate's State is what its
// current revision's validity says at CheckedAt, as certificate.get states it. No list verifies anything of a case or
// a bundle; the certificate list verifies each certificate's current revision, and lists one it cannot verify as not
// intact instead of failing.

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits and hyphens, not
// starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// MarketPattern is the form of the certificate list's market filter: a two-letter market code, upper case; the
// transport states it as the parameter's pattern (review of stl-read-followups).
const MarketPattern = `^[A-Z]{2}$`

var marketCode = regexp.MustCompile(MarketPattern)

// The values a closed filter of a list query may name, each the set its Validate accepts; the transport states them as
// the enums of the contract (stl-read-followups). A certificate's kinds are CertificateKinds.
var (
	DeclarationStatuses = []string{DeclarationDraft, DeclarationConfirmed, DeclarationSubmitted, DeclarationUnknown, DeclarationReceived,
		DeclarationAccepted, DeclarationReleased, DeclarationRejected, DeclarationAmended, DeclarationWithdrawn, DeclarationNotReceived}
	BundleStatuses         = []string{BundleIncomplete, BundleComplete}
	CertificateObjectKinds = []string{ObjectSkuSpec, ObjectExportLot, ObjectShipment}
)

// listFilter is one filter of a list query: its value, the member it is refused at, and what a value must be.
type listFilter struct {
	value, path string
	ok          func(string) bool
}

func oneOf(values []string) func(string) bool {
	return func(s string) bool { return slices.Contains(values, s) }
}

// checkList checks the filters that are set, then the period from (included) to until (excluded) of UTC timestamps
// — one that holds nothing is refused at /until — then the paging.
func checkList(after string, limit int, from, until string, filters ...listFilter) error {
	for _, f := range filters {
		if f.value != "" && !f.ok(f.value) {
			return schema(f.path)
		}
	}
	if _, _, err := listPeriod(from, until); err != nil {
		return err
	}
	if _, field := kernel.ListPosition(after, limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

func listPeriod(from, until string) (f, u *time.Time, err error) {
	bound := func(s, path string) (*time.Time, error) {
		if s == "" {
			return nil, nil
		}
		t, err := kernel.ParseTimestamp(s)
		if err != nil {
			return nil, schema(path)
		}
		at := kernel.Instant(t)
		return &at, nil
	}
	if f, err = bound(from, "/from"); err != nil {
		return nil, nil, err
	}
	if u, err = bound(until, "/until"); err != nil {
		return nil, nil, err
	}
	if f != nil && u != nil && !f.Before(*u) {
		return nil, nil, schema("/until")
	}
	return f, u, nil
}

// DeclarationListQuery asks for a page of declaration cases. Status is a case's (SM-CNX-DECLARATION). ShipmentID,
// ExportLotID and OrderID narrow to the cases of one shipment, export lot or sales order; Number to the case that
// has this formal number of ours (customs' own number is DeclarationNumber on the entry, found with Search). From
// (included) and Until (excluded) bound when the case was opened (UTC timestamps). Search keeps those whose ID, our
// number or customs' declaration number contains the text, whatever its case. After is the Next of the previous
// page, empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type DeclarationListQuery struct {
	Status      string
	ShipmentID  string
	ExportLotID string
	OrderID     string
	Number      string
	From        string
	Until       string
	Search      string
	After       string
	Limit       int
}

// Validate checks the closed contract.
func (q DeclarationListQuery) Validate() error {
	return checkList(q.After, q.Limit, q.From, q.Until, listFilter{q.Status, "/status", oneOf(DeclarationStatuses)},
		listFilter{q.ShipmentID, "/shipment_id", kernel.ValidIdentifier}, listFilter{q.ExportLotID, "/export_lot_id", kernel.ValidIdentifier},
		listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier}, listFilter{q.Number, "/number", documentNumber.MatchString},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q DeclarationListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// DeclarationPage is a page of a DeclarationListQuery. Next is the After of the following page, empty on the last.
type DeclarationPage struct {
	DeclarationCases []DeclarationSummary
	Next             string
}

// BundleListQuery asks for a page of document bundles. Status is incomplete or complete. ExportLotID narrows to the
// bundle of one export lot, OrderID to those of one sales order. From (included) and Until (excluded) bound when the
// bundle was opened (UTC timestamps). Search keeps those whose ID or export lot contains the text. After and Limit
// page as on every list.
type BundleListQuery struct {
	Status      string
	ExportLotID string
	OrderID     string
	From        string
	Until       string
	Search      string
	After       string
	Limit       int
}

// Validate checks the closed contract.
func (q BundleListQuery) Validate() error {
	return checkList(q.After, q.Limit, q.From, q.Until, listFilter{q.Status, "/status", oneOf(BundleStatuses)},
		listFilter{q.ExportLotID, "/export_lot_id", kernel.ValidIdentifier}, listFilter{q.OrderID, "/order_id", kernel.ValidIdentifier},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q BundleListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// BundlePage is a page of a BundleListQuery. Next is the After of the following page, empty on the last.
type BundlePage struct {
	DocumentBundles []BundleSummary
	Next            string
}

// CertificateListQuery asks for a page of certificate results. Kind is a certificate's; Market the two-letter market
// of its current revision; ObjectKind (sku_spec, export_lot, shipment) and ObjectID the object its current revision
// names (a certificate of SKU specifications names no ID); Number the issuer's number of its current revision, exact
// (a certificate takes no number of ours). Search keeps those whose ID, issuer's number or issuer contains the text.
// A certificate that is not intact (CertificateSummary) is kept by Kind, Number and Search, which its own row
// answers, and by neither Market nor ObjectKind nor ObjectID, which only a revision states. After and Limit page as
// on every list; with Market, ObjectKind or ObjectID a page stops after 1,000 certificates read, so it may hold fewer
// entries than Limit, or none, and still have a Next.
type CertificateListQuery struct {
	Kind       string
	Market     string
	ObjectKind string
	ObjectID   string
	Number     string
	Search     string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q CertificateListQuery) Validate() error {
	return checkList(q.After, q.Limit, "", "", listFilter{q.Kind, "/kind", oneOf(CertificateKinds)},
		listFilter{q.Market, "/market", marketCode.MatchString}, listFilter{q.ObjectKind, "/object_kind", oneOf(CertificateObjectKinds)},
		listFilter{q.ObjectID, "/object_id", kernel.ValidIdentifier}, listFilter{q.Number, "/number", kernel.ValidSearchText},
		listFilter{q.Search, "/q", kernel.ValidSearchText})
}

// CertificatePage is a page of a CertificateListQuery. Next is the After of the following page, empty on the last.
type CertificatePage struct {
	Certificates []CertificateSummary
	Next         string
}
