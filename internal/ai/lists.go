package ai

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
	"go.idp.xyz/idp-brant/internal/ai/capability"
	"go.idp.xyz/idp-brant/internal/ai/execution"
	"go.idp.xyz/idp-brant/internal/ai/executionevidence"
	"go.idp.xyz/idp-brant/internal/ai/policy"
	"go.idp.xyz/idp-brant/internal/ai/proposal"
	tskapi "go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/foundation/accounts"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The lists of the AI layer (S7-06; permission ai.read) beside the reads by ID, and what a person who
// delegates or follows tasks asks of several at once.
const (
	// CommandAgents reads the AI accounts a delegation of the caller's company can name.
	CommandAgents = "ai.agent.list"
	// CommandTaskBudgets reads what tasks the reader sees in TSK have used of their budgets.
	CommandTaskBudgets = "ai.task_budget.list"
	// CommandCapabilities reads what an AI agent can be let do in the caller's company.
	CommandCapabilities = "ai.capability.list"
	// CommandServedBundles reads the bundles runners served the caller's company with.
	CommandServedBundles = "ai.execution_bundle.list"

	// MaxBudgetTasks is the most tasks one TaskBudgets names.
	MaxBudgetTasks = 50
)

func listRules() []authorization.Rule {
	anyActor := []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem}
	return []authorization.Rule{
		{Command: CommandAgents, Permission: policy.PermissionRead, ActorKinds: anyActor},
		{Command: CommandTaskBudgets, Permission: policy.PermissionRead, ActorKinds: anyActor},
		{Command: CommandCapabilities, Permission: policy.PermissionRead, ActorKinds: anyActor},
		{Command: CommandServedBundles, Permission: policy.PermissionRead, ActorKinds: anyActor},
	}
}

// Agent is an AI account.
type Agent struct {
	AgentID string
}

// Agents are the active AI accounts of a company in the order of their IDs. What each may do is not
// among it: that is a read of its own (auth.read).
type Agents struct {
	Agents []Agent
}

// Agents returns the active AI accounts of the caller's company: those ai.delegation.grant takes as
// agent_id.
func (l *Layer) Agents(ctx context.Context) (Agents, error) {
	var out Agents
	err := l.ledger.Read(ctx, CommandAgents, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		ids, err := accounts.ActiveAgents(ctx, exec, scopeOf(ctx))
		out = Agents{}
		for _, id := range ids {
			out.Agents = append(out.Agents, Agent{AgentID: id})
		}
		return err
	})
	return out, err
}

// Capability is something an AI agent can be let do: a delegation names its Command among its capabilities, with an
// autonomy that covers its SideEffect (read changes nothing; draft and submit write). NeedsApprovalGrant says that a
// person approves every single request of it besides. Permission is what the person who delegates it must hold. PluginID
// is the industry plugin whose task profile offers it, absent for the platform's own task profile.
type Capability struct {
	Command            string
	Description        string // one plain sentence
	SideEffect         string `enum:"read,draft,submit"`
	NeedsApprovalGrant bool
	Permission         string
	PluginID           string `json:",omitempty"`
}

// Capabilities are what the agents of a company can be let do: the platform's own task profile first, then each
// industry task profile, each in the order of the commands. A command that several profiles offer is there once for each.
type Capabilities struct {
	Capabilities []Capability
}

// Capabilities returns what an AI agent can be let do in the caller's company: what the tasks of the platform's own
// bundle can use and, where the company's activation of an industry plugin is the plugin of this process, what those of
// the plugin's bundle can.
func (l *Layer) Capabilities(ctx context.Context) (Capabilities, error) {
	var out Capabilities
	err := l.ledger.Read(ctx, CommandCapabilities, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		out = Capabilities{}
		tenant := scopeOf(ctx).Tenant
		add := func(r *capability.Registry, pluginID string) {
			for _, c := range r.Capabilities() {
				if c.AppliesTo(tenant) {
					out.Capabilities = append(out.Capabilities, Capability{Command: c.Command, Description: c.Sentence(), SideEffect: string(c.SideEffect),
						NeedsApprovalGrant: c.Approval == capability.ApprovalGrant, Permission: c.Permission(), PluginID: pluginID})
				}
			}
		}
		add(l.Registry, "")
		for _, p := range l.Industry {
			fingerprint := execution.PluginFingerprint(p.Registration.Manifest)
			active, err := execution.Activated(ctx, exec, fingerprint, string(p.Registration.TaskProfile.DocumentProfile()))
			if err != nil {
				return err
			}
			if active {
				add(p.Registry, fingerprint.ID)
			}
		}
		return nil
	})
	return out, err
}

// ServedBundles returns a page of the bundles runners served the caller's company with: what task.create takes as an AI
// task's execution_bundle.
func (l *Layer) ServedBundles(ctx context.Context, q executionevidence.ServedQuery) (executionevidence.ServedPage, error) {
	return executionevidence.ListServed(ctx, l.ledger, CommandServedBundles, q)
}

// ListDelegations returns a page of the delegations the caller sees.
func (l *Layer) ListDelegations(ctx context.Context, q policy.DelegationListQuery) (policy.DelegationPage, error) {
	return l.Delegations.ListDelegations(ctx, q)
}

// ListApprovalGrants returns a page of the approval grants the caller sees.
func (l *Layer) ListApprovalGrants(ctx context.Context, q approvalgrant.GrantListQuery) (approvalgrant.GrantPage, error) {
	return l.Grants.ListGrants(ctx, q)
}

// ListProposals returns a page of the proposals the caller sees, without the arguments of their
// requests.
func (l *Layer) ListProposals(ctx context.Context, q proposal.ListQuery) (proposal.Page, error) {
	return proposal.Service{Ledger: l.ledger}.List(ctx, q)
}

// TaskBudgets returns what each of up to MaxBudgetTasks tasks has used of its budget, summed as the
// runner's reservations count it (executionevidence.Spend), under the limits its next reservation is
// held to: a budget raised in TSK shows at once. A task the caller does not see in TSK (tsk.read) is
// absent, and so is one no call was ever reserved for: it has no budget yet.
func (l *Layer) TaskBudgets(ctx context.Context, taskIDs []string) ([]executionevidence.TaskSpend, error) {
	if l.tasks == nil {
		return nil, ErrNoTasks
	}
	if err := kernel.CheckAsked(taskIDs, MaxBudgetTasks, "/task_id"); err != nil {
		return nil, listquery.Refuse(ctx, l.ledger, CommandTaskBudgets, err)
	}
	seen, err := l.tasks.ListTasks(ctx, tskapi.TaskQuery{TaskIDs: taskIDs, Limit: MaxBudgetTasks})
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(seen.Tasks))
	budgets := map[string]*tskapi.Budget{}
	for i, t := range seen.Tasks {
		ids[i], budgets[t.TaskID] = t.TaskID, t.Budget
	}
	var out []executionevidence.TaskSpend
	err = l.ledger.Read(ctx, CommandTaskBudgets, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		var err error
		out, err = executionevidence.LoadSpends(ctx, exec, scopeOf(ctx), ids)
		return err
	})
	for i, s := range out {
		limits, lerr := executionevidence.LimitsOf(budgets[s.TaskID], s.Limits)
		if lerr != nil {
			return nil, lerr
		}
		out[i].Limits, _ = s.Limits.Raised(limits)
	}
	return out, err
}
