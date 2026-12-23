-- CST: a substitution request names the supply condition that prices the substitute (apparel plugin
-- design 4.3, NB-05).
--
-- Before, an approved substitution changed the material code of the line alone: the line kept the
-- supply condition of the material it replaced, which has no price for the substitute, and the
-- estimate refused the new revision. The request may now name a verified supplier offer or purchase
-- terms revision; the revision the approval writes binds the substitute and that condition. Requests
-- stored before this file name none and are decided as before.

ALTER TABLE brant_cst.cost_bom_substitution
    ADD COLUMN substitute_supply_kind     text CHECK (substitute_supply_kind IN ('supplier_offer', 'purchase_terms')),
    ADD COLUMN substitute_supply_id       text CHECK (substitute_supply_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    ADD COLUMN substitute_supply_revision bigint CHECK (substitute_supply_revision > 0),
    ADD CONSTRAINT cost_bom_substitution_supply CHECK (
        num_nulls(substitute_supply_kind, substitute_supply_id, substitute_supply_revision) IN (0, 3));

-- As in 000006, and a decision does not rewrite the supply condition the request names either.
CREATE OR REPLACE FUNCTION brant_cst.guard_cost_bom_substitution() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_cst.cost_bom_substitution: a substitution is never deleted'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'requested' THEN
            RAISE EXCEPTION 'brant_cst.cost_bom_substitution: a substitution starts requested'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.status <> 'requested' THEN
        RAISE EXCEPTION 'brant_cst.cost_bom_substitution: a decided substitution does not change'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.status NOT IN ('approved', 'rejected')
            OR NEW.tenant_id IS DISTINCT FROM OLD.tenant_id OR NEW.company_id IS DISTINCT FROM OLD.company_id
            OR NEW.substitution_id IS DISTINCT FROM OLD.substitution_id OR NEW.bom_id IS DISTINCT FROM OLD.bom_id
            OR NEW.original_line_id IS DISTINCT FROM OLD.original_line_id
            OR NEW.original_material_code IS DISTINCT FROM OLD.original_material_code
            OR NEW.substitute_material_code IS DISTINCT FROM OLD.substitute_material_code
            OR NEW.applicable_quantity IS DISTINCT FROM OLD.applicable_quantity
            OR NEW.target_spec_revision IS DISTINCT FROM OLD.target_spec_revision
            OR NEW.cost_delta_minor IS DISTINCT FROM OLD.cost_delta_minor
            OR NEW.currency IS DISTINCT FROM OLD.currency OR NEW.minor_units IS DISTINCT FROM OLD.minor_units
            OR NEW.lead_days_delta IS DISTINCT FROM OLD.lead_days_delta
            OR NEW.sample_impact IS DISTINCT FROM OLD.sample_impact
            OR NEW.substitute_measured IS DISTINCT FROM OLD.substitute_measured
            OR NEW.substitute_evidence_id IS DISTINCT FROM OLD.substitute_evidence_id
            OR NEW.substitute_supply_kind IS DISTINCT FROM OLD.substitute_supply_kind
            OR NEW.substitute_supply_id IS DISTINCT FROM OLD.substitute_supply_id
            OR NEW.substitute_supply_revision IS DISTINCT FROM OLD.substitute_supply_revision
            OR NEW.reason IS DISTINCT FROM OLD.reason
            OR NEW.requested_by_id IS DISTINCT FROM OLD.requested_by_id
            OR NEW.requested_at IS DISTINCT FROM OLD.requested_at THEN
        RAISE EXCEPTION 'brant_cst.cost_bom_substitution: a decision does not rewrite the request'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.decided_by_id IS NULL OR NEW.decided_by_id = OLD.requested_by_id THEN
        RAISE EXCEPTION 'brant_cst.cost_bom_substitution: the requester does not decide'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
