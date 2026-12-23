package application

import (
	"context"
	"errors"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/contexts/cat/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/authorization"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The audited list reads (api/lists.go), under cat.read.
const (
	CommandListSkus    = "sku.list"
	CommandListItems   = "item.list"
	CommandListSamples = "sample_approval.list"
	CommandListNames   = "name.list"
)

// ListSkus returns a page of the SKUs the caller sees, audited as sku.list. A query that fails
// validation is refused and audited.
func (s Service) ListSkus(ctx context.Context, q api.SkuQuery) (api.SkuPage, error) {
	if err := q.Validate(); err != nil {
		if rej, ok := kernel.AsRejection(err); ok {
			if aerr := s.Ledger.AuditRejected(ctx, CommandListSkus, "", rej.Code); aerr != nil {
				return api.SkuPage{}, errors.Join(err, aerr)
			}
		}
		return api.SkuPage{}, err
	}
	pos, _ := kernel.ListPosition(q.After, q.Limit) // Validate accepted it
	size := kernel.ListSize(q.Limit)
	out := api.SkuPage{Skus: []api.SkuSummary{}}
	err := s.Ledger.Read(ctx, CommandListSkus, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		rows, err := postgres.ListSkus(ctx, exec, scope(ctx), q.Status, q.Search,
			listquery.Sight{DataScope: string(d.DataScope), ActorID: d.Actor.ID, Team: d.Team, After: pos, Limit: size + 1})
		if err != nil {
			return err
		}
		if len(rows) > size {
			rows = rows[:size]
			out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
		}
		for _, r := range rows {
			out.Skus = append(out.Skus, api.SkuSummary{SkuID: r.ID, Name: r.Name, Status: r.Status, BaseUnit: r.BaseUnit, SpecRevision: r.SpecRevision,
				RowVersion: r.RowVersion, OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt})
		}
		return nil
	})
	if err != nil {
		return api.SkuPage{}, err
	}
	return out, nil
}

// companyList runs the audited list read command of objects that belong to the company: the
// caller's data scope does not narrow them, as their read by ID does not. fetch returns up to
// limit+1 rows; companyList reports the page size and whether more follow. A query that fails
// validation is refused and audited.
func (s Service) companyList(ctx context.Context, command string, validation error, after string, limit int,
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
	err = s.Ledger.Read(ctx, command, "", func(ctx context.Context, exec bentopg.Executor, _ authorization.Decision) error {
		n, err := fetch(ctx, exec, listquery.Sight{After: pos, Limit: size + 1})
		more = n > size
		return err
	})
	return size, more, err
}

// ListItems returns a page of the company's styles, audited as item.list.
func (s Service) ListItems(ctx context.Context, q api.ItemQuery) (api.ItemPage, error) {
	var rows []postgres.ItemListRow
	size, more, err := s.companyList(ctx, CommandListItems, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (int, error) {
			var err error
			rows, err = postgres.ListItems(ctx, exec, scope(ctx), q.Status, q.DocumentProfile, q.Search, sight)
			return len(rows), err
		})
	if err != nil {
		return api.ItemPage{}, err
	}
	out := api.ItemPage{Items: []api.ItemSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		out.Items = append(out.Items, api.ItemSummary{ItemID: r.ID, DocumentProfile: r.Profile, StyleCode: r.StyleCode, Status: r.Status,
			RootVersion: r.RootVersion, LastRevision: r.LastRevision, CurrentRevision: r.CurrentRevision, FabricComposition: r.FabricComposition,
			OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// ListSampleApprovals returns a page of the company's sample approvals, audited as sample_approval.list.
func (s Service) ListSampleApprovals(ctx context.Context, q api.SampleApprovalQuery) (api.SampleApprovalPage, error) {
	var rows []postgres.SampleListRow
	size, more, err := s.companyList(ctx, CommandListSamples, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) (int, error) {
			var err error
			rows, err = postgres.ListSamples(ctx, exec, scope(ctx), q.SkuID, q.Status, q.Stage, sight)
			return len(rows), err
		})
	if err != nil {
		return api.SampleApprovalPage{}, err
	}
	out := api.SampleApprovalPage{SampleApprovals: []api.SampleApprovalSummary{}}
	if more {
		rows = rows[:size]
		out.Next = kernel.ListCursor{At: rows[size-1].UpdatedAt, ID: rows[size-1].ID}.String()
	}
	for _, r := range rows {
		a := api.SampleApprovalSummary{SampleApprovalID: r.ID, SkuID: r.SkuID, SampleStage: r.Stage,
			Status: r.Status, RootVersion: r.RootVersion, LastRevision: r.LastRevision, CurrentRevision: r.CurrentRevision,
			SpecRevision: r.SpecRevision, ApprovedSpecRevision: r.ApprovedSpecRevision, OwnerActorID: r.OwnerActor, UpdatedAt: r.UpdatedAt}
		if r.ApprovedAt != nil {
			a.ApprovedAt = kernel.Instant(*r.ApprovedAt)
		}
		out.SampleApprovals = append(out.SampleApprovals, a)
	}
	return out, nil
}

// PageDeclarationProfiles returns a page of the company's declaration profiles, audited as declaration_profile.list.
func (s Service) PageDeclarationProfiles(ctx context.Context, q api.DeclarationProfileQuery) (api.DeclarationProfilePage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListDeclarationProfiles, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.DeclarationProfileEntry, error) {
			return postgres.PageDeclarationProfiles(ctx, exec, scope(ctx), q, sight)
		}, func(p api.DeclarationProfileEntry) kernel.ListCursor {
			return kernel.ListCursor{At: p.UpdatedAt, ID: p.ProfileID}
		})
	return api.DeclarationProfilePage{Profiles: rows, Next: next}, err
}

// ListItemCodeMappings returns a page of the company's item code mappings, audited as item_code_mapping.list.
func (s Service) ListItemCodeMappings(ctx context.Context, q api.ItemCodeMappingQuery) (api.ItemCodeMappingPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListItemCodeMappings, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.ItemCodeMappingSummary, error) {
			return postgres.ListItemCodeMappings(ctx, exec, scope(ctx), q, sight)
		}, func(m api.ItemCodeMappingSummary) kernel.ListCursor {
			return kernel.ListCursor{At: m.UpdatedAt, ID: m.MappingID}
		})
	return api.ItemCodeMappingPage{Mappings: rows, Next: next}, err
}

// ListNames returns what the asked SKUs the caller sees and the asked styles are called, audited as name.list.
func (s Service) ListNames(ctx context.Context, q api.NameQuery) (api.Names, error) {
	if err := q.Validate(); err != nil {
		return api.Names{}, listquery.Refuse(ctx, s.Ledger, CommandListNames, err)
	}
	var out api.Names
	err := s.Ledger.Read(ctx, CommandListNames, "", func(ctx context.Context, exec bentopg.Executor, d authorization.Decision) error {
		var err error
		if out.Skus, err = postgres.SkuNames(ctx, exec, scope(ctx), q.IDs, listquery.SightOf(d, nil, 0)); err == nil {
			out.Items, err = postgres.ItemNames(ctx, exec, scope(ctx), q.IDs)
		}
		return err
	})
	if err != nil {
		return api.Names{}, err
	}
	return out, nil
}
