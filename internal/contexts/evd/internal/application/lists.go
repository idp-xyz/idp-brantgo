package application

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/contexts/evd/internal/adapters/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/bento"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// ListSources returns a page of the sources the caller may read (api.ListQueries).
func (s Service) ListSources(ctx context.Context, q api.SourceListQuery) (api.SourcePage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListSources, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.SourceSummary, error) {
			scope, _ := bento.ScopeFromContext(ctx)
			return postgres.ListSources(ctx, exec, scope, q, sight)
		}, func(x api.SourceSummary) kernel.ListCursor {
			return kernel.ListCursor{At: x.RegisteredAt, ID: x.SourceID}
		})
	return api.SourcePage{Sources: rows, Next: next}, err
}

// ListFiles returns a page of the business files the caller sees (api.ListQueries).
func (s Service) ListFiles(ctx context.Context, q api.FileListQuery) (api.FilePage, error) {
	rows, next, err := listquery.Page(ctx, s.Ledger, api.CommandListFiles, q.Validate(), q.After, q.Limit,
		func(ctx context.Context, exec bentopg.Executor, sight listquery.Sight) ([]api.FileSummary, error) {
			scope, _ := bento.ScopeFromContext(ctx)
			return postgres.ListFiles(ctx, exec, scope, q, sight)
		}, func(x api.FileSummary) kernel.ListCursor { return kernel.ListCursor{At: x.RegisteredAt, ID: x.FileID} })
	return api.FilePage{Files: rows, Next: next}, err
}
