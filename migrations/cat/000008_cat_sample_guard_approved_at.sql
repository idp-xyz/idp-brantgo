-- CAT: SampleGuard v1 says when the current approval was given (WBS S7-03 unit C; apparel plugin
-- design 4.3).
--
-- A cost BOM substitution that affects the sample (sample_impact) requires a new sample approval of
-- the specification once it is approved. Whether an approval is new is a question of time: it must
-- have been given after the substitution was decided. CST knows that instant (CostBOMGuard v1,
-- cst/000007) and CAT the approval's; the guard now answers approved_at, the instant sample.approve
-- recorded on the current approved revision, and the caller's validator compares the two
-- (quote.validate.v1, APP-VAL-03). Before, an approval given before the substitution satisfied the
-- guard again and nothing asked for a new sample.
--
-- The answer grows by one column after code, so a caller that names the earlier columns is
-- unchanged: same arguments, same locks (the approval, its current revision, then the SKU, all FOR
-- SHARE), same codes. approved_at is NULL when no approved revision is current. The return type
-- grows, so the function is dropped and created again, as trd/000016 did for OrderGuard v1; the
-- grant is in deploy/postgres/10_app_grants.sql.
DROP FUNCTION brant_cat.guard_sample_approved_v1(text, bigint, text);

CREATE FUNCTION brant_cat.guard_sample_approved_v1(p_sku_id text, p_spec_revision bigint, p_stage text)
    RETURNS TABLE (known boolean, approved boolean, sample_approval_id text, approved_spec_revision bigint, code text,
                   approved_at timestamptz)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
    v_id      text;
    v_status  text;
    v_current bigint;
    v_spec    bigint;
    v_revstat text;
    v_at      timestamptz;
    v_sku     text;
BEGIN
    IF p_sku_id IS NULL OR p_spec_revision IS NULL OR p_stage IS NULL THEN
        RAISE EXCEPTION 'brant_cat.guard_sample_approved_v1: sku_id, spec_revision and stage are required'
            USING ERRCODE = 'null_value_not_allowed';
    END IF;
    IF p_stage NOT IN ('proto', 'fit', 'pp_sample', 'shipment') THEN
        RAISE EXCEPTION 'brant_cat.guard_sample_approved_v1: unknown sample stage'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    SELECT a.sample_approval_id, a.status, a.current_revision INTO v_id, v_status, v_current
    FROM brant_cat.sample_approval a
    WHERE a.tenant_id = v_tenant AND a.company_id = v_company AND a.sku_id = p_sku_id AND a.sample_stage = p_stage
    FOR SHARE;
    IF FOUND AND v_current > 0 THEN
        SELECT r.spec_revision, r.status, r.approved_at INTO v_spec, v_revstat, v_at
        FROM brant_cat.sample_approval_revision r
        WHERE r.tenant_id = v_tenant AND r.company_id = v_company AND r.sample_approval_id = v_id AND r.revision = v_current
        FOR SHARE;
    END IF;
    SELECT k.status INTO v_sku
    FROM brant_cat.sku k
    WHERE k.tenant_id = v_tenant AND k.company_id = v_company AND k.sku_id = p_sku_id
    FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, false, NULL::text, NULL::bigint, 'REFERENCE_INVALID'::text, NULL::timestamptz;
        RETURN;
    END IF;
    IF v_sku = 'inactive' THEN
        RETURN QUERY SELECT true, false, v_id, v_spec, 'REFERENCE_INVALID'::text, NULL::timestamptz;
        RETURN;
    END IF;
    IF v_id IS NULL OR v_status IS DISTINCT FROM 'approved' OR v_revstat IS DISTINCT FROM 'approved' THEN
        RETURN QUERY SELECT true, false, v_id, v_spec, 'SAMPLE_APPROVAL_REQUIRED'::text, NULL::timestamptz;
        RETURN;
    END IF;
    IF v_spec IS DISTINCT FROM p_spec_revision THEN
        RETURN QUERY SELECT true, false, v_id, v_spec, 'SAMPLE_SPEC_MISMATCH'::text, v_at;
        RETURN;
    END IF;
    RETURN QUERY SELECT true, true, v_id, v_spec, NULL::text, v_at;
END
$$;

REVOKE ALL ON FUNCTION brant_cat.guard_sample_approved_v1(text, bigint, text) FROM PUBLIC;
