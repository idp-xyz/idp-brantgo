package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/inspection"
	"go.idp.xyz/idp-brant/internal/foundation/listquery"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The list reads (api/lists.go). Each returns the rows of the scope the caller sees — the owner
// within the caller's data scope, as the read by ID decides it before it asks where the subject
// lives — without locks; a filter that is not set is not in the statement.

func instant(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return kernel.Instant(*t)
}

// equals adds column = value for every pair whose value is set.
func equals(w *listquery.Where, pairs ...[2]string) {
	for _, p := range pairs {
		if p[1] != "" {
			w.Add(p[0] + " = " + w.Arg(p[1]))
		}
	}
}

// exact rewrites the stored quantities at ptrs as their exact decimals, as the reads by ID state
// them.
func exact(ptrs ...*string) error {
	for _, p := range ptrs {
		q, err := quantity(*p)
		if err != nil {
			return err
		}
		*p = Text(q)
	}
	return nil
}

// InspectionFilter narrows a list of inspections; an empty member does not narrow. Nonconforming
// keeps the inspections that found a nonconforming quantity.
type InspectionFilter struct {
	Status, SubjectKind, SubjectID, SubjectLineID, SupplierID, OrderID, Number, Search string
	Nonconforming                                                                      bool
	From, Until                                                                        *time.Time
	// IDs, when not nil, keeps the rows with these IDs: the audited read of a page that was scanned.
	IDs []string
}

// InspectionListRow is one inspection of a list: the stored row without its bindings' hashes,
// standard, report and evidence.
type InspectionListRow struct {
	ID, Number, Status, SubjectKind, SubjectID, SubjectLineID, SupplierID, OrderID, OrderLineID, SkuID, UnitID string
	Inspected, Conforming, Nonconforming, SamplingMethod, InspectorKind, InspectorActor, AgencyParty           string
	Supersedes, SupersededBy, OwnerActor                                                                       string
	RowVersion                                                                                                 int64
	InspectedAt, RecordedAt, DisposedAt, SupersededAt                                                          time.Time
}

// ListInspections returns the inspections of the scope the caller sees, in (recorded_at,
// inspection_id) descending order (index inspection_listing, 000006). The subject narrows by the
// unique key of an inspection's place in its subject (000001), the number by inspection_number
// (000005), the supplier and the order by the indexes of 000006; search matches the ID or the number.
func ListInspections(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f InspectionFilter, s listquery.Sight) ([]InspectionListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"status", f.Status}, [2]string{"subject_kind", f.SubjectKind}, [2]string{"subject_id", f.SubjectID},
		[2]string{"subject_line_id", f.SubjectLineID}, [2]string{"supplier_id", f.SupplierID}, [2]string{"order_id", f.OrderID},
		[2]string{"number", f.Number})
	if f.Nonconforming {
		w.Add("nonconforming > 0")
	}
	if f.Search != "" {
		w.Contains(f.Search, "inspection_id", "number")
	}
	if f.From != nil {
		w.Add("inspected_at >= " + w.Arg(*f.From))
	}
	if f.Until != nil {
		w.Add("inspected_at < " + w.Arg(*f.Until))
	}
	if f.IDs != nil {
		w.Add("inspection_id = ANY (" + w.Arg(f.IDs) + ")")
	}
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "recorded_at", "inspection_id")
	rows, err := exec.Query(ctx, `SELECT inspection_id, coalesce(number, ''), status, row_version, subject_kind, subject_id, subject_line_id,
		supplier_id, order_id, order_line_id, sku_id, unit_id, inspected::text, conforming::text, nonconforming::text, sampling_method,
		inspector_kind, coalesce(inspector_actor_id, ''), coalesce(agency_party_id, ''), inspected_at,
		coalesce(supersedes_inspection_id, ''), coalesce(superseded_by_inspection_id, ''), owner_actor_id, recorded_at, disposed_at, superseded_at
		FROM brant_qlt.inspection WHERE `+w.SQL()+` ORDER BY recorded_at DESC, inspection_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (InspectionListRow, error) {
		var r InspectionListRow
		var disposed, superseded *time.Time
		if err := row.Scan(&r.ID, &r.Number, &r.Status, &r.RowVersion, &r.SubjectKind, &r.SubjectID, &r.SubjectLineID, &r.SupplierID, &r.OrderID,
			&r.OrderLineID, &r.SkuID, &r.UnitID, &r.Inspected, &r.Conforming, &r.Nonconforming, &r.SamplingMethod, &r.InspectorKind,
			&r.InspectorActor, &r.AgencyParty, &r.InspectedAt, &r.Supersedes, &r.SupersededBy, &r.OwnerActor, &r.RecordedAt, &disposed,
			&superseded); err != nil {
			return r, err
		}
		r.InspectedAt, r.RecordedAt, r.DisposedAt, r.SupersededAt = kernel.Instant(r.InspectedAt), kernel.Instant(r.RecordedAt), instant(disposed), instant(superseded)
		return r, exact(&r.Inspected, &r.Conforming, &r.Nonconforming)
	})
}

// ReleaseFilter narrows a list of releases; an empty member does not narrow. InspectionID keeps the
// releases judged on that inspection.
type ReleaseFilter struct {
	Status, SubjectKind, SubjectID, SubjectLineID, SupplierID, OrderID, InspectionID, Search string
	// IDs, when not nil, keeps the rows with these IDs: the audited read of a page that was scanned.
	IDs []string
}

// ReleaseListRow is one release of a list: the stored row without its bindings' hashes, the
// quantities it was judged on and its evidence.
type ReleaseListRow struct {
	ID, Status, SubjectKind, SubjectID, SubjectLineID, SupplierID, OrderID, OrderLineID, SkuID, UnitID, Quantity, Concession, OwnerActor string
	InspectionIDs                                                                                                                        []string
	RowVersion                                                                                                                           int64
	ValidFrom, ValidUntil, GrantedAt, RevokedAt                                                                                          time.Time
}

// ListReleases returns the releases of the scope the caller sees, in (granted_at, release_id)
// descending order (index quality_release_listing, 000006). The subject narrows by
// quality_release_subject (000001), the supplier and the order by the indexes of 000006; search
// matches the ID.
func ListReleases(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, f ReleaseFilter, s listquery.Sight) ([]ReleaseListRow, error) {
	var w listquery.Where
	w.Scope("", scope)
	equals(&w, [2]string{"status", f.Status}, [2]string{"subject_kind", f.SubjectKind}, [2]string{"subject_id", f.SubjectID},
		[2]string{"subject_line_id", f.SubjectLineID}, [2]string{"supplier_id", f.SupplierID}, [2]string{"order_id", f.OrderID})
	if f.InspectionID != "" {
		w.Add(w.Arg(f.InspectionID) + " = ANY (inspection_ids)")
	}
	if f.Search != "" {
		w.Contains(f.Search, "release_id")
	}
	if f.IDs != nil {
		w.Add("release_id = ANY (" + w.Arg(f.IDs) + ")")
	}
	w.Sees(s, "owner_actor_id", "owner_team_id")
	w.After(s, "granted_at", "release_id")
	rows, err := exec.Query(ctx, `SELECT release_id, status, row_version, subject_kind, subject_id, subject_line_id, supplier_id, order_id,
		order_line_id, sku_id, unit_id, quantity::text, concession_quantity::text, valid_from, valid_until, inspection_ids, owner_actor_id,
		granted_at, revoked_at
		FROM brant_qlt.quality_release WHERE `+w.SQL()+` ORDER BY granted_at DESC, release_id DESC LIMIT `+w.Arg(s.Limit), w.Args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReleaseListRow, error) {
		var r ReleaseListRow
		var revoked *time.Time
		if err := row.Scan(&r.ID, &r.Status, &r.RowVersion, &r.SubjectKind, &r.SubjectID, &r.SubjectLineID, &r.SupplierID, &r.OrderID,
			&r.OrderLineID, &r.SkuID, &r.UnitID, &r.Quantity, &r.Concession, &r.ValidFrom, &r.ValidUntil, &r.InspectionIDs, &r.OwnerActor,
			&r.GrantedAt, &revoked); err != nil {
			return r, err
		}
		r.ValidFrom, r.ValidUntil, r.GrantedAt, r.RevokedAt = kernel.Instant(r.ValidFrom), kernel.Instant(r.ValidUntil), kernel.Instant(r.GrantedAt), instant(revoked)
		return r, exact(&r.Quantity, &r.Concession)
	})
}

// LoadInspectionsCited returns the inspections ids that exist with what they cite — standard,
// evidence, disposition evidence and apparel checks — in two statements: what LoadInspection returns
// of each without its disposition items, for the inspections of a page.
func LoadInspectionsCited(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, ids []string) (map[string]*inspection.Inspection, error) {
	out := map[string]*inspection.Inspection{}
	if len(ids) == 0 {
		return out, nil
	}
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT `+inspectionColumns+` FROM brant_qlt.inspection WHERE tenant_id = $1 AND company_id = $2
		AND inspection_id = ANY ($3)`, t, c, ids)
	if err != nil {
		return nil, err
	}
	var list []*inspection.Inspection
	for rows.Next() {
		i, err := scanInspection(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list, out[i.ID] = append(list, i), i
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, loadApparel(ctx, exec, scope, list)
}
