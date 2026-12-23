package bootstrap

import (
	"context"

	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/identity"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// AdvanceCounter moves the counter of a document type in one company on to a value without issuing numbers
// (polapi.AdvanceCounter), for cmd/brant-admin counter: it returns what the move does, and makes it when
// apply is set. The actor is system:pol.counter, which gets exactly polapi.CounterPermissions here.
func (p *Platform) AdvanceCounter(ctx context.Context, tenant, company, documentType string, to int64, reason string, apply bool) (polapi.CounterAdvance, error) {
	var none polapi.CounterAdvance
	scope, err := kernel.NewScope(tenant, company)
	if err != nil {
		return none, err
	}
	actor := kernel.ActorRef{Kind: kernel.ActorSystem, ID: polapi.CounterActorID}
	contexts, err := p.Contexts()
	if err != nil {
		return none, err
	}
	if _, err = p.Provision(ctx, Grant{Scope: scope, Actor: actor, Permissions: polapi.CounterPermissions, DataScope: authorization.DataScopeCompany}); err != nil {
		return none, err
	}
	if ctx, err = identity.WithPrincipal(ctx, identity.Principal{Actor: actor, Scope: scope}); err != nil {
		return none, err
	}
	var counters polapi.Counters = contexts.POL
	cmd := polapi.AdvanceCounter{IdempotencyKey: action.NewID("counter", bento.SystemClock{}.Now()), DocumentType: documentType, To: to, Reason: reason}
	advance, err := counters.CheckCounterAdvance(ctx, cmd)
	if err == nil && apply {
		_, err = counters.AdvanceCounter(ctx, cmd)
	}
	return advance, err
}
