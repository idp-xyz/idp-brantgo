// Package ai assembles the AI layer (ADR-BR-003: not a bounded context; repository structure §13,
// layer "inbound"): the capability registry, the delegations and approval grants in brant_ai on a
// transaction owner of their own, and the gateway that turns a model's tool calls into registered
// api commands. It imports only context api packages, the kernel and foundation (dependency-check
// D6).
//
// What other units call:
//
//   - the execution entry and agent runner (unit C2): Layer.Gateway — Decode a model.ToolCall
//     under a gateway.Binding (task and delegation from TSK, grant from the human), persist the
//     action intent, Admit with its idempotency key, Run with the task's claim in the context;
//     Gateway.Tools offers the model only what the delegation allows; model.Port is the model;
//   - the HTTP routes (unit C3): GrantDelegation, RevokeDelegation, IssueApprovalGrant,
//     RevokeApprovalGrant, DeclineProposal, CorrectModelCall (human-only), GetDelegation, GetApprovalGrant,
//     ApprovalGrantsOf (ai.read), GetProposal (ai.read: the request an approval grant is asked for), the lists of
//     these three, of the AI accounts, of the tasks' budgets, of what an agent can be let do and of
//     the bundles the runners serve (ai.read; lists.go), Audit
//     (ai.audit), AuditRejected;
//   - bootstrap: New with its own *bentopg.DB, capability.Q01Registry over the composed contexts,
//     WithTasks (TSK and the owning contexts' request identities) and WithSources (EVD); Runner for
//     brant-worker -agent;
//   - the task-step route (unit C3): RunStep, the execution entry of a person's step on a task;
//     ModelCalls and ExecutionBundle, the audited reads of the execution evidence (ai.read).
package ai

import (
	"context"
	"strings"

	"go.idp.xyz/idp-bento-go/application"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/gateway"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	"go.idp.xyz/idp-brant/internal/foundation/action"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/plugin"
	"go.idp.xyz/idp-brant/internal/kernel"
)

const (
	// Source identifies the AI layer in the ledger; it publishes no integration events.
	Source = "idp-brant.ai"
	// Contract names the AI layer's command contract (Context Map platformCommands AI), the envelope's
	// contract member on POST /api/brant/v1/ai/commands/<command> (S4 unit C3).
	Contract = "brant.ai/0.1.0"
	// CommandAudit reads the AI layer's audit trail (permission ai.audit).
	CommandAudit = "ai.audit"
	// PermissionAudit reads the AI layer's audit trail (role templates compliance, administrator).
	PermissionAudit = "ai.audit"
)

// Rules are the authorization rules of the AI layer's commands and reads: the human-only commands of
// platformCommands AI, the reads (ai.read) and the audit (ai.audit).
func Rules() []authorization.Rule {
	rules := append(policy.Rules(), approvalgrant.Rules()...)
	rules = append(rules, evidenceRules()...)
	rules = append(rules, proposal.Rules()...)
	rules = append(rules, listRules()...)
	return append(rules, authorization.Rule{Command: CommandAudit, Permission: PermissionAudit,
		ActorKinds: []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem}})
}

// Layer is the AI layer of a process.
type Layer struct {
	Registry    *capability.Registry
	Delegations policy.Service
	Grants      approvalgrant.Service
	Gateway     gateway.Gateway
	// Evidence is the execution evidence in brant_ai: ExecutionBundles, task budgets and the model
	// and tool call ledger (unit C2); Corrections what people state of the calls whose outcome it did
	// not learn.
	Evidence    executionevidence.Ledger
	Corrections executionevidence.Corrections
	// Execution is the execution entry of task-bound steps; WithTasks wires it.
	Execution execution.Executor
	// Industry are the industry task profiles of the process (WBS S7-04): each has its own
	// capability registry and gateway, beside Registry and Gateway, which stay the Q01 profile's.
	Industry []IndustryProfile
	// Inquiries reads the RFQ a task targets as its agent (execution.Runner.Rfqs); nil: the runner
	// does not compare a task's profile with its inquiry's.
	Inquiries execution.Inquiries
	ledger    *action.Ledger
	tasks     execution.RunnerTasks
}

// IndustryProfile is an industry task profile: the plugin registration that declares it, the
// capabilities the platform offers its agents, and the reads its context is built from.
type IndustryProfile struct {
	Registration plugin.Registration
	Registry     *capability.Registry
	Reads        execution.IndustryReads
	// Unbound are the actions the plugin declares that the platform offers no agent
	// (capability.Industry.Unbound); the composition root logs them when the runner starts.
	Unbound []string
}

// WithInquiries wires the read of a task's target RFQ, made as the task's agent.
func WithInquiries(rfqs execution.Inquiries) Option {
	return func(l *Layer) { l.Inquiries = rfqs }
}

// WithSources wires the read of the evidence a correction of a model call cites.
func WithSources(s executionevidence.Sources) Option {
	return func(l *Layer) { l.Corrections.Sources = s }
}

// WithIndustry adds industry task profiles. A delegation may name, and an approval grant may bind,
// a capability of any profile, so the registry the delegations and grants are checked against
// becomes the union of the Q01 registry and the profiles'; the Q01 gateway and the Q01 bundle keep
// the Q01 registry alone.
func WithIndustry(profiles ...IndustryProfile) Option {
	return func(l *Layer) {
		l.Industry = append(l.Industry, profiles...)
		all := []*capability.Registry{l.Registry}
		for _, p := range l.Industry {
			all = append(all, p.Registry)
		}
		union, err := capability.Union(all...)
		if err != nil {
			// Every registry was built by NewRegistry and the union keeps one capability per command.
			panic("ai: the union of valid registries is invalid: " + err.Error())
		}
		l.Delegations.Registry, l.Grants.Registry = union, union
		l.Gateway.Policy, l.Gateway.Grants = l.Delegations, l.Grants
	}
}

// gatewayOf returns the gateway of an industry profile: the layer's, over the profile's registry.
func (l *Layer) gatewayOf(p IndustryProfile) gateway.Gateway {
	g := l.Gateway
	g.Registry = p.Registry
	return g
}

// Option changes the assembly; the tests use it.
type Option func(*Layer)

// WithClock replaces the system clock.
func WithClock(c application.Clock) Option {
	return func(l *Layer) {
		l.ledger.Clock, l.Delegations.Clock, l.Grants.Clock, l.Evidence.Clock, l.Corrections.Clock = c, c, c, c, c
		l.Gateway.Policy, l.Gateway.Grants = l.Delegations, l.Grants
	}
}

// New wires the AI layer to db, a transaction owner that belongs to it alone, with registry as the
// capabilities AI actors may call (nil: none, everything is refused).
func New(db *bentopg.DB, registry *capability.Registry, opts ...Option) (*Layer, error) {
	if registry == nil {
		var err error
		if registry, err = capability.NewRegistry(); err != nil {
			return nil, err
		}
	}
	rules, err := authorization.NewPolicy(Rules()...)
	if err != nil {
		return nil, err
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	clock := bento.SystemClock{}
	ledger := &action.Ledger{DB: db, Schema: policy.Schema, Source: Source, Authorizer: authorization.Authorizer{Policy: rules},
		Outbox: outbox, Clock: clock, ReplayRead: policy.CommandGet, Visible: visible}
	l := &Layer{Registry: registry, ledger: ledger,
		Delegations: policy.Service{Ledger: ledger, Clock: clock, Registry: registry},
		Grants:      approvalgrant.Service{Ledger: ledger, Clock: clock, Registry: registry}}
	l.Gateway = gateway.Gateway{Registry: registry, Policy: l.Delegations, Grants: l.Grants, Auditor: ledger,
		Declined: func(ctx context.Context, c gateway.Call) (bool, error) {
			return proposal.Store{DB: db, Clock: clock}.Declined(ctx, proposal.Request{TaskID: c.Delegation.TaskID, Command: c.Capability.Command,
				RequestHash: c.RequestHash, ObjectID: c.Object.ID, ObjectVersion: c.Object.Version})
		}}
	l.Evidence = executionevidence.Ledger{DB: db, Clock: clock}
	l.Corrections = executionevidence.Corrections{Ledger: ledger, Clock: clock}
	for _, o := range opts {
		o(l)
	}
	return l, nil
}

// visible dispatches the ledger's replay visibility to the command's records.
func visible(ctx context.Context, exec bentopg.Executor, d authorization.Decision, command, id string) (bool, error) {
	switch {
	case strings.HasPrefix(command, "ai.approval_grant."):
		return approvalgrant.Visible(ctx, exec, d, id)
	case strings.HasPrefix(command, "ai.proposal."):
		return proposal.Visible(ctx, exec, d, id)
	case command == executionevidence.CommandCorrect:
		return executionevidence.CorrectionVisible(ctx, exec, d, id)
	}
	return policy.Visible(ctx, exec, d, id)
}

// GrantDelegation grants a delegation (human-only; policy.Service.GrantDelegation).
func (l *Layer) GrantDelegation(ctx context.Context, cmd policy.GrantDelegation) (policy.Receipt, error) {
	return l.Delegations.GrantDelegation(ctx, cmd)
}

// RevokeDelegation revokes a delegation (human-only).
func (l *Layer) RevokeDelegation(ctx context.Context, cmd policy.RevokeDelegation) (policy.Receipt, error) {
	return l.Delegations.RevokeDelegation(ctx, cmd)
}

// IssueApprovalGrant issues an approval grant (human-only; approvalgrant.Service.IssueGrant).
func (l *Layer) IssueApprovalGrant(ctx context.Context, cmd approvalgrant.IssueGrant) (approvalgrant.Receipt, error) {
	return l.Grants.IssueGrant(ctx, cmd)
}

// RevokeApprovalGrant revokes an unused approval grant (human-only).
func (l *Layer) RevokeApprovalGrant(ctx context.Context, cmd approvalgrant.RevokeGrant) (approvalgrant.Receipt, error) {
	return l.Grants.RevokeGrant(ctx, cmd)
}

// DeclineProposal says no to a request an agent proposed (human-only;
// approvalgrant.Service.DeclineProposal).
func (l *Layer) DeclineProposal(ctx context.Context, cmd approvalgrant.DeclineProposal) (approvalgrant.Receipt, error) {
	return l.Grants.DeclineProposal(ctx, cmd)
}

// GetDelegation reads a delegation (ai.read).
func (l *Layer) GetDelegation(ctx context.Context, id string) (policy.DelegationEntry, error) {
	return l.Delegations.GetDelegation(ctx, id)
}

// GetApprovalGrant reads an approval grant (ai.read).
func (l *Layer) GetApprovalGrant(ctx context.Context, id string) (approvalgrant.GrantEntry, error) {
	return l.Grants.GetGrant(ctx, id)
}

// GetProposal reads the request an agent proposed and a person is asked to approve, with its
// arguments and what became of it (ai.read, audited as ai.proposal.get; S4 G7b).
func (l *Layer) GetProposal(ctx context.Context, id string) (proposal.Proposal, error) {
	return proposal.Service{Ledger: l.ledger}.Get(ctx, id)
}

// ApprovalGrantsOf reads the approval grants of a delegation (ai.read).
func (l *Layer) ApprovalGrantsOf(ctx context.Context, delegationID string) ([]approvalgrant.GrantEntry, error) {
	return l.Grants.GrantsOf(ctx, delegationID)
}

// Audit returns the AI layer's audit trail of the caller's scope (ai.audit).
func (l *Layer) Audit(ctx context.Context) ([]kernel.AuditEntry, error) {
	return l.ledger.Audit(ctx, CommandAudit)
}

// AuditPage returns a page of that trail, most recently recorded first.
func (l *Layer) AuditPage(ctx context.Context, q kernel.AuditQuery) (kernel.AuditPage, error) {
	return l.ledger.AuditPage(ctx, CommandAudit, q)
}

// AuditRejected records a request an inbound adapter refused before it reached the AI layer.
func (l *Layer) AuditRejected(ctx context.Context, command, objectID, code string) error {
	return l.ledger.AuditRejected(ctx, command, objectID, code)
}
