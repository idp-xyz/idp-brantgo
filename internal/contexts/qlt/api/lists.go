package api

import (
	"context"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of inspections and quality releases (the workbench's page 检验与放行): a page of the
// objects the caller sees, audited as inspection.list and quality_release.list under qlt.read.
//
// What a caller sees at all is what its read by ID does not answer NOT_FOUND for: the owner within
// the caller's data scope, applied in the query. The read by ID then asks, before its transaction,
// whether the caller still reads the subject where it lives (PUR, or MFG for a subcontract
// operation) and, for an inspection, its standard and every source it cites in EVD, and refuses
// when not. The list asks the same for the rows it scans, and what it does with a row the read by
// ID would refuse — or whose subject's owner answers a refusal (manufacturing switched off) —
// depends on the query:
//
//   - Without a filter the row is listed with Restricted true and nothing but what identifies it:
//     its ID, its owner and the time the list is ordered by, as a cost snapshot is
//     (cost_snapshot.list).
//   - With any filter (anything but After and Limit; Search is a filter) the row is not listed at
//     all: a row the caller may not read matches no filter, or every filter value would tell the
//     caller that value of it. The page is filled from the rows that follow, within a bound
//     (listquery.Scan): a page shorter than its limit that has a Next means that matching rows
//     were left out.
//
// The page is read again by ID in the audited read: a row that left the caller's sight or the
// filter meanwhile is not in the answer, and an inspection that changed meanwhile is restricted.
//
// A question that could not be asked at all (the subject's owner or EVD failed or timed out) is
// not a refusal: the list fails, filtered or not, and the caller asks again.
//
// Inspections are ordered by their record and releases by their grant, most recent first: neither
// row stores a time of its last change, and both times never change, so an inspection that is
// disposed of or superseded and a release that is revoked keep their place. An entry states what
// the stored row holds and computes nothing: no state derived from the clock (not_yet_valid,
// expired), no totals of a subject.

// The audited names of the pages of inspections and of quality releases.
const (
	CommandListInspections = "inspection.list"
	CommandListReleases    = "quality_release.list"
	CommandListSubjects    = "inspection_subject.list"
)

// documentNumber is the form of a document number POL issues: 1 to 64 upper-case letters, digits
// and hyphens, not starting with a hyphen.
var documentNumber = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,63}$`)

// InspectionStatuses, ReleaseStatuses and SubjectKinds are the stored values a list query may name.
var (
	InspectionStatuses = []string{StatusRecorded, StatusDisposed, StatusSuperseded}
	ReleaseStatuses    = []string{StatusGranted, StatusRevoked}
	SubjectKinds       = []string{SubjectCommitmentLine, SubjectSubcontractOperation}
)

// subjectFilter checks the subject members of a list query: a kind QLT knows, identifiers, and a
// line only together with its subject.
func subjectFilter(kind, id, line string) string {
	switch {
	case kind != "" && !slices.Contains(SubjectKinds, kind):
		return "subject_kind"
	case id != "" && !kernel.ValidIdentifier(id):
		return "subject_id"
	case line != "" && (!kernel.ValidIdentifier(line) || id == ""):
		return "subject_line_id"
	}
	return ""
}

// InspectionListQuery asks for a page of inspections. Status is recorded, disposed or superseded;
// Nonconforming keeps the inspections that found a nonconforming quantity (with status recorded:
// those that await their disposition). SubjectKind, SubjectID and SubjectLineID keep the
// inspections of a kind of subject, of one subject (a purchase commitment, a subcontract) or of one
// line of it (SubjectLineID needs SubjectID); SupplierID and OrderID those of one supplier or sales
// order; Number the one that has this formal number. Search keeps those whose ID or number contains
// the text, whatever its case. From and Until bound the time of the inspection (inspected at), From
// included and Until not (UTC timestamps). After is the Next of the previous page, empty for the
// first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type InspectionListQuery struct {
	Status        string
	Nonconforming bool
	SubjectKind   string
	SubjectID     string
	SubjectLineID string
	SupplierID    string
	OrderID       string
	Number        string
	Search        string
	From          string
	Until         string
	After         string
	Limit         int
}

// Validate checks the closed contract.
func (q InspectionListQuery) Validate() error {
	if field := subjectFilter(q.SubjectKind, q.SubjectID, q.SubjectLineID); field != "" {
		return schema("/" + field)
	}
	switch {
	case q.Status != "" && !slices.Contains(InspectionStatuses, q.Status):
		return schema("/status")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.Number != "" && !documentNumber.MatchString(q.Number):
		return schema("/number")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, _, field := listPeriod(q.From, q.Until); field != "" {
		return schema("/" + field)
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// Period returns From and Until as instants, nil when not set. Validate has accepted them.
func (q InspectionListQuery) Period() (from, until *time.Time) {
	from, until, _ = listPeriod(q.From, q.Until)
	return from, until
}

// listPeriod checks the bounds of a period, From included and Until not, and returns them as
// instants, nil when not set. field is the offending member when the period is not valid: a bound
// that is no timestamp, or an empty period (until).
func listPeriod(from, until string) (f, u *time.Time, field string) {
	bound := func(s string) (*time.Time, bool) {
		if s == "" {
			return nil, true
		}
		t, err := kernel.ParseTimestamp(s)
		if err != nil {
			return nil, false
		}
		at := kernel.Instant(t)
		return &at, true
	}
	var ok bool
	if f, ok = bound(from); !ok {
		return nil, nil, "from"
	}
	if u, ok = bound(until); !ok {
		return nil, nil, "until"
	}
	if f != nil && u != nil && !f.Before(*u) {
		return nil, nil, "until"
	}
	return f, u, ""
}

// InspectionSummary is one inspection of a list: the stored row as inspection.get shows it, without
// its bindings' revisions and hashes, sampling plan, standard, report, evidence, disposition items
// and apparel checks. Number is its formal number, empty for an inspection recorded before
// inspections were numbered. The subject is the line SubjectLineID of SubjectID, of kind
// SubjectKind, as it was bound: supplier, sales order line, SKU and unit. InspectorActorID is our
// inspector (inspector kind internal), AgencyPartyID the external agency (external_agency).
// SupersedesInspectionID is the inspection it replaces, SupersededByInspectionID the one that
// replaced it. DisposedAt and SupersededAt are empty until then. RecordedAt is the order of the
// list. A Restricted entry states only InspectionID, OwnerActorID and RecordedAt.
type InspectionSummary struct {
	InspectionID             string
	Restricted               bool
	Number                   string
	Status                   string `enum:"recorded,disposed,superseded"`
	RowVersion               *int64
	SubjectKind              string `enum:"purchase_commitment_line,mfg_subcontract_operation"`
	SubjectID                string
	SubjectLineID            string
	SupplierID               string
	OrderID                  string
	OrderLineID              string
	SkuID                    string
	UnitID                   string
	InspectedQuantity        string
	ConformingQuantity       string
	NonconformingQuantity    string
	SamplingMethod           string `enum:"full,sample"`
	InspectorKind            string `enum:"internal,external_agency"`
	InspectorActorID         string
	AgencyPartyID            string
	InspectedAt              time.Time
	SupersedesInspectionID   string
	SupersededByInspectionID string
	OwnerActorID             string
	RecordedAt               time.Time
	DisposedAt               time.Time
	SupersededAt             time.Time
}

// InspectionPage is a page of an InspectionListQuery. Next is the After of the following page,
// empty on the last.
type InspectionPage struct {
	Inspections []InspectionSummary
	Next        string
}

// ReleaseListQuery asks for a page of quality releases. Status is granted or revoked. SubjectKind,
// SubjectID and SubjectLineID keep the releases of a kind of subject, of one subject or of one line
// of it (SubjectLineID needs SubjectID); SupplierID and OrderID those of one supplier or sales
// order; InspectionID those judged on that inspection. Search keeps those whose ID contains the
// text, whatever its case (a release has no formal number). After is the Next of the previous page,
// empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type ReleaseListQuery struct {
	Status        string
	SubjectKind   string
	SubjectID     string
	SubjectLineID string
	SupplierID    string
	OrderID       string
	InspectionID  string
	Search        string
	After         string
	Limit         int
}

// Validate checks the closed contract.
func (q ReleaseListQuery) Validate() error {
	if field := subjectFilter(q.SubjectKind, q.SubjectID, q.SubjectLineID); field != "" {
		return schema("/" + field)
	}
	switch {
	case q.Status != "" && !slices.Contains(ReleaseStatuses, q.Status):
		return schema("/status")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	case q.InspectionID != "" && !kernel.ValidIdentifier(q.InspectionID):
		return schema("/inspection_id")
	case q.Search != "" && !kernel.ValidSearchText(q.Search):
		return schema("/q")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// ReleaseSummary is one quality release of a list: the stored row as quality_release.get shows it,
// without its bindings' revisions and hashes, the quantities it was judged on, its evidence and its
// revocation's reason. Status is granted or revoked: whether a granted release is valid now is for
// the reader to see from ValidFrom and ValidUntil. ConcessionQuantity is what of Quantity was
// released by an approved concession ("0" when none). RevokedAt is empty unless it was revoked.
// GrantedAt is the order of the list. A Restricted entry states only ReleaseID, OwnerActorID and
// GrantedAt.
type ReleaseSummary struct {
	ReleaseID          string
	Restricted         bool
	Status             string `enum:"granted,revoked"`
	RowVersion         *int64
	SubjectKind        string `enum:"purchase_commitment_line,mfg_subcontract_operation"`
	SubjectID          string
	SubjectLineID      string
	SupplierID         string
	OrderID            string
	OrderLineID        string
	SkuID              string
	UnitID             string
	Quantity           string
	ConcessionQuantity string
	ValidFrom          time.Time
	ValidUntil         time.Time
	InspectionIDs      []string
	OwnerActorID       string
	GrantedAt          time.Time
	RevokedAt          time.Time
}

// ReleasePage is a page of a ReleaseListQuery. Next is the After of the following page, empty on
// the last.
type ReleasePage struct {
	Releases []ReleaseSummary
	Next     string
}

// ListQueries are QLT's audited list reads (qlt.read).
type ListQueries interface {
	// ListSubjects is audited as inspection_subject.list.
	ListSubjects(ctx context.Context, q SubjectListQuery) (SubjectPage, error)
	// ListInspections is audited as inspection.list.
	ListInspections(ctx context.Context, q InspectionListQuery) (InspectionPage, error)
	// ListReleases is audited as quality_release.list.
	ListReleases(ctx context.Context, q ReleaseListQuery) (ReleasePage, error)
}

// What the lines of a purchase commitment wait for in quality: an inspection of what no valid inspection covers yet, or the
// release of what an inspection found conforming (or accepted by a concession) and no release counts yet.
const (
	WaitingInspection = "inspection"
	WaitingRelease    = "release"
)

// WaitingFor are the values SubjectListQuery.Waiting takes.
var WaitingFor = []string{WaitingInspection, WaitingRelease}

// SubjectListQuery asks for a page of the purchase commitments that are issued or confirmed and of which a line waits for an
// inspection or for a release (Waiting empty), or for the one named: the worklist of an inspector. SupplierID and OrderID keep
// the commitments of one supplier or sales order. A subcontract operation is not in it. After is the Next of the previous
// page, empty for the first. Limit is 0 (kernel.DefaultListPage) to kernel.MaxListPage.
type SubjectListQuery struct {
	Waiting    string
	SupplierID string
	OrderID    string
	After      string
	Limit      int
}

// Validate checks the closed contract.
func (q SubjectListQuery) Validate() error {
	switch {
	case q.Waiting != "" && !slices.Contains(WaitingFor, q.Waiting):
		return schema("/waiting")
	case q.SupplierID != "" && !kernel.ValidIdentifier(q.SupplierID):
		return schema("/supplier_id")
	case q.OrderID != "" && !kernel.ValidIdentifier(q.OrderID):
		return schema("/order_id")
	}
	if _, field := kernel.ListPosition(q.After, q.Limit); field != "" {
		return schema("/" + field)
	}
	return nil
}

// SubjectSummary is one commitment of a SubjectListQuery: its purchase order number, supplier and sales order, the earliest day
// the supplier promised for one of its waiting lines (YYYY-MM-DD, empty when none states one) and those lines. UpdatedAt is the
// commitment's last change, the order of the list.
type SubjectSummary struct {
	SubjectKind  string `enum:"purchase_commitment_line"`
	SubjectID    string
	PONumber     string
	SupplierID   string
	OrderID      string
	SupplierDate string
	Lines        []SubjectLine
	UpdatedAt    time.Time
}

// SubjectLine is one waiting line: what is bought, what its valid inspections cover, what is found conforming, what is accepted
// by a concession, what its releases count and what may still be released, in its unit, as inspection_subject.get states them.
type SubjectLine struct {
	SubjectLineID string
	SkuID         string
	UnitID        string
	Quantity      string
	Inspected     string
	Conforming    string
	Conceded      string
	Released      string
	Releasable    string
}

// SubjectPage is a page of a SubjectListQuery. Next is the After of the following page, empty on the last. The page is filled from
// the commitments that follow within a bound: a page shorter than its limit that has a Next means that more may follow.
type SubjectPage struct {
	Subjects []SubjectSummary
	Next     string
}
