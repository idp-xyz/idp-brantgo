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
			SourcingMode: r.SourcingMode, CostBomID: r.BomID, CostBomRevision: r.BomRevision, SnapshotID: r.SnapshotID,
			OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt})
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
	if validation == nil && q.RfqID != "" {
		return s.listSnapshotsOfRfq(ctx, q)
	}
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
		out.Snapshots = append(out.Snapshots, snapshotSummary(r, full[i]))
	}
	return out, nil
}

// snapshotSummary is a snapshot of a list: in full, or restricted to what identifies it.
func snapshotSummary(r postgres.SnapshotListRow, full bool) api.SnapshotSummary {
	// What identifies the snapshot: all a restricted entry states.
	e := api.SnapshotSummary{SnapshotID: r.ID, ScenarioID: r.ScenarioID, Restricted: !full, SupersedesSnapshotID: r.Supersedes,
		SupersededBySnapshotID: r.SupersededBy, OwnerActorID: r.OwnerActor, FrozenAt: r.FrozenAt}
	if full {
		e.EvaluationID, e.ContextID, e.ContextRevision = r.EvaluationID, r.ContextID, &r.ContextRevision
		e.RfqID, e.RfqRowVersion, e.ResultHash, e.Currency, e.TotalMinor = r.RfqID, &r.RfqRowVersion, r.ResultHash, r.Currency, r.TotalMinor
		e.SourcingMode, e.CostBomID, e.CostBomRevision, e.FrozenByID = r.SourcingMode, r.BomID, &r.BomRevision, r.FrozenBy
	}
	return e
}

// listSnapshotsOfRfq is ListSnapshots narrowed to an RFQ (the query is valid). A restricted entry
// does not state the snapshot's RFQ, so listing one for rfq_id would tell the caller the RFQ of a
// cost it may not read: a snapshot the read by ID would refuse matches no rfq_id and is left out,
// and the page is filled from the snapshots that follow (listquery.Scan; review of the list reads,
// 2026-12-16). scenario_id alone does not take this path: a restricted entry states its scenario.
// The snapshots are judged as in the unfiltered list — the upstream contexts asked between CST's
// transactions, CST's own inputs inside one — and judged again in the audited read, where the
// page is read again by ID, under the decision that is audited.
func (s Service) listSnapshotsOfRfq(ctx context.Context, q api.SnapshotListQuery) (api.SnapshotPage, error) {
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	histories := map[string]history{}
	list := func(ctx context.Context, sight func(authorization.Decision) listquery.Sight, ids ...string) (rows []postgres.SnapshotListRow, err error) {
		err = s.Ledger.Lookup(ctx, CommandListSnapshots, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
			rows, err = postgres.ListSnapshots(ctx, exec, scope(ctx), q.RfqID, q.ScenarioID, sight(d), ids...)
			return err
		})
		return rows, err
	}
	scan := listquery.Scan[postgres.SnapshotListRow]{Size: kernel.ListSize(q.Limit), After: pos, Filtered: true,
		Key: func(r postgres.SnapshotListRow) kernel.ListCursor { return kernel.ListCursor{At: r.FrozenAt, ID: r.ID} },
		Fetch: func(after *kernel.ListCursor, limit int) ([]postgres.SnapshotListRow, error) {
			return list(ctx, func(d authorization.Decision) listquery.Sight { return sightOf(d, after, limit) })
		},
		Judge: func(rows []postgres.SnapshotListRow) ([]bool, bool, error) {
			full := make([]bool, len(rows))
			if len(rows) == 0 {
				return full, false, nil
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = r.ID
			}
			var bound map[string][]scenario.BoundInput
			if err := s.Ledger.Lookup(ctx, CommandListSnapshots, func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
				var err error
				bound, err = postgres.SnapshotInputs(ctx, exec, scope(ctx), ids)
				return err
			}); err != nil {
				return nil, false, err
			}
			asked, err := s.historiesOf(ctx, bound)
			if err != nil {
				return nil, false, err
			}
			for id, h := range asked {
				histories[id] = h
			}
			err = s.Ledger.Lookup(ctx, CommandListSnapshots, func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
				for i, id := range ids {
					var err error
					if full[i], err = reads(ctx, exec, d, histories, id); err != nil {
						return err
					}
				}
				return nil
			})
			return full, false, err
		}}
	page, err := scan.Run()
	var denied error
	if rej, ok := kernel.AsRejection(err); ok && rej.Code == kernel.CodePermissionDenied {
		// The audited read refuses the caller too, and records it.
		page, denied, err = listquery.Scanned[postgres.SnapshotListRow]{}, err, nil
	}
	if err != nil {
		return api.SnapshotPage{}, err
	}
	out := api.SnapshotPage{Snapshots: []api.SnapshotSummary{}, Next: page.Next}
	err = s.Ledger.Read(ctx, CommandListSnapshots, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		out.Snapshots = []api.SnapshotSummary{}
		if len(page.Rows) == 0 {
			return nil
		}
		ids := make([]string, len(page.Rows))
		for i, r := range page.Rows {
			ids[i] = r.ID
		}
		rows, err := postgres.ListSnapshots(ctx, exec, scope(ctx), q.RfqID, q.ScenarioID, sightOf(d, nil, len(ids)), ids...)
		if err != nil {
			return err
		}
		for _, r := range rows { // in the list's order, as the scan read them
			full, err := reads(ctx, exec, d, histories, r.ID)
			if err != nil {
				return err
			}
			if full {
				out.Snapshots = append(out.Snapshots, snapshotSummary(r, true))
			}
		}
		return nil
	})
	if err == nil && denied != nil {
		err = denied
	}
	if err != nil {
		return api.SnapshotPage{}, err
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
