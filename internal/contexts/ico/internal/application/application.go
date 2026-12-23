// Package application runs ICO's commands and queries on the command ledger. What the two companies' acts mean is in
// domain; SQL in adapters/postgres; the carrying of a message from one company to the other in adapters/channel.
//
// A command runs in one company, its caller's. It reads its upstreams before its transaction and asks their guards in
// it (R97–R99, FOR SHARE, in the order of the context codes): PTY's for a party it registers, PUR's for a commitment and
// TRD's for an order it binds or orders for. In the transaction it locks, in this order, what the internal orders hold
// of the external order it changes, the registrations of the counterparts it says something to in the order of their
// IDs, and the authority guard; a registration is the lock of everything shared with that counterpart.
package application

import (
	"context"
	"errors"

	"go.idp.xyz/idp-bento-go/application"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	evdapi "go.idp.xyz/idp-brant/internal/contexts/evd/api"
	fulapi "go.idp.xyz/idp-brant/internal/contexts/ful/api"
	"go.idp.xyz/idp-brant/internal/contexts/ico/api"
	polapi "go.idp.xyz/idp-brant/internal/contexts/pol/api"
	ptyapi "go.idp.xyz/idp-brant/internal/contexts/pty/api"
	purapi "go.idp.xyz/idp-brant/internal/contexts/pur/api"
	stlapi "go.idp.xyz/idp-brant/internal/contexts/stl/api"
	trdapi "go.idp.xyz/idp-brant/internal/contexts/trd/api"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// Rules is ICO's authorization policy: every command of a person is human only (humanOnlyCommands), the channel's and
// the binding consumer's are the system's, reads need ico.read and the group's margin ico.group_margin.
func Rules() []authorization.Rule {
	var rules []authorization.Rule
	for _, c := range []string{api.CommandRegisterCounterpart, api.CommandCloseCounterpart, api.CommandProposeAgreement, api.CommandSignAgreement,
		api.CommandDeclineAgreement, api.CommandEndAgreement, api.CommandPlaceOrder, api.CommandAcceptOrder, api.CommandDeclineOrder, api.CommandCancelOrder,
		api.CommandBindOrder, api.CommandBindCommitments, api.CommandStateSettlement, api.CommandAcceptDifference, api.CommandResendMessage} {
		rules = append(rules, authorization.HumanOnly(c, c))
	}
	for _, c := range []string{api.CommandReceiveMessage, api.CommandSettleMessage, api.CommandJudgeBinding} {
		rules = append(rules, authorization.Rule{Command: c, Permission: c, ActorKinds: []kernel.ActorKind{kernel.ActorSystem}})
	}
	reads := func(permission string, commands ...string) {
		for _, c := range commands {
			rules = append(rules, authorization.Rule{Command: c, Permission: permission,
				ActorKinds: []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem}})
		}
	}
	reads(api.PermissionRead, api.CommandListCounterparts, api.CommandGetCounterpart, api.CommandListAgreements, api.CommandGetAgreement, api.CommandListOrders,
		api.CommandGetOrder, api.CommandGetPlacement, api.CommandListSettlements, api.CommandGetSettlement, api.CommandListMessages, api.CommandGetMessage)
	reads(api.PermissionGroupMargin, api.CommandListGroupMargins, api.CommandGetGroupMargin, api.CommandGetOrderGroupMargin)
	reads(api.PermissionAudit, api.CommandAudit)
	return rules
}

// Upstream are the lookups ICO makes before its transactions.
type Upstream struct {
	Parties     Parties                    // R97
	Orders      Orders                     // R98
	Commitments purapi.CommitmentRefs      // R99
	Shipments   fulapi.ShipmentLineLookups // R100
	Figures     stlapi.OrderFigureLookups  // R101
	Rates       Rates                      // R102
	Sources     Sources                    // R103
}

// Orders is TRD's OrderSnapshot v1: the lookup the commands ask, and TRD's audited read of the same, by which TRD decides
// what a person is shown of an export order (internal_order.placement).
type Orders interface {
	trdapi.OrderSnapshotLookups
	trdapi.OrderSnapshotQueries
}

// Parties is PTY's PartyRef v1.
type Parties interface {
	ResolveParties(ctx context.Context, q ptyapi.Resolve) (ptyapi.Resolved, error)
}

// Rates is POL's FX lookup, which gives a currency's minor units too.
type Rates interface {
	LookupFX(ctx context.Context, q polapi.FXQuery) (polapi.ExchangeRate, error)
}

// Sources is EVD's SourceRef v1.
type Sources interface {
	ResolveSources(ctx context.Context, ids []string) (map[string]evdapi.SourceRef, error)
}

// Complete reports whether every upstream is wired.
func (u Upstream) Complete() bool {
	return u.Parties != nil && u.Orders != nil && u.Commitments != nil && u.Shipments != nil && u.Figures != nil && u.Rates != nil && u.Sources != nil
}

// Service runs ICO's use cases.
type Service struct {
	Ledger   *action.Ledger
	Clock    application.Clock
	Upstream Upstream
}

// Visible reports whether d's actor sees the object a stored result names: every object is the company's.
func Visible(_ context.Context, _ bentopg.Executor, d authorization.Decision, _, _ string) (bool, error) {
	return companyWide(d), nil
}

func companyWide(d authorization.Decision) bool { return d.DataScope == authorization.DataScopeCompany }

// object is what a command changed, as its receipt names it once it is saved.
type object interface{ outcome() action.Outcome }

// act is one command: what it reads of its upstreams, what it locks and what it does. A refusal of an upstream is kept
// by prepare and given by do, so refusals keep their order. of is the member that names the object, "" for a new one.
type act struct {
	Service
	of      string
	prepare func(ctx context.Context) error
	lock    func(ctx context.Context, w *work) error
	do      func(ctx context.Context, w *work) (object, error)
	w       *work
}

// Prepare reads the upstreams outside any transaction.
func (a *act) Prepare(ctx context.Context) error {
	if a.prepare == nil {
		return nil
	}
	return a.prepare(ctx)
}

// Lock locks what the command changes.
func (a *act) Lock(ctx context.Context, exec bentopg.Executor) (err error) {
	if a.w, err = a.begin(ctx, exec); err != nil {
		return err
	}
	return a.lock(ctx, a.w)
}

// Apply does the command and saves what it changed.
func (a *act) Apply(ctx context.Context, _ bentopg.Executor, d authorization.Decision) (action.Outcome, error) {
	if !companyWide(d) {
		if a.of == "" {
			return action.Outcome{}, kernel.Reject(kernel.CodePermissionDenied, "/", "Needs the data scope of the company")
		}
		return action.Outcome{}, kernel.Reject(kernel.CodeNotFound, "/args/"+a.of, "")
	}
	a.w.epoch = d.Epoch
	o, err := a.do(ctx, a.w)
	if err == nil {
		err = a.w.save(ctx)
	}
	if err != nil {
		return action.Outcome{}, err
	}
	out := o.outcome()
	out.Events = a.w.events
	return out, nil
}

// passed is what a preparation does with its judgement: a refusal is given in the transaction, so it passes as nil; an
// error that is not a refusal is returned.
func passed(err error) error {
	if _, refused := kernel.AsRejection(err); refused {
		return nil
	}
	return err
}

// run runs command cmd on object objectID, "" for a new one, for reason.
func (s Service) run(ctx context.Context, cmd api.Command, objectID, reason string, validation error, h *act) (api.Receipt, error) {
	name, key, args := requestOf(cmd)
	if validation != nil {
		if rej, ok := kernel.AsRejection(validation); ok {
			if err := s.Ledger.AuditRejected(ctx, name, objectID, rej.Code); err != nil {
				return api.Receipt{}, errors.Join(validation, err)
			}
		}
		return api.Receipt{}, validation
	}
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Receipt{}, err
	}
	h.Service = s
	res, err := s.Ledger.Execute(ctx, action.Command{Name: name, IdempotencyKey: key, RequestHash: hash, ObjectID: objectID, Reason: reason}, h)
	return api.Receipt(res), err
}

// request returns the name, the idempotency key and the business arguments of command c. The request hash covers
// everything but the key and the expected version.
func request[C any](name string, c *C, key *string, expected *int64) (string, string, any) {
	k := *key
	*key, *expected = "", 0
	return name, k, *c
}

func requestOf(cmd api.Command) (name, key string, args any) {
	switch c := cmd.(type) {
	case api.RegisterCounterpart:
		return request(api.CommandRegisterCounterpart, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.CloseCounterpart:
		return request(api.CommandCloseCounterpart, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.ProposeAgreement:
		return request(api.CommandProposeAgreement, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.SignAgreement:
		return request(api.CommandSignAgreement, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.DeclineAgreement:
		return request(api.CommandDeclineAgreement, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.EndAgreement:
		return request(api.CommandEndAgreement, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.PlaceOrder:
		return request(api.CommandPlaceOrder, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.AcceptOrder:
		return request(api.CommandAcceptOrder, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.DeclineOrder:
		return request(api.CommandDeclineOrder, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.CancelOrder:
		return request(api.CommandCancelOrder, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.BindOrder:
		return request(api.CommandBindOrder, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.BindCommitments:
		return request(api.CommandBindCommitments, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.StateSettlement:
		return request(api.CommandStateSettlement, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.AcceptDifference:
		return request(api.CommandAcceptDifference, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	case api.ResendMessage:
		return request(api.CommandResendMessage, &c, &c.IdempotencyKey, &c.ExpectedVersion)
	}
	return "", "", nil
}

// Reconcile reports what became of cmd without executing it.
func (s Service) Reconcile(ctx context.Context, cmd api.Command) (api.Reconciliation, error) {
	name, key, args := requestOf(cmd)
	if name == "" {
		return api.Reconciliation{}, kernel.Reject(kernel.CodeSchemaInvalid, "/command", "")
	}
	hash, err := action.RequestHash(args)
	if err != nil {
		return api.Reconciliation{}, err
	}
	r, err := s.Ledger.Reconcile(ctx, name, key, hash)
	if err != nil {
		return api.Reconciliation{}, err
	}
	out := api.Reconciliation{State: r.State, ActionID: r.ActionID, ObjectID: r.ObjectID}
	if r.Result != nil {
		receipt := api.Receipt(*r.Result)
		out.Receipt = &receipt
	}
	return out, nil
}

// AuditPage returns a page of ICO's audit trail, most recently recorded first.
func (s Service) AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error) {
	return s.Ledger.AuditPage(ctx, api.CommandAudit, q)
}

// AuditRejected records a request an inbound adapter refused before it became a command.
func (s Service) AuditRejected(ctx context.Context, command, objectID, code string) error {
	return s.Ledger.AuditRejected(ctx, command, objectID, code)
}
