-- TRD (S7-03, ADR-BR-EXT-007, design 5.3): the delivery tolerance of a sales order. An apparel
-- contract may allow a short or an over shipment: ratios of the whole order's quantity and of each
-- line's, at most 20 %. The quote revision seals them in its commercial document (they are part of
-- the business hash and of the order's snapshot); the order keeps them in four columns, set when
-- the order is prepared and never changed, so that OrderGuard v1 can answer them to FUL in FUL's
-- own transaction. A generic order holds zeros: it ships exactly what it orders.
--
-- This file shares no column and no function with any other trd/000015: it adds its own columns to
-- sales_order and replaces only brant_trd.guard_order_active_v1.

ALTER TABLE brant_trd.sales_order
    ADD COLUMN tolerance_short_pct      numeric(9,8) NOT NULL DEFAULT 0 CHECK (tolerance_short_pct BETWEEN 0 AND 0.2),
    ADD COLUMN tolerance_over_pct       numeric(9,8) NOT NULL DEFAULT 0 CHECK (tolerance_over_pct BETWEEN 0 AND 0.2),
    ADD COLUMN tolerance_line_short_pct numeric(9,8) NOT NULL DEFAULT 0 CHECK (tolerance_line_short_pct BETWEEN 0 AND 0.2),
    ADD COLUMN tolerance_line_over_pct  numeric(9,8) NOT NULL DEFAULT 0 CHECK (tolerance_line_over_pct BETWEEN 0 AND 0.2),
    ADD CONSTRAINT sales_order_tolerance_profile CHECK (document_profile = 'apparel'
        OR (tolerance_short_pct = 0 AND tolerance_over_pct = 0 AND tolerance_line_short_pct = 0 AND tolerance_line_over_pct = 0));

CREATE FUNCTION brant_trd.guard_delivery_tolerance() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.tolerance_short_pct, NEW.tolerance_over_pct, NEW.tolerance_line_short_pct, NEW.tolerance_line_over_pct)
            IS DISTINCT FROM (OLD.tolerance_short_pct, OLD.tolerance_over_pct, OLD.tolerance_line_short_pct, OLD.tolerance_line_over_pct) THEN
        RAISE EXCEPTION 'brant_trd.sales_order: the delivery tolerance does not change after the order is prepared'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER sales_order_delivery_tolerance
    BEFORE UPDATE OF tolerance_short_pct, tolerance_over_pct, tolerance_line_short_pct, tolerance_line_over_pct ON brant_trd.sales_order
    FOR EACH ROW EXECUTE FUNCTION brant_trd.guard_delivery_tolerance();

-- OrderGuard v1 answers the tolerance in four more columns, after document_profile, so a caller
-- that names the earlier columns is unchanged. The return type grows, so the function is dropped
-- and created again, as trd/000013 did; the grant is in deploy/postgres/10_app_grants.sql.
DROP FUNCTION brant_trd.guard_order_active_v1(text, bigint, text);

CREATE FUNCTION brant_trd.guard_order_active_v1(p_order_id text, p_order_revision bigint, p_order_hash text)
    RETURNS TABLE (known boolean, status text, order_revision bigint, order_hash text, quote_id text, revision bigint,
                   business_hash text, review_id text, approval_revoked boolean, code text, document_profile text,
                   tolerance_short_pct text, tolerance_over_pct text, tolerance_line_short_pct text, tolerance_line_over_pct text)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
    v_order   record;
    v_revoked boolean;
BEGIN
    IF p_order_id IS NULL OR p_order_revision IS NULL OR p_order_hash IS NULL THEN
        RAISE EXCEPTION 'brant_trd.guard_order_active_v1: order_id, order_revision and order_hash are required'
            USING ERRCODE = 'null_value_not_allowed';
    END IF;
    SELECT o.status, o.order_revision, o.order_hash, o.quote_id, o.revision, o.business_hash, o.activated_review_id,
           o.document_profile, o.tolerance_short_pct, o.tolerance_over_pct, o.tolerance_line_short_pct, o.tolerance_line_over_pct
        INTO v_order
    FROM brant_trd.sales_order o
    WHERE o.tenant_id = v_tenant AND o.company_id = v_company AND o.order_id = p_order_id
    FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text, NULL::bigint, NULL::text, NULL::text, NULL::bigint, NULL::text, NULL::text, false,
            'REFERENCE_INVALID'::text, NULL::text, NULL::text, NULL::text, NULL::text, NULL::text;
        RETURN;
    END IF;
    v_revoked := EXISTS (SELECT 1 FROM brant_trd.sales_order_review r WHERE r.tenant_id = v_tenant AND r.company_id = v_company
        AND r.order_id = p_order_id AND r.review_id = v_order.activated_review_id AND r.status = 'revoked');
    RETURN QUERY SELECT true, v_order.status, v_order.order_revision, v_order.order_hash, v_order.quote_id, v_order.revision,
        v_order.business_hash, v_order.activated_review_id, v_revoked,
        CASE
            WHEN v_order.order_revision <> p_order_revision OR v_order.order_hash <> p_order_hash THEN 'REFERENCE_STALE'
            WHEN v_order.status <> 'active' THEN 'ORDER_NOT_ACTIVE'
            WHEN v_revoked THEN 'ORDER_APPROVAL_REVOKED'
        END::text,
        v_order.document_profile,
        v_order.tolerance_short_pct::text, v_order.tolerance_over_pct::text, v_order.tolerance_line_short_pct::text,
        v_order.tolerance_line_over_pct::text;
END
$$;

REVOKE ALL ON FUNCTION brant_trd.guard_order_active_v1(text, bigint, text) FROM PUBLIC;

-- OrderProfile v1 (S7-03, design 5.1 and 5.4): the document profile of an order, for a downstream
-- context that must know whether its own record serves an apparel order — PUR states it on
-- InspectionSubject v1 for QLT. Like order_state_v1 (000008) it takes no lock and applies no data
-- scope: the profile is set when the order is prepared and never changes, and whether the goods of
-- an order are judged as apparel must not depend on who asks. SECURITY DEFINER, fixed search_path,
-- qualified names; brant_app alone may execute it (deploy/postgres/10_app_grants.sql).
CREATE FUNCTION brant_trd.order_profile_v1(p_order_id text)
    RETURNS TABLE (known boolean, document_profile text)
    LANGUAGE plpgsql STABLE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
BEGIN
    IF p_order_id IS NULL THEN
        RAISE EXCEPTION 'brant_trd.order_profile_v1: order_id is required' USING ERRCODE = 'null_value_not_allowed';
    END IF;
    RETURN QUERY
    SELECT true, o.document_profile
    FROM brant_trd.sales_order o
    WHERE o.tenant_id = v_tenant AND o.company_id = v_company AND o.order_id = p_order_id;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text;
    END IF;
END
$$;

REVOKE ALL ON FUNCTION brant_trd.order_profile_v1(text) FROM PUBLIC;
