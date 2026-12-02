package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go), audited under cst.read. The page of cost snapshots is audited as
// cost_snapshot.list (CommandListSnapshots), like the snapshots of one RFQ.
const (
	CommandListContexts  = "costing_context.list"
	CommandListScenarios = "cost_scenario.list"
	CommandListCostBOMs  = "cost_bom.list"
)

func listRules() []authorization.Rule {
	return []authorization.Rule{
		{Command: CommandListContexts, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListScenarios, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListCostBOMs, Permission: PermissionRead, ActorKinds: anyActor},
	}
}

// listRead runs the audited list read command. fetch returns up to limit+1 rows of the caller's
// sight; listRead reports the page size and whether more follow. A query that fails validation is
// refused and audited.
func (s Service) listRead(ctx context.Context, command string, validation error, after string, limit int,
	fetch func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (int, error)) (size int, more bool, err error) {
	if validation != nil {
		if rej, ok := kernel.AsRejection(validation); ok {
			if aerr := s.Ledger.AuditRejected(ctx, command, "", rej.Code); aerr != nil {
				return 0, false, errors.Join(validation, aerr)
			}
		}
		return 0, false, validation
	}
	pos, _ := kernel.ListPosition(after, limit) // validation accepted it
	size = kernel.ListSize(limit)
	err = s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		n, err := fetch(ctx, exec, listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		more = n > size
		return err
	})
	return size, more, err
}

// ListContexts returns a page of the costing contexts the caller sees, audited as costing_context.list.
func (s Service) ListContexts(ctx context.Context, q api.ContextListQuery) (api.ContextPage, error) {
	var rows []postgres.ContextListRow
	size, more, err := s.listRead(ctx, CommandListContexts, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (int, error) {
			var err error
			rows, err = postgres.ListContexts(ctx, exec, scope(ctx), q.RfqID, q.Status, sight)
			return len(rows), err
		})
	if err != nil {
		return api.ContextPage{}, err
	}
	out := api.ContextPage{Contexts: []api.ContextSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		out.Contexts = append(out.Contexts, api.ContextSummary{ContextID: r.ID, RootVersion: r.RootVersion, LastRevision: r.LastRevision,
			Status: r.Status, ActiveRevision: r.ActiveRevision, RfqID: r.RfqID, ContextKind: r.Kind, Lines: r.Lines,
			OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// ListScenarios returns a page of the cost scenarios the caller sees, audited as cost_scenario.list.
func (s Service) ListScenarios(ctx context.Context, q api.ScenarioListQuery) (api.ScenarioPage, error) {
	var rows []postgres.ScenarioListRow
	size, more, err := s.listRead(ctx, CommandListScenarios, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (int, error) {
			var err error
			rows, err = postgres.ListScenarios(ctx, exec, scope(ctx), q.ContextID, q.RfqID, q.Status, sight)
			return len(rows), err
		})
	if err != nil {
		return api.ScenarioPage{}, err
	}
	out := api.ScenarioPage{Scenarios: []api.ScenarioSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		out.Scenarios = append(out.Scenarios, api.ScenarioSummary{ScenarioID: r.ID, RootVersion: r.RootVersion, Status: r.Status,
			ContextID: r.ContextID, ContextRevision: r.ContextRevision, RfqID: r.RfqID, LastEvaluation: r.LastEvaluation,
			SourcingMode: r.SourcingMode, CostBomID: r.BomID, CostBomRevision: r.BomRevision, SnapshotID: r.SnapshotID,
			OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// ListSnapshots returns a page of the cost snapshots the caller sees, most recently frozen first,
// audited as cost_snapshot.list. It reads no document, input or component and runs no guard.
func (s Service) ListSnapshots(ctx context.Context, q api.SnapshotListQuery) (api.SnapshotPage, error) {
	var rows []postgres.SnapshotListRow
	size, more, err := s.listRead(ctx, CommandListSnapshots, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (int, error) {
			var err error
			rows, err = postgres.ListSnapshots(ctx, exec, scope(ctx), q.RfqID, q.ScenarioID, sight)
			return len(rows), err
		})
	if err != nil {
		return api.SnapshotPage{}, err
	}
	out := api.SnapshotPage{Snapshots: []api.SnapshotSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].FrozenAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		out.Snapshots = append(out.Snapshots, api.SnapshotSummary{SnapshotID: r.ID, ScenarioID: r.ScenarioID, EvaluationID: r.EvaluationID,
			ContextID: r.ContextID, ContextRevision: r.ContextRevision, RfqID: r.RfqID, RfqRowVersion: r.RfqRowVersion, ResultHash: r.ResultHash,
			Currency: r.Currency, TotalMinor: r.TotalMinor, SourcingMode: r.SourcingMode, CostBomID: r.BomID, CostBomRevision: r.BomRevision,
			SupersedesSnapshotID: r.Supersedes, SupersededBySnapshotID: r.SupersededBy, FrozenByID: r.FrozenBy, OwnerActorID: r.OwnerActor,
			FrozenAt: r.FrozenAt})
	}
	return out, nil
}

// ListCostBOMs returns a page of the cost BOMs the caller sees, audited as cost_bom.list.
func (s Service) ListCostBOMs(ctx context.Context, q api.CostBOMListQuery) (api.CostBOMPage, error) {
	var rows []postgres.BOMListRow
	size, more, err := s.listRead(ctx, CommandListCostBOMs, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (int, error) {
			var err error
			rows, err = postgres.ListBOMs(ctx, exec, scope(ctx), q.Status, q.ItemID, q.SkuID, q.DocumentProfile, q.Search, sight)
			return len(rows), err
		})
	if err != nil {
		return api.CostBOMPage{}, err
	}
	out := api.CostBOMPage{CostBoms: []api.CostBOMSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		out.CostBoms = append(out.CostBoms, api.CostBOMSummary{BomID: r.ID, Status: r.Status, DocumentProfile: r.Profile, BaseSizeCode: r.BaseSize,
			ItemID: r.ItemID, SkuID: r.SkuID, SpecRevision: r.SpecRevision, RootVersion: r.RootVersion, ActiveRevision: r.ActiveRevision,
			LastRevision: r.LastRevision, OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}
