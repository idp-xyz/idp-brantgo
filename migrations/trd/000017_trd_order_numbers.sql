-- TRD (S7-12, batch 1): a sales order and a contract amendment have formal numbers of their own.
--
-- sales_order.number stays what it is: the number of the quote the order converts, bound when the
-- order is prepared (trd/000005) and never changed. The order's own number goes into a new column.
--
-- order_number. POL issues one number of document type order for an order ID (NumberIssue v1, R15):
-- order.activate takes it, and order.document.generate takes the same one for the sales contract
-- document, whichever runs first. The order's row holds it from that first command on. It is set
-- once, by a statement of its own; an order becomes active only with it; a sales contract document
-- is stored only with the order's number.
--
--   - Orders that have a sales contract document today already have their number: POL issued it
--     for the order ID when the document was generated. It is copied to the order's row below. No
--     number is issued by this file.
--   - Orders that are active, or ended, without a sales contract document keep no number. One that
--     is still a draft or active takes its number when its sales contract is generated.
--
-- sales_order_amendment.number. order.amendment.apply takes a number of document type
-- order_amendment for the amendment and stores it as the amendment becomes applied; an amendment
-- is applied only with it. Amendments applied before this file keep none.
--
-- For the operator (with inq/000008, which adds the inquiry's number; the release of S7-12 batch 1).
--
--  1. Before the release, publish a numbering rule for customer inquiries (rfq), sales orders
--     (order) and contract amendments (order_amendment) in every company: 设置 › 单据编号, or
--     config.save_draft and config.publish of a number_sequence of each type. The commands take the
--     number from the type's rule in force and from nothing else (the owner's decision of
--     2026-12-02: no fallback). Without the rule, rfq.confirm_scope, order.activate and
--     order.amendment.apply are refused CONFIG_NOT_ACTIVE and say which rule is missing; nothing
--     else stops working. A company that has two sequences of one of these types in force is
--     refused BUSINESS_KEY_CONFLICT until all but one are retired; no file repairs that.
--  2. brant-api and every brant-worker are stopped while this file is applied, and the binary and
--     the file are deployed together. The binary before this file does not run on the schema after
--     it: the guards below refuse an order.activate that sets no order_number, a sales contract
--     document of an order that has none, and an order.amendment.apply that sets no number. The
--     binary with it does not run on the schema before it (the columns are missing). After this
--     file, going back to the earlier binary needs a restore of the database.
--  3. The file holds ACCESS EXCLUSIVE on sales_order, sales_order_amendment and
--     sales_order_document from its first statement to its commit: through the copy of the contract
--     numbers and the building of two indexes. Their size is the company's orders. brant-migrate
--     sets no lock_timeout.
--  4. Run deploy/postgres/10_app_grants.sql again after brant-migrate: the application role needs
--     UPDATE (order_number) on sales_order and UPDATE (number) on sales_order_amendment. Without
--     them every update of an amendment fails (submit, decide, apply, withdraw: each names the
--     column), and so does every activation.
--  5. The file stops, and applies nothing, if an order has sales contract documents with
--     different numbers (POL keeps one per order; none is expected). Its message names the order.
--  6. A command whose idempotency key was in flight across the release is safe to send again:
--     order.document.generate asks POL under a key of its own from this release on, so its retry
--     is answered with the number the order has and not IDEMPOTENCY_PAYLOAD_CONFLICT.

ALTER TABLE brant_trd.sales_order
    ADD COLUMN order_number text CHECK (order_number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');
ALTER TABLE brant_trd.sales_order_amendment
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$'),
    ADD CONSTRAINT sales_order_amendment_numbered_applied CHECK (number IS NULL OR status = 'applied');

-- The order guard as trd/000011 left it, with three changes, each marked S7-12: an order is
-- prepared without a number; the number is set once by a statement of its own; a draft becomes
-- active only with its number.
CREATE OR REPLACE FUNCTION brant_trd.guard_sales_order() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    mutable constant text[] := ARRAY['status', 'row_version', 'activated_review_id', 'updated_at', 'order_revision', 'order_hash'];
    v_same  boolean;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_trd.sales_order: orders are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'draft' OR NEW.row_version <> 1 OR NEW.order_revision <> 1 OR NEW.order_hash <> NEW.snapshot_hash
                OR NEW.order_number IS NOT NULL
                OR NOT EXISTS (SELECT 1 FROM brant_trd.quote_document d WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id
                    AND d.quote_id = NEW.quote_id AND d.revision = NEW.revision AND d.business_hash = NEW.business_hash
                    AND d.number = NEW.number AND d.content_sha256 = NEW.document_sha256)
                OR NOT EXISTS (SELECT 1 FROM brant_trd.acceptance a WHERE a.tenant_id = NEW.tenant_id AND a.company_id = NEW.company_id
                    AND a.acceptance_id = NEW.acceptance_id AND a.quote_id = NEW.quote_id AND a.revision = NEW.revision
                    AND a.business_hash = NEW.business_hash AND a.effectivity = 'valid' AND a.effectivity_version = NEW.acceptance_version
                    AND a.arrival_at = NEW.arrival_at AND a.arrival_basis = NEW.arrival_basis AND a.expires_at = NEW.expires_at) THEN
            RAISE EXCEPTION 'brant_trd.sales_order: an order is prepared a draft, binding the formal document and a valid acceptance of the revision'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        IF NEW.slot = 'full_v1' THEN
            IF NOT EXISTS (SELECT 1 FROM brant_trd.quote_conversion_slot s WHERE s.tenant_id = NEW.tenant_id
                    AND s.company_id = NEW.company_id AND s.quote_id = NEW.quote_id AND s.slot = NEW.slot AND s.order_id = NEW.order_id
                    AND s.revision = NEW.revision AND s.business_hash = NEW.business_hash)
                    OR EXISTS (SELECT 1 FROM brant_trd.quote_order_consumption c WHERE c.tenant_id = NEW.tenant_id
                        AND c.company_id = NEW.company_id AND c.quote_id = NEW.quote_id) THEN
                RAISE EXCEPTION 'brant_trd.sales_order: a full_v1 order is prepared for its conversion slot, and not after a partial order'
                    USING ERRCODE = 'integrity_constraint_violation';
            END IF;
        ELSIF NEW.slot = 'multi_order' THEN
            IF EXISTS (SELECT 1 FROM brant_trd.quote_conversion_slot s WHERE s.tenant_id = NEW.tenant_id
                    AND s.company_id = NEW.company_id AND s.quote_id = NEW.quote_id)
                    OR NOT EXISTS (SELECT 1 FROM brant_trd.quote_order_consumption c WHERE c.tenant_id = NEW.tenant_id
                        AND c.company_id = NEW.company_id AND c.order_id = NEW.order_id AND c.quote_id = NEW.quote_id
                        AND c.business_revision = NEW.revision)
                    OR EXISTS (SELECT 1 FROM brant_trd.quote_order_consumption c WHERE c.tenant_id = NEW.tenant_id
                        AND c.company_id = NEW.company_id AND c.order_id = NEW.order_id
                        AND (c.quote_id <> NEW.quote_id OR c.business_revision <> NEW.revision)) THEN
                RAISE EXCEPTION 'brant_trd.sales_order: a multi_order order binds its consumption rows and no full_v1 slot'
                    USING ERRCODE = 'integrity_constraint_violation';
            END IF;
        ELSE
            RAISE EXCEPTION 'brant_trd.sales_order: slot % is not a conversion', NEW.slot
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    -- S7-12: the order's own number is set once, by a statement that changes nothing else and
    -- moves no version (order.document.generate moves none); no other statement changes it, since
    -- it is not among the mutable columns below.
    IF NEW.order_number IS DISTINCT FROM OLD.order_number THEN
        IF OLD.order_number IS NOT NULL OR OLD.status NOT IN ('draft', 'active')
                OR (to_jsonb(OLD) - 'order_number') IS DISTINCT FROM (to_jsonb(NEW) - 'order_number') THEN
            RAISE EXCEPTION 'brant_trd.sales_order: order % takes its number once, while it is a draft or active, in a statement of its own',
                OLD.order_id USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF (to_jsonb(OLD) - mutable) IS DISTINCT FROM (to_jsonb(NEW) - mutable) OR NEW.row_version <> OLD.row_version + 1 THEN
        RAISE EXCEPTION 'brant_trd.sales_order: order % keeps its identity, binding and snapshot; its row version moves by one',
            OLD.order_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    v_same := NEW.order_revision = OLD.order_revision AND NEW.order_hash = OLD.order_hash;
    IF v_same AND OLD.status = 'draft' AND NEW.status = 'draft' AND NEW.activated_review_id IS NULL THEN
        RETURN NEW;
    END IF;
    IF v_same AND OLD.status = 'draft' AND NEW.status = 'active' AND NEW.order_number IS NOT NULL
            AND EXISTS (SELECT 1 FROM brant_trd.sales_order_commit_evidence e
            JOIN brant_trd.sales_order_review r ON r.tenant_id = e.tenant_id AND r.company_id = e.company_id AND r.order_id = e.order_id
                AND r.review_id = e.review_id
            WHERE e.tenant_id = NEW.tenant_id AND e.company_id = NEW.company_id AND e.order_id = NEW.order_id
                AND e.order_revision = NEW.order_revision AND e.order_hash = NEW.order_hash AND e.review_id = NEW.activated_review_id
                AND e.row_version = NEW.row_version AND r.status = 'approved') THEN
        RETURN NEW;
    END IF;
    IF v_same AND OLD.status = 'draft' AND NEW.status IN ('cancelled', 'closed_unfulfilled') AND NEW.activated_review_id IS NULL
            AND EXISTS (SELECT 1 FROM brant_trd.sales_order_closure c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
                AND c.order_id = NEW.order_id AND c.status = NEW.status AND c.row_version = NEW.row_version) THEN
        RETURN NEW;
    END IF;
    IF OLD.status = 'active' AND NEW.status = 'active' AND NEW.activated_review_id = OLD.activated_review_id
            AND (v_same OR (NEW.order_revision = OLD.order_revision + 1
                AND EXISTS (SELECT 1 FROM brant_trd.sales_order_revision r WHERE r.tenant_id = NEW.tenant_id AND r.company_id = NEW.company_id
                    AND r.order_id = NEW.order_id AND r.order_revision = NEW.order_revision AND r.order_hash = NEW.order_hash
                    AND r.previous_hash = OLD.order_hash AND r.row_version = NEW.row_version)
                AND EXISTS (SELECT 1 FROM brant_trd.sales_order_amendment_commit e WHERE e.tenant_id = NEW.tenant_id
                    AND e.company_id = NEW.company_id AND e.order_id = NEW.order_id AND e.order_revision = NEW.order_revision
                    AND e.row_version = NEW.row_version))) THEN
        RETURN NEW;
    END IF;
    IF v_same AND OLD.status = 'active' AND NEW.status IN ('cancelled', 'closed') AND NEW.activated_review_id = OLD.activated_review_id
            AND EXISTS (SELECT 1 FROM brant_trd.sales_order_end e WHERE e.tenant_id = NEW.tenant_id AND e.company_id = NEW.company_id
                AND e.order_id = NEW.order_id AND e.status = NEW.status AND e.row_version = NEW.row_version
                AND e.order_revision = NEW.order_revision AND e.order_hash = NEW.order_hash) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_trd.sales_order: order % is %; it does not become % here', OLD.order_id, OLD.status, NEW.status
        USING ERRCODE = 'integrity_constraint_violation';
END $$;

-- The numbers the orders already have: the number of each order's sales contract documents. Every
-- S/C of an order carries one number (POL keeps one per business reference); an order whose
-- documents disagree stops this file rather than be given either.
ALTER TABLE brant_trd.sales_order NO FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_trd.sales_order_document NO FORCE ROW LEVEL SECURITY;
DO $$
DECLARE
    r record;
BEGIN
    SELECT d.tenant_id, d.company_id, d.order_id INTO r FROM brant_trd.sales_order_document d
    WHERE d.document_kind = 'sales_contract'
    GROUP BY d.tenant_id, d.company_id, d.order_id HAVING count(DISTINCT d.number) > 1 LIMIT 1;
    IF FOUND THEN
        RAISE EXCEPTION 'brant_trd.sales_order: order % of company % has sales contract documents with different numbers', r.order_id, r.company_id;
    END IF;
END $$;
ALTER TABLE brant_trd.sales_order DISABLE TRIGGER sales_order_guard;
UPDATE brant_trd.sales_order o SET order_number = d.number
FROM (SELECT DISTINCT tenant_id, company_id, order_id, number FROM brant_trd.sales_order_document WHERE document_kind = 'sales_contract') d
WHERE d.tenant_id = o.tenant_id AND d.company_id = o.company_id AND d.order_id = o.order_id;
ALTER TABLE brant_trd.sales_order ENABLE TRIGGER sales_order_guard;
ALTER TABLE brant_trd.sales_order_document FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_trd.sales_order FORCE ROW LEVEL SECURITY;

-- One order per number in a company, and the index the list's number filter reads.
CREATE UNIQUE INDEX sales_order_order_number ON brant_trd.sales_order (tenant_id, company_id, order_number) WHERE order_number IS NOT NULL;
CREATE UNIQUE INDEX sales_order_amendment_number ON brant_trd.sales_order_amendment (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- One sales order, one number, on the order and on its contract document alike: a sales contract
-- document is stored with the number its order has. (A proforma invoice has numbers of its own.)
CREATE FUNCTION brant_trd.guard_sales_contract_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.document_kind = 'sales_contract' AND NOT EXISTS (SELECT 1 FROM brant_trd.sales_order o WHERE o.tenant_id = NEW.tenant_id
            AND o.company_id = NEW.company_id AND o.order_id = NEW.order_id AND o.order_number = NEW.number) THEN
        RAISE EXCEPTION 'brant_trd.sales_order_document: a sales contract carries the number of its order'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER sales_order_document_contract_number BEFORE INSERT ON brant_trd.sales_order_document
    FOR EACH ROW EXECUTE FUNCTION brant_trd.guard_sales_contract_number();

-- The amendment guard as trd/000006 left it, with two changes: the number is among what the
-- application of an amendment sets, and an amendment is applied only with it. No other step of
-- SM-TRD-ORDER-AMENDMENT lists it, so no other step changes it.
CREATE OR REPLACE FUNCTION brant_trd.guard_sales_order_amendment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    prepared  constant text[] := ARRAY['base_revision', 'base_hash', 'content', 'amendment_hash', 'version', 'preparations', 'updated_at'];
    submitted constant text[] := ARRAY['status', 'version', 'submitted_by_kind', 'submitted_by_id', 'submit_epoch', 'submitted_at', 'updated_at'];
    decided   constant text[] := ARRAY['status', 'version', 'decided_by_kind', 'decided_by_id', 'decide_epoch', 'decided_at', 'decision',
        'decision_reason', 'decision_evidence', 'updated_at'];
    applied   constant text[] := ARRAY['status', 'version', 'applied_by_kind', 'applied_by_id', 'apply_epoch', 'applied_at', 'applied_revision',
        'updated_at', 'number'];
    withdrawn constant text[] := ARRAY['status', 'version', 'withdrawn_by_kind', 'withdrawn_by_id', 'withdraw_epoch', 'withdrawn_at',
        'withdraw_reason', 'withdraw_evidence', 'updated_at'];
    v_at_base boolean;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_trd.sales_order_amendment: amendments are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    v_at_base := EXISTS (SELECT 1 FROM brant_trd.sales_order o WHERE o.tenant_id = NEW.tenant_id AND o.company_id = NEW.company_id
        AND o.order_id = NEW.order_id AND o.status = 'active' AND o.order_revision = NEW.base_revision AND o.order_hash = NEW.base_hash);
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'draft' OR NEW.version <> 1 OR jsonb_array_length(NEW.preparations::jsonb) <> 1 OR NOT v_at_base THEN
            RAISE EXCEPTION 'brant_trd.sales_order_amendment: an amendment is prepared a draft against the active order''s current revision'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.version = OLD.version + 1 AND (
            (OLD.status = 'draft' AND NEW.status = 'draft' AND v_at_base AND (to_jsonb(OLD) - prepared) = (to_jsonb(NEW) - prepared)
                AND jsonb_array_length(NEW.preparations::jsonb) = jsonb_array_length(OLD.preparations::jsonb) + 1
                AND (NEW.preparations::jsonb - (jsonb_array_length(NEW.preparations::jsonb) - 1)) = OLD.preparations::jsonb)
            OR (OLD.status = 'draft' AND NEW.status = 'pending_approval' AND v_at_base AND (to_jsonb(OLD) - submitted) = (to_jsonb(NEW) - submitted))
            OR (OLD.status = 'pending_approval' AND NEW.status IN ('approved', 'rejected') AND (to_jsonb(OLD) - decided) = (to_jsonb(NEW) - decided)
                AND (NEW.status = 'rejected' OR v_at_base)
                AND NOT EXISTS (SELECT 1 FROM jsonb_array_elements(NEW.preparations::jsonb) p WHERE p->>'by_id' = NEW.decided_by_id))
            OR (OLD.status = 'approved' AND NEW.status = 'applied' AND (to_jsonb(OLD) - applied) = (to_jsonb(NEW) - applied)
                AND NEW.number IS NOT NULL
                AND EXISTS (SELECT 1 FROM brant_trd.sales_order_revision r WHERE r.tenant_id = NEW.tenant_id AND r.company_id = NEW.company_id
                    AND r.order_id = NEW.order_id AND r.amendment_id = NEW.amendment_id AND r.order_revision = NEW.applied_revision
                    AND r.amendment_hash = NEW.amendment_hash AND r.previous_revision = NEW.base_revision AND r.previous_hash = NEW.base_hash))
            OR (OLD.status IN ('draft', 'pending_approval') AND NEW.status = 'withdrawn'
                AND (to_jsonb(OLD) - withdrawn) = (to_jsonb(NEW) - withdrawn))) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_trd.sales_order_amendment: amendment % is %; SM-TRD-ORDER-AMENDMENT does not move it to % that way',
        OLD.amendment_id, OLD.status, NEW.status USING ERRCODE = 'integrity_constraint_violation';
END
$$;
