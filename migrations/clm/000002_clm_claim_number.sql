-- CLM (S7-12, batch 3): a claim has a formal number.
--
-- claim.open has POL issue a number of document type claim for the claim it opens (NumberIssue v1,
-- Context Map R93; business reference the claim ID) before CLM's transaction, and the claim is
-- inserted with it. It keeps the number through its returns, its remedy and its closing; the number
-- never changes. A claim opened before this file keeps none: none is issued for it afterwards.
--
-- For the operator: this file is released with qlt/000005, ful/000015, cnx/000011 and stk/000002,
-- whose release steps are in the header of ful/000015 and in the README. Of this file alone:
--  - Before the release, every company that opens claims publishes a numbering rule for claims
--    (document type claim) in 设置 › 单据编号; without it claim.open is refused CONFIG_NOT_ACTIVE
--    at /args/claim_id (no fallback, owner decision 2026-12-02). An actor granted claim.open
--    directly, not through the sales clerk's or the merchandiser's role, needs number.issue too
--    (PERMISSION_DENIED at /args/claim_id otherwise), and so does a merchandiser assigned the role
--    before 2026-12-02 and not assigned again: assign every actor that holds a role template again
--    before the release (point 2 of ful/000015).
--  - The binary before this file does not run on the schema after it: the trigger below refuses
--    its insert of a claim (it names no number). Its returns, remedies and closings write no number
--    and go through. The binary with this file does not run on the schema before it (the column is
--    missing).
--  - The file holds ACCESS EXCLUSIVE on claim_case from the ALTER TABLE to its commit, through the
--    check of the new column's constraint and the building of the unique index (a scan of the table
--    each).
--  - deploy/postgres/10_app_grants.sql needs nothing new for this file: the number is written by
--    the insert (INSERT is granted on the table), and no update writes it.

ALTER TABLE brant_clm.claim_case
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One claim per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX claim_case_number ON brant_clm.claim_case (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- A claim is opened with its number, and the number never changes. (guard_mutation keeps the rest of
-- the claim's anchor.)
CREATE FUNCTION brant_clm.guard_claim_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.number IS NULL THEN
            RAISE EXCEPTION 'brant_clm: a claim is opened with its number' USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_clm: a claim keeps the number it was opened with' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER claim_case_number_guard BEFORE INSERT OR UPDATE ON brant_clm.claim_case
    FOR EACH ROW EXECUTE FUNCTION brant_clm.guard_claim_number();
