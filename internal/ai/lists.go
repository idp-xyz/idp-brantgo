package ai

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/ai/approvalgrant"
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

	// MaxBudgetTasks is the most tasks one TaskBudgets names.
	MaxBudgetTasks = 50
)

func listRules() []authorization.Rule {
	anyActor := []kernel.ActorKind{kernel.ActorHuman, kernel.ActorAI, kernel.ActorSystem}
	return []authorization.Rule{
		{Command: CommandAgents, Permission: policy.PermissionRead, ActorKinds: anyActor},
		{Command: CommandTaskBudgets, Permission: policy.PermissionRead, ActorKinds: anyActor},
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
// runner's reservations count it (executionevidence.Spend). A task the caller does not see in TSK
// (tsk.read) is absent, and so is one no call was ever reserved for: it has no budget yet.
func (l *Layer) TaskBudgets(ctx context.Context, taskIDs []string) ([]executionevidence.TaskSpend, error) {
	if l.tasks == nil {
		return nil, ErrNoTasks
	}
	if err := checkTasks(taskIDs); err != nil {
		return nil, listquery.Refuse(ctx, l.ledger, CommandTaskBudgets, err)
	}
	seen, err := l.tasks.ListTasks(ctx, tskapi.TaskQuery{TaskIDs: taskIDs, Limit: MaxBudgetTasks})
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(seen.Tasks))
	for i, t := range seen.Tasks {
		ids[i] = t.TaskID
	}
	var out []executionevidence.TaskSpend
	err = l.ledger.Read(ctx, CommandTaskBudgets, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		var err error
		out, err = executionevidence.LoadSpends(ctx, exec, scopeOf(ctx), ids)
		return err
	})
	return out, err
}

func checkTasks(ids []string) error {
	seen := map[string]bool{}
	for _, id := range ids {
		if !kernel.ValidIdentifier(id) || seen[id] {
			return kernel.Reject(kernel.CodeSchemaInvalid, "/task_id", "")
		}
		seen[id] = true
	}
	if len(ids) == 0 || len(ids) > MaxBudgetTasks {
		return kernel.Reject(kernel.CodeSchemaInvalid, "/task_id", "")
	}
	return nil
}
