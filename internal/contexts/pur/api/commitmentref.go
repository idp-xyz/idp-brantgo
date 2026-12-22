package api

import (
	"context"
	"strconv"
	"time"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// CommitmentRef v1 (S8-02, Context Map R99 PUR→ICO, guardLock true): a purchase commitment as the
// internal order of two companies compares it, at its revision in force. The buying company binds
// its commitment to the internal order it placed with another company of its group, and ICO judges
// the commitment line by line against what both companies accepted.
//
// Like PUR's other lookups it needs no permission beyond an active grant; a commitment outside the
// caller's data scope is absent, and so is one whose sealed document is not intact. Ask before opening
// your own transaction, then keep the commitment as it was read with PurchaseCommitmentGuard v1:
//
//	brant_pur.guard_commitment_v1(p_commitment_id text)
//	    RETURNS TABLE (known boolean, status text, row_version bigint)
//
// (migrations/pur/000011_pur_commitment_guard.sql). It always returns one row in the caller's scope
// and locks the commitment root FOR SHARE in the caller's transaction. Every command that changes a
// commitment locks that row FOR UPDATE and moves its row version, so each either committed before
// the guard read it, and the verdict is stale, or waits until the caller's transaction ends. A caller
// locks its own aggregate root FOR UPDATE first. The guard applies no data scope.

// MaxCommitmentRefs is how many commitments ResolveCommitments answers at once.
const MaxCommitmentRefs = 20

// CommitmentRef is a purchase commitment now: its state, row version and revision in force, the
// supplier and order it buys from and for, the currency, its lines at that revision with their
// amounts in minor units, their gross total, and its verified deliveries by delivery ID.
type CommitmentRef struct {
	CommitmentID string
	Status       string // CommitmentRequested … CommitmentConfirmed, or the state a cancellation left
	RowVersion   int64
	Revision     int64
	PONumber     string // "" until it is issued
	OrderID      string
	SupplierID   string
	Currency     string
	MinorUnits   int
	Lines        []CommitmentRefLine
	GrossMinor   string
	Deliveries   []CommitmentRefDelivery
}

// CommitmentRefLine is what the commitment buys for one order line. UnitPrice is per
// PriceBasisQuantity of the unit and empty when the line's price group applied several price tiers.
type CommitmentRefLine struct {
	OrderLineID        string
	SkuID              string
	SpecRevision       int64
	UnitID             string
	Quantity           string
	UnitPrice          string
	PriceBasisQuantity string
	NetMinor           string
	TaxMinor           string
	GrossMinor         string
}

// CommitmentRefDelivery is a verified delivery of the commitment at its verified version, with the
// reference the supplier's own document carries ("" when none was recorded).
type CommitmentRefDelivery struct {
	DeliveryID        string
	Number            string
	Version           int64
	SupplierReference string
	HandedOverAt      time.Time
	Lines             []CommitmentRefQuantity
}

// CommitmentRefQuantity is the verified quantity of one order line.
type CommitmentRefQuantity struct {
	OrderLineID string
	Quantity    string
}

// Buys reports whether the commitment binds the company to buy: it was issued and stands.
func (c CommitmentRef) Buys() bool {
	return c.Status == CommitmentIssued || c.Status == CommitmentConfirmed
}

// CommitmentRefs answers ICO before its transaction.
type CommitmentRefs interface {
	// ResolveCommitments answers at most MaxCommitmentRefs commitments; those the caller does not see
	// are absent.
	ResolveCommitments(ctx context.Context, commitmentIDs []string) (map[string]CommitmentRef, error)
}

// ValidateCommitmentIDs checks the IDs of ResolveCommitments.
func ValidateCommitmentIDs(ids []string) error {
	if len(ids) > MaxCommitmentRefs {
		return schema("/commitment_ids")
	}
	for i, id := range ids {
		if !kernel.ValidIdentifier(id) {
			return schema(index("/commitment_ids", i))
		}
	}
	return nil
}

// PurchaseCommitmentGuard v1.
const (
	CommitmentGuardFunction = "brant_pur.guard_commitment_v1"
	CommitmentGuardSQL      = `SELECT known, status, row_version FROM brant_pur.guard_commitment_v1($1)`
)

// CommitmentVerdict is the guard's answer for a commitment read at row version ReadVersion.
type CommitmentVerdict struct {
	Known       bool
	Status      string
	RowVersion  int64
	ReadVersion int64
}

// ScanCommitmentGuard reads the row of CommitmentGuardSQL for a commitment read at row version
// readVersion through scan, such as a pgx row's Scan.
func ScanCommitmentGuard(readVersion int64, scan func(dest ...any) error) (CommitmentVerdict, error) {
	v := CommitmentVerdict{ReadVersion: readVersion}
	var status *string
	var version *int64
	if err := scan(&v.Known, &status, &version); err != nil {
		return CommitmentVerdict{}, err
	}
	if status != nil && version != nil {
		v.Status, v.RowVersion = *status, *version
	}
	return v, nil
}

// Check returns nil when the commitment is as it was read, and at path of the caller's request
// REFERENCE_INVALID for an unknown commitment and REFERENCE_STALE (409) for one that changed.
func (v CommitmentVerdict) Check(path string) error {
	switch {
	case !v.Known:
		return kernel.Reject(kernel.CodeReferenceInvalid, path, "No such purchase commitment")
	case v.RowVersion != v.ReadVersion:
		return kernel.RejectAs(CodeReferenceStale, kernel.CategoryConflict, path,
			"The purchase commitment changed while it was read; it is at version "+strconv.FormatInt(v.RowVersion, 10))
	}
	return nil
}
