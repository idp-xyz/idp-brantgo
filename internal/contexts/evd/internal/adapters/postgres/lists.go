package postgres

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/evd/api"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The owner of a source (o) and of a business file (f), actor and team: the lists decide by it who sees them, and name
// the actor. What a message brought has the message's owner (joinMail).
var (
	sourceActor, sourceTeam = mailActor("om", "o"), mailTeam("om", "o")
	fileActor, fileTeam     = mailActor("fm", "f"), mailTeam("fm", "f")
)

// ListSources returns the sources of the scope the caller may read (source.Origin.Readable: an extract with its file),
// in (registered_at, origin_id) descending order, without locks.
func ListSources(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.SourceListQuery, s listquery.Sight) ([]api.SourceSummary, error) {
	var w listquery.Where
	w.Scope("o", scope)
	w.Is("o.source_kind", q.Kind)
	w.Is("o.provider", q.Provider)
	w.Is("x.file_id", q.FileID)
	w.During("o.registered_at", q.From, q.Until)
	w.Contains(q.Search, "o.origin_id", "o.author_claim", "o.message_id")
	w.Sees(s, sourceActor, sourceTeam)
	if file := w.SeesClause(s, fileActor, fileTeam); file != "" {
		w.Add("(o.extract_id IS NULL OR " + file + ")")
	}
	// left(x || '', n): of a long text left(x, n) reads only a part, and PostgreSQL 16.12 refuses a part that ends inside a
	// character (its release notes for 16.13).
	return listquery.Rows(ctx, exec, &w, s, `o.origin_id, o.source_kind, left(c.content_text || '', `+strconv.Itoa(api.ExcerptCharacters)+`),
		coalesce(o.provider, ''), coalesce(o.account_ref, ''), coalesce(o.message_id, ''), coalesce(o.author_claim, ''), c.sha256,
		coalesce(f.file_id, ''), coalesce(f.file_name, ''), (SELECT count(*) FROM brant_evd.source_import i
			WHERE i.tenant_id = o.tenant_id AND i.company_id = o.company_id AND i.origin_id = o.origin_id), `+sourceActor+`, o.registered_at`,
		strings.TrimPrefix(fromOrigin, " FROM "), "o.registered_at", "o.origin_id", func(row pgx.CollectableRow) (api.SourceSummary, error) {
			var x api.SourceSummary
			err := row.Scan(&x.SourceID, &x.SourceKind, &x.Excerpt, &x.Provider, &x.AccountRef, &x.ExternalMessageID, &x.AuthorClaim,
				&x.ContentSHA256, &x.FileID, &x.FileName, &x.ImportCount, &x.OwnerActorID, listquery.At(&x.RegisteredAt))
			return x, err
		})
}

// ListFiles returns the business files of the scope the caller sees, in (registered_at, file_id) descending order,
// without locks and without their bytes.
func ListFiles(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.FileListQuery, s listquery.Sight) ([]api.FileSummary, error) {
	var w listquery.Where
	w.Scope("f", scope)
	w.Is("f.mime_type", q.MimeType)
	switch q.Origin {
	case api.FileOriginRegistered:
		w.Add("ff.file_id IS NULL AND sf.file_id IS NULL")
	case api.FileOriginFormal:
		w.Add("(ff.file_id IS NOT NULL OR sf.file_id IS NOT NULL)")
	}
	w.During("f.registered_at", q.From, q.Until)
	w.Contains(q.Search, "f.file_id", "f.file_name", "ff.number", "sf.number")
	return files(ctx, exec, &w, s, "")
}

// FileByID returns the business file id with its bytes, as ListFiles lists it, or nil when the caller sees none.
func FileByID(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, s listquery.Sight) (*api.FileView, error) {
	var w listquery.Where
	w.Scope("f", scope)
	w.Add("f.file_id = " + w.Arg(id))
	var v api.FileView
	rows, err := files(ctx, exec, &w, s, ", f.content", &v.Content)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	v.FileSummary = rows[0]
	return &v, nil
}

// files returns the rows of business_file f that w keeps and the caller sees, and reads the columns more names into dest.
// A successor the caller does not see is not named; its owner is its own, because a message brings no new version of a
// file.
func files(ctx context.Context, exec bentopg.Executor, w *listquery.Where, s listquery.Sight, more string, dest ...any) ([]api.FileSummary, error) {
	w.Sees(s, fileActor, fileTeam)
	successor := w.SeesClause(s, "n.owner_actor_id", "n.owner_team_id")
	if successor == "" {
		successor = "true"
	}
	return listquery.Rows(ctx, exec, w, s, `f.file_id, f.file_name, f.mime_type, f.byte_size, f.sha256, coalesce(f.supersedes_file_id, ''),
		n.file_id IS NOT NULL, coalesce(CASE WHEN `+successor+` THEN n.file_id END, ''), `+fileActor+`, f.registered_at,
		coalesce(ff.document_kind, sf.document_kind), coalesce(ff.number, sf.number, ''), coalesce(ff.quote_id, ''),
		coalesce(ff.business_revision, 0), coalesce(ff.order_id, sf.order_id, ''), coalesce(ff.order_revision, sf.order_revision, 0),
		coalesce(sf.document_set_id, ''), coalesce(sf.version, 0), coalesce(sf.language, ''), coalesce(sf.shipment_id, '')`+more, `brant_evd.business_file f
		LEFT JOIN brant_evd.business_file n ON n.tenant_id = f.tenant_id AND n.company_id = f.company_id AND n.supersedes_file_id = f.file_id
		LEFT JOIN brant_evd.formal_file ff ON ff.tenant_id = f.tenant_id AND ff.company_id = f.company_id AND ff.file_id = f.file_id
		LEFT JOIN brant_evd.shipment_file sf ON sf.tenant_id = f.tenant_id AND sf.company_id = f.company_id AND sf.file_id = f.file_id`+
		joinMail("fm", "file_id", "f.tenant_id", "f.company_id", "f.file_id"),
		"f.registered_at", "f.file_id", func(row pgx.CollectableRow) (api.FileSummary, error) {
			x := api.FileSummary{Origin: api.FileOriginRegistered}
			var kind *string
			var d api.FormalDocument
			err := row.Scan(append([]any{&x.FileID, &x.FileName, &x.MimeType, &x.SizeBytes, &x.ContentSHA256, &x.SupersedesFileID, &x.Superseded,
				&x.SupersededByFileID, &x.OwnerActorID, listquery.At(&x.RegisteredAt), &kind, &d.Number, &d.QuoteID, &d.BusinessRevision, &d.OrderID,
				&d.OrderRevision, &d.DocumentSetID, &d.Version, &d.Language, &d.ShipmentID}, dest...)...)
			if kind != nil {
				d.Kind = *kind
				x.Origin, x.Formal = api.FileOriginFormal, &d
			}
			return x, err
		})
}
