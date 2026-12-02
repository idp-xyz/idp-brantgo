-- CST: CostBOMGuard v1 says from when a sample approval must date (WBS S7-03 unit C; apparel plugin
-- design 4.3: "若 sample_impact = true，批准后自动要求目标 spec_revision 具备新的 SampleApproval").
--
-- An approved substitution appends a verified revision of the cost BOM. When the substitution was
-- requested with sample_impact, a garment costed from that revision, or from a later one, is made
-- of a material the approved sample was not made of: the sample must be approved again. Until now
-- nothing asked for it — CAT's SampleGuard v1 accepted the approval given before the substitution.
--
-- The guard now answers sample_required_from: the instant of the latest approved substitution with
-- sample_impact that produced the asked revision or an earlier revision of the same cost BOM, NULL
-- when there is none. It is a fact of decided substitution rows, which never change, so it needs no
-- column of its own and a revision keeps the same answer for as long as it exists. CAT's SampleGuard
-- v1 answers when the approval was given (cat/000008), and the caller's validator compares the two:
-- a sample approval satisfies a quote on such a revision only when it was given after that instant
-- (quote.validate.v1, APP-VAL-03).
--
-- Same arguments, same locks in the same order (the BOM root, the revision, its lines in line
-- order, the size grades asked in line order, the BOM's substitutions in ID order, all FOR SHARE),
-- same statuses and codes as cst/000006; the answer grows by one column after document_profile, so
-- a caller that names the earlier columns is unchanged. The return type grows, so the function is
-- dropped and created again, as trd/000016 did for OrderGuard v1; the grant is in
-- deploy/postgres/10_app_grants.sql.
DROP FUNCTION brant_cst.guard_cost_bom_current_v1(text, bigint, text, text, text);

CREATE FUNCTION brant_cst.guard_cost_bom_current_v1(
    p_bom_id text, p_revision bigint, p_content_sha256 text, p_size_code text, p_substitution_id text)
    RETURNS TABLE (known boolean, status text, code text, content_sha256 text, revision bigint, document_profile text,
                   sample_required_from timestamptz)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog
AS $$
DECLARE
    t constant text := pg_catalog.current_setting('app.tenant_id', true);
    c constant text := pg_catalog.current_setting('app.company_id', true);
    root_profile text;
    rev_status text;
    rev_hash text;
    rev_no bigint;
    sample_from timestamptz;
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
        RETURN QUERY SELECT false, NULL::text, NULL::text, NULL::text, NULL::bigint, NULL::text, NULL::timestamptz;
        RETURN;
    END IF;
    SELECT r.status, r.content_sha256, r.revision INTO rev_status, rev_hash, rev_no
        FROM brant_cst.cost_bom_revision r
        WHERE r.tenant_id = t AND r.company_id = c AND r.bom_id = p_bom_id AND r.revision = p_revision
        FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text, NULL::text, NULL::text, NULL::bigint, NULL::text, NULL::timestamptz;
        RETURN;
    END IF;
    PERFORM 1 FROM brant_cst.cost_bom_line l
        WHERE l.tenant_id = t AND l.company_id = c AND l.bom_id = p_bom_id AND l.revision = p_revision
        ORDER BY l.line_id
        FOR SHARE;
    -- The substitutions that made this revision what it is are decided rows, which never change, and
    -- a decision takes the root FOR UPDATE, which the share lock above excludes: no lock is needed.
    SELECT max(s.decided_at) INTO sample_from FROM brant_cst.cost_bom_substitution s
        WHERE s.tenant_id = t AND s.company_id = c AND s.bom_id = p_bom_id AND s.status = 'approved'
          AND s.sample_impact AND s.decided_revision <= p_revision;
    IF rev_status IS DISTINCT FROM 'verified' THEN
        RETURN QUERY SELECT true, rev_status, unverified, rev_hash, rev_no, root_profile, sample_from;
        RETURN;
    END IF;
    IF p_content_sha256 IS NOT NULL AND rev_hash IS DISTINCT FROM p_content_sha256 THEN
        RETURN QUERY SELECT true, 'not_current'::text, NULL::text, rev_hash, rev_no, root_profile, sample_from;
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
            RETURN QUERY SELECT true, rev_status, 'BOM_SIZE_GRADE_MISSING'::text, rev_hash, rev_no, root_profile, sample_from;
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
        RETURN QUERY SELECT true, rev_status, 'BOM_SUBSTITUTION_UNAPPROVED'::text, rev_hash, rev_no, root_profile, sample_from;
        RETURN;
    END IF;
    IF EXISTS (SELECT 1 FROM brant_cst.cost_bom_line l
            WHERE l.tenant_id = t AND l.company_id = c AND l.bom_id = p_bom_id AND l.revision = p_revision
              AND l.measured = false) THEN
        RETURN QUERY SELECT true, rev_status, unverified, rev_hash, rev_no, root_profile, sample_from;
        RETURN;
    END IF;
    RETURN QUERY SELECT true, 'verified'::text, NULL::text, rev_hash, rev_no, root_profile, sample_from;
END
$$;

REVOKE ALL ON FUNCTION brant_cst.guard_cost_bom_current_v1(text, bigint, text, text, text) FROM PUBLIC;
