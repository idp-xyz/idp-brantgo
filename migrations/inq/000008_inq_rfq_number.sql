-- INQ (S7-12, batch 1): a customer inquiry has a formal number.
--
-- rfq.confirm_scope has POL issue a number of document type rfq for the RFQ (NumberIssue v1, R47;
-- business reference the RFQ ID) before INQ's transaction and stores it here as the RFQ becomes
-- ready. The number is set by that step alone and never changes. An RFQ that was ready, cancelled
-- or closed before this file keeps no number: none is issued for it afterwards.
--
-- For the operator: this file is released with trd/000017, whose header has the steps. Of this file
-- alone: the binary before it names the column in no statement, so it leaves number empty on the
-- schema after it (read from its statements, not run); the binary with it does not run on the
-- schema before it; and a company needs a numbering rule in force for
-- customer inquiries (document type rfq) before the release, or rfq.confirm_scope is refused
-- CONFIG_NOT_ACTIVE.

ALTER TABLE brant_inq.customer_rfq
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$'),
    -- A draft has no number.
    ADD CONSTRAINT customer_rfq_draft_unnumbered CHECK (status <> 'draft' OR number IS NULL);

-- One inquiry per number in a company (POL issues a number once; this holds it here too), and the
-- index the list's number filter reads.
CREATE UNIQUE INDEX customer_rfq_number ON brant_inq.customer_rfq (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- The number is taken as a draft becomes ready and at no other step. (customer_rfq_guard already
-- refuses any change of a ready RFQ but its status, row version and update time, and every change
-- of a cancelled or closed one.)
CREATE FUNCTION brant_inq.guard_rfq_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.number IS DISTINCT FROM OLD.number
            AND NOT (OLD.number IS NULL AND OLD.status = 'draft' AND NEW.status = 'ready') THEN
        RAISE EXCEPTION 'brant_inq.customer_rfq: an RFQ takes its number once, as its scope is confirmed'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER customer_rfq_number_guard BEFORE UPDATE OF number ON brant_inq.customer_rfq
    FOR EACH ROW EXECUTE FUNCTION brant_inq.guard_rfq_number();
