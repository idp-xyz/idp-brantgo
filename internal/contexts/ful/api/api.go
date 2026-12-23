// Package api is FUL's published contract (fulfilment and shipment). S5 unit B1a (WBS S5-03a) builds
// its first aggregates: the Shipment with its lines, packing plan and actual packing, and the
// OrderFulfilment root of an order (tactical model FUL-AGG-Shipment, FUL-AGG-OrderFulfilment,
// SM-FUL-SHIPMENT; FUL-INV-001, FUL-INV-003; UL FUL-ShipmentConfirmation, FUL-ActualPackage; S5
// decisions D-1, D-3, D-10, D-11, D-19). Unit B1b (S5-03b) adds milestone plans (milestone.go),
// export lots with ShipmentLineRef v1 and ExportLotRef v1 (exportlot.go); the commercial release,
// bookings and shipment documents follow (C1, C2). Python V0.50 has no fulfilment context: every rule
// comes from the design, and the tests cite its IDs.
//
//	shipment.prepare       human or AI (merchandiser): prepares a shipment of one active sales order
//	                       at the order revision and hash TRD shows now (ActiveOrderRef v1, R27). Each
//	                       line ships a quantity of an order line, in the order line's unit. Route
//	                       supplier_direct takes one line of a PUR supplier delivery (R59) under one
//	                       QLT quality release (R26); the delivery line and the release must be of
//	                       that order line, its SKU specification and its supplier. Route stock names
//	                       a balance (location, batch, custody) and an optional reservation (R29,
//	                       S6-D02); STK disabled is DEPENDENCY_NOT_SUPPORTED. A shipment line never
//	                       exceeds its order line; preparing does not post stock. S5R: the lines'
//	                       prices, the address roles and the notify party are read from that revision
//	                       (OrderRevisionRef v1, D35); the shipment's parties — screened at every
//	                       release (R44) — are the customer, the address roles, the order's notify
//	                       party and the end user the request may state (end_user_party, D40), which
//	                       CNX's licence check takes first; a line records whether its quality release
//	                       was granted on a concession (D18). S7-03 (ADR-BR-EXT-007): a shipment of
//	                       an apparel order ships within the order's delivery tolerance — a line up
//	                       to floor(ordered × (1 + per_line_over_pct)), the order up to floor(total
//	                       ordered × (1 + over_pct)), over its confirmed shipments
//	                       (DELIVERY_TOLERANCE_EXCEEDED) — and binds those ratios and the order's
//	                       total; a generic shipment never exceeds its order line. S7-12: the
//	                       shipment takes its formal number as it is first prepared — booking needs
//	                       it (POL's NumberIssue v1, R49, document type shipment, the company's rule
//	                       in force for the type and no other; the command names none): no rule,
//	                       several or none left, or a preparer without number.issue, is POL's
//	                       refusal at /args/shipment_id and nothing is prepared. The same request
//	                       again is answered from the shipment, which keeps its number; a cancelled
//	                       shipment keeps it too. The number is on the reads and on ShipmentConfirmed
//	                       (number).
//	packing.plan          human or AI: the planned packing of a prepared shipment — groups of equal
//	                       cartons with their contents per shipment line.
//	packing.record_actual  human or AI: the actual packing — carton numbers, contents per carton (the
//	                       SKU and size ratio), gross and net weight and volume per carton. Planned and
//	                       actual packing account for exactly the quantity of every shipment line
//	                       (BT11 "箱至订单数量一致"); a new record replaces the one before, which is kept.
//	shipment.cancel        human or AI: cancels a prepared shipment, with a reason.
//	shipment.confirm       human only (merchandiser): confirms the actual shipment. In FUL's
//	                       transaction, with the shipment and the order's fulfilment root locked, every
//	                       guard is re-checked in context code order — PTY PartyScreeningGuard on the
//	                       order's parties (R44), PUR SupplierDeliveryGuard (R59), QLT
//	                       QualityReleaseGuard (R26), STL's payment condition, then on route stock
//	                       only STK StockAvailability v2 (R29), then TRD OrderGuard (R27) — and the quantities are
//	                       judged on what FUL's confirmed shipments consumed before: of each supplier
//	                       delivery line (FUL-INV-003, SUPPLIER_DELIVERY_INSUFFICIENT), of each
//	                       quality release (QUALITY_RELEASE_INSUFFICIENT) and of each order line
//	                       (FUL-INV-001, SHIPMENT_QUANTITY_EXCEEDED, zero tolerance, D-19). Since S5
//	                       unit C1 it also runs CNX's trade compliance and export licence guards and
//	                       STL's payment condition guard, needs a granted shipment release
//	                       (COMMERCIAL_RELEASE_BLOCKED) and consumes it (release.go); unchecked_guards
//	                       stays empty. S7-03 (ADR-BR-EXT-007): an apparel shipment is judged against
//	                       the delivery tolerance OrderGuard v1 answers (DELIVERY_TOLERANCE_EXCEEDED
//	                       for a line or the whole order), and when the confirmation takes a line
//	                       beyond its ordered quantity, STL's OverShipmentCreditGuard v1 must cover
//	                       what the order's lines have then shipped over (after the payment
//	                       condition, before STK and TRD; COMMERCIAL_RELEASE_BLOCKED otherwise, which
//	                       no payment-condition exception covers). S7-05: a shipment in a standing
//	                       consolidation is confirmed only when that is loaded and none of its reviews
//	                       is open (CONSOLIDATION_NOT_READY; consolidation.go).
//
// TRD reads what an order shipped through ShipmentFacts v1 (facts.go, R70).
//
// Request members in snake_case: shipment.prepare {shipment_id, order_id, route, lines [{line_id,
// order_line_id, quantity, supplier_delivery {delivery_id, line_id, version}, quality_release_id,
// stock {location_id, batch_id, custody_kind, reservation_id}}]},
// end_user_party {party_id, revision} (optional, S5R-D40)};
// packing.plan and packing.record_actual {shipment_id, expected_version, packages [{cartons,
// carton_from, contents [{line_id, quantity_per_carton, dye_lot_no}], gross_weight_kg, net_weight_kg,
// volume_cbm, remainder}], evidence_ids, assortment {item_id, mode, sizes [{size_code,
// units_per_carton}], units_per_carton, allow_remainder_carton, same_dye_lot_per_carton}, carton_spec
// {length_cm, width_cm, height_cm, net_weight_kg, gross_weight_kg}, container_type, container_spec_ref
// {kind, id, revision}} — dye_lot_no, remainder and the members from assortment on for an apparel
// shipment only (packing_apparel.go; S7-03); shipment.cancel {shipment_id, expected_version, reason};
// shipment.confirm {shipment_id, expected_version, evidence_ids}.
package api

import (
	"context"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.idp.xyz/idp-brant/internal/kernel"
)

// Source is FUL's event source.
const Source = "idp-brant.ful"

// Contract names FUL's command contract, the envelope's contract member on the command routes
// POST /api/brant/v1/ful/commands/<command>.
const Contract = "brant.fulfilment/0.1.0"

// Commands, reads, permissions and events (Context Map FUL, tactical model FUL aggregates).
const (
	CommandPrepareShipment = "shipment.prepare"
	CommandPlanPacking     = "packing.plan"
	CommandRecordPacking   = "packing.record_actual"
	CommandCancelShipment  = "shipment.cancel"
	CommandConfirmShipment = "shipment.confirm"

	// Reads: a shipment, an order's fulfilment, the audit trail.
	CommandGetShipment   = "shipment.get"
	CommandGetFulfilment = "order_fulfilment.get"
	CommandAudit         = "ful.audit"
	PermissionRead       = "ful.read"
	PermissionAudit      = "ful.audit"

	EventShipmentConfirmed = "idp-brant.ful.shipment_confirmed.v1"

	// Routes of a shipment (ShipmentRoute). Only RouteSupplierDirect is delivered in S5 (D-10).
	RouteSupplierDirect = "supplier_direct"
	RouteStock          = "stock"

	// States of a shipment (SM-FUL-SHIPMENT).
	StatusPrepared  = "prepared"
	StatusConfirmed = "confirmed"
	StatusCancelled = "cancelled"

	// Kinds of a packing record.
	PackingPlan   = "plan"
	PackingActual = "actual"

	// The guards shipment.confirm, commercial_release.evaluate and document_release.record name in
	// their evidence. NotWired is the value confirmations before S5 unit C1 recorded for the guards
	// that were extension points then.
	GuardCommercialRelease = "ful.commercial_release.v1"
	GuardTradeCompliance   = "cnx.trade_compliance_guard.v1"
	GuardExportLicense     = "cnx.export_license_guard.v1"
	GuardPaymentCondition  = "stl.payment_condition_guard.v1"
	GuardCreditInsurance   = "stl.credit_insurance_guard.v2" // named only for an order on insured credit (S8-01)
	GuardPartyScreening    = "pty.party_screening_guard.v1"
	GuardSupplierDelivery  = "pur.supplier_delivery_guard.v2"
	GuardQualityRelease    = "qlt.quality_release_guard.v1"
	GuardOrder             = "trd.order_guard.v1"
	NotWired               = "not_wired"

	// GuardConfirmation names, in the evidence of the documents release of a confirmed shipment, the
	// shipment confirmation whose verdicts it reused (S5 C1b): "<release>/v<version>/consumed/<guard
	// evidence SHA-256>/r<order revision the goods left under>".
	GuardConfirmation = "ful.shipment_confirmation"
	// GuardTradeComplianceCurrent names, in the evidence of the documents release of a confirmed
	// shipment whose order moved to a later revision, CNX's answer for that current revision (S5
	// C1c): "<status>/<reason>/<check>/<decision>/<license_required>/r<revision>";
	// GuardTradeCompliance names the same for the revision the goods left under.
	GuardTradeComplianceCurrent = "cnx.trade_compliance_guard.v1/current"

	MaxLines          = 200
	MaxPackages       = 500
	MaxContents       = 50
	MaxCartons        = 999999
	MaxCartonNumber   = 999999999
	MaxReason         = 1000
	MaxEvidence       = 20
	MaxShippedLookups = 200
	maxVersion        = 2147483647
)

// DeliveryLineRef names a line of a PUR supplier delivery at a version of the delivery, as PUR's
// SupplierDeliveryGuard v1 and v2 take it (R59): LineID is the order line the delivery line's commitment
// line buys, Version the delivery's verified version the shipment ships from.
type DeliveryLineRef struct {
	DeliveryID string
	LineID     string
	Version    int64
}

// StockLine is the balance a stock-route line ships from (R29). ReservationID empty issues
// unreserved quantity; a reservation named is one made for the line's order line, or for no order.
// custody_kind is one of STK's four kinds.
type StockLine struct {
	LocationID    string
	BatchID       string
	CustodyKind   string `enum:"own_warehouse,external_factory_material,external_factory_wip,in_transit"`
	ReservationID string `json:",omitempty"`
}

// ShipmentLine ships Quantity (kernel.QuantityFormat, positive, in the order line's unit) of order
// line OrderLineID. A supplier_direct line names SupplierDelivery and QualityReleaseID. A stock
// line names Stock and neither of those. Stock is omitted from the request hash when absent.
type ShipmentLine struct {
	LineID           string
	OrderLineID      string
	Quantity         string
	SupplierDelivery DeliveryLineRef
	QualityReleaseID string
	Stock            *StockLine `json:",omitempty"`
}

// Roles of a shipment's parties (ShipmentParty.Role) besides the address roles the order binds: the
// order's customer, its notify party and the end user the shipment states (S5R-D40).
const (
	PartyRoleCustomer = "customer"
	PartyRoleNotify   = "notify"
	PartyRoleEndUser  = "end_user"
)

// PartyRef names a PTY party at a confirmed revision (PartyRef v1, R44).
type PartyRef struct {
	PartyID  string
	Revision int64
}

func (r PartyRef) validate(path string) error {
	switch {
	case !kernel.ValidIdentifier(r.PartyID):
		return schema(path + "/party_id")
	case r.Revision < 1 || r.Revision > maxVersion:
		return schema(path + "/revision")
	}
	return nil
}

// PrepareShipment prepares shipment ShipmentID of order OrderID by Route. Human or AI. EndUserParty is
// the end user the shipment states (S5R-D40, optional): a confirmed PTY party at its latest confirmed
// revision, screened with the shipment's other parties (R44) and taken by CNX's licence check before
// the consignee and the customer (CNX-INV-002). JSON end_user_party {party_id, revision}; omitempty so
// that the request hash of a shipment prepared before S5R stays what it was.
type PrepareShipment struct {
	IdempotencyKey string
	ShipmentID     string
	OrderID        string
	Route          string
	Lines          []ShipmentLine
	EndUserParty   *PartyRef `json:",omitempty"`
	// OrderIDs cites every order a consolidated shipment would carry. Empty means the one OrderID.
	// Mixed document profiles are DOCUMENT_PROFILE_MISMATCH. json:"-" keeps the member out of the
	// Q01 tool schema; MarshalJSON records it in the request hash only when it is set.
	OrderIDs []string `json:"-"`
}

// PackageContent is what each carton of a package holds of shipment line LineID. DyeLotNo is the dye
// lot the packer states for it (apparel only, packing_apparel.go); omitted when empty, so a content
// without one keeps the request hash it had.
type PackageContent struct {
	LineID            string
	QuantityPerCarton string
	DyeLotNo          string `json:",omitempty"`
}

// Package is a group of Cartons equal cartons. CartonFrom is the number of its first carton (the
// cartons are numbered CartonFrom to CartonFrom+Cartons−1); GrossWeightKg, NetWeightKg and VolumeCbm
// are per carton (kernel.QuantityFormat). A plan may leave the numbers, weights and volume out; an
// actual packing states them all.
//
// Remainder declares the package a remainder carton of an apparel assortment (packing_apparel.go);
// omitted when false.
type Package struct {
	Cartons       int64
	CartonFrom    int64
	Contents      []PackageContent
	GrossWeightKg string
	NetWeightKg   string
	VolumeCbm     string
	Remainder     bool `json:",omitempty"`
}

// PlanPacking records the planned packing of shipment ShipmentID at ExpectedVersion. Human or AI.
// Assortment, CartonSpec, ContainerType and ContainerSpecRef are the apparel members
// (packing_apparel.go): a generic shipment states none (DOCUMENT_PROFILE_MISMATCH otherwise), and
// each is omitted from the request hash when absent.
type PlanPacking struct {
	IdempotencyKey   string
	ShipmentID       string
	ExpectedVersion  int64
	Packages         []Package
	EvidenceIDs      []string
	Assortment       *Assortment `json:",omitempty"`
	CartonSpec       *CartonSpec `json:",omitempty"`
	ContainerType    string      `json:",omitempty"`
	ContainerSpecRef *ConfigRef  `json:",omitempty"`
}

// RecordPacking records the actual packing of shipment ShipmentID at ExpectedVersion; EvidenceIDs
// are EVD sources such as the factory's packing list (R74). Human or AI. The apparel members are
// PlanPacking's.
type RecordPacking struct {
	IdempotencyKey   string
	ShipmentID       string
	ExpectedVersion  int64
	Packages         []Package
	EvidenceIDs      []string
	Assortment       *Assortment `json:",omitempty"`
	CartonSpec       *CartonSpec `json:",omitempty"`
	ContainerType    string      `json:",omitempty"`
	ContainerSpecRef *ConfigRef  `json:",omitempty"`
}

// CancelShipment cancels prepared shipment ShipmentID at ExpectedVersion for Reason. Human or AI.
type CancelShipment struct {
	IdempotencyKey  string
	ShipmentID      string
	ExpectedVersion int64
	Reason          string
}

// ConfirmShipment confirms prepared shipment ShipmentID at ExpectedVersion; EvidenceIDs are EVD
// sources of the shipment (R74). Human only.
type ConfirmShipment struct {
	IdempotencyKey  string
	ShipmentID      string
	ExpectedVersion int64
	EvidenceIDs     []string
}

// Command is one of FUL's commands.
type Command interface{ fulCommand() }

func (PrepareShipment) fulCommand() {}
func (PlanPacking) fulCommand()     {}
func (RecordPacking) fulCommand()   {}
func (CancelShipment) fulCommand()  {}
func (ConfirmShipment) fulCommand() {}

func schema(path string) error { return kernel.Reject(kernel.CodeSchemaInvalid, path, "") }

func invalid(path, reason string) error {
	return kernel.Reject(kernel.CodeInvalidKnownValue, path, reason)
}

// Reason reports whether s is a reason: 1 to MaxReason characters of valid UTF-8, not only white
// space, without control characters.
func Reason(s string) bool {
	n := utf8.RuneCountInString(s)
	return n >= 1 && n <= MaxReason && utf8.ValidString(s) && strings.TrimSpace(s) != "" && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Quantity parses s as a quantity in kernel.QuantityFormat.
func Quantity(s string) (kernel.Decimal, bool) {
	q, err := kernel.ParseDecimal(s, kernel.QuantityFormat)
	return q, err == nil
}

func index(path string, i int) string { return path + "/" + strconv.Itoa(i) }

func evidence(ids []string, path string) error {
	if len(ids) > MaxEvidence {
		return schema(path)
	}
	seen := map[string]bool{}
	for i, id := range ids {
		if !kernel.ValidIdentifier(id) || seen[id] {
			return schema(index(path, i))
		}
		seen[id] = true
	}
	return nil
}

func head(key, shipmentID string) error {
	switch {
	case !kernel.ValidIdentifier(key):
		return schema("/idempotency_key")
	case !kernel.ValidIdentifier(shipmentID):
		return schema("/args/shipment_id")
	}
	return nil
}

func stockCustody(kind string) bool {
	switch kind {
	case "own_warehouse", "external_factory_material", "external_factory_wip", "in_transit":
		return true
	}
	return false
}

// stockLine checks a stock-route line: a balance, no supplier delivery and no quality release.
func stockLine(l ShipmentLine, p string) error {
	if l.Stock == nil {
		return schema(p + "/stock")
	}
	if l.SupplierDelivery.DeliveryID != "" || l.SupplierDelivery.LineID != "" || l.SupplierDelivery.Version != 0 || l.QualityReleaseID != "" {
		return schema(p + "/supplier_delivery")
	}
	switch {
	case !kernel.ValidIdentifier(l.Stock.LocationID):
		return schema(p + "/stock/location_id")
	case !kernel.ValidIdentifier(l.Stock.BatchID):
		return schema(p + "/stock/batch_id")
	case !stockCustody(l.Stock.CustodyKind):
		return schema(p + "/stock/custody_kind")
	case l.Stock.ReservationID != "" && !kernel.ValidIdentifier(l.Stock.ReservationID):
		return schema(p + "/stock/reservation_id")
	}
	return nil
}

func version(v int64) error {
	if v < 1 || v > maxVersion {
		return schema("/args/expected_version")
	}
	return nil
}

// Validate checks the closed contract: identifiers, a known route, 1 to MaxLines lines with
// distinct line IDs (DUPLICATE_LINE_ID), positive quantities and complete references.
func (c PrepareShipment) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	switch {
	case !kernel.ValidIdentifier(c.OrderID):
		return schema("/args/order_id")
	case c.Route != RouteSupplierDirect && c.Route != RouteStock:
		return schema("/args/route")
	case len(c.Lines) < 1 || len(c.Lines) > MaxLines:
		return schema("/args/lines")
	case len(c.OrderIDs) > MaxLines:
		return schema("/args/order_ids")
	}
	for i, id := range c.OrderIDs {
		if !kernel.ValidIdentifier(id) {
			return schema("/args/order_ids/" + strconv.Itoa(i))
		}
	}
	seen := map[string]bool{}
	for i, l := range c.Lines {
		p := index("/args/lines", i)
		if !kernel.ValidIdentifier(l.LineID) {
			return schema(p + "/line_id")
		}
		if seen[l.LineID] {
			return kernel.Reject(kernel.CodeDuplicateLineID, p+"/line_id", "")
		}
		seen[l.LineID] = true
		q, ok := Quantity(l.Quantity)
		switch {
		case !kernel.ValidIdentifier(l.OrderLineID):
			return schema(p + "/order_line_id")
		case !ok || q.Sign() <= 0:
			return schema(p + "/quantity")
		}
		if c.Route == RouteStock {
			if err := stockLine(l, p); err != nil {
				return err
			}
			continue
		}
		if l.Stock != nil {
			return schema(p + "/stock")
		}
		switch {
		case !kernel.ValidIdentifier(l.SupplierDelivery.DeliveryID):
			return schema(p + "/supplier_delivery/delivery_id")
		case !kernel.ValidIdentifier(l.SupplierDelivery.LineID):
			return schema(p + "/supplier_delivery/line_id")
		case l.SupplierDelivery.Version < 1 || l.SupplierDelivery.Version > maxVersion:
			return schema(p + "/supplier_delivery/version")
		case !kernel.ValidIdentifier(l.QualityReleaseID):
			return schema(p + "/quality_release_id")
		}
	}
	if c.EndUserParty != nil {
		return c.EndUserParty.validate("/args/end_user_party")
	}
	return nil
}

// measure parses an optional per-carton measure; required says whether it must be stated.
func measure(s, path string, required bool) (kernel.Decimal, error) {
	if s == "" {
		if required {
			return kernel.Decimal{}, schema(path)
		}
		return kernel.Decimal{}, nil
	}
	q, ok := Quantity(s)
	if !ok || q.Sign() <= 0 {
		return kernel.Decimal{}, schema(path)
	}
	return q, nil
}

// packages checks the packages of a packing record: 1 to MaxPackages packages of 1 to MaxCartons
// cartons, each with 1 to MaxContents contents of distinct lines and positive quantities; carton
// numbers that do not overlap; a net weight not above the gross weight. An actual packing states
// carton numbers, weights and volume of every package.
func packages(ps []Package, actual bool) error {
	if len(ps) < 1 || len(ps) > MaxPackages {
		return schema("/args/packages")
	}
	type span struct{ from, to int64 }
	var numbered []span
	for i, p := range ps {
		at := index("/args/packages", i)
		switch {
		case p.Cartons < 1 || p.Cartons > MaxCartons:
			return schema(at + "/cartons")
		case p.CartonFrom < 0 || p.CartonFrom > MaxCartonNumber || (actual && p.CartonFrom == 0):
			return schema(at + "/carton_from")
		case len(p.Contents) < 1 || len(p.Contents) > MaxContents:
			return schema(at + "/contents")
		}
		seen := map[string]bool{}
		for j, c := range p.Contents {
			cp := index(at+"/contents", j)
			if !kernel.ValidIdentifier(c.LineID) {
				return schema(cp + "/line_id")
			}
			if seen[c.LineID] {
				return kernel.Reject(kernel.CodeDuplicateLineID, cp+"/line_id", "")
			}
			seen[c.LineID] = true
			if q, ok := Quantity(c.QuantityPerCarton); !ok || q.Sign() <= 0 {
				return schema(cp + "/quantity_per_carton")
			}
			if c.DyeLotNo != "" && !DyeLotNo(c.DyeLotNo) {
				return schema(cp + "/dye_lot_no")
			}
		}
		gross, err := measure(p.GrossWeightKg, at+"/gross_weight_kg", actual)
		if err != nil {
			return err
		}
		net, err := measure(p.NetWeightKg, at+"/net_weight_kg", actual)
		if err != nil {
			return err
		}
		if _, err = measure(p.VolumeCbm, at+"/volume_cbm", actual); err != nil {
			return err
		}
		if p.GrossWeightKg != "" && p.NetWeightKg != "" && net.Cmp(gross) > 0 {
			return invalid(at+"/net_weight_kg", "The net weight is above the gross weight")
		}
		if p.CartonFrom > 0 {
			s := span{p.CartonFrom, p.CartonFrom + p.Cartons - 1}
			if s.to > MaxCartonNumber {
				return schema(at + "/carton_from")
			}
			for _, o := range numbered {
				if s.from <= o.to && o.from <= s.to {
					return invalid(at+"/carton_from", "Carton numbers overlap those of another package")
				}
			}
			numbered = append(numbered, s)
		}
	}
	return nil
}

// Validate checks the closed contract of a planned packing.
func (c PlanPacking) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	if err := packages(c.Packages, false); err != nil {
		return err
	}
	if err := (ApparelPacking{c.Assortment, c.CartonSpec, c.ContainerType, c.ContainerSpecRef}).validate(c.Packages); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids")
}

// Validate checks the closed contract of an actual packing: every package states its carton
// numbers, gross and net weight and volume.
func (c RecordPacking) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	if err := packages(c.Packages, true); err != nil {
		return err
	}
	if err := (ApparelPacking{c.Assortment, c.CartonSpec, c.ContainerType, c.ContainerSpecRef}).validate(c.Packages); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids")
}

// Validate checks the closed contract.
func (c CancelShipment) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	if !Reason(c.Reason) {
		return schema("/args/reason")
	}
	return nil
}

// Validate checks the closed contract.
func (c ConfirmShipment) Validate() error {
	if err := head(c.IdempotencyKey, c.ShipmentID); err != nil {
		return err
	}
	if err := version(c.ExpectedVersion); err != nil {
		return err
	}
	return evidence(c.EvidenceIDs, "/args/evidence_ids")
}

// Receipt is the closed success answer of a command.
type Receipt struct {
	ActionID   string
	ObjectID   string
	RowVersion int64
	Status     string
	Replayed   bool
}

// OrderBinding is an order as a shipment binds it: at an order revision and its order hash (TRD
// OrderBinding).
type OrderBinding struct {
	OrderID       string
	OrderRevision int64
	OrderHash     string
}

// ShipmentReceipt answers every shipment command: the receipt (ObjectID the shipment, Status its
// state) and the order the shipment binds. UncheckedGuards names, for a confirmed shipment, the
// extension points its confirmation recorded as not wired. A shipment.prepare answered from the
// stored shipment (the same request by the same preparer under another key) is Replayed.
type ShipmentReceipt struct {
	Receipt
	Order           OrderBinding
	UncheckedGuards []string
}

// ShipmentLineView is a shipment line as the reads show it: the order line with its SKU
// specification, unit and quantity at the bound order revision, the quantity shipped, the supplier
// delivery line at the version bound with the purchase commitment and supplier it is of, and the
// quality release.
type ShipmentLineView struct {
	LineID            string
	OrderLineID       string
	SkuID             string
	SpecRevision      int64
	UnitID            string
	UnitRevision      int64
	OrderLineQuantity string
	Quantity          string
	SupplierDelivery  DeliveryLineRef
	CommitmentID      string
	SupplierID        string
	QualityReleaseID  string
	// QualityConcession: QLT granted the line's quality release on an approved concession (S5R-D18,
	// recorded when the shipment was prepared; false for a shipment prepared before S5R).
	QualityConcession bool
	// Stock is set on a stock-route line (R29). A supplier_direct line leaves it empty.
	Stock *StockLine `json:",omitempty"`
}

// ShipmentParty is a party the confirmation screens (R44): the order's customer (Role customer, no
// address), the party of an address role the order binds (buyer, payer, consignee, …), the order's
// notify party (Role notify, S5R-D40) or the end user the shipment states (Role end_user, no address,
// S5R-D40).
type ShipmentParty struct {
	Role          string
	PartyID       string
	PartyRevision int64
	AddressID     string
}

// PackingView is a packing record: its kind and version, the packages, the totals derived from them
// and who recorded it.
//
// Apparel is what an apparel packing record stated and was validated on (packing_apparel.go); nil
// for a record without apparel members, which reads as it did.
type PackingView struct {
	Kind           string `enum:"plan,actual"`
	Version        int64
	Packages       []Package
	CartonCount    int64
	GrossWeightKg  string
	NetWeightKg    string
	VolumeCbm      string
	EvidenceIDs    []string
	RecordedBy     kernel.ActorRef
	RecordedAt     time.Time
	AuthorityEpoch int64
	Apparel        *ApparelPackingView
}

// GuardEvidence is one named value of a confirmation's evidence.
type GuardEvidence struct {
	Name  string
	Value string
}

// ConfirmationView is the confirmation of a shipment: who confirmed it when, the evidence it
// cited, what every guard answered in the confirming transaction, the SHA-256 of those entries, and
// the extension points recorded as not wired.
type ConfirmationView struct {
	ConfirmedBy     kernel.ActorRef
	ConfirmedAt     time.Time
	AuthorityEpoch  int64
	EvidenceIDs     []string
	Guards          []GuardEvidence
	GuardsSHA256    string
	UncheckedGuards []string
}

// CancellationView is the cancellation of a shipment.
type CancellationView struct {
	Reason         string
	CancelledBy    kernel.ActorRef
	CancelledAt    time.Time
	AuthorityEpoch int64
}

// ShipmentView is a shipment as the reads show it. DocumentProfile is the document profile of the
// order it ships (generic or apparel; ADR-BR-EXT-003), stored when the shipment was prepared. Number
// is the shipment's formal number (S7-12; POL document type shipment), which it took when it was
// first prepared — booking needs it — and never changes, whatever becomes of the shipment; empty for
// a shipment prepared before shipments were numbered. Consolidation is the standing consolidation it is
// in (consolidation.go), nil for none. CartonMeasurements are the cartons of a confirmed shipment as a
// costing measures them (packing_apparel.go), empty when there is none to state.
type ShipmentView struct {
	ShipmentID      string
	Number          string
	DocumentProfile string `enum:"generic,apparel"`
	Status          string `enum:"prepared,confirmed,cancelled"`
	RowVersion      int64
	Route           string `enum:"supplier_direct,stock"`
	Order           OrderBinding
	CustomerID      string
	Lines           []ShipmentLineView
	Parties         []ShipmentParty
	PackingPlan     *PackingView
	ActualPacking   *PackingView
	PreparedBy      kernel.ActorRef
	PreparedAt      time.Time
	AuthorityEpoch  int64
	Confirmation    *ConfirmationView
	Cancellation    *CancellationView
	Consolidation   *ShipmentConsolidation

	CartonMeasurements []CartonMeasurement
}

// FulfilmentLine is an order line's fulfilment now: its quantity at the order's current revision
// (empty when that revision no longer has the line), what the confirmed shipments shipped of it
// over every revision, what remains, and what prepared shipments plan to ship.
type FulfilmentLine struct {
	OrderLineID   string
	UnitID        string
	UnitRevision  int64
	OrderQuantity string
	Shipped       string
	Remaining     string
	Prepared      string
}

// FulfilmentShipment is one shipment of an order. ShipmentID and Number (its formal number, S7-12;
// empty for one prepared before shipments were numbered) are empty for one the reader does not see.
type FulfilmentShipment struct {
	ShipmentID    string
	Number        string
	Status        string `enum:"prepared,confirmed,cancelled"`
	OrderRevision int64
	ConfirmedAt   time.Time
}

// FulfilmentView is the fulfilment of an order (OrderFulfilment): the order as TRD shows it now,
// its lines with the shipped quantities derived from the confirmed shipment lines, and its
// shipments.
type FulfilmentView struct {
	Order       OrderBinding
	OrderStatus string
	Lines       []FulfilmentLine
	Shipments   []FulfilmentShipment
	CheckedAt   time.Time
}

// Commands is FUL's command entry point. Errors are *kernel.Rejection for refusals. An error that
// is application.ErrCommitUncertain from IDP-Bento-Go means the outcome is unknown: the caller sends
// the same command with the same idempotency key again, or reconciles it.
type Commands interface {
	PrepareShipment(ctx context.Context, cmd PrepareShipment) (ShipmentReceipt, error)
	PlanPacking(ctx context.Context, cmd PlanPacking) (ShipmentReceipt, error)
	RecordPacking(ctx context.Context, cmd RecordPacking) (ShipmentReceipt, error)
	CancelShipment(ctx context.Context, cmd CancelShipment) (ShipmentReceipt, error)
	ConfirmShipment(ctx context.Context, cmd ConfirmShipment) (ShipmentReceipt, error)
}

// Queries is FUL's audited read side.
type Queries interface {
	// GetShipment returns a shipment the caller sees, audited as shipment.get (ful.read): NOT_FOUND
	// otherwise.
	GetShipment(ctx context.Context, shipmentID string) (ShipmentView, error)
	// GetFulfilment returns the fulfilment of an order TRD shows the caller, audited as
	// order_fulfilment.get (ful.read): NOT_FOUND otherwise. Shipments outside the caller's data
	// scope count without their IDs.
	GetFulfilment(ctx context.Context, orderID string) (FulfilmentView, error)
	// Audit returns FUL's audit trail (ful.audit).
	Audit(ctx context.Context) ([]kernel.AuditEntry, error)
	// AuditPage returns a page of that trail, most recently recorded first.
	AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error)
}

// Auditor records a request an inbound adapter refused before it became a command.
type Auditor interface {
	AuditRejected(ctx context.Context, command, objectID, code string) error
}

// Reconciliation is what became of a command whose answer the caller lost.
type Reconciliation struct {
	State    kernel.ReconcileState
	ActionID string
	ObjectID string
	Receipt  *Receipt
}

// Reconciler recovers from an unknown outcome without executing anything (contract 06, 动作对账).
// Reconciling needs ful.read, not the command's own permission.
type Reconciler interface {
	Reconcile(ctx context.Context, cmd Command) (Reconciliation, error)
}
