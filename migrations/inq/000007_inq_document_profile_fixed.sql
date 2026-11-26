-- INQ: the document profile of a customer RFQ is set when the RFQ is first saved and never after
-- (WBS S7-03 unit C; ADR-BR-EXT-003: a document carries an immutable document_profile).
--
-- 000005 let a draft change its profile and fixed it only once the RFQ left draft. A later save of a
-- draft could therefore turn an apparel inquiry into a generic one — an rfq.save_draft that states
-- no profile is generic — and everything downstream would run generic, with no sample approval, no
-- cost BOM and no validation; or the reverse. rfq.save_draft now refuses such a save
-- (DOCUMENT_PROFILE_MISMATCH); this trigger function, replaced in place, refuses the change in the
-- table whatever the status.
CREATE OR REPLACE FUNCTION brant_inq.guard_document_profile() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.document_profile IS DISTINCT FROM OLD.document_profile THEN
        RAISE EXCEPTION 'brant_inq.customer_rfq: document_profile does not change after the RFQ is first saved'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
