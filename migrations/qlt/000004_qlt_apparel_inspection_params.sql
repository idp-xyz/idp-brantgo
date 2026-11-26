-- QLT (S7-03, design 5.4, APP-D02, APP-T10): the apparel checks of an inspection.
--
-- inspection.record may state apparel_checks when the inspected subject serves an apparel order.
-- One row is what the inspection recorded of one dye lot of the inspected goods: the colour
-- fastness grade (grey scale), the washed warp and weft shrinkage in percent, whether the
-- measurements are within the tolerance, and the evidence of the check. Each value carries its own
-- measured flag: a value that was not measured is stored as not measured (the flag false, the value
-- NULL) and is never zero and never a pass.
--
-- The row also binds the style cell the inspection was judged against, as CAT showed it when the
-- inspection was recorded: the style and its confirmed revision, the colour and size of the
-- inspected SKU, the style's dye lot policy and its warp and weft shrinkage specification. A quality
-- release is judged on these rows, never on what the style says later. The reference to CAT is a
-- plain ID: no foreign key crosses a schema.
--
-- Rows are written with their inspection, in the transaction that records it, and never change. An
-- inspection without apparel checks has no row here and is stored exactly as before.

CREATE TABLE brant_qlt.inspection_apparel_check (
    tenant_id                      text          NOT NULL,
    company_id                     text          NOT NULL,
    inspection_id                  text          NOT NULL,
    check_seq                      integer       NOT NULL CHECK (check_seq BETWEEN 1 AND 50),
    item_id                        text          NOT NULL CHECK (item_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    item_revision                  bigint        NOT NULL CHECK (item_revision > 0),
    color_code                     text          NOT NULL CHECK (color_code ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    size_code                      text          NOT NULL CHECK (size_code ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    dye_lot_policy                 text          NOT NULL CHECK (dye_lot_policy IN ('none', 'same_lot_per_color', 'same_lot_per_order')),
    spec_warp_shrinkage_pct        numeric(18,6) NOT NULL CHECK (spec_warp_shrinkage_pct BETWEEN 0 AND 100),
    spec_weft_shrinkage_pct        numeric(18,6) NOT NULL CHECK (spec_weft_shrinkage_pct BETWEEN 0 AND 100),
    -- The dye lot number as the test report states it: text, 1 to 64 characters, no control character,
    -- no leading or trailing blank (qltapi.DyeLotNo; brant_ful.shipment_package_content holds the same).
    dye_lot_no                     text          NOT NULL CHECK (char_length(dye_lot_no) BETWEEN 1 AND 64
                                                     AND dye_lot_no = btrim(dye_lot_no) AND dye_lot_no !~ '[[:cntrl:]]'),
    color_fastness_measured        boolean       NOT NULL,
    color_fastness_grade           text          CHECK (color_fastness_grade IN ('1', '1-2', '2', '2-3', '3', '3-4', '4', '4-5', '5')),
    warp_shrinkage_measured        boolean       NOT NULL,
    warp_shrinkage_pct             numeric(18,6) CHECK (warp_shrinkage_pct BETWEEN 0 AND 100),
    weft_shrinkage_measured        boolean       NOT NULL,
    weft_shrinkage_pct             numeric(18,6) CHECK (weft_shrinkage_pct BETWEEN 0 AND 100),
    measurement_tolerance_measured boolean       NOT NULL,
    measurement_tolerance_pass     boolean,
    evidence_ids                   text[]        NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    PRIMARY KEY (tenant_id, company_id, inspection_id, check_seq),
    UNIQUE (tenant_id, company_id, inspection_id, dye_lot_no),
    FOREIGN KEY (tenant_id, company_id, inspection_id) REFERENCES brant_qlt.inspection (tenant_id, company_id, inspection_id),
    -- Not measured is stored as not measured: no value without the flag, no flag without the value.
    CHECK (color_fastness_measured = (color_fastness_grade IS NOT NULL)),
    CHECK (warp_shrinkage_measured = (warp_shrinkage_pct IS NOT NULL)),
    CHECK (weft_shrinkage_measured = (weft_shrinkage_pct IS NOT NULL)),
    CHECK (measurement_tolerance_measured = (measurement_tolerance_pass IS NOT NULL))
);

-- The dye lot rule reads the valid inspections of one order, style and colour over every subject.
CREATE INDEX inspection_apparel_check_colour ON brant_qlt.inspection_apparel_check (tenant_id, company_id, item_id, color_code);

-- A check is written with its inspection — recorded, not yet disposed or superseded — and never
-- changes; the checks of one inspection bind one style cell.
CREATE FUNCTION brant_qlt.guard_inspection_apparel_check() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'brant_qlt.inspection_apparel_check: apparel checks never change and are never deleted'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM brant_qlt.inspection i WHERE i.tenant_id = NEW.tenant_id AND i.company_id = NEW.company_id
            AND i.inspection_id = NEW.inspection_id AND i.status = 'recorded' AND i.row_version = 1) THEN
        RAISE EXCEPTION 'brant_qlt.inspection_apparel_check: inspection % is not being recorded', NEW.inspection_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF EXISTS (SELECT 1 FROM brant_qlt.inspection_apparel_check c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
            AND c.inspection_id = NEW.inspection_id AND (c.item_id, c.item_revision, c.color_code, c.size_code, c.dye_lot_policy,
                c.spec_warp_shrinkage_pct, c.spec_weft_shrinkage_pct) IS DISTINCT FROM (NEW.item_id, NEW.item_revision, NEW.color_code,
                NEW.size_code, NEW.dye_lot_policy, NEW.spec_warp_shrinkage_pct, NEW.spec_weft_shrinkage_pct)) THEN
        RAISE EXCEPTION 'brant_qlt.inspection_apparel_check: the checks of inspection % bind one style cell', NEW.inspection_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER inspection_apparel_check_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_qlt.inspection_apparel_check
    FOR EACH ROW EXECUTE FUNCTION brant_qlt.guard_inspection_apparel_check();

ALTER TABLE brant_qlt.inspection_apparel_check ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_qlt.inspection_apparel_check FORCE ROW LEVEL SECURITY;
CREATE POLICY inspection_apparel_check_scope ON brant_qlt.inspection_apparel_check
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
