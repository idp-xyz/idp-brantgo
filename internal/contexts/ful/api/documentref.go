package api

import "context"

// ShipmentDocumentRef v1 for STL (Context Map R30; WBS S8-01): the documents of a shipment as its document set has issued
// them, with what an issued version states that a letter of credit is compared by. STL presents them to a bank. An issued
// version never changes; a later one takes its place, so STL keeps which version it presented and shows whether another is
// issued now.

// ShipmentDocumentRef is a shipment with the version of each kind that is issued now, in kind order; none while none is.
type ShipmentDocumentRef struct {
	ShipmentID     string
	ShipmentStatus string
	Order          OrderBinding
	Issued         []IssuedDocumentRef
}

// IssuedDocumentRef is an issued version of a document with its number and the SHA-256 of its content. A commercial invoice
// states its currency and the payable amount in minor units, a bill of lading its on-board date (YYYY-MM-DD) and ports.
type IssuedDocumentRef struct {
	Kind            string
	Version         int64
	Number          string
	ContentSHA256   string
	Currency        string
	MinorUnits      int
	PayableMinor    string
	ShippedOnBoard  string
	PortOfLoading   string
	PortOfDischarge string
}

// ShipmentDocumentLookups answers ShipmentDocumentRef v1, under the same rules as ShipmentLineLookups: it needs no permission
// beyond an active grant, and what the caller does not see is absent. Ask before opening your own transaction.
type ShipmentDocumentLookups interface {
	// ResolveShipmentDocuments answers for a shipment in any state, nil for one the caller does not see.
	ResolveShipmentDocuments(ctx context.Context, shipmentID string) (*ShipmentDocumentRef, error)
}
