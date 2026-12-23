-- STL: CreditInsuranceGuard v2 (Context Map R45 STL→FUL beside v1, guardLock; STL-INV-025; S8, 2026-12-22).
--
-- An insurer approves a buyer for ways of payment (insured_buyer_limit_version.payment_modes). v1 judges the period, the
-- longest term and the amount, so goods could leave on documents against acceptance under a limit approved for open
-- account alone. v2 takes v1's parameters and answers what v1 answers, but where v1 lets goods leave on credit under the
-- limit it also asks how the customer pays the order's stages on credit that are not paid in full: by remittance (a stage
-- without an instrument: open_account) or against acceptance. A way the insurer did not approve is mode_not_approved, and
-- nothing is written. Every such stage of the order counts, whichever this shipment fills, as for the term. A stage paid
-- by letter of credit or against payment is not compared: its documents hold it (guard_payment_condition_v2). Where the
-- order's reservation did not take it for secured, its amount and its term count here all the same, as in v1.
--
-- v1 is unchanged, takes the locks and writes insured_shipment. brant_app gets EXECUTE in deploy/postgres/10_app_grants.sql.

CREATE FUNCTION brant_stl.guard_credit_insurance_v2(p_order_id text, p_order_revision bigint, p_shipment_id text, p_before_minor numeric,
        p_amount_minor numeric, p_confirm boolean, p_at timestamptz)
    RETURNS TABLE (status text, insured_limit_id text, limit_version bigint, policy_id text, policy_version bigint, state text, stage_id text,
                   stage_days integer, max_term_days integer, currency text, minor_units smallint, on_credit_minor numeric, limit_currency text,
                   limit_minor_units smallint, approved_minor numeric, open_minor numeric, share_minor numeric, code text, stage_mode text,
                   credit_modes text[], approved_modes text[])
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant   text := pg_catalog.current_setting('app.tenant_id', true);
    v_company  text := pg_catalog.current_setting('app.company_id', true);
    v_g        record;
    v_secured  boolean;
    v_modes    text[];
    v_approved text[];
    v_stage    text;
    v_mode     text;
BEGIN
    IF p_confirm IS NULL THEN
        RAISE EXCEPTION 'brant_stl.guard_credit_insurance_v2: confirm is required' USING ERRCODE = 'null_value_not_allowed';
    END IF;
    SELECT g.* INTO v_g
    FROM brant_stl.guard_credit_insurance_v1(p_order_id, p_order_revision, p_shipment_id, p_before_minor, p_amount_minor, false, p_at) g;
    IF v_g.status = 'within_limit' THEN
        -- The reservation and the terms v1 judged by.
        SELECT r.secured_minor > 0 INTO v_secured FROM brant_stl.credit_reservation r
        WHERE r.tenant_id = v_tenant AND r.company_id = v_company AND r.order_id = p_order_id AND r.order_revision <= p_order_revision
            AND r.status IN ('reserved', 'consumed')
        ORDER BY r.order_revision DESC LIMIT 1;
        SELECT e.payment_modes INTO v_approved FROM brant_stl.insured_buyer_limit_version e
        WHERE e.tenant_id = v_tenant AND e.company_id = v_company AND e.insured_limit_id = v_g.insured_limit_id AND e.version = v_g.limit_version;
        -- Goods beyond the plan fall due with its last stage. What is paid of a stage is counted as credit_stages_paid does:
        -- at every revision of the account, an installment beyond the plan for the last stage of the revision it was
        -- scheduled at.
        SELECT array_agg(DISTINCT s.mode ORDER BY s.mode),
            (array_agg(s.stage_id ORDER BY s.seq) FILTER (WHERE NOT s.mode = ANY (v_approved)))[1],
            (array_agg(s.mode ORDER BY s.seq) FILTER (WHERE NOT s.mode = ANY (v_approved)))[1]
          INTO v_modes, v_stage, v_mode
        FROM (SELECT o.stage_id, o.seq, o.stage_trigger, o.release_control, o.amount_minor, coalesce(nullif(o.instrument, ''), 'open_account') AS mode,
                sum(o.amount_minor) OVER () AS plan_minor, o.seq = max(o.seq) OVER () AS last
            FROM brant_stl.order_account_stage o
            WHERE o.tenant_id = v_tenant AND o.company_id = v_company AND o.order_id = p_order_id AND o.order_revision = p_order_revision) s
        WHERE s.mode IN ('open_account', 'documents_against_acceptance') AND brant_stl.stage_on_credit(s.stage_trigger, s.release_control, v_secured)
            AND s.amount_minor + CASE WHEN s.last THEN greatest(p_before_minor + p_amount_minor - s.plan_minor, 0) ELSE 0 END > (
                SELECT coalesce(sum(a.amount_minor), 0) FROM brant_stl.application a
                WHERE a.tenant_id = v_tenant AND a.company_id = v_company AND a.order_id = p_order_id AND a.status = 'applied'
                    AND s.stage_id = coalesce(a.stage_id, (SELECT l.stage_id FROM brant_stl.order_account_stage l
                        WHERE l.tenant_id = v_tenant AND l.company_id = v_company AND l.order_id = p_order_id AND l.order_revision = a.order_revision
                        ORDER BY l.seq DESC LIMIT 1)));
        IF v_mode IS NOT NULL THEN
            v_g.status := 'mode_not_approved';
            v_g.code := 'COMMERCIAL_RELEASE_BLOCKED';
            v_g.stage_id := v_stage;
        ELSIF p_confirm THEN
            SELECT g.* INTO v_g
            FROM brant_stl.guard_credit_insurance_v1(p_order_id, p_order_revision, p_shipment_id, p_before_minor, p_amount_minor, true, p_at) g;
        END IF;
    END IF;
    RETURN QUERY SELECT v_g.status, v_g.insured_limit_id, v_g.limit_version, v_g.policy_id, v_g.policy_version, v_g.state, v_g.stage_id, v_g.stage_days,
        v_g.max_term_days, v_g.currency, v_g.minor_units, v_g.on_credit_minor, v_g.limit_currency, v_g.limit_minor_units, v_g.approved_minor,
        v_g.open_minor, v_g.share_minor, v_g.code, v_mode, v_modes, v_approved;
END
$$;

REVOKE ALL ON FUNCTION brant_stl.guard_credit_insurance_v2(text, bigint, text, numeric, numeric, boolean, timestamptz) FROM PUBLIC;
