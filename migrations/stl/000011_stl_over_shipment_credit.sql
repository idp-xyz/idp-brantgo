-- STL (S7-03, ADR-BR-EXT-007): credit for what an apparel order ships over. STL checks a customer's
-- limit when credit is reserved (credit.reserve, STL-INV-004), never when goods leave. So a
-- reservation of an order whose contract allows an over shipment also holds the most that over
-- shipment can add to the customer's debt (TRD's OverShipmentAllowanceMinor of the order revision):
-- amount_minor is the credit portion plus that allowance, checked against the limit or released by a
-- credit decision like the rest of it, and over_shipment_allowance_minor says how much of it is the
-- allowance. FUL asks OverShipmentCreditGuard v1 below before it confirms a shipment that takes a
-- line beyond its ordered quantity. A reservation made before this file, or for an order without a
-- tolerance or without a credit portion, holds 0: nothing ships over on it.
--
-- The reservation's guard trigger compares every column that does not move, so the allowance never
-- changes once the reservation is inserted.

ALTER TABLE brant_stl.credit_reservation
    ADD COLUMN over_shipment_allowance_minor numeric(32,0) NOT NULL DEFAULT 0
        CHECK (over_shipment_allowance_minor >= 0 AND over_shipment_allowance_minor <= amount_minor);

-- OverShipmentCreditGuard v1 (Context Map R45, STL→FUL with guardLock): the order revision's live
-- reservation, locked FOR SHARE in the caller's transaction; always one row in the caller's scope.
-- p_excess_minor is in the order currency, the reservation's own (one order revision, one currency).
-- See internal/contexts/stl/api/guard.go.
CREATE FUNCTION brant_stl.guard_over_shipment_credit_v1(p_order_id text, p_order_revision bigint, p_excess_minor numeric, p_at timestamptz)
    RETURNS TABLE (status text, reservation_id text, reservation_status text, currency text, reserved_minor numeric,
                   allowance_minor numeric, basis text, expires_at timestamptz, code text)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
    v_r       record;
    v_status  text;
BEGIN
    IF p_order_id IS NULL OR p_order_revision IS NULL OR p_excess_minor IS NULL OR p_at IS NULL THEN
        RAISE EXCEPTION 'brant_stl.guard_over_shipment_credit_v1: order_id, order_revision, excess_minor and at are required'
            USING ERRCODE = 'null_value_not_allowed';
    END IF;
    IF p_excess_minor < 0 OR p_excess_minor <> pg_catalog.trunc(p_excess_minor) THEN
        RAISE EXCEPTION 'brant_stl.guard_over_shipment_credit_v1: the excess is a whole number of minor units, not negative'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    SELECT r.reservation_id, r.status, r.currency, r.amount_minor, r.over_shipment_allowance_minor, r.basis, r.expires_at INTO v_r
    FROM brant_stl.credit_reservation r
    WHERE r.tenant_id = v_tenant AND r.company_id = v_company AND r.order_id = p_order_id AND r.order_revision = p_order_revision
        AND r.status IN ('reserved', 'consumed')
    FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT 'missing'::text, NULL::text, NULL::text, NULL::text, NULL::numeric, NULL::numeric, NULL::text,
            NULL::timestamptz, 'CREDIT_RESERVATION_REQUIRED'::text;
        RETURN;
    END IF;
    v_status := CASE
        WHEN v_r.status = 'reserved' AND v_r.expires_at <= p_at THEN 'expired'
        WHEN v_r.over_shipment_allowance_minor < p_excess_minor THEN 'insufficient'
        ELSE 'covered' END;
    RETURN QUERY SELECT v_status, v_r.reservation_id, v_r.status, v_r.currency, v_r.amount_minor, v_r.over_shipment_allowance_minor,
        v_r.basis, v_r.expires_at, CASE WHEN v_status = 'covered' THEN NULL ELSE 'CREDIT_RESERVATION_REQUIRED' END::text;
END
$$;

REVOKE ALL ON FUNCTION brant_stl.guard_over_shipment_credit_v1(text, bigint, numeric, timestamptz) FROM PUBLIC;
