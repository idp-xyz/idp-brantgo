package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/tsk/api"
	"go.idp.xyz/idp-brant/internal/contexts/tsk/internal/domain/task"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListFilter selects a page of tasks. DataScope, ActorID and Team are the caller's authorization
// decision: the query returns only the tasks task.Task.Visible accepts for it, as SQL. After is
// the last entry of the previous page, nil for the first.
type ListFilter struct {
	Lifecycle, ControlMode, RfqID, QuoteID string
	TaskIDs                                []string // nil: any task
	DataScope, ActorID, Team               string
	After                                  *kernel.ListCursor
	Limit                                  int
}

// ListRow is one task of a list.
type ListRow struct {
	ID, GoalCode, Lifecycle, ControlMode, Owner, Agent, TargetRfq, TargetQuote, BoundQuote, WaitKind string
	TaskVersion                                                                                      int64
	Budget                                                                                           *task.Budget
	Deadline                                                                                         *time.Time
	UpdatedAt                                                                                        time.Time
}

// List returns at most f.Limit tasks of the scope that the caller sees, in (updated_at, task_id)
// descending order (index business_task_listing), without locks.
func List(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ListFilter) ([]ListRow, error) {
	var afterAt *time.Time
	afterID := ""
	if f.After != nil {
		afterAt, afterID = &f.After.At, f.After.ID
	}
	rows, err := exec.Query(ctx, `SELECT task_id, goal_code, lifecycle, control_mode, task_version, owner_id, coalesce(agent_id, ''),
		coalesce(target_rfq_id, ''), coalesce(target_quote_id, ''),
		CASE WHEN binding_state = 'bound' THEN coalesce(binding_quote_id, '') ELSE '' END, coalesce(wait_kind, ''), deadline, updated_at,
		budget_max_model_calls, budget_max_retries, budget_cost_currency, budget_cost_minor_units, budget_cost_minor::text
		FROM brant_tsk.business_task
		WHERE tenant_id = $1 AND company_id = $2
		  AND ($3 = '' OR lifecycle = $3)
		  AND ($4 = '' OR control_mode = $4)
		  AND ($5 = '' OR target_rfq_id = $5)
		  AND ($6 = '' OR target_quote_id = $6 OR (binding_state = 'bound' AND binding_quote_id = $6))
		  AND ($7 = 'company' OR owner_id = $8 OR initiator_id = $8 OR agent_id = $8
		       OR ($7 = 'team' AND $9 <> '' AND owner_team_id = $9))
		  AND ($10::timestamptz IS NULL OR (updated_at, task_id) < ($10::timestamptz, $11))
		  AND ($13::text[] IS NULL OR task_id = ANY($13::text[]))
		ORDER BY updated_at DESC, task_id DESC
		LIMIT $12`,
		string(scope.Tenant), string(scope.Company), f.Lifecycle, f.ControlMode, f.RfqID, f.QuoteID, f.DataScope, f.ActorID, f.Team,
		afterAt, afterID, f.Limit, f.TaskIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ListRow
	for rows.Next() {
		var r ListRow
		var calls, retries, units *int
		var currency, minor *string
		if err := rows.Scan(&r.ID, &r.GoalCode, &r.Lifecycle, &r.ControlMode, &r.TaskVersion, &r.Owner, &r.Agent, &r.TargetRfq, &r.TargetQuote,
			&r.BoundQuote, &r.WaitKind, &r.Deadline, &r.UpdatedAt, &calls, &retries, &currency, &units, &minor); err != nil {
			return nil, err
		}
		if r.Budget, err = budgetOf(calls, retries, currency, units, minor); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// TasksForClerk returns at most limit tasks of the scope that wait for the system (api.ClerkQuery) and
// that the caller sees, in task_id order after after (index business_task_for_clerk), without locks.
func TasksForClerk(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, dataScope, actorID, team string, idleSince time.Time,
	after string, limit int) ([]api.ClerkTask, error) {
	rows, err := exec.Query(ctx, `SELECT task_id, goal_code, goal_version, lifecycle, control_mode, task_version, coalesce(target_rfq_id, ''),
		coalesce(target_quote_id, ''), coalesce(target_customer_id, '')
		FROM brant_tsk.business_task
		WHERE tenant_id = $1 AND company_id = $2 AND task_id > $3
		  AND lifecycle IN ('created', 'scoping', 'running', 'verifying', 'stopping')
		  AND (control_mode = 'manual' OR (lifecycle IN ('verifying', 'stopping') AND updated_at < $4))
		  AND ($5 = 'company' OR owner_id = $6 OR initiator_id = $6 OR ($5 = 'team' AND $7 <> '' AND owner_team_id = $7))
		ORDER BY task_id
		LIMIT $8`, string(scope.Tenant), string(scope.Company), after, idleSince, dataScope, actorID, team, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (api.ClerkTask, error) {
		var t api.ClerkTask
		err := row.Scan(&t.TaskID, &t.GoalCode, &t.GoalVersion, &t.Lifecycle, &t.ControlMode, &t.TaskVersion, &t.Target.RfqID, &t.Target.QuoteID,
			&t.Target.CustomerID)
		return t, err
	})
}
