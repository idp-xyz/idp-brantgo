package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/cat/api"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// SkuListRow is one SKU of a list.
type SkuListRow struct {
	ID, Name, Status, BaseUnit, OwnerActor string
	SpecRevision, RowVersion               int64
	UpdatedAt                              time.Time
}

// ListSkus returns the SKUs of the scope the caller sees, in (updated_at, sku_id) descending
// order (index sku_listing), without locks. status and search narrow when not empty; search
// matches the name or the ID.
func ListSkus(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, status, search string, s listquery.Sight) ([]SkuListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	if status != "" {
		w.Add("status = " + w.Arg(status))
	}
	if search != "" {
		w.Contains(search, "name", "sku_id")
	}
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "updated_at", "sku_id")
	rows, err := exec.Query(ctx, `SELECT sku_id, coalesce(name, ''), status, coalesce(base_uom, ''), spec_revision, row_version, owner_actor_id, updated_at
		FROM brant_cat.sku WHERE `+w.SQL()+` ORDER BY updated_at DESC, sku_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SkuListRow
	for rows.Next() {
		var r SkuListRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Status, &r.BaseUnit, &r.SpecRevision, &r.RowVersion, &r.OwnerActor, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ItemListRow is one style of a list: the root and its latest revision.
type ItemListRow struct {
	ID, Profile, StyleCode, Status, FabricComposition, OwnerActor string
	RootVersion, LastRevision, CurrentRevision                    int64
	UpdatedAt                                                     time.Time
}

// itemStatus is the status of a style in a list: retired, or that of its latest revision.
const itemStatus = "CASE WHEN i.retired_at IS NOT NULL THEN 'retired' ELSE coalesce(v.status, '') END"

// ListItems returns the styles of the scope, in (updated_at, item_id) descending order (index
// item_listing), without locks. A style belongs to the company (item.get shows it whatever the
// caller's data scope), so the sight's data scope is not applied: only its page boundary and
// limit are. status narrows by the style's status, which is the latest revision's until the style
// is retired; search matches the style code or the ID.
func ListItems(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, status, profile, search string, s listquery.Sight) ([]ItemListRow, error) {
	var w listquery.Where
	w.Scope("i", scope)
	if status != "" {
		w.Add(itemStatus + " = " + w.Arg(status))
	}
	if profile != "" {
		w.Add("i.document_profile = " + w.Arg(profile))
	}
	if search != "" {
		w.Contains(search, "i.style_code", "i.item_id")
	}
	w.After(s, "i.updated_at", "i.item_id")
	rows, err := exec.Query(ctx, `SELECT i.item_id, i.document_profile, i.style_code, `+itemStatus+`, i.root_version, i.last_revision, i.current_revision,
		coalesce(v.fabric_composition, ''), i.owner_actor_id, i.updated_at
		FROM brant_cat.item i
		LEFT JOIN brant_cat.item_revision v ON v.tenant_id = i.tenant_id AND v.company_id = i.company_id AND v.item_id = i.item_id
			AND v.revision = i.last_revision
		WHERE `+w.SQL()+` ORDER BY i.updated_at DESC, i.item_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ItemListRow
	for rows.Next() {
		var r ItemListRow
		if err := rows.Scan(&r.ID, &r.Profile, &r.StyleCode, &r.Status, &r.RootVersion, &r.LastRevision, &r.CurrentRevision,
			&r.FabricComposition, &r.OwnerActor, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SampleListRow is one sample approval of a list: the root, its latest revision's SKU specification
// revision and, while one is approved, the approved revision's and when it was approved.
type SampleListRow struct {
	ID, SkuID, Stage, Status, OwnerActor                                           string
	RootVersion, LastRevision, CurrentRevision, SpecRevision, ApprovedSpecRevision int64
	ApprovedAt                                                                     *time.Time
	UpdatedAt                                                                      time.Time
}

// ListSamples returns the sample approvals of the scope, in (updated_at, sample_approval_id)
// descending order (index sample_approval_listing), without locks. A sample approval belongs to
// the company (sample_approval.get shows it whatever the caller's data scope), so the sight's data
// scope is not applied. sku, status and stage narrow when not empty.
func ListSamples(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, sku, status, stage string, s listquery.Sight) ([]SampleListRow, error) {
	var w listquery.Where
	w.Scope("a", scope)
	if sku != "" {
		w.Add("a.sku_id = " + w.Arg(sku))
	}
	if status != "" {
		w.Add("a.status = " + w.Arg(status))
	}
	if stage != "" {
		w.Add("a.sample_stage = " + w.Arg(stage))
	}
	w.After(s, "a.updated_at", "a.sample_approval_id")
	rows, err := exec.Query(ctx, `SELECT a.sample_approval_id, a.sku_id, a.sample_stage, a.status, a.root_version, a.last_revision, a.current_revision,
		coalesce(v.spec_revision, 0), coalesce(c.spec_revision, 0), c.approved_at, a.owner_actor_id, a.updated_at
		FROM brant_cat.sample_approval a
		LEFT JOIN brant_cat.sample_approval_revision v ON v.tenant_id = a.tenant_id AND v.company_id = a.company_id
			AND v.sample_approval_id = a.sample_approval_id AND v.revision = a.last_revision
		LEFT JOIN brant_cat.sample_approval_revision c ON c.tenant_id = a.tenant_id AND c.company_id = a.company_id
			AND c.sample_approval_id = a.sample_approval_id AND c.status = 'approved'
		WHERE `+w.SQL()+` ORDER BY a.updated_at DESC, a.sample_approval_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SampleListRow
	for rows.Next() {
		var r SampleListRow
		if err := rows.Scan(&r.ID, &r.SkuID, &r.Stage, &r.Status, &r.RootVersion, &r.LastRevision, &r.CurrentRevision, &r.SpecRevision,
			&r.ApprovedSpecRevision, &r.ApprovedAt, &r.OwnerActor, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// PageDeclarationProfiles returns the declaration profiles of the scope, in (updated_at, profile_id) descending order
// (index declaration_profile_listing; those of one SKU through declaration_profile_key), without locks. A profile
// belongs to the company, so only the sight's page boundary and limit are applied.
func PageDeclarationProfiles(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.DeclarationProfileQuery, s listquery.Sight) ([]api.DeclarationProfileEntry, error) {
	var w listquery.Where
	w.Scope("p", scope)
	w.Is("p.sku_id", q.SkuID)
	w.Is("v.status", q.Status)
	w.Contains(q.Search, "p.profile_id", "v.content #>> '{commodity,code}'", "v.content ->> 'declaration_name'")
	return listquery.Rows(ctx, exec, &w, s, `p.profile_id, p.sku_id, p.spec_revision, p.code_table_version, p.root_version,
		CASE WHEN v.status = 'draft' THEN v.revision ELSE 0 END,
		coalesce((SELECT a.revision FROM brant_cat.declaration_profile_revision a WHERE a.tenant_id = p.tenant_id AND a.company_id = p.company_id
			AND a.profile_id = p.profile_id AND a.status = 'verified'), 0), v.status, v.content #>> '{commodity,code}',
		v.content ->> 'declaration_name', v.content #>> '{origin,country}', v.content #>> '{export_control,status}', v.saved_by_kind,
		v.saved_by_id, p.updated_at`,
		`brant_cat.declaration_profile p JOIN brant_cat.declaration_profile_revision v ON v.tenant_id = p.tenant_id
			AND v.company_id = p.company_id AND v.profile_id = p.profile_id AND v.revision = p.last_revision`, "p.updated_at", "p.profile_id",
		func(row pgx.CollectableRow) (api.DeclarationProfileEntry, error) {
			var p api.DeclarationProfileEntry
			err := row.Scan(&p.ProfileID, &p.Key.SkuID, &p.Key.SpecRevision, &p.Key.CodeTableVersion, &p.RootVersion, &p.DraftRevision,
				&p.VerifiedRevision, &p.Status, &p.CommodityCode, &p.DeclarationName, &p.OriginCountry, &p.ExportControlStatus, &p.SavedBy.Kind,
				&p.SavedBy.ID, listquery.At(&p.UpdatedAt))
			return p, err
		})
}

// ListItemCodeMappings returns the item code mappings of the scope, in (updated_at, mapping_id) descending order (index
// item_code_mapping_listing; those of one party or SKU through item_code_mapping_of_party and
// item_code_mapping_revision_of_sku), without locks. A mapping belongs to the company, so only the sight's page
// boundary and limit are applied.
func ListItemCodeMappings(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, q api.ItemCodeMappingQuery, s listquery.Sight) ([]api.ItemCodeMappingSummary, error) {
	var w listquery.Where
	w.Scope("m", scope)
	w.Is("m.party_id", q.PartyID)
	w.Is("v.status", q.Status)
	if q.SkuID != "" {
		w.Add(`m.mapping_id IN (SELECT r.mapping_id FROM brant_cat.item_code_mapping_revision r WHERE r.tenant_id = m.tenant_id
			AND r.company_id = m.company_id AND r.sku_id = ` + w.Arg(q.SkuID) + ` AND r.status <> 'superseded')`)
	}
	w.Contains(q.Search, "m.mapping_id", "m.external_code")
	return listquery.Rows(ctx, exec, &w, s, `m.mapping_id, m.party_id, m.party_role, m.external_code, m.root_version,
		CASE WHEN v.status = 'draft' THEN v.revision ELSE 0 END, coalesce(a.revision, 0), v.status, v.sku_id, v.spec_revision,
		coalesce(a.sku_id, ''), coalesce(a.spec_revision, 0), v.saved_by_kind, v.saved_by_id, m.updated_at`,
		`brant_cat.item_code_mapping m JOIN brant_cat.item_code_mapping_revision v ON v.tenant_id = m.tenant_id
			AND v.company_id = m.company_id AND v.mapping_id = m.mapping_id AND v.revision = m.last_revision
			LEFT JOIN brant_cat.item_code_mapping_revision a ON a.tenant_id = m.tenant_id AND a.company_id = m.company_id
			AND a.mapping_id = m.mapping_id AND a.status = 'active'`, "m.updated_at", "m.mapping_id",
		func(row pgx.CollectableRow) (api.ItemCodeMappingSummary, error) {
			var m api.ItemCodeMappingSummary
			var active api.SpecRef
			err := row.Scan(&m.MappingID, &m.Code.PartyID, &m.Code.PartyRole, &m.Code.ExternalCode, &m.RootVersion, &m.DraftRevision,
				&m.ActiveRevision, &m.Status, &m.Sku.SkuID, &m.Sku.SpecRevision, &active.SkuID, &active.SpecRevision, &m.SavedBy.Kind,
				&m.SavedBy.ID, listquery.At(&m.UpdatedAt))
			if m.ActiveRevision != 0 {
				m.ActiveSku = &active
			}
			return m, err
		})
}

// SkuNames returns the SKUs of the scope among ids that the caller sees, by the table's key and in its order, without
// locks.
func SkuNames(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string, s listquery.Sight) ([]api.SkuName, error) {
	var w listquery.Where
	w.Scope("", scope)
	w.Sees(s, "owner_actor_id", "owner_team_id")
	return listquery.Asked(ctx, exec, &w, "sku_id, coalesce(name, ''), status", "brant_cat.sku", "sku_id", ids, pgx.RowToStructByPos[api.SkuName])
}

// ItemNames returns the styles of the scope among ids, each with the status ListItems shows, as SkuNames does. A style
// belongs to the company, so no data scope narrows them.
func ItemNames(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) ([]api.ItemName, error) {
	var w listquery.Where
	w.Scope("i", scope)
	return listquery.Asked(ctx, exec, &w, "i.item_id, i.style_code, "+itemStatus, `brant_cat.item i
		LEFT JOIN brant_cat.item_revision v ON v.tenant_id = i.tenant_id AND v.company_id = i.company_id AND v.item_id = i.item_id
			AND v.revision = i.last_revision`, "i.item_id", ids, pgx.RowToStructByPos[api.ItemName])
}
