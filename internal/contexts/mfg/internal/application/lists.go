package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/mfg/api"
	"go.idp.xyz/idp-brant/internal/contexts/mfg/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListSubcontracts returns a page of the subcontracts the caller sees, audited as
// subcontract_order.list (api/lists.go). A subcontract is in it exactly when subcontract_order.get
// shows it to the caller: its owner within the caller's data scope, in the query. A query that
// fails validation is refused and audited. Like subcontract_order.get, it answers whether the
// company has enabled manufacturing or not: what was issued stays readable.
func (s Service) ListSubcontracts(ctx context.Context, q api.SubcontractListQuery) (api.SubcontractPage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, api.CommandListSubcontracts, "", rej.Code); aerr != nil {
				return api.SubcontractPage{}, errors.Join(err, aerr)
			}
		}
		return api.SubcontractPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	out := api.SubcontractPage{Subcontracts: []api.SubcontractSummary{}}
	err := s.Ledger.Read(ctx, api.CommandListSubcontracts, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListSubcontracts(ctx, exec, scopeOf(ctx), postgres.SubcontractFilter{Status: q.Status, PlanID: q.PlanID,
			FactoryID: q.FactoryID, OrderID: q.OrderID, CommitmentID: q.CommitmentID, Number: q.Number, Search: q.Search},
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].OpenedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			out.Subcontracts = append(out.Subcontracts, api.SubcontractSummary{SubcontractID: r.ID, Number: r.Number, Status: r.Status,
				RowVersion: r.RowVersion, PlanID: r.PlanID, OperationID: r.OperationID, FactoryPartyID: r.FactoryID, SkuID: r.SkuID,
				SpecRevision: r.SpecRevision, Quantity: r.Quantity, UnitID: r.UnitID, UnitRevision: r.UnitRevision, Currency: r.Currency,
				MinorUnits: r.MinorUnits, ProcessingFeeMinor: r.FeeMinor, CommitmentID: r.CommitmentID, OrderID: r.OrderID,
				OrderLineID: r.OrderLineID, OwnerActorID: r.OwnerActor, IssuedAt: r.OpenedAt})
		}
		return nil
	})
	if err != nil {
		return api.SubcontractPage{}, err
	}
	return out, nil
}

// ListPlans returns a page of the collaboration plans the caller sees, audited as collaboration_plan.list. Like
// collaboration_plan.get, it answers whether the company has enabled manufacturing or not.
func (s Service) ListPlans(ctx context.Context, q api.PlanListQuery) (api.PlanPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListPlans, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.PlanSummary, error) {
			return postgres.ListPlans(ctx, exec, scopeOf(ctx), q, sight)
		}, func(p api.PlanSummary) kernel.ListCursor { return kernel.ListCursor{At: p.OpenedAt, ID: p.PlanID} })
	return api.PlanPage{Plans: rows, Next: next}, err
}
