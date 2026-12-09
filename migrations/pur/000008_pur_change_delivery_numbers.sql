-- PUR (S7-12, batch 2): a purchase order change and a supplier delivery note have formal numbers.
--
-- purchase_commitment_change.number. purchase.commitment.change.apply has POL issue a number of
-- document type purchase_order_change for the change (NumberIssue v1, R48; business reference the
-- change ID) before PUR's transaction, and stores it as the change becomes applied; a change is
-- applied only with it, and it never changes. A cancellation is not numbered: it cites the purchase
-- order's number. Changes applied before this file keep none.
--
-- supplier_delivery.number. supplier_delivery.verify has POL issue a number of document type
-- supplier_delivery for the delivery (business reference the delivery ID) when a claim of a delivery
-- that has none is verified, and stores it on the delivery's root with that verification: the first
-- verification of a delivery, or the first verification of a correction of a delivery verified
-- before this file. From then on every verification is of a delivery that has its number, and the
-- number never changes. A rejection takes none. Deliveries verified before this file keep none until
-- a correction of theirs is verified. The supplier's own reference on a claim
-- (supplier_delivery_version.supplier_reference) is the supplier's number and stays what it is.
--
-- No number is issued by this file.
--
-- For the operator (with sup/000004, which adds the supplier RFQ's number, and mfg/000002, which
-- adds the subcontract order's; the release of S7-12 batch 2).
--
--  1. Before the release, publish a numbering rule for supplier RFQs (supplier_rfq), purchase order
--     changes (purchase_order_change), supplier delivery notes (supplier_delivery) and subcontract
--     orders (subcontract_order) in every company: 设置 › 单据编号, or config.save_draft and
--     config.publish of a number_sequence of each type. The commands take the number from the
--     type's rule in force and from nothing else (the owner's decision of 2026-12-02: no fallback).
--     Without the rule, supplier_rfq.save_draft (of a new request, and of a draft that has no
--     number), supplier_rfq.record_issued (of a draft that has no number),
--     purchase.commitment.change.apply, supplier_delivery.verify (a verification of a delivery that
--     has no number) and subcontract_order.issue are refused CONFIG_NOT_ACTIVE and say which rule is
--     missing. A company that has two sequences of one of these types in force is refused
--     BUSINESS_KEY_CONFLICT until all but one are retired; no file repairs that.
--  2. Who runs these commands needs number.issue too: POL issues the number as the person who runs
--     the command. The purchaser's role template holds it; an actor granted one of the commands
--     directly, not through a role that holds number.issue, is refused PERMISSION_DENIED at the
--     document's member (/args/id, /args/change_id, /args/delivery_id, /args/subcontract_id) with a
--     reason that names number.issue, where the same call went through before the release. Grant
--     number.issue to such actors before the release. The same holds since S7-12 batch 1 for
--     rfq.confirm_scope, order.activate, order.amendment.apply and order.document.generate, which
--     answer it the same way from this release on (before it they answered PERMISSION_DENIED at /).
--  3. brant-api and every brant-worker are stopped while the three files are applied, and the
--     binary and the files are deployed together. The binary before them does not run on the schema
--     after them: the guards refuse its insert of a supplier RFQ, its save and its issue of a draft
--     that has no number (sup/000004), its application of a change (below: a change is applied only
--     with its number), its verification of a delivery that has none (below, at commit) and its
--     insert of a subcontract order (mfg/000002). The binary with them does not run on the schema
--     before them (the columns are missing). After them, going back to the earlier binary needs a
--     restore of the database. (Both directions were run for S7-12 batch 2: the earlier binary's
--     tests of these commands against a database migrated with the three files ran up to these
--     commands and stopped there; this binary's against one migrated without them stopped at their
--     first read of the altered tables.)
--  4. Locks, each held from its statement to the file's commit (brant-migrate sets no
--     lock_timeout). ACCESS EXCLUSIVE on every table a file alters — here purchase_commitment_change
--     and supplier_delivery; supplier_rfq in sup/000004; subcontract_order in mfg/000002 — through a
--     scan of the table that checks the constraints its ALTER TABLE adds with the new column and one
--     more that builds its unique index. Here also SHARE ROW EXCLUSIVE on supplier_delivery_version,
--     which the constraint trigger supplier_delivery_zz_numbered is created on: no claim is recorded
--     or decided until the file commits. The tables' rows all have no number, so the scans find
--     nothing to refuse; their length is the tables' size.
--  5. Run deploy/postgres/10_app_grants.sql again after brant-migrate: the application role needs
--     UPDATE (number) on supplier_rfq, purchase_commitment_change and supplier_delivery. Without
--     them every save, issue and close of a supplier RFQ fails, every decision and application of
--     a change, and every record of a correction and every decision of a delivery (each names the
--     column). subcontract_order needs nothing new (its number is written by the insert).
--  6. A command whose idempotency key was in flight across the release is safe to send again: the
--     four commands asked POL nothing before this release, their request hashes are unchanged, and
--     the key they ask POL under is derived from theirs.
--  7. No number is issued for the past: documents from before keep none. A draft supplier RFQ from
--     before takes its number at its next save, or as it is issued if it is not saved again; a
--     delivery verified before takes one only if a correction of it is verified after the release;
--     changes applied and subcontracts issued before keep none.

ALTER TABLE brant_pur.purchase_commitment_change
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$'),
    ADD CONSTRAINT purchase_commitment_change_numbered_applied CHECK (number IS NULL OR status = 'applied');

-- One change per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX purchase_commitment_change_number ON brant_pur.purchase_commitment_change (tenant_id, company_id, number)
    WHERE number IS NOT NULL;

-- The change guard as pur/000004 has it, with two changes, each marked S7-12: a change is prepared
-- without a number, and the application writes the number with the change's other columns and is
-- refused without it.
CREATE OR REPLACE FUNCTION brant_pur.guard_purchase_commitment_change() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_decision text[] := ARRAY['status', 'row_version', 'updated_at', 'decided_by_kind', 'decided_by_id', 'decide_epoch', 'decided_at',
        'decision', 'decision_reason', 'acknowledgements'];
    -- S7-12: the application writes the change's number.
    v_apply    text[] := ARRAY['status', 'row_version', 'updated_at', 'applied_by_kind', 'applied_by_id', 'apply_epoch', 'applied_at',
        'applied_revision', 'number'];
    v_changed  text[];
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_pur.purchase_commitment_change: changes are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        -- S7-12: NEW.number IS NOT NULL is refused (a change takes its number as it is applied).
        IF NEW.status <> 'draft' OR NEW.number IS NOT NULL OR NOT EXISTS (SELECT 1 FROM brant_pur.purchase_commitment c
                WHERE c.tenant_id = NEW.tenant_id
                AND c.company_id = NEW.company_id AND c.commitment_id = NEW.commitment_id AND c.status IN ('issued', 'confirmed')
                AND c.revision = NEW.base_revision AND c.draft_id = NEW.draft_id AND c.order_id = NEW.order_id
                AND c.supplier_id = NEW.supplier_id AND c.currency = NEW.currency) THEN
            RAISE EXCEPTION 'brant_pur.purchase_commitment_change: a change is prepared for the revision in force of an issued commitment'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    v_changed := CASE
        WHEN OLD.status = 'draft' AND NEW.status IN ('approved', 'rejected') THEN v_decision
        WHEN OLD.status = 'approved' AND NEW.status = 'applied' THEN v_apply
    END;
    IF v_changed IS NULL OR NEW.row_version <> OLD.row_version + 1
            OR (to_jsonb(NEW) - v_changed) IS DISTINCT FROM (to_jsonb(OLD) - v_changed)
            OR (NEW.status IN ('approved', 'rejected') AND EXISTS (SELECT 1 FROM brant_pur.purchase_commitment c
                WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id AND c.commitment_id = NEW.commitment_id
                    AND c.requested_by_id = NEW.decided_by_id))
            OR (NEW.status = 'approved' AND NOT EXISTS (SELECT 1 FROM brant_pur.purchase_commitment c
                WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id AND c.commitment_id = NEW.commitment_id
                    AND c.status IN ('issued', 'confirmed') AND c.revision = NEW.base_revision))
            OR (NEW.status = 'applied' AND NOT EXISTS (SELECT 1 FROM brant_pur.purchase_commitment c
                JOIN brant_pur.purchase_commitment_revision r ON r.tenant_id = c.tenant_id AND r.company_id = c.company_id
                    AND r.commitment_id = c.commitment_id AND r.revision = c.revision
                WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id AND c.commitment_id = NEW.commitment_id
                    AND c.revision = NEW.applied_revision AND r.change_id = NEW.change_id))
            -- S7-12: a change is applied only with its number.
            OR (NEW.status = 'applied' AND NEW.number IS NULL) THEN
        RAISE EXCEPTION 'brant_pur.purchase_commitment_change: change % (%) changes only along SM-PUR-COMMITMENT-CHANGE (PUR-INV-011)',
            OLD.change_id, OLD.status USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

ALTER TABLE brant_pur.supplier_delivery
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One delivery per number in a company.
CREATE UNIQUE INDEX supplier_delivery_number ON brant_pur.supplier_delivery (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- The delivery root's guard as pur/000003 has it, with two changes, each marked S7-12: a delivery is
-- recorded without a number, and its number is set once, by the update that verifies a claim of it
-- (verified_version moves to that claim), and never changes.
CREATE OR REPLACE FUNCTION brant_pur.guard_supplier_delivery() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_moving text[] := ARRAY['row_version', 'latest_version', 'verified_version', 'updated_at', 'number'];
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_pur.supplier_delivery: deliveries are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.row_version <> 1 OR NEW.latest_version <> 1 OR NEW.verified_version IS NOT NULL
                OR NEW.number IS NOT NULL -- S7-12: a claim is recorded without a number
                OR NOT EXISTS (SELECT 1 FROM brant_pur.purchase_commitment c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
                    AND c.commitment_id = NEW.commitment_id AND c.status IN ('issued', 'confirmed') AND c.order_id = NEW.order_id
                    AND c.supplier_id = NEW.supplier_id AND c.owner_actor_id = NEW.owner_actor_id
                    AND c.owner_team_id IS NOT DISTINCT FROM NEW.owner_team_id) THEN
            RAISE EXCEPTION 'brant_pur.supplier_delivery: a delivery is recorded against an issued commitment and binds it exactly'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.row_version <> OLD.row_version + 1 OR NEW.latest_version NOT IN (OLD.latest_version, OLD.latest_version + 1)
            OR (to_jsonb(NEW) - v_moving) IS DISTINCT FROM (to_jsonb(OLD) - v_moving) THEN
        RAISE EXCEPTION 'brant_pur.supplier_delivery: delivery % only moves its versions, one command at a time', OLD.delivery_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    -- S7-12: the number is set once, with a verification, and never changes.
    IF NEW.number IS DISTINCT FROM OLD.number
            AND (OLD.number IS NOT NULL OR NEW.verified_version IS NULL OR NEW.verified_version IS NOT DISTINCT FROM OLD.verified_version) THEN
        RAISE EXCEPTION 'brant_pur.supplier_delivery: delivery % takes its number once, as a claim of it is verified', OLD.delivery_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

-- S7-12 at commit: a claim verified in the transaction is of a delivery that has its number. It is a
-- deferred check because the verification writes the root before the version. Its name puts it after
-- supplier_delivery_within_commitment (the triggers of one event fire in the order of their names), so
-- a verification beyond what the commitment buys is refused as PUR-INV-008 first.
CREATE FUNCTION brant_pur.check_supplier_delivery_numbered() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM brant_pur.supplier_delivery d WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id
            AND d.delivery_id = NEW.delivery_id AND d.number IS NULL) THEN
        RAISE EXCEPTION 'brant_pur.supplier_delivery: delivery % is verified only with its number', NEW.delivery_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER supplier_delivery_zz_numbered AFTER UPDATE ON brant_pur.supplier_delivery_version
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (OLD.status = 'recorded' AND NEW.status = 'verified')
    EXECUTE FUNCTION brant_pur.check_supplier_delivery_numbered();
