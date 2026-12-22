package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/domain/file"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ShipmentFile is a stored shipment document (brant_evd.shipment_file, migration 000005): the
// business file that holds one language of a commercial invoice or packing list version FUL issued,
// the document and the event that registered it.
type ShipmentFile struct {
	FileID       string
	Document     file.Shipment
	EventID      string
	RegisteredAt time.Time
}

const shipmentColumns = `sf.file_id, sf.document_set_id, sf.document_kind, sf.version, sf.language, sf.shipment_id, sf.order_id, sf.order_revision,
	sf.number, f.file_name, f.mime_type, sf.document_sha256, sf.size_bytes, sf.event_id, sf.registered_at`

const fromShipment = ` FROM brant_evd.shipment_file sf JOIN brant_evd.business_file f
	ON f.tenant_id = sf.tenant_id AND f.company_id = sf.company_id AND f.file_id = sf.file_id`

func scanShipment(row pgx.Row) (*ShipmentFile, error) {
	var x ShipmentFile
	d := &x.Document
	err := row.Scan(&x.FileID, &d.SetID, &d.Kind, &d.Version, &d.Language, &d.ShipmentID, &d.OrderID, &d.OrderRevision, &d.Number, &d.FileName,
		&d.MimeType, &d.SHA256, &d.Size, &x.EventID, &x.RegisteredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &x, err
}

// ShipmentFileByDocument returns the file of the shipment document key, or nil.
func ShipmentFileByDocument(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, key file.ShipmentKey) (*ShipmentFile, error) {
	return scanShipment(exec.QueryRow(ctx, `SELECT `+shipmentColumns+fromShipment+`
		WHERE sf.tenant_id = $1 AND sf.company_id = $2 AND sf.document_set_id = $3 AND sf.document_kind = $4 AND sf.version = $5 AND sf.language = $6`,
		string(scope.Tenant), string(scope.Company), key.SetID, key.Kind, key.Version, key.Language))
}

// ShipmentFileByID returns the shipment document the business file id holds, or nil.
func ShipmentFileByID(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string) (*ShipmentFile, error) {
	return scanShipment(exec.QueryRow(ctx, `SELECT `+shipmentColumns+fromShipment+`
		WHERE sf.tenant_id = $1 AND sf.company_id = $2 AND sf.file_id = $3`, string(scope.Tenant), string(scope.Company), id))
}

// InsertShipmentFile records that the business file x.FileID, stored in the same transaction, holds
// the shipment document x.Document. The database checks that its bytes hash to the document's SHA-256.
func InsertShipmentFile(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, x ShipmentFile) error {
	d := x.Document
	_, err := exec.Exec(ctx, `INSERT INTO brant_evd.shipment_file (tenant_id, company_id, file_id, document_set_id, document_kind, version,
		language, shipment_id, order_id, order_revision, number, document_sha256, size_bytes, event_id, registered_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		string(scope.Tenant), string(scope.Company), x.FileID, d.SetID, d.Kind, d.Version, d.Language, d.ShipmentID, d.OrderID, d.OrderRevision, d.Number,
		d.SHA256, d.Size, x.EventID, x.RegisteredAt)
	return err
}
