// Package stl assembles the STL bounded context (business settlement). S5 unit A6 brings its first
// aggregate, CustomerCredit — credit limits, reservations and decisions — and CreditGuard v1 for
// TRD; settlements, funds, applications and order accounts follow. Code outside STL uses it
// through package api; everything under internal/ is private to STL.
package stl

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	clmapi "go.idp.xyz/idp-brant/internal/contexts/clm/api"
	cnxapi "go.idp.xyz/idp-brant/internal/contexts/cnx/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/api"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/events"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/invoices"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/orders"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/adapters/sources"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/application"
	"go.idp.xyz/idp-brant/internal/contexts/stl/internal/domain/settlement"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Module is STL wired to PostgreSQL through its own IDP-Bento-Go transaction owner.
type Module struct {
	application.Service
}

var (
	_ api.Commands   = (*Module)(nil)
	_ api.Queries    = (*Module)(nil)
	_ api.Auditor    = (*Module)(nil)
	_ api.Reconciler = (*Module)(nil)

	_ api.FundCommands      = (*Module)(nil)
	_ api.FundQueries       = (*Module)(nil)
	_ api.FundRecordLookups = (*Module)(nil)

	_ api.ReviewCommands = (*Module)(nil)
	_ api.ReviewQueries  = (*Module)(nil)

	_ api.SettlementCommands = (*Module)(nil)
	_ api.SettlementQueries  = (*Module)(nil)

	_ api.CreditNoteCommands = (*Module)(nil)
	_ api.CreditNoteQueries  = (*Module)(nil)
	_ api.CreditNoteLookups  = (*Module)(nil)

	_ api.ResultCommands = (*Module)(nil)
	_ api.ResultQueries  = (*Module)(nil)

	_ api.OpeningCommands = (*Module)(nil)
	_ api.OpeningQueries  = (*Module)(nil)

	_ api.PayerCommands = (*Module)(nil)

	_ api.PayableCommands = (*Module)(nil) // S5R-D20, S5R-D22 (R8)
	_ api.PayableQueries  = (*Module)(nil) // a payable adjustment by its ID (stl-read-followups)

	_ api.ListQueries = (*Module)(nil) // the lists of the workbench's settlement pages

	_ api.CreditListQueries = (*Module)(nil) // the reads of the page 客户信用 (ui-reads-d)
	_ api.ResultListQueries = (*Module)(nil) // the list of the page 订单损益 (ui-reads-d)
	_ api.WorkbenchQueries  = (*Module)(nil) // the reads the workbench still lacked (S7-06)

	_ api.GLExportCommands = (*Module)(nil) // posting vouchers for the external ledger (S7-08)
	_ api.GLExportQueries  = (*Module)(nil)

	_ api.InsuranceCommands = (*Module)(nil) // export credit insurance and forward exchange contracts (S8-01)
	_ api.InsuranceQueries  = (*Module)(nil)
	_ api.ForwardCommands   = (*Module)(nil)
	_ api.ForwardQueries    = (*Module)(nil)

	_ api.LetterCommands       = (*Module)(nil) // letters of credit (S8-01)
	_ api.LetterQueries        = (*Module)(nil)
	_ api.PresentationCommands = (*Module)(nil) // presentations of documents (S8-01)
	_ api.PresentationQueries  = (*Module)(nil)

	_ api.OrderFigureLookups = (*Module)(nil) // the group's other company and its margin view (S8-02)

	_ api.BankCommands = (*Module)(nil) // bank statements (S8-03)
	_ api.BankQueries  = (*Module)(nil)
)

// Upstream are the lookups of STL's upstream contexts: TRD's orders through STL's port Orders (R32),
// POL's configurations (R33), PTY's parties and trading profiles (R43) and EVD's sources (R75); and POL's
// number.issue (R33, S7-12 batch 4), which numbers STL's documents.
type Upstream = application.Upstream

// Numbers is STL's port to POL's NumberIssue v1 (R33, S7-12 batch 4); polapi.Commands satisfies it.
type Numbers = application.Numbers

// Workbooks is STL's port to a reader of XLSX workbooks (S8-03), and what passes through it; Upstream.Workbooks is optional.
type (
	Workbooks = application.Workbooks
	SheetRow  = application.SheetRow
	SheetCell = application.SheetCell
)

// What Workbooks.FirstSheet says of a workbook STL does not take.
var (
	ErrSheetTooLarge = application.ErrSheetTooLarge
	ErrNoResult      = application.ErrNoResult
)

// Parties is STL's port to PTY (R43): PartyRef v1 and TradingProfileRef v1 (S5R-D21).
type Parties = application.Parties

// The port to TRD (OrderCommercialSnapshot v1) and what passes through it.
type (
	Orders       = application.Orders
	Order        = application.Order
	OrderBinding = application.OrderBinding
	OrderStage   = application.OrderStage
	CurrencyRef  = application.CurrencyRef
	// OrderAnalysis is the order's analysis rate (TRD AnalysisFX) a cross-currency application compares with (C8).
	OrderAnalysis = application.OrderAnalysis
	// OrderSightSet and OrderSet are the half of the port order_result.list uses: every order the caller reads (TRD
	// OrderSightSetLookups, ui-reads-d).
	OrderSightSet = application.OrderSightSet
	OrderSet      = application.OrderSet
)

// Order states TRD reports.
const (
	OrderDraft  = application.OrderDraft
	OrderActive = application.OrderActive
)

// The order-level halves of STL's ports to FUL and PUR (C9, the order result): FULShipmentLines and
// PURSettlementSources implement them.
type (
	OrderShipments    = application.OrderShipments
	OrderShipmentLine = application.OrderShipmentLine
	OrderPurchases    = application.OrderPurchases
	OrderPurchaseLine = application.OrderPurchaseLine
	// OrderDisposition is an approved disposition of a commitment line's goods (R31 PurchaseLineRef v1; S5R-D42).
	OrderDisposition = application.OrderDisposition
)

// PurchaseInvoices is STL's port to CNX's PurchaseInvoiceRef v1 (R55, S5R-D20) and what passes through it; Upstream.Invoices
// is optional (nil: CNX shows STL no purchase invoice).
type (
	PurchaseInvoices     = application.PurchaseInvoices
	PurchaseInvoiceQuery = application.PurchaseInvoiceQuery
	PurchaseInvoice      = application.PurchaseInvoice
	PurchaseInvoiceMatch = application.PurchaseInvoiceMatch
)

// CNXPurchaseInvoices is STL's port to CNX on CNX's api: PurchaseInvoiceLookups (PurchaseInvoiceRef v1, R55, S5R-D20)
// before STL's transaction. CNX is composed after STL, so lookups returns CNX's lookups once CNX exists (nil: CNX shows
// no purchase invoice).
func CNXPurchaseInvoices(lookups func() cnxapi.PurchaseInvoiceLookups) PurchaseInvoices {
	return invoices.CNX{Lookups: lookups}
}

// TRDOrders is STL's port to TRD on TRD's api: OrderSnapshotLookups (OrderCommercialSnapshot v1,
// R32) before STL's transaction; when lookups also answers OrderRevisionLookups (OrderRevisionRef v1), the Incoterm a
// charge's cost component is checked against is the sealed revision's (S5R-D24).
func TRDOrders(lookups trdapi.OrderSnapshotLookups) Orders { return orders.TRD{Lookups: lookups} }

// The ports to the sources of settlement statements and what passes through them (S5-04b).
type (
	Shipments      = application.Shipments
	Deliveries     = application.Deliveries
	ShipmentSource = application.ShipmentSource
	DeliverySource = application.DeliverySource
	ShipmentLine   = settlement.ShipmentLine
	DeliveryLine   = settlement.DeliveryLine
)

// FULShipmentLines is STL's port to FUL on FUL's api: ShipmentLineLookups (ShipmentLineRef v1, R30)
// before STL's transaction. FUL is composed after STL, so lookups returns FUL's lookups once FUL
// exists (S5 decision D-2; nil: FUL shows no line).
func FULShipmentLines(lookups func() fulapi.ShipmentLineLookups) Shipments {
	return sources.FUL{Lookups: lookups}
}

// PURSettlementSources is STL's port to PUR on PUR's api: DeliveryLookups.ResolveSettlementSources
// (PurchaseSettlementSource v1, R31) before STL's transaction.
func PURSettlementSources(lookups purapi.DeliveryLookups) Deliveries {
	return sources.PUR{Lookups: lookups}
}

// Claims is CLM's CreditRequest v1 (R35).
type Claims = application.Claims

type clmCredits struct{ lookups func() clmapi.CreditLookups }

// CLMCredits binds CreditRequest v1. CLM is composed after STL, so the lookup is a function (D-2).
func CLMCredits(lookups func() clmapi.CreditLookups) Claims { return clmCredits{lookups} }

func (c clmCredits) ResolveCreditRequest(ctx context.Context, claimID, remedyID string) (clmapi.CreditRequest, error) {
	l := c.lookups()
	if l == nil {
		return clmapi.CreditRequest{}, kernel.Reject(kernel.CodeNotFound, "/args/claim_id", "")
	}
	return l.ResolveCreditRequest(ctx, claimID, remedyID)
}

func (c clmCredits) ResolveOrderClaims(ctx context.Context, orderID string) ([]clmapi.OrderClaim, error) {
	l := c.lookups()
	if l == nil {
		return nil, nil
	}
	return l.ResolveOrderClaims(ctx, orderID)
}

// New wires STL to db, a transaction owner that belongs to STL alone, and to its upstreams.
func New(db *bentopg.DB, upstream Upstream) (*Module, error) {
	if !upstream.Complete() {
		return nil, errors.New("stl: module needs TRD's orders, the lookups of POL, PTY and EVD, the settlement sources of FUL and PUR, " +
			"and POL's number.issue")
	}
	policy, err := authorization.NewPolicy(application.Rules()...)
	if err != nil {
		return nil, err
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	clock := bento.SystemClock{}
	return &Module{application.Service{Clock: clock, Upstream: upstream, Ledger: &action.Ledger{
		DB: db, Schema: postgres.Schema, Source: api.Source, Authorizer: authorization.Authorizer{Policy: policy},
		Outbox: outbox, Clock: clock, ReplayRead: api.CommandGetReservation, Visible: application.Visible,
	}}}, nil
}

// Subscriptions are STL's Inbox consumers on its own transaction owner (repository structure §07):
// stl.order_credit, which has TRD's order events consume and release the order's credit reservations
// (Context Map R32; PL-12, PL-13) and moves them to an amended revision, and stl.order_account, which
// opens an activated order's account and opens the payment plan review of an amended one (D-4, D-18,
// PL-09); and stl.insurance_declaration, which opens the declaration of a shipment FUL confirmed on
// insured credit (R30, S8-01).
func (m *Module) Subscriptions() []messaging.Subscription {
	return events.Subscriptions(m.Ledger.DB, m.Service)
}
