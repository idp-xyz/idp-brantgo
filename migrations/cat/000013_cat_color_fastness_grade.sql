-- CAT: a style may state the lowest colour fastness grade it accepts (item.save_draft
-- color_fastness_grade_min; apparel plugin design 5.4, NB-09).
--
-- The grade is a grey scale grade, 1 the worst and 5 the best. It is part of the revision's technical
-- content, like the shrinkage specification: a draft states it, confirming keeps it, and an
-- inspection binds it with the style cell when it is recorded. NULL is a style that asks for no
-- colour fastness: every revision stored before this migration, whose content hash does not change.

ALTER TABLE brant_cat.item_revision
    ADD COLUMN color_fastness_grade_min text
        CHECK (color_fastness_grade_min IN ('1', '1-2', '2', '2-3', '3', '3-4', '4', '4-5', '5'));

-- As in 000005; confirming keeps the grade too.
CREATE OR REPLACE FUNCTION brant_cat.guard_item_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_cat.item_revision: revisions are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF (NEW.tenant_id, NEW.company_id, NEW.item_id, NEW.revision) IS DISTINCT FROM (OLD.tenant_id, OLD.company_id, OLD.item_id, OLD.revision) THEN
        RAISE EXCEPTION 'brant_cat.item_revision: identity is fixed' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.status = 'draft' AND NEW.status = 'draft' AND NEW.confirmed_by_kind IS NULL AND NEW.evidence_ids IS NULL AND NEW.superseded_at IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status = 'draft' AND NEW.status = 'confirmed' AND NEW.superseded_at IS NULL
        AND (NEW.content_hash, NEW.fabric_composition, NEW.fabric_spec, NEW.fabric_width_cm, NEW.fabric_width_measured, NEW.fabric_width_source,
             NEW.fabric_gsm, NEW.fabric_gsm_measured, NEW.fabric_gsm_source, NEW.warp_shrinkage_pct, NEW.warp_shrinkage_measured, NEW.warp_shrinkage_source,
             NEW.weft_shrinkage_pct, NEW.weft_shrinkage_measured, NEW.weft_shrinkage_source, NEW.dye_lot_policy, NEW.color_fastness_grade_min,
             NEW.size_chart_evidence_id, NEW.saved_by_kind, NEW.saved_by_id, NEW.saved_epoch, NEW.saved_at)
            IS NOT DISTINCT FROM
           (OLD.content_hash, OLD.fabric_composition, OLD.fabric_spec, OLD.fabric_width_cm, OLD.fabric_width_measured, OLD.fabric_width_source,
            OLD.fabric_gsm, OLD.fabric_gsm_measured, OLD.fabric_gsm_source, OLD.warp_shrinkage_pct, OLD.warp_shrinkage_measured, OLD.warp_shrinkage_source,
            OLD.weft_shrinkage_pct, OLD.weft_shrinkage_measured, OLD.weft_shrinkage_source, OLD.dye_lot_policy, OLD.color_fastness_grade_min,
            OLD.size_chart_evidence_id, OLD.saved_by_kind, OLD.saved_by_id, OLD.saved_epoch, OLD.saved_at) THEN
        RETURN NEW;
    END IF;
    IF OLD.status = 'confirmed' AND NEW.status = 'superseded' AND NEW.superseded_at IS NOT NULL
        AND (NEW.content_hash, NEW.confirmed_by_kind, NEW.confirmed_by_id, NEW.confirm_epoch, NEW.confirmed_at, NEW.evidence_ids)
            IS NOT DISTINCT FROM
           (OLD.content_hash, OLD.confirmed_by_kind, OLD.confirmed_by_id, OLD.confirm_epoch, OLD.confirmed_at, OLD.evidence_ids) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_cat.item_revision: % to % is not a revision transition', OLD.status, NEW.status
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
