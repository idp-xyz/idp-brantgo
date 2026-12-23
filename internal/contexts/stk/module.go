// Package stk assembles the STK bounded context (inventory, FIFO cost layers, reservations and
// StockAvailability v1; WBS S6-01). Code outside STK uses it through package api.
package stk

import (
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	catapi "go.idp.xyz/idp-brant/internal/contexts/cat/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	"go.idp.xyz/idp-brant/internal/contexts/stk/api"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/stk/internal/application"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
)

// Module is STK wired to PostgreSQL through its own transaction owner.
type Module struct {
	application.Service
}

var (
	_ api.Commands        = (*Module)(nil)
	_ api.Queries         = (*Module)(nil)
	_ api.Auditor         = (*Module)(nil)
	_ api.Reconciler      = (*Module)(nil)
	_ api.MovementQueries = (*Module)(nil)
	_ api.ListQueries     = (*Module)(nil)
)

// New wires STK to db, a transaction owner that belongs to STK alone. skus is CAT's SkuRef v1 (R104),
// which knows the goods a receipt without a purchase line and a count bring in. receipts is PUR's
// ReceiptRequest v1 (R28); nil refuses a receipt that cites a commitment or a hold. numbers is POL's
// commands for NumberIssue v1 (R92, S7-12): POL numbers goods receipts, goods issues and stock
// adjustments as they are recorded.
func New(db *bentopg.DB, skus catapi.Queries, receipts purapi.ReceiptRequests, numbers polapi.Commands) (*Module, error) {
	if skus == nil || numbers == nil {
		return nil, errors.New("stk: module needs CAT's SKUs and POL's number.issue")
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
	return &Module{application.Service{Clock: clock, Skus: skus, Receipts: receipts, Numbers: numbers, Ledger: &action.Ledger{
		DB: db, Schema: postgres.Schema, Source: api.Source, Authorizer: authorization.Authorizer{Policy: policy},
		Outbox: outbox, Clock: clock, ReplayRead: api.CommandGetBalance, Visible: application.Visible,
	}}}, nil
}
