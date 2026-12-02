package postgres

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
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

// ListItems returns the styles of the scope, in (updated_at, item_id) descending order (index
// item_listing), without locks. A style belongs to the company (item.get shows it whatever the
// caller's data scope), so the sight's data scope is not applied: only its page boundary and
// limit are. status narrows by the latest revision; search matches the style code or the ID.
func ListItems(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, status, profile, search string, s listquery.Sight) ([]ItemListRow, error) {
	var w listquery.Where
	w.Scope("i", scope)
	if status != "" {
		w.Add("v.status = " + w.Arg(status))
	}
	if profile != "" {
		w.Add("i.document_profile = " + w.Arg(profile))
	}
	if search != "" {
		w.Contains(search, "i.style_code", "i.item_id")
	}
	w.After(s, "i.updated_at", "i.item_id")
	rows, err := exec.Query(ctx, `SELECT i.item_id, i.document_profile, i.style_code, coalesce(v.status, ''), i.root_version, i.last_revision, i.current_revision,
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

// SampleListRow is one sample approval of a list: the root and its latest revision's SKU
// specification revision.
type SampleListRow struct {
	ID, SkuID, Stage, Status, OwnerActor                     string
	RootVersion, LastRevision, CurrentRevision, SpecRevision int64
	UpdatedAt                                                time.Time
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
		coalesce(v.spec_revision, 0), a.owner_actor_id, a.updated_at
		FROM brant_cat.sample_approval a
		LEFT JOIN brant_cat.sample_approval_revision v ON v.tenant_id = a.tenant_id AND v.company_id = a.company_id
			AND v.sample_approval_id = a.sample_approval_id AND v.revision = a.last_revision
		WHERE `+w.SQL()+` ORDER BY a.updated_at DESC, a.sample_approval_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SampleListRow
	for rows.Next() {
		var r SampleListRow
		if err := rows.Scan(&r.ID, &r.SkuID, &r.Stage, &r.Status, &r.RootVersion, &r.LastRevision, &r.CurrentRevision, &r.SpecRevision,
			&r.OwnerActor, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
