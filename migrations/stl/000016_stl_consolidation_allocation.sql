-- STL (WBS S7-05, STL-INV-018; Context Map R30 ConsolidationLoadRef v1): an allocation of a charge by what was
-- measured of the shipments that shared a container keeps which consolidation at which version measured its weights
-- and by which measure. The basis follows from the measure, and volume is the basis of no other allocation. An
-- allocation whose weights a person stated has none of the three. A consolidation's figures never change, so the
-- weights of the lines are what it still says; FUL owns it, so there is no foreign key.

ALTER TABLE brant_stl.charge_allocation
    ADD COLUMN consolidation_id      text   CHECK (consolidation_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    ADD COLUMN consolidation_version bigint CHECK (consolidation_version >= 1),
    ADD COLUMN measure               text   CHECK (measure IN ('volume_cbm', 'gross_weight_kg', 'cartons', 'pieces')),
    DROP CONSTRAINT charge_allocation_basis_check,
    ADD CONSTRAINT charge_allocation_basis_check CHECK (basis IN ('amount', 'quantity', 'weight', 'volume')),
    ADD CONSTRAINT charge_allocation_measured CHECK (CASE WHEN measure IS NULL
        THEN basis <> 'volume' AND consolidation_id IS NULL AND consolidation_version IS NULL
        ELSE consolidation_id IS NOT NULL AND consolidation_version IS NOT NULL AND basis = CASE measure
            WHEN 'volume_cbm' THEN 'volume' WHEN 'gross_weight_kg' THEN 'weight' ELSE 'quantity' END
        END);
