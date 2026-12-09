-- MFG (S7-12, batch 2): a subcontract order has a formal number.
--
-- subcontract_order.issue has POL issue a number of document type subcontract_order for the
-- subcontract (NumberIssue v1, Context Map R90; business reference the subcontract ID) before MFG's
-- transaction, and the subcontract is inserted with it; it never changes. A subcontract issued
-- before this file keeps none: none is issued for it afterwards.
--
-- For the operator: this file is released with sup/000004 and pur/000008, whose release steps are
-- in the header of pur/000008 and in the README. Of this file alone:
--  - Before the release, every company that issues subcontract orders publishes a numbering rule
--    for them (document type subcontract_order) in 设置 › 单据编号; without it
--    subcontract_order.issue is refused CONFIG_NOT_ACTIVE (no fallback, owner decision 2026-12-02).
--    An actor granted subcontract_order.issue directly, not through the purchaser's role, needs
--    number.issue too (PERMISSION_DENIED at /args/subcontract_id otherwise).
--  - The binary before this file does not run on the schema after it: the trigger below refuses
--    its insert of a subcontract (it names no number). The binary with this file does not run on
--    the schema before it (the column is missing).
--  - The file holds ACCESS EXCLUSIVE on subcontract_order from the ALTER TABLE to its commit,
--    through the check of the new column's constraint and the building of the unique index (a scan
--    of the table each).
--  - deploy/postgres/10_app_grants.sql needs nothing new for this file: the number is written by
--    the insert (INSERT is granted on the table), and no update writes it.

ALTER TABLE brant_mfg.subcontract_order
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One subcontract per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX subcontract_order_number ON brant_mfg.subcontract_order (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- A subcontract is inserted with its number, and the number never changes. (guard_mutation keeps
-- the rest of the subcontract's anchor.)
CREATE FUNCTION brant_mfg.guard_subcontract_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.number IS NULL THEN
            RAISE EXCEPTION 'brant_mfg: a subcontract is issued with its number' USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_mfg: a subcontract keeps the number it was issued with' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER subcontract_order_number_guard BEFORE INSERT OR UPDATE ON brant_mfg.subcontract_order
    FOR EACH ROW EXECUTE FUNCTION brant_mfg.guard_subcontract_number();
