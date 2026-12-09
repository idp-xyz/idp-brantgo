-- FUL (S7-12, batch 3): a shipment has a formal number.
--
-- Booking needs the shipment's number, so shipment.prepare takes it: the first preparation of a
-- shipment has POL issue a number of document type shipment for it (NumberIssue v1, Context Map R49;
-- business reference the shipment ID) before FUL's transaction, and the shipment is inserted with it.
-- The same request sent again is answered from the shipment, which keeps its number; packing,
-- confirmation and cancellation keep it (guard_shipment already refuses any change of a column it
-- does not name), so a cancelled shipment leaves its number unused. A shipment prepared before this
-- file keeps none: none is issued for it afterwards. The stock movements shipment.confirm writes
-- through StockAvailability v1 take no number of their own: they name the shipment and its line.
--
-- For the operator, the release of S7-12 batch 3 (qlt/000005, ful/000015, cnx/000011, stk/000002,
-- clm/000002; the same steps are in the README):
--  1. Before the release, publish a numbering rule in every company for inspection reports
--     (inspection), shipments (shipment), export declarations (export_declaration), goods receipts
--     (stock_receipt), goods issues (stock_issue), stock adjustments (stock_adjustment) and claims
--     (claim): 设置 › 单据编号, or config.save_draft and config.publish of a number_sequence of each
--     type. The commands take the number from the type's rule in force and from nothing else (owner
--     decision 2026-12-02: no fallback). Without it inspection.record, shipment.prepare (of a new
--     shipment), declaration_case.confirm, stock.receive, stock.issue, stock.adjust and claim.open
--     are refused CONFIG_NOT_ACTIVE at the member that names the document (/args/inspection_id,
--     /args/shipment_id, /args/declaration_id, /args/movement_id, /args/claim_id) and say which rule
--     is missing. A company with two rules of one of these types in force is refused
--     BUSINESS_KEY_CONFLICT until all but one are retired; no file repairs that.
--  2. Who runs these commands needs number.issue too: POL issues the number as the person who runs
--     the command. The role templates that hold the commands (quality_inspector, merchandiser,
--     documentation, purchaser, administrator, sales_clerk) hold it, but a template's permissions
--     are copied into an actor's grant when its roles are assigned, and quality_inspector and
--     merchandiser have held number.issue only since 2026-12-02 (4a6dcdb). An inspector or a
--     merchandiser assigned before then and not assigned again holds inspection.record,
--     shipment.prepare or claim.open without number.issue and is refused from this release on,
--     where the same call went through before (PERMISSION_DENIED at the document's member, with a
--     reason that names number.issue; for an inspector, the first QC command that needs the
--     permission). Before the release, assign again, with a binary of this release, every actor
--     that holds a role template (brant-admin assign, or brant-admin role for a tenant role made of
--     templates), and add number.issue to every actor granted one of the commands directly, not
--     through such a role.
--  3. brant-api and every brant-worker are stopped while the five files are applied, and the binary
--     and the files are deployed together. The binary before them does not run on the schema after
--     them: the guards refuse its insert of an inspection, a shipment, a goods receipt, issue or
--     adjustment movement and a claim, and its confirmation of a declaration (each without a number).
--     The binary with them does not run on the schema before them (the columns are missing). After
--     them, going back to the earlier binary needs a restore of the database.
--  4. Locks, each held from its statement to the file's commit (brant-migrate sets no lock_timeout):
--     ACCESS EXCLUSIVE on inspection (qlt/000005), shipment (this file), declaration_case
--     (cnx/000011), stock_movement (stk/000002) and claim_case (clm/000002), through a scan of the
--     table that checks the constraints its ALTER TABLE adds and one more that builds its unique
--     index. The rows all have no number, so the scans refuse nothing; their length is the tables'
--     size.
--  5. Run deploy/postgres/10_app_grants.sql again after brant-migrate: the application role needs
--     UPDATE (number) on brant_cnx.declaration_case; without it every revision, confirmation,
--     submission and receipt of a declaration fails (each update names the column). The other four
--     tables need nothing new (the number is written by the insert).
--  6. A command whose idempotency key was in flight across the release is safe to send again once
--     its first attempt has finished: the seven commands asked POL nothing before this release,
--     their request hashes are unchanged, and the key they ask POL under is derived from theirs. A
--     resend while the first attempt is still running may be refused instead of answered (STK
--     answers it BUSINESS_KEY_CONFLICT at /args/movement_id, as it did before this release); send
--     it again when the first attempt has finished.
--  7. No number is issued for the past: inspections, shipments, stock movements and claims from
--     before keep none, and so does a declaration confirmed before; a declaration prepared before and
--     confirmed after the release takes its number at that confirmation.

ALTER TABLE brant_ful.shipment
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One shipment per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX shipment_number ON brant_ful.shipment (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- A shipment is prepared with its number. (guard_shipment keeps it as it was prepared: an update
-- changes only the columns of a packing record, the confirmation or the cancellation.)
CREATE FUNCTION brant_ful.guard_shipment_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.number IS NULL THEN
        RAISE EXCEPTION 'brant_ful: a shipment is prepared with its number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER shipment_number_guard BEFORE INSERT ON brant_ful.shipment
    FOR EACH ROW EXECUTE FUNCTION brant_ful.guard_shipment_number();
