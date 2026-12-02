package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-brant/internal/contexts/ful/internal/domain/shipment"
	"go.idp.xyz/idp-brant/internal/kernel"
)

// The apparel members of a packing record (migrations/ful/000013): one row of
// brant_ful.packing_assortment_rule beside the record, written with it and never changed.

type storedSize struct {
	SizeCode       string `json:"size_code"`
	UnitsPerCarton string `json:"units_per_carton"`
}

type storedVariant struct {
	LineID    string `json:"line_id"`
	ColorCode string `json:"color_code"`
	SizeCode  string `json:"size_code"`
}

// insertApparelPacking writes what packing record p of shipment id keeps of its apparel members;
// nothing for a record without them.
func insertApparelPacking(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id string, p *shipment.Packing) error {
	a := p.Apparel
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
	var item, mode *string
	var itemRevision *int64
	var units *string
	var allow, sameLot bool
	sizes, variants := []storedSize{}, []storedVariant{}
	if r := a.Assortment; r != nil {
		item, mode, itemRevision = &r.ItemID, &r.Mode, &r.ItemRevision
		units, allow, sameLot = text(r.Units), r.AllowRemainder, r.SameDyeLot
		for _, z := range r.Sizes {
			sizes = append(sizes, storedSize{SizeCode: z.SizeCode, UnitsPerCarton: Text(z.Units)})
		}
		for _, v := range a.Variants {
			variants = append(variants, storedVariant(v))
		}
	}
	sizesJSON, err := json.Marshal(sizes)
	if err != nil {
		return err
	}
	variantsJSON, err := json.Marshal(variants)
	if err != nil {
		return err
	}
	var length, width, height, net, gross *string
	if k := a.Carton; k != nil {
		length, width, height, net, gross = text(&k.Length), text(&k.Width), text(&k.Height), text(&k.Net), text(&k.Gross)
	}
	var specID, specHash *string
	var specRevision *int64
	if k := a.Container; k != nil {
		specID, specRevision, specHash = &k.ID, &k.Revision, &k.Hash
	}
	_, err = exec.Exec(ctx, `INSERT INTO brant_ful.packing_assortment_rule (tenant_id, company_id, shipment_id, kind, seq, plugin_id, item_id,
		item_revision, assortment_mode, sizes, units_per_carton, allow_remainder_carton, same_dye_lot_per_carton, line_variants, length_cm,
		width_cm, height_cm, net_weight_kg, gross_weight_kg, container_type, container_spec_id, container_spec_revision, container_spec_hash)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::jsonb, $11::numeric, $12, $13, $14::jsonb, $15::numeric, $16::numeric, $17::numeric,
		$18::numeric, $19::numeric, $20, $21, $22, $23)`,
		t, c, id, p.Kind, p.Seq, a.PluginID, item, itemRevision, mode, string(sizesJSON), units, allow, sameLot, string(variantsJSON), length, width,
		height, net, gross, nullable(a.ContainerType), specID, specRevision, specHash)
	return err
}

// loadApparelPacking returns what packing record (kind, seq) of shipment id keeps of its apparel
// members, or nil. The capacity of a container specification is POL's: the record keeps the revision
// and its content hash, not the numbers.
func loadApparelPacking(ctx context.Context, exec bentopg.Executor, scope kernel.Scope, id, kind string, seq int64) (*shipment.ApparelPacking, error) {
	t, c := scope2(scope)
	var plugin string
	var item, mode, units, length, width, height, net, gross, containerType, specID, specHash *string
	var itemRevision, specRevision *int64
	var allow, sameLot bool
	var sizesJSON, variantsJSON []byte
	err := exec.QueryRow(ctx, `SELECT plugin_id, item_id, item_revision, assortment_mode, sizes, units_per_carton::text, allow_remainder_carton,
		same_dye_lot_per_carton, line_variants, length_cm::text, width_cm::text, height_cm::text, net_weight_kg::text, gross_weight_kg::text,
		container_type, container_spec_id, container_spec_revision, container_spec_hash
		FROM brant_ful.packing_assortment_rule WHERE tenant_id = $1 AND company_id = $2 AND shipment_id = $3 AND kind = $4 AND seq = $5`,
		t, c, id, kind, seq).Scan(&plugin, &item, &itemRevision, &mode, &sizesJSON, &units, &allow, &sameLot, &variantsJSON, &length, &width, &height,
		&net, &gross, &containerType, &specID, &specRevision, &specHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a := &shipment.ApparelPacking{PluginID: plugin, ContainerType: str(containerType)}
	if mode != nil {
		r := &shipment.Assortment{ItemID: str(item), Mode: *mode, AllowRemainder: allow, SameDyeLot: sameLot}
		if itemRevision != nil {
			r.ItemRevision = *itemRevision
		}
		if units != nil {
			u, err := quantity(*units)
			if err != nil {
				return nil, err
			}
			r.Units = &u
		}
		var sizes []storedSize
		if err = json.Unmarshal(sizesJSON, &sizes); err != nil {
			return nil, err
		}
		for _, z := range sizes {
			u, err := quantity(z.UnitsPerCarton)
			if err != nil {
				return nil, err
			}
			r.Sizes = append(r.Sizes, shipment.SizeUnits{SizeCode: z.SizeCode, Units: u})
		}
		var variants []storedVariant
		if err = json.Unmarshal(variantsJSON, &variants); err != nil {
			return nil, err
		}
		for _, v := range variants {
			a.Variants = append(a.Variants, shipment.LineVariant(v))
		}
		a.Assortment = r
	}
	if length != nil {
		k := &shipment.CartonSpec{}
		for _, m := range []struct {
			from *string
			to   *kernel.Decimal
		}{{length, &k.Length}, {width, &k.Width}, {height, &k.Height}, {net, &k.Net}, {gross, &k.Gross}} {
			if *m.to, err = quantity(str(m.from)); err != nil {
				return nil, err
			}
		}
		a.Carton = k
	}
	if specID != nil {
		a.Container = &shipment.ContainerSpec{ID: *specID, Hash: str(specHash), Type: a.ContainerType}
		if specRevision != nil {
			a.Container.Revision = *specRevision
		}
	}
	return a, nil
}
