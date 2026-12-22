package file

// Documents of a shipment that EVD registers as business files (WBS S7-07; Context Map R96
// FUL→EVD): one language of a commercial invoice or packing list version FUL rendered and issued.
// FUL keeps the bytes in its own schema and announces an issue (ShipmentDocumentIssued); EVD files
// them later, in a transaction of its own, only when they are the ones FUL holds, so that they can be
// mailed to the customer and cited like every other formal document.

// The kinds of shipment document FUL renders.
const (
	ShipmentInvoice     = "commercial_invoice"
	ShipmentPackingList = "packing_list"
)

// ShipmentKey identifies one language of a version of a shipment document.
type ShipmentKey struct {
	SetID    string
	Kind     string
	Version  int64
	Language string
}

// Shipment is a shipment document as FUL's read shows it.
type Shipment struct {
	ShipmentKey
	ShipmentID    string
	OrderID       string
	OrderRevision int64
	Number        string
	FileName      string
	MimeType      string
	SHA256        string
	Size          int
}

// VerifyShipment checks that what FUL's read returned is the document asked for, with bytes whose
// SHA-256 and size are the ones FUL holds of it.
func VerifyShipment(want ShipmentKey, number string, read Shipment, content []byte) error {
	switch {
	case read.ShipmentKey != want:
		return Mismatch{"FUL's read is of another document"}
	case read.Number != number:
		return Mismatch{"FUL's read has another number than the event"}
	case Hash(content) != read.SHA256 || len(content) != read.Size:
		return Mismatch{"the bytes are not the ones FUL holds"}
	}
	return nil
}
