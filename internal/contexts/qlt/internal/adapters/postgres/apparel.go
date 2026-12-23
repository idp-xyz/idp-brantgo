package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/qlt/internal/domain/inspection"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The apparel checks of inspections (brant_qlt.inspection_apparel_check, migrations/qlt/000004 and
// 000008, S7-03): written with their inspection and never changed. A value that was not measured is
// stored with its flag false and no value; a style that asks for no colour fastness is bound with none.

// insertApparel stores the apparel part of new inspection i, one row per check in the order stated.
func insertApparel(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, i *inspection.Inspection) error {
	a := i.Apparel
	if a == nil {
		return nil
	}
	t, c := scope2(scope)
	text := func(d *kernel.Decimal) *string {
		if d == nil {
			return nil
		}
		s := Text(*d)
		return &s
	}
	for n, k := range a.Checks {
		if _, err := exec.Exec(ctx, `INSERT INTO brant_qlt.inspection_apparel_check (tenant_id, company_id, inspection_id, check_seq, item_id,
			item_revision, color_code, size_code, dye_lot_policy, spec_warp_shrinkage_pct, spec_weft_shrinkage_pct, dye_lot_no,
			color_fastness_measured, color_fastness_grade, warp_shrinkage_measured, warp_shrinkage_pct, weft_shrinkage_measured,
			weft_shrinkage_pct, measurement_tolerance_measured, measurement_tolerance_pass, evidence_ids, spec_color_fastness_grade_min)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::numeric, $11::numeric, $12, $13, $14, $15, $16::numeric, $17, $18::numeric,
			$19, $20, $21, $22)`,
			t, c, i.ID, n+1, a.Item.ItemID, a.Item.Revision, a.Item.ColorCode, a.Item.SizeCode, a.Item.DyeLotPolicy, Text(a.Item.SpecWarp),
			Text(a.Item.SpecWeft), k.DyeLotNo, k.Grade != "", nullable(k.Grade), k.Warp != nil, text(k.Warp), k.Weft != nil, text(k.Weft),
			k.Pass != nil, k.Pass, k.Evidence, nullable(a.Item.SpecGradeMin)); err != nil {
			return err
		}
	}
	return nil
}

// loadApparel fills in the apparel part of those of is that have one.
func loadApparel(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, is []*inspection.Inspection) error {
	if len(is) == 0 {
		return nil
	}
	byID := make(map[string]*inspection.Inspection, len(is))
	ids := make([]string, 0, len(is))
	for _, i := range is {
		byID[i.ID] = i
		ids = append(ids, i.ID)
	}
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT inspection_id, item_id, item_revision, color_code, size_code, dye_lot_policy,
		spec_warp_shrinkage_pct::text, spec_weft_shrinkage_pct::text, dye_lot_no, color_fastness_grade, warp_shrinkage_pct::text,
		weft_shrinkage_pct::text, measurement_tolerance_pass, evidence_ids, coalesce(spec_color_fastness_grade_min, '')
		FROM brant_qlt.inspection_apparel_check WHERE tenant_id = $1 AND company_id = $2 AND inspection_id = ANY ($3)
		ORDER BY inspection_id COLLATE "C", check_seq`, t, c, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, specWarp, specWeft string
		var item inspection.ApparelItem
		var k inspection.ApparelCheck
		var grade, warp, weft *string
		if err = rows.Scan(&id, &item.ItemID, &item.Revision, &item.ColorCode, &item.SizeCode, &item.DyeLotPolicy, &specWarp, &specWeft,
			&k.DyeLotNo, &grade, &warp, &weft, &k.Pass, &k.Evidence, &item.SpecGradeMin); err != nil {
			return err
		}
		if item.SpecWarp, err = quantity(specWarp); err != nil {
			return err
		}
		if item.SpecWeft, err = quantity(specWeft); err != nil {
			return err
		}
		if grade != nil {
			k.Grade = *grade
		}
		for _, v := range []struct {
			text *string
			to   **kernel.Decimal
		}{{warp, &k.Warp}, {weft, &k.Weft}} {
			if v.text == nil {
				continue
			}
			d, err := quantity(*v.text)
			if err != nil {
				return err
			}
			*v.to = &d
		}
		if k.Evidence == nil {
			k.Evidence = []string{}
		}
		i := byID[id]
		if i.Apparel == nil {
			i.Apparel = &inspection.Apparel{Item: item}
		}
		i.Apparel.Checks = append(i.Apparel.Checks, k)
	}
	return rows.Err()
}

// LoadColourInspections returns the valid (not superseded) inspections with apparel checks of order
// orderID that bind colour colorCode of style itemID on another subject than except, with their
// dispositions, in inspection ID order, as a statement started now sees them. It takes no lock:
// the dye lot rule of a release reads what the other sizes of the colour recorded.
func LoadColourInspections(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, orderID, itemID, colorCode string,
	except inspection.SubjectRef) ([]*inspection.Inspection, error) {
	t, c := scope2(scope)
	rows, err := exec.Query(ctx, `SELECT `+inspectionColumns+` FROM brant_qlt.inspection i WHERE i.tenant_id = $1 AND i.company_id = $2
		AND i.order_id = $3 AND i.status <> 'superseded'
		AND NOT (i.subject_kind = $6 AND i.subject_id = $7 AND i.subject_line_id = $8)
		AND EXISTS (SELECT 1 FROM brant_qlt.inspection_apparel_check k WHERE k.tenant_id = i.tenant_id AND k.company_id = i.company_id
			AND k.inspection_id = i.inspection_id AND k.item_id = $4 AND k.color_code = $5)
		ORDER BY i.inspection_id COLLATE "C"`, t, c, orderID, itemID, colorCode, except.Kind, except.ID, except.LineID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*inspection.Inspection, error) { return scanInspection(row) })
	if err != nil {
		return nil, err
	}
	if err = loadItems(ctx, exec, scope, out); err != nil {
		return nil, err
	}
	return out, loadApparel(ctx, exec, scope, out)
}
