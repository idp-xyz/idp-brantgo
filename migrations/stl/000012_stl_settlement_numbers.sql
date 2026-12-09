-- STL (S7-12, batch 4): settlement documents have formal numbers.
--
-- Seven document types are numbered by five commands, each having POL issue the number by document type
-- (NumberIssue v1, Context Map R33; business reference the document's ID) in its preparation, before STL's
-- transaction:
--   - settlement.confirm: a customer statement (sales statement, document type sales_statement) or a supplier
--     statement (purchase statement, purchase_statement) — the kind of the statement decides which — is inserted
--     with its number;
--   - fund.record: a fund record is inserted with its number, a receipt voucher's (fund_receipt) when the money
--     came in, a payment voucher's (fund_payment) when it went out — its direction decides which;
--   - credit.confirm, payable_adjustment.confirm, charge.confirm: a credit note (credit_note), a payable
--     adjustment (payable_adjustment) and a charge (charge) take their number as they move to confirmed. A
--     rejected credit note or adjustment takes none.
-- A document keeps its number through everything after: a statement through its credit notes, adjustments and
-- its reversal, a fund record through its resolutions, payer verifications and its reversal, a charge through its
-- allocations; the number never changes. Opening balances are not documents: an opening statement and an opening
-- prepayment's fund record (opening_balance.record) take no number. settlement.reverse and fund.reverse write no
-- new statement or fund record (the reversed one keeps its number); a reversal voucher (冲销凭证) is S7-08's.
-- Documents from before this file keep none; a credit note, an adjustment or a charge requested or recorded before
-- and confirmed after it takes its number at that confirmation.
--
-- For the operator, the release of S7-12 batch 4 (this file alone; the same steps are in the README):
--  1. Before the release, publish a numbering rule in every company for customer statements (sales_statement),
--     supplier statements (purchase_statement), credit notes (credit_note), receipt vouchers (fund_receipt),
--     payment vouchers (fund_payment), charges (charge) and payable adjustments (payable_adjustment): 设置 › 单据编号,
--     or config.save_draft and config.publish of a number_sequence of each type. The commands take the number from
--     the type's rule in force and from nothing else (owner decision 2026-12-02: no fallback). Without it
--     settlement.confirm, fund.record, credit.confirm (of a confirmation; a rejection needs none), charge.confirm
--     and payable_adjustment.confirm (of a confirmation) are refused CONFIG_NOT_ACTIVE at the member that names the
--     document (/args/statement_id, /args/fund_record_id, /args/credit_note_id, /args/charge_id,
--     /args/adjustment_id) and say which rule is missing: a sales statement needs the sales_statement rule, a
--     purchase statement the purchase_statement rule, money in the fund_receipt rule and money out (a payment, a
--     refund, a returned receipt) the fund_payment rule. A company with two rules of one of these types in force is
--     refused BUSINESS_KEY_CONFLICT until all but one are retired; no file repairs that.
--  2. Who runs these commands needs number.issue too: POL issues the number as the person who runs the command.
--     The role templates that hold them — treasury (settlement.confirm, fund.record, charge.confirm) and
--     credit_manager (credit.confirm, payable_adjustment.confirm) — hold it, but a template's permissions are
--     copied into an actor's grant when its roles are assigned, and both have held number.issue only since
--     2026-12-02 (4a6dcdb). A treasurer or a credit manager assigned before then and not assigned again holds the
--     commands without number.issue and is refused from this release on, where the same call went through before
--     (PERMISSION_DENIED at the document's member, with a reason that names number.issue). Before the release,
--     assign again, with a binary of this release, every actor that holds a role template (brant-admin assign, or
--     brant-admin role for a tenant role made of templates), and add number.issue to every actor granted one of the
--     commands directly, not through such a role.
--  3. brant-api and every brant-worker are stopped while this file is applied, and the binary and the file are
--     deployed together. The binary before it does not run on the schema after it: the guards refuse its insert of
--     a statement (at the insert) and of a fund record (at commit) without a number, and its confirmation of a
--     credit note, a payable adjustment and a charge without one. The binary with it does not run on the schema
--     before it (the columns are missing). After it, going back to the earlier binary needs a restore of the
--     database.
--  4. Locks, each held from its statement to the file's commit (brant-migrate sets no lock_timeout): ACCESS
--     EXCLUSIVE on settlement_statement, fund_record, credit_note, payable_adjustment and charge, through a scan of
--     each that checks the constraint its ALTER TABLE adds and one more that builds its unique index; and SHARE ROW
--     EXCLUSIVE on opening_balance from the CREATE CONSTRAINT TRIGGER on it. While the file runs no statement, fund
--     record, credit note, adjustment, charge or opening item is written or locked: no settlement, fund, credit,
--     charge, application or opening command of STL runs, and nothing that locks a statement or a fund record (an
--     application, an unapply, a payer verification). The rows all have no number, so the scans refuse nothing;
--     their length is the tables' size.
--  5. Run deploy/postgres/10_app_grants.sql again after brant-migrate: the application role needs UPDATE (number)
--     on credit_note, payable_adjustment and charge. Without it every decision of a credit note and of a payable
--     adjustment fails, and every bill, confirmation and allocation of a charge (each update names the column).
--     settlement_statement and fund_record need nothing new (the number is written by the insert).
--  6. A command whose idempotency key was in flight across the release is safe to send again once its first
--     attempt has finished: the five commands asked POL nothing before this release, their request hashes are
--     unchanged, and the key they ask POL under is derived from theirs.
--  7. No number is issued for the past: statements, fund records, and credit notes, adjustments and charges
--     confirmed before keep none; a credit note or an adjustment requested before and confirmed after the release,
--     and a charge recorded before and confirmed after it, take their numbers at that confirmation.

-- Settlement statements ------------------------------------------------------------------------------------------

ALTER TABLE brant_stl.settlement_statement
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One statement per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX settlement_statement_number ON brant_stl.settlement_statement (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- settlement.confirm inserts a statement with its number; an opening statement (opening_balance.record) has none.
-- The number never changes (guard_settlement_statement keeps every column but the state and version too).
CREATE FUNCTION brant_stl.guard_settlement_statement_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.opening AND NEW.number IS NOT NULL THEN
            RAISE EXCEPTION 'brant_stl: an opening statement takes no number' USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        IF NOT NEW.opening AND NEW.number IS NULL THEN
            RAISE EXCEPTION 'brant_stl: a statement is confirmed with its number' USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_stl: statement % keeps the number it was confirmed with', OLD.statement_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER settlement_statement_number_guard BEFORE INSERT OR UPDATE ON brant_stl.settlement_statement
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_settlement_statement_number();

-- Fund records ---------------------------------------------------------------------------------------------------

ALTER TABLE brant_stl.fund_record
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One fund record per number in a company.
CREATE UNIQUE INDEX fund_record_number ON brant_stl.fund_record (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- A fund record's number never changes (guard_fund_record keeps every column but the state and version too).
CREATE FUNCTION brant_stl.guard_fund_record_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_stl: fund record % keeps the number it was recorded with', OLD.fund_record_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER fund_record_number_guard BEFORE UPDATE ON brant_stl.fund_record
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_fund_record_number();

-- At commit, for every fund record inserted and every opening item that names one: fund.record recorded it with its
-- number, and an opening prepayment's record — the one an opening item names, written by opening_balance.record in
-- the same transaction, after the record — has none.
CREATE FUNCTION brant_stl.check_fund_record_number(p_tenant text, p_company text, p_fund text) RETURNS void
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_number  text;
    v_opening boolean;
BEGIN
    SELECT f.number, EXISTS (SELECT 1 FROM brant_stl.opening_balance o WHERE o.tenant_id = f.tenant_id AND o.company_id = f.company_id
            AND o.fund_record_id = f.fund_record_id)
      INTO v_number, v_opening
    FROM brant_stl.fund_record f WHERE f.tenant_id = p_tenant AND f.company_id = p_company AND f.fund_record_id = p_fund;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    IF v_opening AND v_number IS NOT NULL THEN
        RAISE EXCEPTION 'brant_stl: an opening prepayment''s fund record % takes no number', p_fund USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NOT v_opening AND v_number IS NULL THEN
        RAISE EXCEPTION 'brant_stl: a fund record is recorded with its number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
END
$$;

CREATE FUNCTION brant_stl.check_fund_record_number_entry() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    PERFORM brant_stl.check_fund_record_number(NEW.tenant_id, NEW.company_id, NEW.fund_record_id);
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER fund_record_numbered AFTER INSERT ON brant_stl.fund_record
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_fund_record_number_entry();
CREATE CONSTRAINT TRIGGER opening_balance_fund_unnumbered AFTER INSERT ON brant_stl.opening_balance
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.fund_record_id IS NOT NULL)
    EXECUTE FUNCTION brant_stl.check_fund_record_number_entry();

-- Credit notes ---------------------------------------------------------------------------------------------------

ALTER TABLE brant_stl.credit_note
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One credit note per number in a company.
CREATE UNIQUE INDEX credit_note_number ON brant_stl.credit_note (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- 000009's credit note guard, with the number left to credit_note_number_guard below: it may change as the credit note
-- is decided, and is kept there.
CREATE OR REPLACE FUNCTION brant_stl.guard_credit_note() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_deciding text[] := ARRAY['status', 'version', 'decided_by_kind', 'decided_by_id', 'decide_epoch', 'decided_at', 'decision_reason',
        'updated_at', 'number'];
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status = 'requested' AND NEW.version = 1 AND EXISTS (SELECT 1 FROM brant_stl.settlement_statement s
            WHERE s.tenant_id = NEW.tenant_id AND s.company_id = NEW.company_id AND s.statement_id = NEW.statement_id AND s.kind = 'sales'
                AND s.status = 'confirmed' AND s.order_id IS NOT DISTINCT FROM NEW.order_id AND s.currency = NEW.currency
                AND s.minor_units = NEW.minor_units) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.status = 'requested' AND NEW.status IN ('confirmed', 'rejected') AND NEW.version = OLD.version + 1
            AND (to_jsonb(NEW) - v_deciding) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_deciding)
            AND (NEW.status = 'rejected' OR EXISTS (SELECT 1 FROM brant_stl.settlement_statement s WHERE s.tenant_id = NEW.tenant_id
                AND s.company_id = NEW.company_id AND s.statement_id = NEW.statement_id AND s.status = 'confirmed')) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.credit_note: a credit note is requested on a confirmed sales statement and decided once (SM-STL-CREDIT-NOTE)'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;

-- A credit note is requested without a number and takes it as it is confirmed, from requested to confirmed, and at no
-- other step; it is confirmed only with its number; a rejection takes none; the number never changes.
CREATE FUNCTION brant_stl.guard_credit_note_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.number IS NOT NULL THEN
            RAISE EXCEPTION 'brant_stl: a credit note is requested without a number and takes it as it is confirmed'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.number IS NOT NULL AND NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_stl: credit note % keeps its number', OLD.credit_note_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.status = 'requested' AND NEW.status = 'confirmed' AND NEW.number IS NULL THEN
        RAISE EXCEPTION 'brant_stl: a credit note is confirmed with its number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.number IS NULL AND NEW.number IS NOT NULL AND NOT (OLD.status = 'requested' AND NEW.status = 'confirmed') THEN
        RAISE EXCEPTION 'brant_stl: credit note % takes its number as it is confirmed', OLD.credit_note_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER credit_note_number_guard BEFORE INSERT OR UPDATE ON brant_stl.credit_note
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_credit_note_number();

-- Payable adjustments --------------------------------------------------------------------------------------------

ALTER TABLE brant_stl.payable_adjustment
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One payable adjustment per number in a company.
CREATE UNIQUE INDEX payable_adjustment_number ON brant_stl.payable_adjustment (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- 000009's adjustment guard, with the number left to payable_adjustment_number_guard below.
CREATE OR REPLACE FUNCTION brant_stl.guard_payable_adjustment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_deciding text[] := ARRAY['status', 'version', 'decided_by_kind', 'decided_by_id', 'decide_epoch', 'decided_at', 'decision_reason',
        'updated_at', 'number'];
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status = 'requested' AND NEW.version = 1 AND EXISTS (SELECT 1 FROM brant_stl.settlement_statement s
            WHERE s.tenant_id = NEW.tenant_id AND s.company_id = NEW.company_id AND s.statement_id = NEW.statement_id AND s.kind = 'purchase'
                AND s.status = 'confirmed' AND s.currency = NEW.currency AND s.minor_units = NEW.minor_units) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.status = 'requested' AND NEW.status IN ('confirmed', 'rejected') AND NEW.version = OLD.version + 1
            AND (to_jsonb(NEW) - v_deciding) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_deciding)
            AND (NEW.status = 'rejected' OR EXISTS (SELECT 1 FROM brant_stl.settlement_statement s WHERE s.tenant_id = NEW.tenant_id
                AND s.company_id = NEW.company_id AND s.statement_id = NEW.statement_id AND s.status = 'confirmed')) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.payable_adjustment: an adjustment is requested on a confirmed purchase statement and decided once (STL-INV-013)'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;

-- An adjustment is requested without a number and takes it as it is confirmed, from requested to confirmed, and at no
-- other step; it is confirmed only with its number; a rejection takes none; the number never changes.
CREATE FUNCTION brant_stl.guard_payable_adjustment_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.number IS NOT NULL THEN
            RAISE EXCEPTION 'brant_stl: a payable adjustment is requested without a number and takes it as it is confirmed'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.number IS NOT NULL AND NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_stl: payable adjustment % keeps its number', OLD.adjustment_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.status = 'requested' AND NEW.status = 'confirmed' AND NEW.number IS NULL THEN
        RAISE EXCEPTION 'brant_stl: a payable adjustment is confirmed with its number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.number IS NULL AND NEW.number IS NOT NULL AND NOT (OLD.status = 'requested' AND NEW.status = 'confirmed') THEN
        RAISE EXCEPTION 'brant_stl: payable adjustment % takes its number as it is confirmed', OLD.adjustment_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER payable_adjustment_number_guard BEFORE INSERT OR UPDATE ON brant_stl.payable_adjustment
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_payable_adjustment_number();

-- Charges --------------------------------------------------------------------------------------------------------

ALTER TABLE brant_stl.charge
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One charge per number in a company.
CREATE UNIQUE INDEX charge_number ON brant_stl.charge (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- 000006's charge guard, with the number among what its confirmation sets (kept by charge_number_guard below); a
-- bill and an allocation keep it.
CREATE OR REPLACE FUNCTION brant_stl.guard_charge() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_billing    text[] := ARRAY['status', 'version', 'source_kind', 'source_party_id', 'source_reference', 'estimate_reference',
        'estimate_minor', 'amount_minor', 'occurred_on', 'analysis_on', 'basis', 'evidence_ids', 'billed_by_kind', 'billed_by_id',
        'bill_epoch', 'billed_at', 'allocation_seq', 'updated_at'];
    v_confirming text[] := ARRAY['status', 'version', 'confirmed_by_kind', 'confirmed_by_id', 'confirm_epoch', 'confirmed_at',
        'confirm_evidence_ids', 'confirm_reason', 'updated_at', 'number'];
    v_allocating text[] := ARRAY['version', 'allocation_seq', 'updated_at'];
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status IN ('estimated', 'pending') AND NEW.version = 1 AND NEW.allocation_seq = 0
            AND NEW.billed_by_id IS NULL AND (NEW.status = 'estimated') = (NEW.estimate_minor IS NOT NULL)
            AND (NEW.estimate_minor IS NULL OR NEW.estimate_minor = NEW.amount_minor) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.version = OLD.version + 1 THEN
        IF OLD.status = 'estimated' AND NEW.status = 'pending' AND NEW.billed_by_id IS NOT NULL
                AND NEW.estimate_minor IS NOT DISTINCT FROM OLD.estimate_minor
                AND (NEW.allocation_seq = OLD.allocation_seq OR NEW.allocation_seq = 0)
                AND (NEW.allocation_seq = 0 OR NEW.amount_minor = OLD.amount_minor)
                AND (to_jsonb(NEW) - v_billing) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_billing) THEN
            RETURN NEW;
        END IF;
        IF OLD.status IN ('estimated', 'pending') AND NEW.status = 'confirmed'
                AND (to_jsonb(NEW) - v_confirming) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_confirming) THEN
            RETURN NEW;
        END IF;
        IF NEW.status = OLD.status AND NEW.allocation_seq > OLD.allocation_seq
                AND (to_jsonb(NEW) - v_allocating) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_allocating) THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'brant_stl.charge: a charge is recorded, billed, confirmed and allocated only along SM-STL-CHARGE'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;

-- A charge is recorded without a number and takes it as it is confirmed, from estimated or pending to confirmed, and
-- at no other step; it is confirmed only with its number; the number never changes.
CREATE FUNCTION brant_stl.guard_charge_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.number IS NOT NULL THEN
            RAISE EXCEPTION 'brant_stl: a charge is recorded without a number and takes it as it is confirmed'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.number IS NOT NULL AND NEW.number IS DISTINCT FROM OLD.number THEN
        RAISE EXCEPTION 'brant_stl: charge % keeps its number', OLD.charge_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.status IN ('estimated', 'pending') AND NEW.status = 'confirmed' AND NEW.number IS NULL THEN
        RAISE EXCEPTION 'brant_stl: a charge is confirmed with its number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.number IS NULL AND NEW.number IS NOT NULL AND NOT (OLD.status IN ('estimated', 'pending') AND NEW.status = 'confirmed') THEN
        RAISE EXCEPTION 'brant_stl: charge % takes its number as it is confirmed', OLD.charge_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER charge_number_guard BEFORE INSERT OR UPDATE ON brant_stl.charge
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_charge_number();
