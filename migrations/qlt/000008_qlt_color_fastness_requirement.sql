-- QLT: an inspection binds the lowest colour fastness grade its style accepts (apparel plugin design
-- 5.4, NB-09).
--
-- The style may state one (brant_cat.item_revision.color_fastness_grade_min, cat/000013). The
-- inspection binds it with the style cell when it is recorded, as it binds the shrinkage
-- specification, and a quality release is judged on it, never on what the style says later. NULL is
-- a style that asked for none when the inspection was recorded: every row stored before this
-- migration, and a grade such a row states decides nothing.

ALTER TABLE brant_qlt.inspection_apparel_check
    ADD COLUMN spec_color_fastness_grade_min text
        CHECK (spec_color_fastness_grade_min IN ('1', '1-2', '2', '2-3', '3', '3-4', '4', '4-5', '5'));

-- As in 000004; the grade is part of the one style cell the checks of an inspection bind.
CREATE OR REPLACE FUNCTION brant_qlt.guard_inspection_apparel_check() RETURNS trigger LANGUAGE plpgsql AS $$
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
                c.spec_warp_shrinkage_pct, c.spec_weft_shrinkage_pct, c.spec_color_fastness_grade_min)
                IS DISTINCT FROM (NEW.item_id, NEW.item_revision, NEW.color_code, NEW.size_code, NEW.dye_lot_policy,
                NEW.spec_warp_shrinkage_pct, NEW.spec_weft_shrinkage_pct, NEW.spec_color_fastness_grade_min)) THEN
        RAISE EXCEPTION 'brant_qlt.inspection_apparel_check: the checks of inspection % bind one style cell', NEW.inspection_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
