-- PUR: PurchaseCommitmentGuard v1 (S8-02, Context Map R99 PUR→ICO; internal/contexts/pur/api/commitmentref.go).
--
-- The buying company of an intercompany trade binds its purchase commitment to the internal order. ICO reads the
-- commitment before its own transaction and keeps it as it read it with this guard: it locks the commitment root FOR
-- SHARE, and every command that changes a commitment locks that row FOR UPDATE and moves its row version. A change
-- therefore either committed before the guard read the row, and the caller refuses its stale reading, or waits until
-- the caller's transaction ends, and its event finds the binding.
--
-- One row always, in the caller's scope (app.tenant_id and app.company_id); known is false for a commitment that does
-- not exist there.

CREATE FUNCTION brant_pur.guard_commitment_v1(p_commitment_id text)
    RETURNS TABLE (known boolean, status text, row_version bigint)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF p_commitment_id IS NULL THEN
        RAISE EXCEPTION 'brant_pur.guard_commitment_v1: commitment_id is required' USING ERRCODE = 'null_value_not_allowed';
    END IF;
    RETURN QUERY SELECT true, c.status, c.row_version
        FROM brant_pur.purchase_commitment c
        WHERE c.tenant_id = pg_catalog.current_setting('app.tenant_id', true)
            AND c.company_id = pg_catalog.current_setting('app.company_id', true)
            AND c.commitment_id = p_commitment_id
        FOR SHARE;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, NULL::text, NULL::bigint;
    END IF;
END
$$;

REVOKE ALL ON FUNCTION brant_pur.guard_commitment_v1(text) FROM PUBLIC;
