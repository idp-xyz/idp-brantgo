-- QLT (S7-12, batch 3): an inspection report has a formal number.
--
-- inspection.record has POL issue a number of document type inspection for the inspection it
-- records (NumberIssue v1, Context Map R91; business reference the inspection ID) before QLT's
-- transaction, and the inspection is inserted with it. A re-inspection or a correction is a new
-- inspection and takes a number of its own; the one it supersedes keeps its number. The number
-- never changes (guard_inspection already refuses any change of a column it does not name). An
-- inspection recorded before this file keeps none: none is issued for it afterwards.
--
-- For the operator: this file is released with ful/000015, cnx/000011, stk/000002 and clm/000002,
-- whose release steps are in the header of ful/000015 and in the README. Of this file alone:
--  - Before the release, every company that records inspections publishes a numbering rule for
--    inspection reports (document type inspection) in 设置 › 单据编号; without it inspection.record
--    is refused CONFIG_NOT_ACTIVE at /args/inspection_id (no fallback, owner decision 2026-12-02).
--    An actor granted inspection.record directly, not through the quality inspector's role, needs
--    number.issue too (PERMISSION_DENIED at /args/inspection_id otherwise), and so does a quality
--    inspector assigned the role before 2026-12-02 and not assigned again: assign every actor that
--    holds a role template again before the release (point 2 of ful/000015).
--  - The binary before this file does not run on the schema after it: the trigger below refuses
--    its insert of an inspection (it names no number). The binary with this file does not run on
--    the schema before it (the column is missing).
--  - The file holds ACCESS EXCLUSIVE on inspection from the ALTER TABLE to its commit, through the
--    check of the new column's constraint and the building of the unique index (a scan of the
--    table each).
--  - deploy/postgres/10_app_grants.sql needs nothing new for this file: the number is written by
--    the insert (INSERT is granted on the table), and no update writes it.

ALTER TABLE brant_qlt.inspection
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One inspection per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX inspection_number ON brant_qlt.inspection (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- An inspection is recorded with its number. (guard_inspection keeps it as it was recorded: an
-- update changes only the columns of a disposition or a supersession.)
CREATE FUNCTION brant_qlt.guard_inspection_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.number IS NULL THEN
        RAISE EXCEPTION 'brant_qlt: an inspection is recorded with its number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER inspection_number_guard BEFORE INSERT ON brant_qlt.inspection
    FOR EACH ROW EXECUTE FUNCTION brant_qlt.guard_inspection_number();
