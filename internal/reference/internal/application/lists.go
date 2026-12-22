package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/reference/api"
	"go.idp.xyz/idp-brant/internal/reference/internal/postgres"
)

// ListScreeningLists returns a page of the company's screening lists, audited as screening_list.list.
func (s Service) ListScreeningLists(ctx context.Context, q api.ListQuery) (api.ListPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListScreeningLists, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.ListVersion, error) {
			return postgres.ListScreeningLists(ctx, exec, scope(ctx), q.Search, sight)
		}, func(v api.ListVersion) kernel.ListCursor { return kernel.ListCursor{At: v.ImportedAt, ID: v.ListCode} })
	return api.ListPage{Lists: rows, Next: next}, err
}

// ListProgrammeLists returns a page of the company's country programme lists, audited as country_programme_list.list.
func (s Service) ListProgrammeLists(ctx context.Context, q api.ListQuery) (api.ProgrammeListPage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListProgrammeLists, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.ProgrammeListSummary, error) {
			return postgres.ListProgrammeLists(ctx, exec, scope(ctx), q.Search, sight)
		}, func(v api.ProgrammeListSummary) kernel.ListCursor {
			return kernel.ListCursor{At: v.ImportedAt, ID: v.ListCode}
		})
	return api.ProgrammeListPage{Lists: rows, Next: next}, err
}
