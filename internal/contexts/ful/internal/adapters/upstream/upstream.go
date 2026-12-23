// Package upstream implements FUL's ports over the api packages of TRD, QLT, PUR, PTY, CNX and STL: their
// lookups before FUL's transaction and their guard functions, executed with FUL's own executor
// inside it.
package upstream

import (
	"context"
	"errors"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/application"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	qltapi "go.idp.xyz/idp-brant/internal/contexts/qlt/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
)

// TRDLookups are the TRD lookups FUL reads before its transaction (R27): ActiveOrderRef v1 and
// OrderRevisionRef v1 (S5R-D35). *trd.Module implements them.
type TRDLookups interface {
	trdapi.ActiveOrderLookups
	trdapi.OrderRevisionLookups
}

// TRD is FUL's port to TRD's sales orders (R27): ActiveOrderRef v1, OrderRevisionRef v1 and
// OrderGuard v1.
type TRD struct {
	Orders TRDLookups
}

func (t TRD) ResolveActiveOrders(ctx context.Context, ids []string) (map[string]trdapi.ActiveOrderFact, error) {
	return t.Orders.ResolveActiveOrders(ctx, ids)
}

// ErrNoOrderSightSet is ReadableOrderSet's answer when the lookups it was given publish no
// OrderSightSetLookups: nobody decided which orders the caller reads.
var ErrNoOrderSightSet = errors.New("ful: TRD's lookups publish no readable order set (OrderSightSetLookups)")

var _ application.OrderSightSet = TRD{}

// ReadableOrderSet asks TRD's OrderSightSetLookups for every order the caller reads.
func (t TRD) ReadableOrderSet(ctx context.Context) (trdapi.ReadableOrderSet, error) {
	sets, ok := t.Orders.(trdapi.OrderSightSetLookups)
	if !ok {
		return trdapi.ReadableOrderSet{}, ErrNoOrderSightSet
	}
	return sets.ReadableOrderSet(ctx)
}

// ResolveOrderRevisions reads committed order revisions by (order, revision) (OrderRevisionRef v1,
// S5R-D35).
func (t TRD) ResolveOrderRevisions(ctx context.Context, keys []trdapi.OrderRevisionKey) (map[trdapi.OrderRevisionKey]trdapi.OrderRevisionFact, error) {
	return t.Orders.ResolveOrderRevisions(ctx, keys)
}

// GuardOrder runs OrderGuard v1, which locks the order row FOR SHARE until FUL's transaction ends.
func (TRD) GuardOrder(ctx context.Context, exec bentopg.Executor, b trdapi.OrderBinding) (trdapi.OrderVerdict, error) {
	return trdapi.ScanOrderGuard(b, exec.QueryRow(ctx, trdapi.OrderGuardSQL, trdapi.OrderGuardArgs(b)...).Scan)
}

// OrderState runs TRD's order state read (brant_trd.order_state_v1), which takes no lock: what the
// order is now, as the last TRD command that committed left it.
func (TRD) OrderState(ctx context.Context, exec bentopg.Executor, orderID string) (trdapi.OrderState, error) {
	return trdapi.ScanOrderState(orderID, exec.QueryRow(ctx, trdapi.OrderStateSQL, trdapi.OrderStateArgs(orderID)...).Scan)
}

// QLT is FUL's port to QLT's quality releases (R26): QualityReleaseRef v1 and QualityReleaseGuard v1.
type QLT struct {
	Releases qltapi.ReleaseLookups
}

func (q QLT) ResolveReleases(ctx context.Context, ids []string, at time.Time) (map[qltapi.QualityReleaseRef]qltapi.ResolvedRelease, error) {
	return q.Releases.ResolveReleases(ctx, ids, at)
}

// GuardRelease runs QualityReleaseGuard v1, which locks the release row FOR SHARE until FUL's
// transaction ends.
func (QLT) GuardRelease(ctx context.Context, exec bentopg.Executor, ref qltapi.QualityReleaseRef, at time.Time) (qltapi.QualityReleaseVerdict, error) {
	return qltapi.ScanQualityReleaseGuard(ref, exec.QueryRow(ctx, qltapi.QualityReleaseGuardSQL, qltapi.QualityReleaseGuardArgs(ref, at)...).Scan)
}

// PUR is FUL's port to PUR's supplier deliveries (R59): DeliveryLookups v1 before FUL's transaction
// and SupplierDeliveryGuard v2 inside it.
type PUR struct {
	Deliveries purapi.DeliveryLookups
}

func purRef(r fulapi.DeliveryLineRef) purapi.DeliveryLineRef {
	return purapi.DeliveryLineRef{DeliveryID: r.DeliveryID, LineID: r.LineID, Version: r.Version}
}

// ResolveDeliveryLines answers the delivery lines among refs the caller reads, with the commitment
// line each is delivered against; PUR's Code is passed on as PUR decides it.
func (p PUR) ResolveDeliveryLines(ctx context.Context, refs []fulapi.DeliveryLineRef) (map[fulapi.DeliveryLineRef]application.DeliveryLine, error) {
	out := map[fulapi.DeliveryLineRef]application.DeliveryLine{}
	if len(refs) == 0 {
		return out, nil
	}
	asked := make([]purapi.DeliveryLineRef, len(refs))
	for i, r := range refs {
		asked[i] = purRef(r)
	}
	got, err := p.Deliveries.ResolveDeliveryLines(ctx, asked)
	if err != nil {
		return nil, err
	}
	for _, r := range refs {
		l, ok := got[purRef(r)]
		if !ok {
			continue
		}
		c := l.Line
		out[r] = application.DeliveryLine{Ref: r, Known: true, Status: l.Status, VerifiedVersion: l.VerifiedVersion, CommitmentID: c.Ref.CommitmentID,
			SupplierID: c.SupplierID, OrderID: c.OrderID, OrderLineID: c.Ref.OrderLineID, SkuID: c.SkuID, SpecRevision: c.SpecRevision,
			UnitID: c.UnitID, UnitRevision: c.UnitRevision, VerifiedQuantity: l.VerifiedQuantity, LineVerifiedQuantity: l.CommitmentLineVerified,
			LineDisposedQuantity: l.CommitmentLineDisposed, Code: l.Code}
	}
	return out, nil
}

// GuardDeliveryLine runs SupplierDeliveryGuard v2 (S5R-D05), which locks the line's commitment root
// FOR SHARE until FUL's transaction ends.
func (PUR) GuardDeliveryLine(ctx context.Context, exec bentopg.Executor, ref fulapi.DeliveryLineRef) (application.DeliveryLine, error) {
	r := purRef(ref)
	v, err := purapi.ScanSupplierDeliveryGuardV2(r, exec.QueryRow(ctx, purapi.SupplierDeliveryGuardV2SQL, purapi.SupplierDeliveryGuardArgs(r)...).Scan)
	if err != nil {
		return application.DeliveryLine{}, err
	}
	return application.DeliveryLine{Ref: ref, Known: v.Known, Status: v.Status, VerifiedVersion: v.VerifiedVersion, CommitmentID: v.CommitmentID,
		SupplierID: v.SupplierID, OrderID: v.OrderID, OrderLineID: v.OrderLineID, SkuID: v.SkuID, SpecRevision: v.SpecRevision, UnitID: v.UnitID,
		UnitRevision: v.UnitRevision, VerifiedQuantity: v.VerifiedQuantity, LineVerifiedQuantity: v.LineVerifiedQuantity,
		LineDisposedQuantity: v.LineDisposedQuantity, Code: v.Code}, nil
}

// CNX is FUL's port to CNX's guards (R56): TradeComplianceGuard v1 and ExportLicenseGuard v1.
type CNX struct{}

// GuardTradeCompliance runs TradeComplianceGuard v1 on order revision b at instant at, which locks
// the revision's check FOR SHARE until FUL's transaction ends.
func (CNX) GuardTradeCompliance(ctx context.Context, exec bentopg.Executor, b cnxapi.OrderBinding, at time.Time) (cnxapi.TradeComplianceVerdict, error) {
	return cnxapi.ScanTradeComplianceGuard(b, exec.QueryRow(ctx, cnxapi.TradeComplianceGuardSQL, cnxapi.TradeComplianceGuardArgs(b, at)...).Scan)
}

// GuardExportLicense runs ExportLicenseGuard v1 on shipment shipmentID at instant at, which locks the
// shipment's licence and allocation FOR SHARE until FUL's transaction ends.
func (CNX) GuardExportLicense(ctx context.Context, exec bentopg.Executor, shipmentID string, at time.Time) (cnxapi.ExportLicenseVerdict, error) {
	return cnxapi.ScanExportLicenseGuard(shipmentID, exec.QueryRow(ctx, cnxapi.ExportLicenseGuardSQL, cnxapi.ExportLicenseGuardArgs(shipmentID, at)...).Scan)
}

// STL is FUL's port to STL's payment condition (R45): PaymentConditionGuard v2 and CreditInsuranceGuard v2.
type STL struct{}

// GuardPaymentCondition runs PaymentConditionGuard v2 for q, which locks the order's account, and the letters of credit and
// presentations the condition stands on, FOR SHARE until FUL's transaction ends.
func (STL) GuardPaymentCondition(ctx context.Context, exec bentopg.Executor, q stlapi.PaymentQuery) (stlapi.PaymentVerdict, error) {
	return stlapi.ScanPaymentConditionV2(q, exec.QueryRow(ctx, stlapi.PaymentConditionSQLV2, stlapi.PaymentConditionArgsV2(q)...).Scan)
}

// GuardCreditInsurance runs CreditInsuranceGuard v2 for q (S8-01), which for an order on insured credit locks the policy
// FOR SHARE and the buyer limit FOR NO KEY UPDATE until FUL's transaction ends.
func (STL) GuardCreditInsurance(ctx context.Context, exec bentopg.Executor, q stlapi.CreditInsuranceQuery) (stlapi.CreditInsuranceVerdict, error) {
	return stlapi.ScanCreditInsuranceV2(q, exec.QueryRow(ctx, stlapi.CreditInsuranceGuardSQLV2, stlapi.CreditInsuranceArgs(q)...).Scan)
}

// GuardOverShipmentCredit runs OverShipmentCreditGuard v1 for q (ADR-BR-EXT-007), which locks the
// order revision's live credit reservation FOR SHARE until FUL's transaction ends.
func (STL) GuardOverShipmentCredit(ctx context.Context, exec bentopg.Executor, q stlapi.OverShipmentQuery) (stlapi.OverShipmentVerdict, error) {
	return stlapi.ScanOverShipmentCredit(q, exec.QueryRow(ctx, stlapi.OverShipmentCreditSQL, stlapi.OverShipmentCreditArgs(q)...).Scan)
}

// PTY is FUL's port to PTY's party screening (R44): PartyScreeningGuard v1.
type PTY struct{}

// GuardScreening runs PartyScreeningGuard v1 at instant at, which locks the party's screening root,
// the party and the lists the conclusion used FOR SHARE until FUL's transaction ends.
func (PTY) GuardScreening(ctx context.Context, exec bentopg.Executor, partyID string, at time.Time) (ptyapi.ScreeningGuardResult, error) {
	var g ptyapi.ScreeningGuardResult
	err := exec.QueryRow(ctx, ptyapi.ScreeningGuardSQL, partyID, at).Scan(g.Targets()...)
	return g, err
}
