-- CST: what the apparel cost estimate needs of the cost BOM tables (WBS S7-03; design 4.2, 4.3).
--
-- 1. A frozen snapshot keeps the components of an industry estimate beside its purchases and
--    charges: cost_snapshot_component admits the kinds material, labour, surcharge and one_off_fee.
-- 2. A substitution request says whether the substitute material's parameters were measured, and on
--    which evidence. Before, an approved substitution copied measured = true from the material it
--    replaced; now the new revision's line is measured only when the request says so on evidence.
--    Requests stored before this file state nothing: they are not measured.
-- 3. CostBOMGuard v1 keeps its signature and its codes and changes two things:
--    * its checks run in the order: revision verified, hash current, a grade for the size asked, no
--      blocking substitution, every line measured. The unmeasured verdict (status 'verified', code
--      BOM_UNVERIFIED) is last, so a caller whose company policy lets a reviewer accept estimates
--      (design 10.2 APP-D03) knows every other check passed;
--    * a requested substitution blocks only when it is a blocking one: it replaces the material of
--      a line the asked revision holds, and it changes what a quote on that revision states: the
--      sample must be confirmed again (sample_impact) or the cost moves (cost_delta_minor is not
--      zero). A request with neither leaves the verified revision adoptable until it is decided;
--      its approval supersedes the revision, which the guard then refuses. Before, every requested
--      row of the BOM blocked every caller.

ALTER TABLE brant_cst.cost_snapshot_component DROP CONSTRAINT cost_snapshot_component_kind_check;
ALTER TABLE brant_cst.cost_snapshot_component ADD CONSTRAINT cost_snapshot_component_kind_check
    CHECK (kind IN ('purchase', 'charge', 'material', 'labour', 'surcharge', 'one_off_fee'));

ALTER TABLE brant_cst.cost_bom_substitution
    ADD COLUMN substitute_measured    boolean NOT NULL DEFAULT false,
    ADD COLUMN substitute_evidence_id text CHECK (substitute_evidence_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    ADD CONSTRAINT cost_bom_substitution_measured_on_evidence CHECK (NOT substitute_measured OR substitute_evidence_id IS NOT NULL);

-- A decision does not rewrite what the request said of the substitute's measurement either.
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

-- CostBOMGuard v1, same signature and row. Lock order inside: the BOM root, the revision, its lines
-- in line order, the size grades asked in line order, the BOM's substitutions in ID order, all FOR
-- SHARE, as before.
CREATE OR REPLACE FUNCTION brant_cst.guard_cost_bom_current_v1(
    p_bom_id text, p_revision bigint, p_content_sha256 text, p_size_code text, p_substitution_id text)
    RETURNS TABLE (known boolean, status text, code text, content_sha256 text, revision bigint, document_profile text)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog
AS $$
DECLARE
    t constant text := pg_catalog.current_setting('app.tenant_id', true);
    c constant text := pg_catalog.current_setting('app.company_id', true);
    root_profile text;
    rev_status text;
    rev_hash text;
    rev_no bigint;
    unverified constant text := 'BOM_UNVERIFIED';
BEGIN
    IF p_bom_id IS NULL OR p_revision IS NULL THEN
        RAISE EXCEPTION 'brant_cst.guard_cost_bom_current_v1: bom and revision are required'
            USING ERRCODE = 'null_value_not_allowed';
    END IF;
    SELECT x.document_profile INTO root_profile FROM brant_cst.cost_bom x
        WHERE x.tenant_id = t AND x.company_id = c AND x.bom_id = p_bom_id
        FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text, NULL::text, NULL::text, NULL::bigint, NULL::text;
        RETURN;
    END IF;
    SELECT r.status, r.content_sha256, r.revision INTO rev_status, rev_hash, rev_no
        FROM brant_cst.cost_bom_revision r
        WHERE r.tenant_id = t AND r.company_id = c AND r.bom_id = p_bom_id AND r.revision = p_revision
        FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text, NULL::text, NULL::text, NULL::bigint, NULL::text;
        RETURN;
    END IF;
    PERFORM 1 FROM brant_cst.cost_bom_line l
        WHERE l.tenant_id = t AND l.company_id = c AND l.bom_id = p_bom_id AND l.revision = p_revision
        ORDER BY l.line_id
        FOR SHARE;
    IF rev_status IS DISTINCT FROM 'verified' THEN
        RETURN QUERY SELECT true, rev_status, unverified, rev_hash, rev_no, root_profile;
        RETURN;
    END IF;
    IF p_content_sha256 IS NOT NULL AND rev_hash IS DISTINCT FROM p_content_sha256 THEN
        RETURN QUERY SELECT true, 'not_current'::text, NULL::text, rev_hash, rev_no, root_profile;
        RETURN;
    END IF;
    IF p_size_code IS NOT NULL AND p_size_code <> '' THEN
        PERFORM 1 FROM brant_cst.cost_bom_size_grade g
            WHERE g.tenant_id = t AND g.company_id = c AND g.bom_id = p_bom_id AND g.revision = p_revision
              AND g.size_code = p_size_code
            ORDER BY g.line_id
            FOR SHARE;
        IF EXISTS (SELECT 1 FROM brant_cst.cost_bom_line l
                WHERE l.tenant_id = t AND l.company_id = c AND l.bom_id = p_bom_id AND l.revision = p_revision
                  AND l.grading_mode = 'size_graded'
                  AND NOT EXISTS (SELECT 1 FROM brant_cst.cost_bom_size_grade g
                      WHERE g.tenant_id = l.tenant_id AND g.company_id = l.company_id AND g.bom_id = l.bom_id
                        AND g.revision = l.revision AND g.line_id = l.line_id AND g.size_code = p_size_code)) THEN
            RETURN QUERY SELECT true, rev_status, 'BOM_SIZE_GRADE_MISSING'::text, rev_hash, rev_no, root_profile;
            RETURN;
        END IF;
    END IF;
    PERFORM 1 FROM brant_cst.cost_bom_substitution s
        WHERE s.tenant_id = t AND s.company_id = c AND s.bom_id = p_bom_id
        ORDER BY s.substitution_id
        FOR SHARE;
    IF EXISTS (SELECT 1 FROM brant_cst.cost_bom_substitution s
            WHERE s.tenant_id = t AND s.company_id = c AND s.bom_id = p_bom_id AND s.status = 'requested'
              AND (s.sample_impact OR s.cost_delta_minor <> 0)
              AND EXISTS (SELECT 1 FROM brant_cst.cost_bom_line l
                  WHERE l.tenant_id = s.tenant_id AND l.company_id = s.company_id AND l.bom_id = s.bom_id
                    AND l.revision = p_revision AND l.line_id = s.original_line_id
                    AND l.material_code = s.original_material_code))
        OR (p_substitution_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM brant_cst.cost_bom_substitution s
            WHERE s.tenant_id = t AND s.company_id = c AND s.substitution_id = p_substitution_id
              AND s.bom_id = p_bom_id AND s.status = 'approved' AND s.decided_revision = p_revision)) THEN
        RETURN QUERY SELECT true, rev_status, 'BOM_SUBSTITUTION_UNAPPROVED'::text, rev_hash, rev_no, root_profile;
        RETURN;
    END IF;
    IF EXISTS (SELECT 1 FROM brant_cst.cost_bom_line l
            WHERE l.tenant_id = t AND l.company_id = c AND l.bom_id = p_bom_id AND l.revision = p_revision
              AND l.measured = false) THEN
        RETURN QUERY SELECT true, rev_status, unverified, rev_hash, rev_no, root_profile;
        RETURN;
    END IF;
    RETURN QUERY SELECT true, 'verified'::text, NULL::text, rev_hash, rev_no, root_profile;
END
$$;
