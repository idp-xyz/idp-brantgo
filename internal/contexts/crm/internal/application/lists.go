package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/crm/api"
	"go.idp.xyz/idp-brant/internal/contexts/crm/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListLeads returns a page of the leads the caller sees (api/lists.go).
func (s Service) ListLeads(ctx context.Context, q api.LeadListQuery) (api.LeadPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListLeads, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.LeadSummary, error) {
			return postgres.ListLeads(ctx, exec, scopeOf(ctx), q, sight)
		}, func(l api.LeadSummary) kernel.ListCursor { return kernel.ListCursor{At: l.CapturedAt, ID: l.LeadID} })
	return api.LeadPage{Leads: rows, Next: next}, err
}

// ListOpportunities returns a page of the opportunities the caller sees.
func (s Service) ListOpportunities(ctx context.Context, q api.OpportunityListQuery) (api.OpportunityPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListOpportunities, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.OpportunitySummary, error) {
			return postgres.ListOpportunities(ctx, exec, scopeOf(ctx), q, sight)
		}, func(o api.OpportunitySummary) kernel.ListCursor {
			return kernel.ListCursor{At: o.UpdatedAt, ID: o.OpportunityID}
		})
	return api.OpportunityPage{Opportunities: rows, Next: next}, err
}

// ListFollowUps returns a page of the follow-ups of the opportunities the caller sees.
func (s Service) ListFollowUps(ctx context.Context, q api.FollowUpListQuery) (api.FollowUpPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListFollowUps, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.FollowUpSummary, error) {
			return postgres.ListFollowUps(ctx, exec, scopeOf(ctx), q, sight)
		}, func(f api.FollowUpSummary) kernel.ListCursor {
			return kernel.ListCursor{At: f.RecordedAt, ID: f.FollowUpID}
		})
	return api.FollowUpPage{FollowUps: rows, Next: next}, err
}
