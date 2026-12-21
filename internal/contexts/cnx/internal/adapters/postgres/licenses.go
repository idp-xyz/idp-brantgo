package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	el "go.idp.xyz/idp-brant/internal/contexts/cnx/internal/domain/exportlicense"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Export licences, their allocations and releases (migrations/cnx/000002_cnx_export_licences.sql).
// Quantities and minor-unit values cross as numeric text, never as floats.

const licenseColumns = `license_id, license_number, issuer, holder, goods, unit, trim_scale(licensed_quantity)::text, currency_id,
	currency_revision, currency_code, currency_minor_units, licensed_value_minor::text, destination, end_user_party_id, end_user_name,
	valid_from, valid_until, file_id, file_sha256, row_version, registered_by_kind, registered_by_id, authority_epoch, registered_at,
	usage_mode, usage_evidence, coalesce(customs_office, '')`

func decimal(s string) (kernel.Decimal, error) {
	d, err := kernel.ParseDecimal(s, kernel.DecimalFormat{IntDigits: kernel.MaxMinorDigits, Scale: 6})
	return d, err
}

func minor(c kernel.Currency, s string) (kernel.Money, error) {
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return kernel.Money{}, errors.New("cnx: unreadable minor units " + strconv.Quote(s))
	}
	return kernel.MoneyFromMinor(c, v)
}

func scanLicense(row pgx.Row) (*el.License, error) {
	var l el.License
	var goods, unit, quantity, value, kind string
	var usageEvidence *string
	err := row.Scan(&l.ID, &l.Number, &l.Issuer, &l.Holder, &goods, &unit, &quantity, &l.Currency.ConfigID, &l.Currency.Revision,
		&l.Currency.Code, &l.Currency.MinorUnits, &value, &l.Destination, &l.EndUserPartyID, &l.EndUserName, &l.Validity.From,
		&l.Validity.Until, &l.FileID, &l.FileSHA256, &l.RowVersion, &kind, &l.RegisteredBy.ID, &l.Epoch, &l.RegisteredAt,
		&l.UsageMode, &usageEvidence, &l.CustomsOffice)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(goods), &l.Goods); err != nil {
		return nil, err
	}
	if usageEvidence != nil {
		if err = json.Unmarshal([]byte(*usageEvidence), &l.UsageEvidence); err != nil {
			return nil, err
		}
	}
	l.Unit, l.RegisteredBy.Kind = kernel.UnitCode(unit), kernel.ActorKind(kind)
	l.Validity.From, l.Validity.Until, l.RegisteredAt = kernel.Instant(l.Validity.From), kernel.Instant(l.Validity.Until), kernel.Instant(l.RegisteredAt)
	if l.Quantity, err = decimal(quantity); err != nil {
		return nil, err
	}
	c, err := l.Currency.Kernel()
	if err != nil {
		return nil, err
	}
	if l.Value, err = minor(c, value); err != nil {
		return nil, err
	}
	return &l, nil
}

// LoadLicense returns a licence by ID, or nil, taking lock.
func LoadLicense(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, licenseID string, lock Lock) (*el.License, error) {
	return scanLicense(exec.QueryRow(ctx, `SELECT `+licenseColumns+` FROM brant_cnx.export_license
		WHERE tenant_id = $1 AND company_id = $2 AND license_id = $3`+string(lock), scoped(scope, licenseID)...))
}

// LicenseByNumber returns the ID of the issuer's licence number, or "".
func LicenseByNumber(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, issuer, number string) (string, error) {
	var id string
	err := exec.QueryRow(ctx, `SELECT license_id FROM brant_cnx.export_license WHERE tenant_id = $1 AND company_id = $2 AND issuer = $3
		AND license_number = $4`, scoped(scope, issuer, number)...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// InsertLicense inserts a new licence at row version 1.
func InsertLicense(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, l *el.License) error {
	goods, err := json.Marshal(l.Goods)
	if err != nil {
		return err
	}
	var usageEvidence *string
	if len(l.UsageEvidence) > 0 {
		b, err := json.Marshal(l.UsageEvidence)
		if err != nil {
			return err
		}
		text := string(b)
		usageEvidence = &text
	}
	_, err = exec.Exec(ctx, `INSERT INTO brant_cnx.export_license (tenant_id, company_id, license_id, license_number, issuer, holder, goods,
		unit, licensed_quantity, currency_id, currency_revision, currency_code, currency_minor_units, licensed_value_minor, destination,
		end_user_party_id, end_user_name, valid_from, valid_until, file_id, file_sha256, status, row_version, registered_by_kind,
		registered_by_id, authority_epoch, registered_at, updated_at, usage_mode, usage_evidence, customs_office)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::numeric, $10, $11, $12, $13, $14::numeric, $15, $16, $17, $18, $19, $20, $21, 'registered',
			1, $22, $23, $24, $25, $25, $26, $27, nullif($28, ''))`,
		scoped(scope, l.ID, l.Number, l.Issuer, l.Holder, string(goods), string(l.Unit), l.Quantity.String(), l.Currency.ConfigID,
			l.Currency.Revision, l.Currency.Code, l.Currency.MinorUnits, l.Value.MinorString(), l.Destination, l.EndUserPartyID, l.EndUserName,
			kernel.Instant(l.Validity.From), kernel.Instant(l.Validity.Until), l.FileID, l.FileSHA256, string(l.RegisteredBy.Kind),
			l.RegisteredBy.ID, l.Epoch, kernel.Instant(l.RegisteredAt), l.UsageMode, usageEvidence, l.CustomsOffice)...)
	return err
}

// TouchLicense moves the licence from row version from to its row version now.
func TouchLicense(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, l *el.License, from int64, at time.Time) error {
	tag, err := exec.Exec(ctx, `UPDATE brant_cnx.export_license SET row_version = $4, updated_at = $5
		WHERE tenant_id = $1 AND company_id = $2 AND license_id = $3 AND row_version = $6`,
		scoped(scope, l.ID, l.RowVersion, kernel.Instant(at), from)...)
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrConflict
	}
	return err
}

type lineDoc struct {
	LineID         string `json:"line_id"`
	SkuID          string `json:"sku_id"`
	SpecRevision   int64  `json:"spec_revision"`
	Quantity       string `json:"quantity"`
	Unit           string `json:"unit"`
	CommodityCode  string `json:"commodity_code,omitempty"`
	ShipmentLineID string `json:"shipment_line_id,omitempty"` // an export lot line's (S5R-D04; ExportLicenseGuard v1 reads it)
}

const allocationColumns = `a.allocation_id, a.license_id, a.target_kind, a.target_id, a.target_version, a.attempt, a.order_id, a.order_revision,
	a.destination, a.end_user_party_id, a.lines, a.lines_hash, trim_scale(a.quantity)::text, a.value_minor::text, a.allocated_by_kind,
	a.allocated_by_id, a.authority_epoch, a.allocated_at, coalesce(a.shipment_id, ''), coalesce(a.end_user_source, ''),
	coalesce((SELECT trim_scale(sum(r.quantity))::text FROM brant_cnx.export_license_release r WHERE r.tenant_id = a.tenant_id
		AND r.company_id = a.company_id AND r.allocation_id = a.allocation_id), '0'),
	coalesce((SELECT sum(r.value_minor)::text FROM brant_cnx.export_license_release r WHERE r.tenant_id = a.tenant_id
		AND r.company_id = a.company_id AND r.allocation_id = a.allocation_id), '0')`

// Allocations returns the allocations of licence l, oldest first, with what their releases
// released; with allocationID only that one.
func Allocations(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, l *el.License, allocationID string) ([]*el.Allocation, error) {
	c, err := l.Currency.Kernel()
	if err != nil {
		return nil, err
	}
	rows, err := exec.Query(ctx, `SELECT `+allocationColumns+` FROM brant_cnx.export_license_allocation a
		WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.license_id = $3 AND ($4 = '' OR a.allocation_id = $4)
		ORDER BY a.allocated_at, a.allocation_id`, scoped(scope, l.ID, allocationID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*el.Allocation
	for rows.Next() {
		a, err := scanAllocation(rows, func(string) (kernel.Currency, error) { return c, nil })
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AllocationsOf returns, in one query, the allocations of each of licences, by licence ID, each licence's oldest first
// with what their releases released, as Allocations returns them.
func AllocationsOf(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, licences []*el.License) (map[string][]*el.Allocation, error) {
	out := map[string][]*el.Allocation{}
	currencies := map[string]kernel.Currency{}
	ids := make([]string, 0, len(licences))
	for _, l := range licences {
		c, err := l.Currency.Kernel()
		if err != nil {
			return nil, err
		}
		currencies[l.ID] = c
		ids = append(ids, l.ID)
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := exec.Query(ctx, `SELECT `+allocationColumns+` FROM brant_cnx.export_license_allocation a
		WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.license_id = ANY($3)
		ORDER BY a.license_id, a.allocated_at, a.allocation_id`, scoped(scope, ids)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := scanAllocation(rows, func(id string) (kernel.Currency, error) { return currencies[id], nil })
		if err != nil {
			return nil, err
		}
		out[a.LicenseID] = append(out[a.LicenseID], a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// scanAllocation reads an allocation of allocationColumns, its values in the currency of its licence (currency).
func scanAllocation(row pgx.Row, currency func(licenseID string) (kernel.Currency, error)) (*el.Allocation, error) {
	var a el.Allocation
	var lines, quantity, value, kind, released, releasedValue string
	if err := row.Scan(&a.ID, &a.LicenseID, &a.Target.Kind, &a.Target.ID, &a.Target.Version, &a.Attempt, &a.Target.OrderID,
		&a.Target.OrderRevision, &a.Target.Destination, &a.Target.EndUserPartyID, &lines, &a.LinesHash, &quantity, &value, &kind, &a.By.ID,
		&a.Epoch, &a.At, &a.Target.ShipmentID, &a.Target.EndUserSource, &released, &releasedValue); err != nil {
		return nil, err
	}
	c, err := currency(a.LicenseID)
	if err != nil {
		return nil, err
	}
	var docs []lineDoc
	if err := json.Unmarshal([]byte(lines), &docs); err != nil {
		return nil, err
	}
	for _, d := range docs {
		q, err := decimal(d.Quantity)
		if err != nil {
			return nil, err
		}
		a.Target.Lines = append(a.Target.Lines, el.Line{LineID: d.LineID, SkuID: d.SkuID, SpecRevision: d.SpecRevision, Quantity: q,
			Unit: kernel.UnitCode(d.Unit), CommodityCode: d.CommodityCode, ShipmentLineID: d.ShipmentLineID})
	}
	if a.Quantity, err = decimal(quantity); err != nil {
		return nil, err
	}
	if a.Released, err = decimal(released); err != nil {
		return nil, err
	}
	if a.Value, err = minor(c, value); err != nil {
		return nil, err
	}
	if a.ReleasedValue, err = minor(c, releasedValue); err != nil {
		return nil, err
	}
	a.Target.Value, a.By.Kind, a.At = a.Value, kernel.ActorKind(kind), kernel.Instant(a.At)
	return &a, nil
}

// AllocationOwner returns the licence an allocation ID belongs to, or "".
func AllocationOwner(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, allocationID string) (string, error) {
	var id string
	err := exec.QueryRow(ctx, `SELECT license_id FROM brant_cnx.export_license_allocation WHERE tenant_id = $1 AND company_id = $2
		AND allocation_id = $3`, scoped(scope, allocationID)...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// TargetAttempt returns the next attempt of a target's allocations and whether one of them still
// has quantity outstanding.
func TargetAttempt(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, kind, id string) (int, bool, error) {
	var n int
	var held bool
	err := exec.QueryRow(ctx, `SELECT count(*) + 1, coalesce(bool_or(a.quantity > coalesce((SELECT sum(r.quantity)
		FROM brant_cnx.export_license_release r WHERE r.tenant_id = a.tenant_id AND r.company_id = a.company_id
		AND r.allocation_id = a.allocation_id), 0)), false)
		FROM brant_cnx.export_license_allocation a WHERE a.tenant_id = $1 AND a.company_id = $2 AND a.target_kind = $3 AND a.target_id = $4`,
		scoped(scope, kind, id)...).Scan(&n, &held)
	return n, held, err
}

// InsertAllocation appends an allocation.
func InsertAllocation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, a *el.Allocation) error {
	docs := []lineDoc{}
	for _, l := range a.Target.Lines {
		docs = append(docs, lineDoc{LineID: l.LineID, SkuID: l.SkuID, SpecRevision: l.SpecRevision, Quantity: l.Quantity.String(),
			Unit: string(l.Unit), CommodityCode: l.CommodityCode, ShipmentLineID: l.ShipmentLineID})
	}
	lines, err := json.Marshal(docs)
	if err != nil {
		return err
	}
	t := a.Target
	_, err = exec.Exec(ctx, `INSERT INTO brant_cnx.export_license_allocation (tenant_id, company_id, allocation_id, license_id, target_kind,
		target_id, target_version, attempt, order_id, order_revision, destination, end_user_party_id, lines, lines_hash, quantity, value_minor,
		currency_code, allocated_by_kind, allocated_by_id, authority_epoch, allocated_at, shipment_id, end_user_source)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15::numeric, $16::numeric, $17, $18, $19, $20, $21,
			nullif($22, ''), nullif($23, ''))`,
		scoped(scope, a.ID, a.LicenseID, t.Kind, t.ID, t.Version, a.Attempt, t.OrderID, t.OrderRevision, t.Destination, t.EndUserPartyID,
			string(lines), a.LinesHash, a.Quantity.String(), a.Value.MinorString(), a.Value.Currency().Code(), string(a.By.Kind), a.By.ID, a.Epoch,
			kernel.Instant(a.At), t.ShipmentID, t.EndUserSource)...)
	return err
}

// Releases returns the releases of licence l's allocations, oldest first.
func Releases(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, l *el.License) ([]*el.Release, error) {
	c, err := l.Currency.Kernel()
	if err != nil {
		return nil, err
	}
	rows, err := exec.Query(ctx, `SELECT release_id, allocation_id, kind, result_source, coalesce(receipt_id, ''), coalesce(declaration_number, ''),
		coalesce(receipt_text, ''), received_at, evidence, trim_scale(quantity)::text, value_minor::text, reason, released_by_kind, released_by_id,
		authority_epoch, released_at, basis, coalesce(target_version, 0)
		FROM brant_cnx.export_license_release WHERE tenant_id = $1 AND company_id = $2 AND license_id = $3 ORDER BY released_at, release_id`,
		scoped(scope, l.ID)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*el.Release
	for rows.Next() {
		r := el.Release{LicenseID: l.ID}
		var evidence, quantity, value, kind string
		var received *time.Time
		if err := rows.Scan(&r.ID, &r.AllocationID, &r.Kind, &r.Source, &r.ReceiptID, &r.DeclarationNumber, &r.ReceiptText, &received, &evidence,
			&quantity, &value, &r.Reason, &kind, &r.By.ID, &r.Epoch, &r.At, &r.Basis, &r.TargetVersion); err != nil {
			return nil, err
		}
		if received != nil {
			r.ReceivedAt = *received
		}
		if err := json.Unmarshal([]byte(evidence), &r.Evidence); err != nil {
			return nil, err
		}
		if r.Quantity, err = decimal(quantity); err != nil {
			return nil, err
		}
		if r.Value, err = minor(c, value); err != nil {
			return nil, err
		}
		r.By.Kind, r.At = kernel.ActorKind(kind), kernel.Instant(r.At)
		if !r.ReceivedAt.IsZero() {
			r.ReceivedAt = kernel.Instant(r.ReceivedAt)
		}
		out = append(out, &r)
	}
	return out, rows.Err()
}

// ReleaseExists reports whether a release ID is taken in the scope.
func ReleaseExists(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, releaseID string) (bool, error) {
	var taken bool
	err := exec.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM brant_cnx.export_license_release WHERE tenant_id = $1 AND company_id = $2
		AND release_id = $3)`, scoped(scope, releaseID)...).Scan(&taken)
	return taken, err
}

// InsertRelease appends a release.
func InsertRelease(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, r *el.Release) error {
	evidence, err := json.Marshal(r.Evidence)
	if err != nil {
		return err
	}
	var received *time.Time
	if !r.ReceivedAt.IsZero() {
		t := kernel.Instant(r.ReceivedAt)
		received = &t
	}
	var targetVersion *int64
	if r.Basis == el.LocalCancellation {
		targetVersion = &r.TargetVersion
	}
	basis := r.Basis
	if basis == "" {
		basis = el.ExternalResult
	}
	_, err = exec.Exec(ctx, `INSERT INTO brant_cnx.export_license_release (tenant_id, company_id, release_id, license_id, allocation_id, kind,
		result_source, declaration_number, receipt_text, received_at, evidence, quantity, value_minor, reason, released_by_kind, released_by_id,
		authority_epoch, released_at, receipt_id, basis, target_version)
		VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''), nullif($9, ''), $10, $11, $12::numeric, $13::numeric, $14, $15, $16, $17, $18,
			nullif($19, ''), $20, $21)`,
		scoped(scope, r.ID, r.LicenseID, r.AllocationID, r.Kind, r.Source, r.DeclarationNumber, r.ReceiptText, received,
			string(evidence), r.Quantity.String(), r.Value.MinorString(), r.Reason, string(r.By.Kind), r.By.ID, r.Epoch, kernel.Instant(r.At),
			r.ReceiptID, basis, targetVersion)...)
	return err
}

// ShipmentStateSQL derives ExportLicenseGuard v1's verdict for a shipment without locks, in the
// guard's columns (brant_cnx.export_license_state).
const ShipmentStateSQL = `SELECT covered, status, reason, license_id, allocation_id, quantity, unit, value_minor, currency, lines_hash,
	valid_until, code FROM brant_cnx.export_license_state($1, $2, false)`

// TargetDeclared reports whether a declaration case covering a shipment or export lot is submitted
// or later (S5R-D03: brant_cnx.export_target_declared).
func TargetDeclared(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, kind, id string) (bool, error) {
	var declared bool
	err := exec.QueryRow(ctx, `SELECT brant_cnx.export_target_declared($1, $2, $3, $4)`, scoped(scope, kind, id)...).Scan(&declared)
	return declared, err
}

// LicenseDeclared reports whether an allocation of a licence was declared (S5R-D04:
// brant_cnx.export_license_declared).
func LicenseDeclared(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, licenseID string) (bool, error) {
	var declared bool
	err := exec.QueryRow(ctx, `SELECT brant_cnx.export_license_declared($1, $2, $3)`, scoped(scope, licenseID)...).Scan(&declared)
	return declared, err
}

// MixedAllocation returns the live allocation that keeps a shipment from holding its own allocation
// beside its export lots' (S5R-D04), "" when none: for an export lot of shipment shipmentID the
// shipment's own, for a shipment any of its lots'.
func MixedAllocation(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, kind, targetID, shipmentID string) (string, error) {
	var id string
	err := exec.QueryRow(ctx, `SELECT a.allocation_id FROM brant_cnx.export_license_allocation a WHERE a.tenant_id = $1 AND a.company_id = $2
		AND (($3 = 'export_lot' AND a.target_kind = 'shipment' AND a.target_id = $5)
			OR ($3 = 'shipment' AND a.target_kind = 'export_lot' AND a.shipment_id = $4))
		AND brant_cnx.export_allocation_outstanding(a.tenant_id, a.company_id, a.allocation_id) > 0
		ORDER BY a.allocation_id LIMIT 1`, scoped(scope, kind, targetID, shipmentID)...).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// CoveringLicense returns the licence whose live allocation covers an export lot of shipment
// shipmentID — the lot's own, else the shipment's — with the allocation's target kind, or nil
// (S5R-D04: the licence a declaration of the lot uses). It takes lock on the licence row.
func CoveringLicense(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, lotID, shipmentID string, lock Lock) (*el.License, string, error) {
	var licenseID, kind string
	err := exec.QueryRow(ctx, `SELECT a.license_id, a.target_kind FROM brant_cnx.export_license_allocation a WHERE a.tenant_id = $1
		AND a.company_id = $2 AND ((a.target_kind = 'export_lot' AND a.target_id = $3) OR (a.target_kind = 'shipment' AND a.target_id = $4))
		AND brant_cnx.export_allocation_outstanding(a.tenant_id, a.company_id, a.allocation_id) > 0
		ORDER BY a.target_kind = 'export_lot' DESC, a.attempt DESC LIMIT 1`, scoped(scope, lotID, shipmentID)...).Scan(&licenseID, &kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	l, err := LoadLicense(ctx, exec, scope, licenseID, lock)
	return l, kind, err
}
