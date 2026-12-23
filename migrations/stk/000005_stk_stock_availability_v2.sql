-- STK: StockAvailability v2 (Context Map R29 STK→FUL beside v1, guardLock; STK-INV-001; S8, 2026-12-22).
--
-- v1 issues a shipment line from the reservation it names when that is active, holds the same balance and covers the
-- quantity; it does not ask for which order the reservation was made, so goods held for one order could leave under
-- another. v2 takes the order and the order line the shipment line ships besides, and answers STOCK_RESERVATION_CONFLICT
-- (status reservation_other_order), writing nothing, when the reservation was made for another order line. A
-- reservation made for no order serves any. In every other case it answers what v1 answers, which does the work: a
-- company without STK and a line issued before are answered as v1 answers them, whatever the reservation. A
-- reservation's order and line never change: they are read without a lock, and v1's locks keep their order. v1 is
-- unchanged. brant_app gets EXECUTE in deploy/postgres/10_app_grants.sql.

CREATE FUNCTION brant_stk.stock_availability_issue_v2(
    p_shipment_id text, p_shipment_line_id text, p_order_id text, p_order_line_id text, p_sku_id text, p_location_id text,
    p_batch_id text, p_custody_kind text, p_reservation_id text, p_quantity text, p_unit_id text, p_unit_revision bigint,
    p_actor_kind text, p_actor_id text, p_epoch bigint, p_at timestamptz)
    RETURNS TABLE (status text, movement_id text, total_cost_minor bigint, currency text, available_qty text, replayed boolean, code text)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
BEGIN
    IF p_order_id IS NULL OR p_order_line_id IS NULL THEN
        RAISE EXCEPTION 'brant_stk.stock_availability_issue_v2: the order and the order line shipped are required'
            USING ERRCODE = 'null_value_not_allowed';
    END IF;
    IF EXISTS (SELECT 1 FROM brant_stk.stock_reservation r
            WHERE r.tenant_id = v_tenant AND r.company_id = v_company AND r.reservation_id = p_reservation_id
                AND r.order_id IS NOT NULL AND (r.order_id, r.order_line_id) IS DISTINCT FROM (p_order_id, p_order_line_id))
        AND EXISTS (SELECT 1 FROM brant_stk.company_setting s
            WHERE s.tenant_id = v_tenant AND s.company_id = v_company AND s.enabled)
        AND NOT EXISTS (SELECT 1 FROM brant_stk.stock_movement m
            WHERE m.tenant_id = v_tenant AND m.company_id = v_company AND m.source_kind = 'ful_shipment_line'
                AND m.source_id = p_shipment_id AND m.source_line_id = p_shipment_line_id) THEN
        RETURN QUERY SELECT 'reservation_other_order'::text, NULL::text, NULL::bigint, NULL::text, NULL::text, false,
            'STOCK_RESERVATION_CONFLICT'::text;
        RETURN;
    END IF;
    RETURN QUERY SELECT * FROM brant_stk.stock_availability_issue_v1(p_shipment_id, p_shipment_line_id, p_sku_id, p_location_id, p_batch_id,
        p_custody_kind, p_reservation_id, p_quantity, p_unit_id, p_unit_revision, p_actor_kind, p_actor_id, p_epoch, p_at);
END
$$;

REVOKE ALL ON FUNCTION brant_stk.stock_availability_issue_v2(text, text, text, text, text, text, text, text, text, text, text, bigint, text, text, bigint, timestamptz) FROM PUBLIC;
