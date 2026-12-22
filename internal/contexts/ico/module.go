// Package ico assembles the ICO bounded context (关联公司: two companies of one group in one trade; WBS S8-02): the
// registration of counterparts and the channel between them, the agreement on the internal price, the internal order with
// each company's own documents, its settlement and the group's margin. Code outside ICO uses it through package api;
// everything under internal/ is private to ICO.
package ico

import (
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/channel"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/events"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ico/internal/application"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/messaging"
)

// Module is ICO wired to PostgreSQL through its own IDP-Bento-Go transaction owner.
type Module struct {
	application.Service
	db *bentopg.DB
}

var (
	_ api.Commands    = (*Module)(nil)
	_ api.Queries     = (*Module)(nil)
	_ api.ListQueries = (*Module)(nil)
	_ api.Auditor     = (*Module)(nil)
	_ api.Reconciler  = (*Module)(nil)
)

// Upstream are the published reads ICO asks before its transaction (Context Map R97–R103).
type Upstream = application.Upstream

// New wires ICO to db, a transaction owner that belongs to ICO alone, and to its upstreams.
func New(db *bentopg.DB, upstream Upstream) (*Module, error) {
	if !upstream.Complete() {
		return nil, errors.New("ico: module needs the published reads of PTY, TRD, PUR, FUL, STL, POL and EVD")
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
	return &Module{db: db, Service: application.Service{Clock: clock, Upstream: upstream, Ledger: &action.Ledger{
		DB: db, Schema: postgres.Schema, Source: api.Source, Authorizer: authorization.Authorizer{Policy: policy},
		Outbox: outbox, Clock: clock, ReplayRead: api.CommandGetOrder, Visible: application.Visible,
	}}}, nil
}

// Subscriptions returns the event consumer of ICO (ico.bindings).
func (m *Module) Subscriptions() []messaging.Subscription {
	return events.Subscriptions(m.db, m.Service)
}

// Carrier returns what carries ICO's sealed messages from one company to another.
func (m *Module) Carrier() messaging.Carrier { return channel.Carrier(m.Service) }
