-- FUL (S7-03, apparel design 5.4): the assortment rule, carton specification and container of an
-- apparel packing record. A generic shipment's packing records have none of this and are stored as
-- before.
--
-- packing_assortment_rule holds, for one packing record (plan or actual, by its number), what the
-- packer stated and what packing.validate.v1 judged it on:
--   - the assortment: the CAT style whose matrix gave every line its colour and size (item_id and
--     the confirmed revision read), the mode (ratio: units per carton by size, as sizes; solid: one
--     colour and size per carton, units_per_carton), whether a declared remainder carton is allowed
--     and whether a carton holds one dye lot; line_variants keeps the colour and size each shipment
--     line was judged with;
--   - the carton specification: outer dimensions in centimetres and the net and gross weight of a
--     full carton in kilograms (gross not below net);
--   - the container: its type (20GP, 40GP, 40HQ or LCL) and, for a full container, the POL
--     container_spec revision whose net volume and payload the load was checked against, with its
--     content hash (APP-D06: capacities are company configuration, never constants);
--   - the plugin that validated it.
-- A record states at least one of the three. A package says whether it is a declared remainder
-- carton, and a content the dye lot the packer states for it.
--
-- The rule row is inserted with its packing record while the shipment is prepared and never
-- changes (guard_shipment_part, 000001).

ALTER TABLE brant_ful.shipment_package
    ADD COLUMN remainder boolean NOT NULL DEFAULT false;

ALTER TABLE brant_ful.shipment_package_content
    -- A dye lot number as a mill states it, the format QLT records too (qlt/000004): 1 to 64
    -- characters, no control character, no white space at either end.
    ADD COLUMN dye_lot_no text CHECK (char_length(dye_lot_no) BETWEEN 1 AND 64 AND dye_lot_no !~ '[[:cntrl:]]'
        AND dye_lot_no = btrim(dye_lot_no));

CREATE TABLE brant_ful.packing_assortment_rule (
    tenant_id               text          NOT NULL,
    company_id              text          NOT NULL,
    shipment_id             text          NOT NULL,
    kind                    text          NOT NULL,
    seq                     bigint        NOT NULL,
    plugin_id               text          NOT NULL CHECK (plugin_id ~ '^[a-z][a-z0-9_.]{0,63}$'),
    item_id                 text,
    item_revision           bigint        CHECK (item_revision > 0),
    assortment_mode         text          CHECK (assortment_mode IN ('ratio', 'solid')),
    sizes                   jsonb         NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(sizes) = 'array'),
    units_per_carton        numeric(18,6) CHECK (units_per_carton > 0),
    allow_remainder_carton  boolean       NOT NULL DEFAULT false,
    same_dye_lot_per_carton boolean       NOT NULL DEFAULT false,
    line_variants           jsonb         NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(line_variants) = 'array'),
    length_cm               numeric(18,6) CHECK (length_cm > 0),
    width_cm                numeric(18,6) CHECK (width_cm > 0),
    height_cm               numeric(18,6) CHECK (height_cm > 0),
    net_weight_kg           numeric(18,6) CHECK (net_weight_kg > 0),
    gross_weight_kg         numeric(18,6) CHECK (gross_weight_kg > 0),
    container_type          text          CHECK (container_type IN ('20GP', '40GP', '40HQ', 'LCL')),
    container_spec_id       text,
    container_spec_revision bigint        CHECK (container_spec_revision > 0),
    container_spec_hash     text          CHECK (container_spec_hash ~ '^[0-9a-f]{64}$'),
    PRIMARY KEY (tenant_id, company_id, shipment_id, kind, seq),
    FOREIGN KEY (tenant_id, company_id, shipment_id, kind, seq)
        REFERENCES brant_ful.shipment_packing (tenant_id, company_id, shipment_id, kind, seq),
    CHECK (num_nonnulls(assortment_mode, length_cm, container_type) > 0),
    -- An assortment names its style and, by mode, its sizes or its units per carton.
    CHECK ((assortment_mode IS NULL) = (item_id IS NULL) AND (assortment_mode IS NULL) = (item_revision IS NULL)),
    CHECK (CASE assortment_mode
        WHEN 'ratio' THEN jsonb_array_length(sizes) BETWEEN 1 AND 50 AND units_per_carton IS NULL
        WHEN 'solid' THEN jsonb_array_length(sizes) = 0 AND units_per_carton IS NOT NULL
        ELSE jsonb_array_length(sizes) = 0 AND units_per_carton IS NULL AND NOT allow_remainder_carton AND NOT same_dye_lot_per_carton
             AND jsonb_array_length(line_variants) = 0 END),
    -- A carton specification is whole, and its gross weight is not below its net weight.
    CHECK (num_nulls(length_cm, width_cm, height_cm, net_weight_kg, gross_weight_kg) IN (0, 5)),
    CHECK (gross_weight_kg IS NULL OR gross_weight_kg >= net_weight_kg),
    -- A full container is checked on a carton specification against one POL container_spec revision;
    -- LCL and no container name none.
    CHECK (num_nulls(container_spec_id, container_spec_revision, container_spec_hash) IN (0, 3)),
    CHECK (COALESCE(container_type IN ('20GP', '40GP', '40HQ'), false) = (container_spec_id IS NOT NULL)),
    CHECK (container_spec_id IS NULL OR length_cm IS NOT NULL)
);

CREATE TRIGGER packing_assortment_rule_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_ful.packing_assortment_rule
    FOR EACH ROW EXECUTE FUNCTION brant_ful.guard_shipment_part();

ALTER TABLE brant_ful.packing_assortment_rule ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ful.packing_assortment_rule FORCE ROW LEVEL SECURITY;
CREATE POLICY packing_assortment_rule_scope ON brant_ful.packing_assortment_rule
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
