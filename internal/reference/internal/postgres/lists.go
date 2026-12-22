package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
	"go.idp.xyz/idp-brant/internal/reference/api"
)

// ListScreeningLists returns the company's screening lists as their current versions, in (imported_at, list_code)
// descending order, without locks. A list belongs to the company, so only the sight's page boundary and limit are applied.
func ListScreeningLists(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, search string, s listquery.Sight) ([]api.ListVersion, error) {
	var w listquery.Where
	w.Scope("l", scope)
	w.Contains(search, "l.list_code", "v.source_name")
	return listquery.Rows(ctx, exec, &w, s, `l.list_code, l.jurisdiction, v.version, v.source_name, v.source_url, v.published_on::text,
		v.file_sha256, v.content_hash, v.entry_count, v.import_seq, v.imported_at, v.imported_by_kind, v.imported_by_id, true`,
		`brant_ref.screening_list l JOIN brant_ref.screening_list_version v ON v.tenant_id = l.tenant_id AND v.company_id = l.company_id
			AND v.list_code = l.list_code AND v.version = l.current_version`, "v.imported_at", "l.list_code",
		func(row pgx.CollectableRow) (api.ListVersion, error) {
			var v api.ListVersion
			err := row.Scan(&v.ListCode, &v.Jurisdiction, &v.Version, &v.SourceName, &v.SourceURL, &v.PublishedOn, &v.FileSHA256,
				&v.ContentHash, &v.EntryCount, &v.ImportSeq, listquery.At(&v.ImportedAt), &v.ImportedBy.Kind, &v.ImportedBy.ID, &v.Current)
			return v, err
		})
}

// ListProgrammeLists returns the company's country programme lists as their current versions with the measures of their
// programmes, in (imported_at, list_code) descending order, without locks.
func ListProgrammeLists(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, search string, s listquery.Sight) ([]api.ProgrammeListSummary, error) {
	var w listquery.Where
	w.Scope("l", scope)
	w.Contains(search, "l.list_code", "v.source_name")
	return listquery.Rows(ctx, exec, &w, s, `l.list_code, l.jurisdiction, v.version, v.source_name, v.source_url, v.published_on::text,
		v.file_sha256, v.content_hash, v.programme_count, v.country_count, v.import_seq, v.imported_at, v.imported_by_kind, v.imported_by_id, true,
		ARRAY(SELECT DISTINCT p.measure FROM brant_ref.country_programme p WHERE p.tenant_id = v.tenant_id AND p.company_id = v.company_id
			AND p.list_code = v.list_code AND p.version = v.version ORDER BY p.measure)`,
		`brant_ref.country_programme_list l JOIN brant_ref.country_programme_list_version v ON v.tenant_id = l.tenant_id
			AND v.company_id = l.company_id AND v.list_code = l.list_code AND v.version = l.current_version`, "v.imported_at", "l.list_code",
		func(row pgx.CollectableRow) (api.ProgrammeListSummary, error) {
			var v api.ProgrammeListSummary
			err := row.Scan(&v.ListCode, &v.Jurisdiction, &v.Version, &v.SourceName, &v.SourceURL, &v.PublishedOn, &v.FileSHA256,
				&v.ContentHash, &v.ProgrammeCount, &v.CountryCount, &v.ImportSeq, listquery.At(&v.ImportedAt), &v.ImportedBy.Kind,
				&v.ImportedBy.ID, &v.Current, &v.Measures)
			return v, err
		})
}
