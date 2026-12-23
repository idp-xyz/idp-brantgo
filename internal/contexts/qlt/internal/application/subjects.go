package application

import (
	"context"
	"errors"

	"go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Subjects is QLT's port to PUR (Context Map R24 PUR→QLT, Customer/Supplier, "InspectionSubject v1",
// guardLock false; risk 供应商自报合格被当作放行). QLT asks it before its own transaction, in a
// transaction of PUR's: R24 is no guard edge, so nothing PUR holds is locked while QLT decides.
// What QLT binds of a subject (revision, hash, specification, unit, quantity, order line) is the
// subject as PUR said it was then.
//
// The planned implementation is PUR's InspectionSubject v1 lookup ResolveCommitmentLines (S5 unit
// A4); until it is wired, NotWired answers DEPENDENCY_NOT_SUPPORTED and tests implement the port.
// ResolveSubjects answers at most api.MaxLookup references; subjects PUR does not show the caller
// (another company, outside its data scope, no such line) are absent.
type Subjects interface {
	ResolveSubjects(ctx context.Context, refs []api.SubjectRef) (map[api.SubjectRef]Subject, error)
}

// Subject is what PUR says of a subject now: the line of a purchase commitment at the commitment's
// Revision and content Hash, its state (Status, as PUR names it) and Code — "" when the line serves
// inspection and release now, otherwise PUR's reason (such as a commitment not issued yet or
// cancelled) — the supplier, the sales order line it serves at the order revision and hash, the SKU
// specification revision, the POL unit revision and the line's Quantity (kernel.QuantityFormat,
// positive) in that unit. DocumentProfile is the document profile of the sales order the subject
// serves (generic or apparel; S7-03, design 5.4): only a subject stated as apparel takes apparel
// checks. When the port could not learn the profile it leaves DocumentProfile "" and says why in
// ProfileCode and ProfileReason: REFERENCE_INVALID for a profile that exists and was not readable
// (TRD has no such order: a PUR line, or an MFG subcontract operation issued without a demand
// commitment), DEPENDENCY_NOT_SUPPORTED for a subject whose owner states no profile at all (an MFG
// composed without TRD's OrderProfile v1). A port that
// states neither (an in-memory port of a test) is read as a subject that is not apparel.
type Subject struct {
	Ref           api.SubjectRef
	Revision      int64
	Hash          string
	Status        string
	Code          string
	SupplierID    string
	OrderID       string
	OrderRevision int64
	OrderHash     string
	OrderLineID   string
	SkuID         string
	SpecRevision  int64
	UnitID        string
	UnitRevision  int64
	Quantity      string
	// DocumentProfile and the two members after it are last so that a Subject written without them
	// stays valid.
	DocumentProfile string
	ProfileCode     string
	ProfileReason   string
}

// SubjectWork is QLT's port to PUR for the worklist of subjects (R24, InspectionSubject v1): the commitments whose lines serve
// inspection and release now, most recently changed first, after a position, at most limit of them; more says that others follow.
// Like Subjects it answers in a transaction of PUR's and only what PUR shows the caller.
type SubjectWork interface {
	ListSubjects(ctx context.Context, supplierID, orderID string, after *kernel.ListCursor, limit int) (work []Work, more bool, err error)
}

// Work is one commitment of a SubjectWork: its position, its purchase order number and its lines with the day the supplier promised
// for each (empty when none is stated).
type Work struct {
	At       kernel.ListCursor
	PONumber string
	Lines    []Subject
	Dates    []string
}

// ErrSubjectsNotWired is what a Subjects port answers when PUR's InspectionSubject v1 is not wired
// into the process; QLT refuses the command with DEPENDENCY_NOT_SUPPORTED.
var ErrSubjectsNotWired = errors.New("qlt: PUR's InspectionSubject v1 is not wired")

// NotWired is the Subjects port while PUR publishes no InspectionSubject v1 (S5 unit A4).
type NotWired struct{}

// ResolveSubjects answers ErrSubjectsNotWired.
func (NotWired) ResolveSubjects(context.Context, []api.SubjectRef) (map[api.SubjectRef]Subject, error) {
	return nil, ErrSubjectsNotWired
}
