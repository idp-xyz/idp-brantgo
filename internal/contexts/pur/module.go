// Package pur assembles the PUR bounded context (procurement and supply allocation: purchase
// drafts and the demand allocation of active order lines, purchase commitments and supplier
// confirmations, supplier deliveries on the direct delivery route, commitment changes and
// cancellation, the allocation reviews that follow an order change). Code outside PUR uses it through
// package api; everything under internal/ is private to PUR.
package pur

import (
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	"go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/adapters/events"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/adapters/orders"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/pur/internal/application"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
)

// Module is PUR wired to PostgreSQL through its own IDP-Bento-Go transaction owner.
type Module struct {
	application.Service
}

var (
	_ api.Commands    = (*Module)(nil)
	_ api.Queries     = (*Module)(nil)
	_ api.ListQueries = (*Module)(nil)
	_ api.Auditor     = (*Module)(nil)
	_ api.Reconciler  = (*Module)(nil)

	_ api.InspectionSubjects = (*Module)(nil)
	_ api.DeliveryLookups    = (*Module)(nil)
	_ api.CommitmentRefs     = (*Module)(nil)
	_ api.ReceiptRequests    = (*Module)(nil)
	_ api.SubcontractDemands = (*Module)(nil)
)

// Upstream are the lookups of PUR's upstream contexts: TRD's orders through PUR's port Orders (R19),
// SUP's supply conditions (R20), CST's cost snapshots (R21), PTY's parties (R22), POL's
// configurations and purchase order numbers (R48), CAT's specifications (R52) and EVD's sources and
// files (R76).
type Upstream = application.Upstream

// Numbers is POL's NumberIssue v1 and Sources EVD's SourceRef v1 and FileRef v1, as PUR uses them.
type (
	Numbers = application.Numbers
	Sources = application.Sources
)

// The port to TRD (ActiveOrderRef v1 and OrderGuard v1) and what passes through it.
type (
	Orders        = application.Orders
	Order         = application.Order
	OrderBinding  = application.OrderBinding
	OrderLine     = application.OrderLine
	OrderUnit     = application.OrderUnit
	OrderRfq      = application.OrderRfq
	OrderSnapshot = application.OrderSnapshot
	OrderDelivery = application.OrderDelivery
	OrderVerdict  = application.OrderVerdict
	// OrderSightSet and OrderSet are the half of the port allocation_review.list uses: every order the
	// caller reads (TRD OrderSightSetLookups).
	OrderSightSet = application.OrderSightSet
	OrderSet      = application.OrderSet
)

// Order codes TRD answers, which PUR passes on.
const (
	OrderNotActive        = application.OrderNotActive
	OrderApprovalRequired = application.OrderApprovalRequired
	OrderApprovalRevoked  = application.OrderApprovalRevoked
	OrderStale            = application.OrderStale
)

// TRDOrders is PUR's port to TRD on TRD's api: ActiveOrderLookups before PUR's transaction and
// OrderGuard v1 inside it with PUR's own executor.
func TRDOrders(lookups trdapi.ActiveOrderLookups) Orders { return orders.TRD{Lookups: lookups} }

// OrderProfiles is PUR's port to TRD's OrderProfile v1 (S7-03).
type OrderProfiles = application.OrderProfiles

// TRDProfiles is the port to TRD's OrderProfile v1 (brant_trd.order_profile_v1), the document
// profile InspectionSubject v1 states.
func TRDProfiles() OrderProfiles { return orders.TRD{} }

// New wires PUR to db, a transaction owner that belongs to PUR alone, and to its upstreams.
func New(db *bentopg.DB, upstream Upstream) (*Module, error) {
	if !upstream.Complete() {
		return nil, errors.New("pur: module needs TRD's orders, POL's numbers and the lookups of SUP, CST, PTY, POL, CAT and EVD")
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
		Outbox: outbox, Clock: clock, ReplayRead: api.CommandGetDraft, Visible: application.Visible,
	}}}, nil
}

// Subscriptions are PUR's Inbox consumers on its own transaction owner (repository structure §07):
// pur.allocation_review, which has TRD's OrderAmended, OrderCancelled and OrderRemainderClosed open
// an allocation review of what the change touches (Context Map R19; PL-09; WF-06 step 4).
func (m *Module) Subscriptions() []messaging.Subscription {
	return events.Subscriptions(m.Ledger.DB, m.Service)
}
