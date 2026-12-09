-- CNX (S7-12, batch 3): an export declaration (a declaration case) has a formal number of ours.
--
-- declaration_case.confirm has POL issue a number of document type export_declaration for the case it
-- confirms (NumberIssue v1, Context Map R50; business reference the declaration ID) before CNX's
-- transaction, and the case moves from draft to confirmed with it. A case is confirmed once; it keeps
-- its number through its submission, its receipts and its amendments, and a case customs rejected
-- keeps it too: the lot's next attempt is a new case with a number of its own. Customs' own
-- declaration number (declaration_number, recorded from a receipt) is another member and stays what
-- it is. A case confirmed before this file keeps none, and so does a draft until it is confirmed: a
-- draft prepared before and confirmed after this file takes its number at that confirmation.
--
-- For the operator: this file is released with qlt/000005, ful/000015, stk/000002 and clm/000002,
-- whose release steps are in the header of ful/000015 and in the README. Of this file alone:
--  - Before the release, every company that declares exports publishes a numbering rule for export
--    declarations (document type export_declaration) in 设置 › 单据编号; without it
--    declaration_case.confirm is refused CONFIG_NOT_ACTIVE at /args/declaration_id (no fallback,
--    owner decision 2026-12-02). An actor granted declaration_case.confirm directly, not through the
--    documentation role, needs number.issue too (PERMISSION_DENIED at /args/declaration_id otherwise).
--  - The binary before this file does not run on the schema after it: the trigger below refuses its
--    confirmation of a draft (it names no number); its other writes of a case name no number and go
--    through. The binary with this file does not run on the schema before it (the column is missing).
--  - The file holds ACCESS EXCLUSIVE on declaration_case from the ALTER TABLE to its commit, through
--    the check of the new column's constraint and the building of the unique index (a scan of the
--    table each).
--  - deploy/postgres/10_app_grants.sql is run again after brant-migrate: every update of a case names
--    the column (UPDATE (number)), so without the grant no draft is revised or confirmed and no
--    submission or receipt is recorded.

ALTER TABLE brant_cnx.declaration_case
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One case per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX declaration_case_number ON brant_cnx.declaration_case (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- 000009's case guard, with the number left to declaration_case_number_guard below: it is the one
-- column the guard does not keep, and it is kept there.
CREATE OR REPLACE FUNCTION brant_cnx.guard_declaration_case() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_cnx.declaration_case: cases are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'draft' OR NEW.row_version <> 1 OR NEW.current_version <> 1 OR NEW.submissions <> 0 OR NEW.receipts <> 0
                OR NEW.declaration_number IS NOT NULL OR NEW.exported_at IS NOT NULL OR NEW.last_sequence IS NOT NULL
                OR NEW.updated_at <> NEW.opened_at
                OR NEW.attempt <> 1 + (SELECT count(*) FROM brant_cnx.declaration_case c WHERE c.tenant_id = NEW.tenant_id
                    AND c.company_id = NEW.company_id AND c.export_lot_id = NEW.export_lot_id)
                OR EXISTS (SELECT 1 FROM brant_cnx.declaration_case c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
                    AND c.export_lot_id = NEW.export_lot_id AND c.status NOT IN ('rejected', 'withdrawn', 'not_received')) THEN
            RAISE EXCEPTION 'brant_cnx.declaration_case: a case opens as a draft at version 1 as its lot''s next attempt'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF (to_jsonb(NEW) - ARRAY['status', 'current_version', 'mapping', 'declaration_number', 'exported_at', 'last_sequence', 'submissions',
                'receipts', 'row_version', 'updated_at', 'number'])
            IS DISTINCT FROM (to_jsonb(OLD) - ARRAY['status', 'current_version', 'mapping', 'declaration_number', 'exported_at', 'last_sequence',
                'submissions', 'receipts', 'row_version', 'updated_at', 'number'])
            OR NEW.row_version <> OLD.row_version + 1 OR NEW.updated_at < OLD.updated_at
            OR NEW.current_version NOT IN (OLD.current_version, OLD.current_version + 1)
            OR (NEW.current_version <> OLD.current_version AND NOT (OLD.status = 'draft' OR NEW.status = 'amended'))
            OR NEW.submissions NOT IN (OLD.submissions, OLD.submissions + 1) OR NEW.receipts NOT IN (OLD.receipts, OLD.receipts + 1)
            OR (OLD.declaration_number IS NOT NULL AND NEW.declaration_number IS DISTINCT FROM OLD.declaration_number)
            OR (OLD.last_sequence IS NOT NULL AND (NEW.last_sequence IS NULL OR NEW.last_sequence < OLD.last_sequence))
            OR NOT ((OLD.status = 'draft' AND NEW.status IN ('draft', 'confirmed') AND NEW.receipts = OLD.receipts AND NEW.submissions = OLD.submissions)
                OR (OLD.status = 'confirmed' AND NEW.status = 'submitted' AND NEW.submissions = OLD.submissions + 1)
                OR (NEW.receipts = OLD.receipts + 1 AND (OLD.status, NEW.status) IN (('submitted', 'unknown'), ('submitted', 'received'),
                    ('submitted', 'accepted'), ('submitted', 'released'), ('submitted', 'rejected'), ('unknown', 'received'), ('unknown', 'accepted'),
                    ('unknown', 'released'), ('unknown', 'rejected'), ('unknown', 'not_received'), ('received', 'accepted'), ('received', 'released'),
                    ('received', 'rejected'), ('accepted', 'released'), ('accepted', 'rejected'), ('released', 'amended'), ('released', 'withdrawn'),
                    ('amended', 'amended'), ('amended', 'withdrawn')))) THEN
        RAISE EXCEPTION 'brant_cnx.declaration_case: case % keeps its binding and follows SM-CNX-DECLARATION', OLD.declaration_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

-- A case opens without a number and takes it as it is confirmed, from draft to confirmed, and at no
-- other step; a draft is confirmed only with its number; the number never changes.
CREATE FUNCTION brant_cnx.guard_declaration_case_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.number IS NOT NULL THEN
            RAISE EXCEPTION 'brant_cnx: a declaration case opens without a number and takes it as it is confirmed'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.number IS NOT NULL AND NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_cnx: declaration case % keeps its number', OLD.declaration_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.status = 'draft' AND NEW.status = 'confirmed' AND NEW.number IS NULL THEN
        RAISE EXCEPTION 'brant_cnx: a declaration is confirmed with its number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.number IS NULL AND NEW.number IS NOT NULL AND NOT (OLD.status = 'draft' AND NEW.status = 'confirmed') THEN
        RAISE EXCEPTION 'brant_cnx: declaration case % takes its number as it is confirmed', OLD.declaration_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER declaration_case_number_guard BEFORE INSERT OR UPDATE ON brant_cnx.declaration_case
    FOR EACH ROW EXECUTE FUNCTION brant_cnx.guard_declaration_case_number();
