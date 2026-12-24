package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cst/api"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cst/internal/domain/scenario"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go), audited under cst.read. The page of cost snapshots is audited as
// cost_snapshot.list (CommandListSnapshots), like the snapshots of one RFQ.
const (
	CommandListContexts      = "costing_context.list"
	CommandListScenarios     = "cost_scenario.list"
	CommandListCostBOMs      = "cost_bom.list"
	CommandListSubstitutions = "cost_bom.substitution.list"
	CommandListMeasurements  = "measurement.list"
	CommandListAttestations  = "source_attestation.list"
)

func listRules() []authorization.Rule {
	return []authorization.Rule{
		{Command: CommandListContexts, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListScenarios, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListCostBOMs, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListSubstitutions, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListMeasurements, Permission: PermissionRead, ActorKinds: anyActor},
		{Command: CommandListAttestations, Permission: PermissionRead, ActorKinds: anyActor},
	}
}

// listRead runs the audited list read command. fetch returns up to limit+1 rows of the caller's
// sight, read with the decision of the audited read; listRead reports the page size and whether
// more follow. A query that fails validation is refused and audited.
func (s Service) listRead(ctx context.Context, command string, validation error, after string, limit int,
	fetch func(ctx context.Context, exec bentopg.Executor, d authorization.Decision, sight listquery.Sight) (int, error)) (size int, more bool, err error) {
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
		n, err := fetch(ctx, exec, d, sightOf(d, pos, size+1))
		more = n > size
		return err
	})
	return size, more, err
}

// sightOf is d as a list query applies it.
func sightOf(d authorization.Decision, after *kernel.ListCursor, limit int) listquery.Sight {
	return listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: after, Limit: limit}
}

// ListContexts returns a page of the costing contexts the caller sees, audited as costing_context.list.
func (s Service) ListContexts(ctx context.Context, q api.ContextListQuery) (api.ContextPage, error) {
	var rows []postgres.ContextListRow
	size, more, err := s.listRead(ctx, CommandListContexts, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision, sight listquery.Sight) (int, error) {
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
		func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision, sight listquery.Sight) (int, error) {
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
			SourcingMode: r.SourcingMode, CostBomID: r.BomID, CostBomRevision: r.BomRevision, FurtherCostBoms: r.FurtherBoms,
			SnapshotID: r.SnapshotID, OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// ListSnapshots returns a page of the cost snapshots the caller sees, most recently frozen first,
// audited as cost_snapshot.list. It reads no document or component and runs no guard.
//
// An entry is full only when cost_snapshot.get would show the snapshot. Get refuses a snapshot the
// caller sees with PERMISSION_DENIED when the caller does not read an input of the frozen
// evaluation (history.allowed); the list decides with that same check (reads), for the rows of the
// page after it is cut, so the page and its cursor are what the owner sight alone gives. As in
// get, the upstream contexts are asked before the audited read (pageHistories) and CST's own
// inputs are judged inside it. A snapshot frozen between the two is not in what was asked and is
// listed restricted, never full: the next read lists it as get decides.
func (s Service) ListSnapshots(ctx context.Context, q api.SnapshotListQuery) (api.SnapshotPage, error) {
	validation := q.Validate()
	var histories map[string]history
	if validation == nil {
		var err error
		if histories, err = s.pageHistories(ctx, q); err != nil {
			return api.SnapshotPage{}, err
		}
	}
	var rows []postgres.SnapshotListRow
	var full []bool
	size, more, err := s.listRead(ctx, CommandListSnapshots, validation, q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, d authorization.Decision, sight listquery.Sight) (int, error) {
			var err error
			if rows, err = postgres.ListSnapshots(ctx, exec, scope(ctx), q.RfqID, q.ScenarioID, sight); err != nil {
				return 0, err
			}
			full = make([]bool, min(len(rows), sight.Limit-1))
			for i := range full {
				if full[i], err = reads(ctx, exec, d, histories, rows[i].ID); err != nil {
					return 0, err
				}
			}
			return len(rows), nil
		})
	if err != nil {
		return api.SnapshotPage{}, err
	}
	out := api.SnapshotPage{Snapshots: []api.SnapshotSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].FrozenAt, ID: rows[size-1].ID}.String()
	}
	for i, r := range rows {
		// What identifies the snapshot: all a restricted entry states.
		e := api.SnapshotSummary{SnapshotID: r.ID, ScenarioID: r.ScenarioID, Restricted: !full[i], SupersedesSnapshotID: r.Supersedes,
			SupersededBySnapshotID: r.SupersededBy, OwnerActorID: r.OwnerActor, FrozenAt: r.FrozenAt}
		if full[i] {
			e.EvaluationID, e.ContextID, e.ContextRevision = r.EvaluationID, r.ContextID, &r.ContextRevision
			e.RfqID, e.RfqRowVersion, e.ResultHash, e.Currency, e.TotalMinor = r.RfqID, &r.RfqRowVersion, r.ResultHash, r.Currency, r.TotalMinor
			e.SourcingMode, e.CostBomID, e.CostBomRevision, e.FurtherCostBoms = r.SourcingMode, r.BomID, &r.BomRevision, &r.FurtherBoms
			e.FrozenByID = r.FrozenBy
		}
		out.Snapshots = append(out.Snapshots, e)
	}
	return out, nil
}

// pageHistories reads, before the audited read of a page of snapshots, what snapshotHistory reads
// before cost_snapshot.get for one: the inputs each snapshot's evaluation bound and which of the
// upstream ones the caller reads (historiesOf). The page is the one the caller's sight gives now.
func (s Service) pageHistories(ctx context.Context, q api.SnapshotListQuery) (map[string]history, error) {
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	var bound map[string][]scenario.BoundInput
	if err := s.Ledger.Lookup(ctx, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListSnapshots(ctx, exec, scope(ctx), q.RfqID, q.ScenarioID, sightOf(d, pos, kernel.ListSize(q.Limit)))
		if err != nil {
			return err
		}
		ids := make([]string, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		bound, err = postgres.SnapshotInputs(ctx, exec, scope(ctx), ids)
		return err
	}); err != nil {
		return nil, err
	}
	return s.historiesOf(ctx, bound)
}

// ListCostBOMs returns a page of the cost BOMs the caller sees, audited as cost_bom.list.
func (s Service) ListCostBOMs(ctx context.Context, q api.CostBOMListQuery) (api.CostBOMPage, error) {
	var rows []postgres.BOMListRow
	size, more, err := s.listRead(ctx, CommandListCostBOMs, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision, sight listquery.Sight) (int, error) {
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

// ListSubstitutions returns a page of the substitutions requested of the cost BOMs the caller sees,
// audited as cost_bom.substitution.list.
func (s Service) ListSubstitutions(ctx context.Context, q api.SubstitutionListQuery) (api.SubstitutionPage, error) {
	var rows []postgres.SubstitutionListRow
	var caller string
	size, more, err := s.listRead(ctx, CommandListSubstitutions, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, d authorization.Decision, sight listquery.Sight) (int, error) {
			var err error
			caller = d.Actor.ID
			rows, err = postgres.ListSubstitutions(ctx, exec, scope(ctx), q.Status, q.BomID, sight)
			return len(rows), err
		})
	if err != nil {
		return api.SubstitutionPage{}, err
	}
	out := api.SubstitutionPage{Substitutions: []api.SubstitutionSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].RequestedAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		out.Substitutions = append(out.Substitutions, api.SubstitutionSummary{SubstitutionView: substitutionView(r.SubstitutionRecord),
			BomID: r.BomID, ItemID: r.ItemID, SkuID: r.SkuID, CallerInvolved: r.RequestedByID == caller})
	}
	return out, nil
}

// ListMeasurements returns a page of the measurements the caller sees, audited as measurement.list.
func (s Service) ListMeasurements(ctx context.Context, q api.MeasurementListQuery) (api.MeasurementPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, CommandListMeasurements, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.MeasurementSummary, error) {
			return postgres.ListMeasurements(ctx, exec, scope(ctx), q, sight)
		}, func(m api.MeasurementSummary) kernel.ListCursor {
			return kernel.ListCursor{At: m.UpdatedAt, ID: m.MeasurementID}
		})
	return api.MeasurementPage{Measurements: rows, Next: next}, err
}

// ListAttestations returns a page of the source attestations the caller sees, audited as source_attestation.list.
func (s Service) ListAttestations(ctx context.Context, q api.AttestationListQuery) (api.AttestationPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, CommandListAttestations, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.AttestationSummary, error) {
			return postgres.ListAttestations(ctx, exec, scope(ctx), q, sight)
		}, func(a api.AttestationSummary) kernel.ListCursor {
			return kernel.ListCursor{At: a.AttestedAt, ID: a.AttestationID}
		})
	return api.AttestationPage{Attestations: rows, Next: next}, err
}
