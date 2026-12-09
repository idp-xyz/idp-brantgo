-- SUP (S7-12, batch 2): a supplier RFQ has a formal number.
--
-- The number is on what a purchaser sends to the supplier, so supplier_rfq.save_draft takes it: a
-- save of a request that has none has POL issue a number of document type supplier_rfq for the
-- supplier RFQ (NumberIssue v1, R07; business reference the supplier RFQ ID) before SUP's
-- transaction and stores it with the draft. That is the first save of a new request, and the next
-- save of a draft saved before this file; and supplier_rfq.record_issued of such a draft never saved
-- again takes it as it is issued, so every request issued from this file on has a number. A draft
-- keeps its number through every later save, its issue and its closing; the number never changes. A
-- request issued or closed before this file keeps none: none is issued for it afterwards. The number
-- is not part of the request's content (data, content_hash): offers that answer the request still
-- name it at its issued version.
--
-- For the operator: this file is released with pur/000008 and mfg/000002, whose release steps are
-- in the header of pur/000008 and in the README. Of this file alone:
--  - Before the release, every company publishes a numbering rule for supplier RFQs (document type
--    supplier_rfq) in 设置 › 单据编号; without it supplier_rfq.save_draft of a new request, and the
--    save and the issue of a draft that has no number, are refused CONFIG_NOT_ACTIVE (no fallback,
--    owner decision 2026-12-02). A save or an issue of a draft that has its number, and close, do not
--    ask POL. An actor granted supplier_rfq.save_draft or supplier_rfq.record_issued directly, not
--    through the purchaser's role, needs number.issue too (PERMISSION_DENIED at /args/id otherwise).
--  - The binary before this file does not run on the schema after it: the trigger below refuses
--    its insert of a supplier RFQ (it names no number) and its save and its issue of a draft that has
--    none. The binary with this file does not run on the schema before it (the column is missing).
--  - The file holds ACCESS EXCLUSIVE on supplier_rfq from the ALTER TABLE to its commit, through
--    the check of the new column's constraint and the building of the unique index (a scan of the
--    table each).
--  - deploy/postgres/10_app_grants.sql is run again after brant-migrate: every update of a supplier
--    RFQ names the column (UPDATE (number)), so without the grant no draft is saved again, issued
--    or closed.

ALTER TABLE brant_sup.supplier_rfq
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One supplier RFQ per number in a company (POL issues a number once; this holds it here too), and
-- the index the list's number filter reads.
CREATE UNIQUE INDEX supplier_rfq_number ON brant_sup.supplier_rfq (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- A supplier RFQ is stored with its number; a draft that has none takes it as it is saved or
-- issued, and at no other step; a draft is saved and issued only with its number; the number never
-- changes. (supplier_rfq_guard already refuses any change of an issued request but its closing, and
-- every change of a closed one.)
CREATE FUNCTION brant_sup.guard_supplier_rfq_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.number IS NULL THEN
            RAISE EXCEPTION 'brant_sup.supplier_rfq: a supplier RFQ is saved with its number'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.number IS DISTINCT FROM OLD.number
            AND NOT (OLD.number IS NULL AND OLD.status = 'draft' AND NEW.status IN ('draft', 'issued')) THEN
        RAISE EXCEPTION 'brant_sup.supplier_rfq: a supplier RFQ takes its number once, as a draft is saved or issued'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.status = 'draft' AND NEW.status IN ('draft', 'issued') AND NEW.number IS NULL THEN
        RAISE EXCEPTION 'brant_sup.supplier_rfq: a draft is saved and issued only with its number'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER supplier_rfq_number_guard BEFORE INSERT OR UPDATE ON brant_sup.supplier_rfq
    FOR EACH ROW EXECUTE FUNCTION brant_sup.guard_supplier_rfq_number();
