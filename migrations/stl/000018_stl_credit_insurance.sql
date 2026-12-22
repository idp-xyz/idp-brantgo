-- STL: short-term export credit insurance (tactical model STL-AGG-CreditInsurancePolicy, STL-AGG-InsuredBuyerLimit,
-- STL-AGG-InsuranceDeclaration; STL-INV-024, STL-INV-025; Context Map R30 FUL→STL, R45 STL→FUL; WBS S8-01, CN-M06). Python
-- V0.50 has no STL.
--
-- A policy and the insurer's limit for a buyer under it are each a root with numbered entries. An entry states the
-- terms, or the insurer's end of them, from an instant on; it is only inserted. The entry that applies at an instant is
-- the latest one whose effective_from has come. New terms never take effect before they are recorded or before they are
-- valid, so what left under the terms that stood stays as it was judged and a renewal leaves the current terms alone
-- until it starts; an end takes effect when the insurer says, which may be earlier.
--
-- A credit limit whose Sinosure amount names an insured buyer limit rests on it, and so does an order's reservation under
-- that credit limit. brant_stl.guard_credit_insurance_v1 publishes CreditInsuranceGuard v1: FUL calls it in its own
-- transaction before goods leave on such an order. When the goods leave, the same function writes what they left on
-- credit under the buyer limit (insured_shipment), under the limit's row lock: two shipments cannot both take the last of
-- a limit. STL's consumer of FUL's ShipmentConfirmed then opens the shipment's declaration (insurance_declaration).
--
-- NOT VERIFIED: no insurer and no policy wording has confirmed these rules, and nothing here is sent to an insurer.

CREATE TABLE brant_stl.credit_insurance_policy (
    tenant_id         text        NOT NULL CHECK (tenant_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    company_id        text        NOT NULL CHECK (company_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    policy_id         text        NOT NULL CHECK (policy_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    policy_number     text        NOT NULL CHECK (char_length(policy_number) BETWEEN 1 AND 64),
    insurer_party_id  text        CHECK (insurer_party_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    insurer_name      text        CHECK (char_length(insurer_name) BETWEEN 1 AND 200),
    currency          text        NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units       smallint    NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    currency_revision bigint      NOT NULL CHECK (currency_revision > 0),
    row_version       bigint      NOT NULL CHECK (row_version >= 1),
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL CHECK (updated_at >= created_at),
    PRIMARY KEY (tenant_id, company_id, policy_id),
    CONSTRAINT credit_insurance_policy_number UNIQUE (tenant_id, company_id, policy_number),
    CHECK (num_nonnulls(insurer_party_id, insurer_name) = 1)
);

CREATE TABLE brant_stl.credit_insurance_policy_version (
    tenant_id               text          NOT NULL,
    company_id              text          NOT NULL,
    policy_id               text          NOT NULL,
    version                 bigint        NOT NULL CHECK (version >= 1),
    ended                   boolean       NOT NULL,
    effective_from          timestamptz   NOT NULL,
    valid_from              timestamptz,
    valid_until             timestamptz,
    commercial_percent      numeric(9,6)  CHECK (commercial_percent BETWEEN 0 AND 100),
    political_percent       numeric(9,6)  CHECK (political_percent BETWEEN 0 AND 100),
    maximum_liability_minor numeric(32,0) CHECK (maximum_liability_minor > 0),
    declare_within_days     integer       CHECK (declare_within_days BETWEEN 0 AND 3650),
    report_within_days      integer       CHECK (report_within_days BETWEEN 0 AND 3650),
    reason                  text          CHECK (char_length(reason) BETWEEN 1 AND 1000),
    evidence_ids            text[]        NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    recorded_by_kind        text          NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id          text          NOT NULL,
    record_epoch            bigint        NOT NULL CHECK (record_epoch > 0),
    recorded_at             timestamptz   NOT NULL,
    PRIMARY KEY (tenant_id, company_id, policy_id, version),
    FOREIGN KEY (tenant_id, company_id, policy_id) REFERENCES brant_stl.credit_insurance_policy (tenant_id, company_id, policy_id),
    CHECK (num_nonnulls(valid_from, valid_until, commercial_percent, political_percent, maximum_liability_minor, declare_within_days,
        report_within_days) = CASE WHEN ended THEN 0 ELSE 7 END),
    CHECK (ended OR effective_from >= recorded_at),
    CHECK (effective_from >= valid_from AND effective_from < valid_until),
    CHECK (version > 1 OR NOT ended),
    CHECK (version = 1 OR reason IS NOT NULL)
);

CREATE TABLE brant_stl.insured_buyer_limit (
    tenant_id         text        NOT NULL,
    company_id        text        NOT NULL,
    insured_limit_id  text        NOT NULL CHECK (insured_limit_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    policy_id         text        NOT NULL,
    party_id          text        NOT NULL CHECK (party_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    currency          text        NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units       smallint    NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    currency_revision bigint      NOT NULL CHECK (currency_revision > 0),
    row_version       bigint      NOT NULL CHECK (row_version >= 1),
    owner_actor_id    text        NOT NULL,
    owner_team_id     text,
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL CHECK (updated_at >= created_at),
    PRIMARY KEY (tenant_id, company_id, insured_limit_id),
    FOREIGN KEY (tenant_id, company_id, policy_id) REFERENCES brant_stl.credit_insurance_policy (tenant_id, company_id, policy_id)
);

CREATE INDEX insured_buyer_limit_party ON brant_stl.insured_buyer_limit (tenant_id, company_id, party_id);

CREATE TABLE brant_stl.insured_buyer_limit_version (
    tenant_id        text          NOT NULL,
    company_id       text          NOT NULL,
    insured_limit_id text          NOT NULL,
    version          bigint        NOT NULL CHECK (version >= 1),
    ended            boolean       NOT NULL,
    effective_from   timestamptz   NOT NULL,
    valid_from       timestamptz,
    valid_until      timestamptz,
    approved_minor   numeric(32,0) CHECK (approved_minor > 0),
    max_term_days    integer       CHECK (max_term_days BETWEEN 0 AND 3650),
    payment_modes    text[]        CHECK (cardinality(payment_modes) BETWEEN 1 AND 4 AND payment_modes <@ ARRAY['open_account',
                                       'documents_against_acceptance', 'documents_against_payment', 'letter_of_credit']),
    approval_number  text          CHECK (char_length(approval_number) BETWEEN 1 AND 64),
    conditions       text          CHECK (char_length(conditions) BETWEEN 1 AND 1000),
    reason           text          CHECK (char_length(reason) BETWEEN 1 AND 1000),
    evidence_ids     text[]        NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    recorded_by_kind text          NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id   text          NOT NULL,
    record_epoch     bigint        NOT NULL CHECK (record_epoch > 0),
    recorded_at      timestamptz   NOT NULL,
    PRIMARY KEY (tenant_id, company_id, insured_limit_id, version),
    FOREIGN KEY (tenant_id, company_id, insured_limit_id)
        REFERENCES brant_stl.insured_buyer_limit (tenant_id, company_id, insured_limit_id),
    CHECK (num_nonnulls(valid_from, valid_until, approved_minor, max_term_days, payment_modes, approval_number)
        = CASE WHEN ended THEN 0 ELSE 6 END),
    CHECK (NOT ended OR conditions IS NULL),
    CHECK (ended OR effective_from >= recorded_at),
    CHECK (effective_from >= valid_from AND effective_from < valid_until),
    CHECK (version > 1 OR NOT ended),
    CHECK (version = 1 OR reason IS NOT NULL)
);

-- A root is inserted at version 1 and moves by one with each entry; who the insurer or the buyer is, the policy number
-- and the currency never change. Entries, and what a shipment left on credit, are only inserted. Nothing is deleted.
CREATE FUNCTION brant_stl.guard_insurance_root() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_moving text[] := ARRAY['row_version', 'updated_at'];
BEGIN
    IF (TG_OP = 'INSERT' AND NEW.row_version = 1) OR (TG_OP = 'UPDATE' AND NEW.row_version = OLD.row_version + 1
            AND (to_jsonb(NEW) - v_moving) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_moving)) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.%: a root moves only by the entry it takes', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER credit_insurance_policy_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.credit_insurance_policy
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_insurance_root();
CREATE TRIGGER insured_buyer_limit_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.insured_buyer_limit
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_insurance_root();

CREATE FUNCTION brant_stl.guard_insurance_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'brant_stl.%: what is recorded never changes', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER credit_insurance_policy_version_guard BEFORE UPDATE OR DELETE ON brant_stl.credit_insurance_policy_version
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_insurance_entry();
CREATE TRIGGER insured_buyer_limit_version_guard BEFORE UPDATE OR DELETE ON brant_stl.insured_buyer_limit_version
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_insurance_entry();

-- At commit, a root's version counts its entries, which are numbered from 1 without a gap.
CREATE FUNCTION brant_stl.check_insurance_root() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_version bigint;
    v_count   bigint;
    v_last    bigint;
BEGIN
    IF TG_TABLE_NAME IN ('credit_insurance_policy', 'credit_insurance_policy_version') THEN
        SELECT r.row_version, count(e.version), max(e.version) INTO v_version, v_count, v_last FROM brant_stl.credit_insurance_policy r
        LEFT JOIN brant_stl.credit_insurance_policy_version e USING (tenant_id, company_id, policy_id)
        WHERE r.tenant_id = NEW.tenant_id AND r.company_id = NEW.company_id AND r.policy_id = NEW.policy_id GROUP BY r.row_version;
    ELSE
        SELECT r.row_version, count(e.version), max(e.version) INTO v_version, v_count, v_last FROM brant_stl.insured_buyer_limit r
        LEFT JOIN brant_stl.insured_buyer_limit_version e USING (tenant_id, company_id, insured_limit_id)
        WHERE r.tenant_id = NEW.tenant_id AND r.company_id = NEW.company_id AND r.insured_limit_id = NEW.insured_limit_id GROUP BY r.row_version;
    END IF;
    IF v_count IS DISTINCT FROM v_version OR v_last IS DISTINCT FROM v_version THEN
        RAISE EXCEPTION 'brant_stl.%: a root holds one entry for each of its versions', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER credit_insurance_policy_entries AFTER INSERT OR UPDATE ON brant_stl.credit_insurance_policy
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_insurance_root();
CREATE CONSTRAINT TRIGGER credit_insurance_policy_version_root AFTER INSERT ON brant_stl.credit_insurance_policy_version
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_insurance_root();
CREATE CONSTRAINT TRIGGER insured_buyer_limit_entries AFTER INSERT OR UPDATE ON brant_stl.insured_buyer_limit
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_insurance_root();
CREATE CONSTRAINT TRIGGER insured_buyer_limit_version_root AFTER INSERT ON brant_stl.insured_buyer_limit_version
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_insurance_root();

-- The credit limit and the reservation that rest on a buyer limit ----------------------------------------------------
--
-- A reservation takes the buyer limit of the credit limit version it was made under, and when the order is in another
-- currency the credit rate it was converted at. Both guard triggers compare every column that does not move, so neither
-- changes afterwards.

ALTER TABLE brant_stl.credit_limit_request
    ADD COLUMN insured_limit_id text,
    ADD CONSTRAINT credit_limit_request_insured_fkey FOREIGN KEY (tenant_id, company_id, insured_limit_id)
        REFERENCES brant_stl.insured_buyer_limit (tenant_id, company_id, insured_limit_id),
    ADD CONSTRAINT credit_limit_request_insured_check CHECK (insured_limit_id IS NULL OR sinosure_minor IS NOT NULL);

ALTER TABLE brant_stl.credit_reservation
    ADD COLUMN insured_limit_id text,
    ADD COLUMN insured_rate     numeric(24,12) CHECK (insured_rate > 0),
    ADD CONSTRAINT credit_reservation_insured_fkey FOREIGN KEY (tenant_id, company_id, insured_limit_id)
        REFERENCES brant_stl.insured_buyer_limit (tenant_id, company_id, insured_limit_id),
    ADD CONSTRAINT credit_reservation_insured_check CHECK ((insured_rate IS NOT NULL) = (insured_limit_id IS NOT NULL AND currency <> limit_currency));

-- What a shipment left on credit under a buyer limit -----------------------------------------------------------------
--
-- before_minor and after_minor are what the order's goods have left on its stages on credit without and with this
-- shipment, in the order's currency; on_credit_minor is the part between them that no payment had covered when the goods
-- left. rate converts the order's currency into the buyer limit's. documents_secured says that the order's stages held
-- by its documents were not counted as credit (its reservation holds them as secured).

CREATE TABLE brant_stl.insured_shipment (
    tenant_id         text           NOT NULL,
    company_id        text           NOT NULL,
    shipment_id       text           NOT NULL CHECK (shipment_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    order_id          text           NOT NULL,
    order_revision    bigint         NOT NULL,
    party_id          text           NOT NULL,
    insured_limit_id  text           NOT NULL,
    limit_version     bigint         NOT NULL,
    policy_id         text           NOT NULL,
    policy_version    bigint         NOT NULL,
    currency          text           NOT NULL,
    minor_units       smallint       NOT NULL,
    before_minor      numeric(32,0)  NOT NULL CHECK (before_minor >= 0),
    after_minor       numeric(32,0)  NOT NULL,
    on_credit_minor   numeric(32,0)  NOT NULL CHECK (on_credit_minor > 0 AND on_credit_minor <= after_minor - before_minor),
    documents_secured boolean        NOT NULL,
    limit_currency    text           NOT NULL,
    limit_minor_units smallint       NOT NULL,
    rate              numeric(24,12) CHECK (rate > 0),
    shipped_at        timestamptz    NOT NULL,
    PRIMARY KEY (tenant_id, company_id, shipment_id),
    FOREIGN KEY (tenant_id, company_id, insured_limit_id, limit_version)
        REFERENCES brant_stl.insured_buyer_limit_version (tenant_id, company_id, insured_limit_id, version),
    FOREIGN KEY (tenant_id, company_id, policy_id, policy_version)
        REFERENCES brant_stl.credit_insurance_policy_version (tenant_id, company_id, policy_id, version),
    CHECK ((rate IS NULL) = (currency = limit_currency))
);

CREATE INDEX insured_shipment_limit ON brant_stl.insured_shipment (tenant_id, company_id, insured_limit_id);
CREATE INDEX insured_shipment_order ON brant_stl.insured_shipment (tenant_id, company_id, order_id);
CREATE TRIGGER insured_shipment_guard BEFORE UPDATE OR DELETE ON brant_stl.insured_shipment
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_insurance_entry();

-- Whether a payment stage leaves goods on credit: due after shipment or invoice, and not one the order's reservation
-- holds as secured by its documents.
CREATE FUNCTION brant_stl.stage_on_credit(p_trigger text, p_release_control text, p_documents_secured boolean) RETURNS boolean
    LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT p_trigger IN ('after_shipment', 'after_invoice') AND NOT (p_documents_secured AND p_release_control = 'documents')
$$;

-- What goods worth p_shipped_minor leave on credit of an order: they fill its payment stages in plan order, what exceeds
-- the plan falling due with the last stage, exactly as settlement.confirm schedules a statement of the same goods.
CREATE FUNCTION brant_stl.shipped_on_credit(p_tenant text, p_company text, p_order_id text, p_order_revision bigint, p_documents_secured boolean,
        p_shipped_minor numeric) RETURNS numeric LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT coalesce(sum(greatest(CASE WHEN s.last THEN p_shipped_minor ELSE least(p_shipped_minor, s.below + s.amount_minor) END - s.below, 0))
        FILTER (WHERE brant_stl.stage_on_credit(s.stage_trigger, s.release_control, p_documents_secured)), 0)
    FROM (SELECT o.stage_trigger, o.release_control, o.amount_minor, sum(o.amount_minor) OVER (ORDER BY o.seq) - o.amount_minor AS below,
              o.seq = max(o.seq) OVER () AS last
          FROM brant_stl.order_account_stage o WHERE o.tenant_id = p_tenant AND o.company_id = p_company AND o.order_id = p_order_id
              AND o.order_revision = p_order_revision) s
$$;

-- What stands paid (or credited by a credit note) on an order's stages on credit. A stage is the same stage at every
-- revision of the order's account; an installment beyond the plan belongs to the last stage of the revision it was
-- scheduled at.
CREATE FUNCTION brant_stl.credit_stages_paid(p_tenant text, p_company text, p_order_id text, p_documents_secured boolean) RETURNS numeric
    LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT coalesce(sum(a.amount_minor), 0) FROM brant_stl.application a
    WHERE a.tenant_id = p_tenant AND a.company_id = p_company AND a.order_id = p_order_id AND a.status = 'applied' AND EXISTS (
        SELECT 1 FROM brant_stl.order_account_stage s
        WHERE s.tenant_id = a.tenant_id AND s.company_id = a.company_id AND s.order_id = a.order_id
            AND brant_stl.stage_on_credit(s.stage_trigger, s.release_control, p_documents_secured)
            AND CASE WHEN a.stage_id IS NOT NULL THEN s.stage_id = a.stage_id
                ELSE s.order_revision = a.order_revision AND s.seq = (SELECT max(l.seq) FROM brant_stl.order_account_stage l
                    WHERE l.tenant_id = a.tenant_id AND l.company_id = a.company_id AND l.order_id = a.order_id
                        AND l.order_revision = a.order_revision) END)
$$;

-- p_minor of one currency in another at p_rate (NULL: the same currency), HALF_UP to the other's minor units once.
CREATE FUNCTION brant_stl.converted_minor(p_minor numeric, p_minor_units smallint, p_rate numeric, p_to_minor_units smallint) RETURNS numeric
    LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT CASE WHEN p_rate IS NULL THEN p_minor ELSE round(p_minor * p_rate * power(10::numeric, p_to_minor_units - p_minor_units)) END
$$;

-- What is still open of what each shipment left on credit under a buyer limit, in the order's currency and in the
-- limit's. An order's payments cover its earliest goods first, as settlement applies them.
CREATE FUNCTION brant_stl.insured_open(p_tenant text, p_company text, p_insured_limit_id text)
    RETURNS TABLE (shipment_id text, open_minor numeric, limit_open_minor numeric)
    LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT i.shipment_id, o.open_minor, brant_stl.converted_minor(o.open_minor, i.minor_units, i.rate, i.limit_minor_units)
    FROM brant_stl.insured_shipment i
    CROSS JOIN LATERAL (SELECT greatest(i.after_minor - greatest(i.before_minor,
        brant_stl.credit_stages_paid(i.tenant_id, i.company_id, i.order_id, i.documents_secured)), 0) AS open_minor) o
    WHERE i.tenant_id = p_tenant AND i.company_id = p_company AND i.insured_limit_id = p_insured_limit_id
$$;

-- Where a policy or a buyer limit stands at an instant, by the entry that applies then (p_ended NULL: none does yet).
CREATE FUNCTION brant_stl.insurance_state(p_ended boolean, p_valid_until timestamptz, p_at timestamptz) RETURNS text
    LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT CASE WHEN p_ended IS NULL THEN 'not_yet_valid' WHEN p_ended THEN 'ended' WHEN p_at >= p_valid_until THEN 'expired' ELSE 'in_force' END
$$;

-- CreditInsuranceGuard v1 (Context Map R45, STL→FUL with guardLock): whether shipment p_shipment_id of an order may leave
-- as far as the insurer's limit for the buyer goes. Always one row in the caller's scope. p_before_minor is what the
-- order's other confirmed shipments are worth and p_amount_minor what this one is, in minor units of the order's currency,
-- both as FUL's ShipmentLineRef v1 states them; without them an insured order answers amounts_required and any other
-- order what it would answer with them. p_confirm says that the goods leave now: what they leave on credit is then
-- written. See internal/contexts/stl/api/insuranceguard.go.
CREATE FUNCTION brant_stl.guard_credit_insurance_v1(p_order_id text, p_order_revision bigint, p_shipment_id text, p_before_minor numeric,
        p_amount_minor numeric, p_confirm boolean, p_at timestamptz)
    RETURNS TABLE (status text, insured_limit_id text, limit_version bigint, policy_id text, policy_version bigint, state text, stage_id text,
                   stage_days integer, max_term_days integer, currency text, minor_units smallint, on_credit_minor numeric, limit_currency text,
                   limit_minor_units smallint, approved_minor numeric, open_minor numeric, share_minor numeric, code text)
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    c_blocked CONSTANT text := 'COMMERCIAL_RELEASE_BLOCKED';
    v_tenant  text := pg_catalog.current_setting('app.tenant_id', true);
    v_company text := pg_catalog.current_setting('app.company_id', true);
    v_r       record;
    v_named   record;
    v_limit   record;
    v_policy  record;
    v_terms   record;
    v_secured boolean;
    v_before  numeric;
    v_after   numeric;
    v_rate    numeric;
BEGIN
    IF p_order_id IS NULL OR p_order_revision IS NULL OR p_shipment_id IS NULL OR p_confirm IS NULL OR p_at IS NULL
            OR (p_before_minor IS NULL) <> (p_amount_minor IS NULL) THEN
        RAISE EXCEPTION 'brant_stl.guard_credit_insurance_v1: order_id, order_revision, shipment_id, confirm and at are required, and both amounts or none'
            USING ERRCODE = 'null_value_not_allowed';
    END IF;
    IF p_before_minor < 0 OR p_amount_minor < 0 OR p_before_minor <> trunc(p_before_minor) OR p_amount_minor <> trunc(p_amount_minor) THEN
        RAISE EXCEPTION 'brant_stl.guard_credit_insurance_v1: the amounts are whole numbers of minor units, not negative'
            USING ERRCODE = 'invalid_parameter_value';
    END IF;
    -- The reservation that holds the order's credit: the revision's own, or while an amendment is on its way to STL the
    -- one before it.
    SELECT r.party_id, r.currency, r.minor_units, r.limit_currency, r.secured_minor, r.insured_limit_id, r.insured_rate INTO v_r
    FROM brant_stl.credit_reservation r
    WHERE r.tenant_id = v_tenant AND r.company_id = v_company AND r.order_id = p_order_id AND r.order_revision <= p_order_revision
        AND r.status IN ('reserved', 'consumed')
    ORDER BY r.order_revision DESC LIMIT 1;
    IF NOT FOUND OR v_r.insured_limit_id IS NULL THEN
        status := 'not_insured';
        RETURN NEXT;
        RETURN;
    END IF;
    insured_limit_id := v_r.insured_limit_id;
    -- The customer's credit limit in force now says what its open credit rests on: another buyer limit, or none.
    SELECT q.insured_limit_id INTO v_named FROM brant_stl.credit_limit_version v
    JOIN brant_stl.credit_limit_request q ON q.tenant_id = v.tenant_id AND q.company_id = v.company_id AND q.request_id = v.request_id
    WHERE v.tenant_id = v_tenant AND v.company_id = v_company AND v.party_id = v_r.party_id AND v.valid_from <= p_at AND v.valid_until > p_at
    ORDER BY v.version DESC LIMIT 1;
    IF FOUND AND v_named.insured_limit_id IS NULL THEN
        status := 'own_risk';
        RETURN NEXT;
        RETURN;
    END IF;
    SELECT l.insured_limit_id, l.policy_id, l.currency, l.minor_units INTO v_limit FROM brant_stl.insured_buyer_limit l
    WHERE l.tenant_id = v_tenant AND l.company_id = v_company
        AND l.insured_limit_id = coalesce(v_named.insured_limit_id, v_r.insured_limit_id);
    insured_limit_id := v_limit.insured_limit_id;
    policy_id := v_limit.policy_id;
    currency := v_r.currency;
    minor_units := v_r.minor_units;
    limit_currency := v_limit.currency;
    limit_minor_units := v_limit.minor_units;
    code := c_blocked;
    IF p_amount_minor IS NULL THEN
        status := 'amounts_required';
        RETURN NEXT;
        RETURN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM brant_stl.order_account_stage s WHERE s.tenant_id = v_tenant AND s.company_id = v_company
            AND s.order_id = p_order_id AND s.order_revision = p_order_revision) THEN
        status := 'no_account';
        RETURN NEXT;
        RETURN;
    END IF;
    -- The policy, then the buyer limit: its row lock makes the shipments under it take their share one after the other,
    -- and an end recorded meanwhile come before or after them. It is NO KEY, so a reservation that names the limit does not
    -- wait for the goods to leave: FUL may next ask for the same order's reservation (guard_over_shipment_credit_v1).
    PERFORM 1 FROM brant_stl.credit_insurance_policy p
    WHERE p.tenant_id = v_tenant AND p.company_id = v_company AND p.policy_id = v_limit.policy_id FOR SHARE;
    PERFORM 1 FROM brant_stl.insured_buyer_limit l
    WHERE l.tenant_id = v_tenant AND l.company_id = v_company AND l.insured_limit_id = v_limit.insured_limit_id FOR NO KEY UPDATE;
    v_secured := v_r.secured_minor > 0;
    -- An amendment may have changed the plan since the last shipment: what the earlier ones were counted for stands.
    v_before := greatest(brant_stl.shipped_on_credit(v_tenant, v_company, p_order_id, p_order_revision, v_secured, p_before_minor),
        (SELECT coalesce(max(i.after_minor), 0) FROM brant_stl.insured_shipment i
            WHERE i.tenant_id = v_tenant AND i.company_id = v_company AND i.order_id = p_order_id));
    v_after := greatest(v_before,
        brant_stl.shipped_on_credit(v_tenant, v_company, p_order_id, p_order_revision, v_secured, p_before_minor + p_amount_minor));
    on_credit_minor := greatest(v_after - greatest(v_before, brant_stl.credit_stages_paid(v_tenant, v_company, p_order_id, v_secured)), 0);
    IF on_credit_minor = 0 THEN
        status := 'nothing_on_credit';
        code := NULL;
        RETURN NEXT;
        RETURN;
    END IF;
    SELECT e.version, e.ended, e.valid_until INTO v_policy FROM brant_stl.credit_insurance_policy_version e
    WHERE e.tenant_id = v_tenant AND e.company_id = v_company AND e.policy_id = v_limit.policy_id AND e.effective_from <= p_at
    ORDER BY e.version DESC LIMIT 1;
    SELECT e.version, e.ended, e.valid_until, e.approved_minor, e.max_term_days INTO v_terms FROM brant_stl.insured_buyer_limit_version e
    WHERE e.tenant_id = v_tenant AND e.company_id = v_company AND e.insured_limit_id = v_limit.insured_limit_id AND e.effective_from <= p_at
    ORDER BY e.version DESC LIMIT 1;
    policy_version := v_policy.version;
    limit_version := v_terms.version;
    approved_minor := v_terms.approved_minor;
    max_term_days := v_terms.max_term_days;
    status := 'policy_not_in_force';
    state := brant_stl.insurance_state(v_policy.ended, v_policy.valid_until, p_at);
    IF state = 'in_force' THEN
        status := 'limit_not_in_force';
        state := brant_stl.insurance_state(v_terms.ended, v_terms.valid_until, p_at);
    END IF;
    IF state <> 'in_force' THEN
        RETURN NEXT;
        RETURN;
    END IF;
    SELECT s.stage_id, s.days INTO stage_id, stage_days FROM brant_stl.order_account_stage s
    WHERE s.tenant_id = v_tenant AND s.company_id = v_company AND s.order_id = p_order_id AND s.order_revision = p_order_revision
        AND s.amount_minor > 0 AND s.days > v_terms.max_term_days AND brant_stl.stage_on_credit(s.stage_trigger, s.release_control, v_secured)
    ORDER BY s.days DESC, s.seq LIMIT 1;
    IF FOUND THEN
        status := 'term_too_long';
        RETURN NEXT;
        RETURN;
    END IF;
    -- The rate the order's credit was reserved at. A credit limit moved to a third currency since then left none.
    IF v_r.currency <> v_limit.currency THEN
        IF v_r.limit_currency <> v_limit.currency THEN
            status := 'no_rate';
            RETURN NEXT;
            RETURN;
        END IF;
        v_rate := v_r.insured_rate;
    END IF;
    share_minor := brant_stl.converted_minor(on_credit_minor, v_r.minor_units, v_rate, v_limit.minor_units);
    SELECT coalesce(sum(o.limit_open_minor), 0) INTO open_minor
    FROM brant_stl.insured_open(v_tenant, v_company, v_limit.insured_limit_id) o;
    IF open_minor + share_minor > v_terms.approved_minor THEN
        status := 'limit_used_up';
        RETURN NEXT;
        RETURN;
    END IF;
    IF p_confirm THEN
        INSERT INTO brant_stl.insured_shipment (tenant_id, company_id, shipment_id, order_id, order_revision, party_id, insured_limit_id,
            limit_version, policy_id, policy_version, currency, minor_units, before_minor, after_minor, on_credit_minor, documents_secured,
            limit_currency, limit_minor_units, rate, shipped_at)
        VALUES (v_tenant, v_company, p_shipment_id, p_order_id, p_order_revision, v_r.party_id, v_limit.insured_limit_id, v_terms.version,
            v_limit.policy_id, v_policy.version, v_r.currency, v_r.minor_units, v_before, v_after, on_credit_minor, v_secured, v_limit.currency,
            v_limit.minor_units, v_rate, p_at);
    END IF;
    status := 'within_limit';
    code := NULL;
    RETURN NEXT;
END
$$;

REVOKE ALL ON FUNCTION brant_stl.guard_credit_insurance_v1(text, bigint, text, numeric, numeric, boolean, timestamptz) FROM PUBLIC;

-- Shipment declarations ----------------------------------------------------------------------------------------------
--
-- One for each insured shipment, opened by STL's consumer of FUL's confirmation. shipped_on, declare_by and overdue_from
-- (the first instant after declare_by) are days of the company's time zone when it was opened. A declaration's entries are
-- only inserted; the latest says what was declared.

CREATE TABLE brant_stl.insurance_declaration (
    tenant_id         text        NOT NULL,
    company_id        text        NOT NULL,
    shipment_id       text        NOT NULL,
    status            text        NOT NULL CHECK (status IN ('open', 'declared', 'dismissed')),
    row_version       bigint      NOT NULL CHECK (row_version >= 1),
    time_zone         text        NOT NULL CHECK (char_length(time_zone) BETWEEN 1 AND 64),
    shipped_on        date        NOT NULL,
    declare_by        date        NOT NULL CHECK (declare_by >= shipped_on),
    overdue_from      timestamptz NOT NULL,
    owner_actor_id    text        NOT NULL,
    owner_team_id     text,
    opened_by_kind    text        NOT NULL CHECK (opened_by_kind = 'system'),
    opened_by_id      text        NOT NULL,
    open_epoch        bigint      NOT NULL CHECK (open_epoch > 0),
    opened_at         timestamptz NOT NULL,
    dismissed_by_kind text        CHECK (dismissed_by_kind = 'human'),
    dismissed_by_id   text,
    dismiss_epoch     bigint      CHECK (dismiss_epoch > 0),
    dismissed_at      timestamptz,
    dismiss_reason    text        CHECK (char_length(dismiss_reason) BETWEEN 1 AND 1000),
    dismiss_evidence  text[]      CHECK (cardinality(dismiss_evidence) BETWEEN 1 AND 20),
    updated_at        timestamptz NOT NULL CHECK (updated_at >= opened_at),
    PRIMARY KEY (tenant_id, company_id, shipment_id),
    FOREIGN KEY (tenant_id, company_id, shipment_id) REFERENCES brant_stl.insured_shipment (tenant_id, company_id, shipment_id),
    CHECK (num_nonnulls(dismissed_by_kind, dismissed_by_id, dismiss_epoch, dismissed_at, dismiss_reason, dismiss_evidence)
        = CASE WHEN status = 'dismissed' THEN 6 ELSE 0 END)
);

CREATE INDEX insurance_declaration_due ON brant_stl.insurance_declaration (tenant_id, company_id, declare_by) WHERE status = 'open';
CREATE INDEX insurance_declaration_listing ON brant_stl.insurance_declaration (tenant_id, company_id, updated_at DESC, shipment_id DESC);

CREATE TABLE brant_stl.insurance_declaration_version (
    tenant_id          text          NOT NULL,
    company_id         text          NOT NULL,
    shipment_id        text          NOT NULL,
    version            bigint        NOT NULL CHECK (version >= 1),
    declared_on        date          NOT NULL,
    declaration_number text          NOT NULL CHECK (char_length(declaration_number) BETWEEN 1 AND 64),
    amount_minor       numeric(32,0) NOT NULL CHECK (amount_minor > 0),
    reason             text          CHECK (char_length(reason) BETWEEN 1 AND 1000),
    evidence_ids       text[]        NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    recorded_by_kind   text          NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id     text          NOT NULL,
    record_epoch       bigint        NOT NULL CHECK (record_epoch > 0),
    recorded_at        timestamptz   NOT NULL,
    PRIMARY KEY (tenant_id, company_id, shipment_id, version),
    FOREIGN KEY (tenant_id, company_id, shipment_id) REFERENCES brant_stl.insurance_declaration (tenant_id, company_id, shipment_id),
    CHECK ((version = 1) = (reason IS NULL))
);
CREATE TRIGGER insurance_declaration_version_guard BEFORE UPDATE OR DELETE ON brant_stl.insurance_declaration_version
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_insurance_entry();

-- A declaration is inserted open at version 1 and moves one version at a time along SM-STL-INSURANCE-DECLARATION: declared,
-- then corrected; or dismissed, which is final. What it was opened from never changes. A dismissal is by another person
-- than the one who recorded the buyer limit the goods left under (independence row insurance_declaration.dismiss).
CREATE FUNCTION brant_stl.guard_insurance_declaration() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_moving text[] := ARRAY['status', 'row_version', 'updated_at', 'dismissed_by_kind', 'dismissed_by_id', 'dismiss_epoch', 'dismissed_at',
        'dismiss_reason', 'dismiss_evidence'];
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status = 'open' AND NEW.row_version = 1 THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.row_version = OLD.row_version + 1
            AND (OLD.status, NEW.status) IN (('open', 'declared'), ('declared', 'declared'), ('open', 'dismissed'))
            AND (to_jsonb(NEW) - v_moving) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_moving)
            AND (NEW.status <> 'dismissed' OR NOT EXISTS (SELECT 1 FROM brant_stl.insured_shipment i
                JOIN brant_stl.insured_buyer_limit_version e ON e.tenant_id = i.tenant_id AND e.company_id = i.company_id
                    AND e.insured_limit_id = i.insured_limit_id AND e.version = i.limit_version
                WHERE i.tenant_id = NEW.tenant_id AND i.company_id = NEW.company_id AND i.shipment_id = NEW.shipment_id
                    AND e.recorded_by_id = NEW.dismissed_by_id)) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.insurance_declaration: a declaration moves only along SM-STL-INSURANCE-DECLARATION'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER insurance_declaration_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.insurance_declaration
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_insurance_declaration();

-- At commit, a declaration's version counts its entries and its dismissal, and it is declared exactly when it has one.
CREATE FUNCTION brant_stl.check_insurance_declaration() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_d     record;
    v_count bigint;
    v_last  bigint;
BEGIN
    SELECT d.status, d.row_version INTO v_d FROM brant_stl.insurance_declaration d
    WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id AND d.shipment_id = NEW.shipment_id;
    SELECT count(*), coalesce(max(e.version), 0) INTO v_count, v_last FROM brant_stl.insurance_declaration_version e
    WHERE e.tenant_id = NEW.tenant_id AND e.company_id = NEW.company_id AND e.shipment_id = NEW.shipment_id;
    IF v_count <> v_last OR (v_d.status = 'declared') <> (v_count > 0)
            OR v_d.row_version <> 1 + v_count + (CASE WHEN v_d.status = 'dismissed' THEN 1 ELSE 0 END) THEN
        RAISE EXCEPTION 'brant_stl.insurance_declaration: % does not hold the declarations it states', NEW.shipment_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER insurance_declaration_entries AFTER INSERT OR UPDATE ON brant_stl.insurance_declaration
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_insurance_declaration();
CREATE CONSTRAINT TRIGGER insurance_declaration_version_root AFTER INSERT ON brant_stl.insurance_declaration_version
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_insurance_declaration();

-- Row-level security: every table on app.tenant_id and app.company_id ---------------------------------------------

ALTER TABLE brant_stl.credit_insurance_policy ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.credit_insurance_policy FORCE ROW LEVEL SECURITY;
CREATE POLICY credit_insurance_policy_scope ON brant_stl.credit_insurance_policy
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.credit_insurance_policy_version ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.credit_insurance_policy_version FORCE ROW LEVEL SECURITY;
CREATE POLICY credit_insurance_policy_version_scope ON brant_stl.credit_insurance_policy_version
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.insured_buyer_limit ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.insured_buyer_limit FORCE ROW LEVEL SECURITY;
CREATE POLICY insured_buyer_limit_scope ON brant_stl.insured_buyer_limit
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.insured_buyer_limit_version ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.insured_buyer_limit_version FORCE ROW LEVEL SECURITY;
CREATE POLICY insured_buyer_limit_version_scope ON brant_stl.insured_buyer_limit_version
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.insured_shipment ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.insured_shipment FORCE ROW LEVEL SECURITY;
CREATE POLICY insured_shipment_scope ON brant_stl.insured_shipment
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.insurance_declaration ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.insurance_declaration FORCE ROW LEVEL SECURITY;
CREATE POLICY insurance_declaration_scope ON brant_stl.insurance_declaration
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.insurance_declaration_version ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.insurance_declaration_version FORCE ROW LEVEL SECURITY;
CREATE POLICY insurance_declaration_version_scope ON brant_stl.insurance_declaration_version
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
