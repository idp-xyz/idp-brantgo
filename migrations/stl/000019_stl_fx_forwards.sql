-- STL: forward exchange contracts (tactical model STL-AGG-FxForward, SM-STL-FX-FORWARD; STL-INV-026, STL-INV-027; WBS S8-01,
-- CN-M06). Python V0.50 has no STL.
--
-- A forward is a contract with a bank to sell an amount of one currency for another at a rate fixed today, delivered on a
-- day inside a window. Its terms never change. A delivery is an fx_conversion fund record that names the contract: at the
-- contract's rate, between its currencies, with a value date inside the window. What is left of a contract is its amount
-- less the deliveries that stand and what was closed out with the bank, so a reversed conversion gives its amount back.
-- The orders a contract hedges are lists with a version of their own: each states all of them.
--
-- NOT VERIFIED: no bank has confirmed these rules, and nothing here is sent to a bank.

CREATE TABLE brant_stl.fx_forward (
    tenant_id                text           NOT NULL CHECK (tenant_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    company_id               text           NOT NULL CHECK (company_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    forward_id               text           NOT NULL CHECK (forward_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    contract_number          text           NOT NULL CHECK (char_length(contract_number) BETWEEN 1 AND 64),
    bank_account_id          text           CHECK (bank_account_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    bank_account_revision    bigint         CHECK (bank_account_revision > 0),
    bank_name                text           CHECK (char_length(bank_name) BETWEEN 1 AND 200),
    sold_currency            text           NOT NULL CHECK (sold_currency ~ '^[A-Z]{3}$'),
    sold_minor_units         smallint       NOT NULL CHECK (sold_minor_units BETWEEN 0 AND 4),
    sold_currency_revision   bigint         NOT NULL CHECK (sold_currency_revision > 0),
    sold_minor               numeric(32,0)  NOT NULL CHECK (sold_minor > 0),
    bought_currency          text           NOT NULL CHECK (bought_currency ~ '^[A-Z]{3}$'),
    bought_minor_units       smallint       NOT NULL CHECK (bought_minor_units BETWEEN 0 AND 4),
    bought_currency_revision bigint         NOT NULL CHECK (bought_currency_revision > 0),
    rate                     numeric(18,10) NOT NULL CHECK (rate > 0),
    trade_date               date           NOT NULL,
    deliver_from             date           NOT NULL,
    deliver_until            date           NOT NULL,
    time_zone                text           NOT NULL CHECK (char_length(time_zone) BETWEEN 1 AND 64),
    evidence_ids             text[]         NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    row_version              bigint         NOT NULL CHECK (row_version >= 1),
    owner_actor_id           text           NOT NULL,
    owner_team_id            text,
    recorded_by_kind         text           NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id           text           NOT NULL,
    record_epoch             bigint         NOT NULL CHECK (record_epoch > 0),
    recorded_at              timestamptz    NOT NULL,
    updated_at               timestamptz    NOT NULL CHECK (updated_at >= recorded_at),
    PRIMARY KEY (tenant_id, company_id, forward_id),
    CHECK (num_nonnulls(bank_account_id, bank_name) = 1 AND (bank_account_id IS NULL) = (bank_account_revision IS NULL)),
    CHECK (sold_currency <> bought_currency),
    CHECK (trade_date <= deliver_from AND deliver_from <= deliver_until),
    CHECK (owner_actor_id = recorded_by_id)
);

-- A bank gives a contract number once.
CREATE UNIQUE INDEX fx_forward_contract ON brant_stl.fx_forward (tenant_id, company_id, coalesce(bank_account_id, ''), coalesce(bank_name, ''),
    contract_number);

CREATE INDEX fx_forward_listing ON brant_stl.fx_forward (tenant_id, company_id, updated_at DESC, forward_id DESC);

CREATE TABLE brant_stl.fx_forward_assignment (
    tenant_id        text        NOT NULL,
    company_id       text        NOT NULL,
    forward_id       text        NOT NULL,
    version          integer     NOT NULL CHECK (version >= 1),
    order_count      integer     NOT NULL CHECK (order_count BETWEEN 0 AND 50),
    reason           text        CHECK (char_length(reason) BETWEEN 1 AND 1000),
    assigned_by_kind text        NOT NULL CHECK (assigned_by_kind = 'human'),
    assigned_by_id   text        NOT NULL,
    assign_epoch     bigint      NOT NULL CHECK (assign_epoch > 0),
    assigned_at      timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, forward_id, version),
    FOREIGN KEY (tenant_id, company_id, forward_id) REFERENCES brant_stl.fx_forward (tenant_id, company_id, forward_id)
);

CREATE TABLE brant_stl.fx_forward_order (
    tenant_id    text          NOT NULL,
    company_id   text          NOT NULL,
    forward_id   text          NOT NULL,
    version      integer       NOT NULL,
    order_id     text          NOT NULL CHECK (order_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    amount_minor numeric(32,0) NOT NULL CHECK (amount_minor > 0),
    PRIMARY KEY (tenant_id, company_id, forward_id, version, order_id),
    FOREIGN KEY (tenant_id, company_id, forward_id, version)
        REFERENCES brant_stl.fx_forward_assignment (tenant_id, company_id, forward_id, version)
);

CREATE INDEX fx_forward_order_order ON brant_stl.fx_forward_order (tenant_id, company_id, order_id);

-- What was closed out with the bank instead of being delivered: gain_loss_minor is the bank's settlement in the bought
-- currency, above zero what it paid the company. More than one only after a delivery was reversed.
CREATE TABLE brant_stl.fx_forward_close_out (
    tenant_id       text          NOT NULL,
    company_id      text          NOT NULL,
    forward_id      text          NOT NULL,
    seq             integer       NOT NULL CHECK (seq >= 1),
    amount_minor    numeric(32,0) NOT NULL CHECK (amount_minor > 0),
    gain_loss_minor numeric(32,0) NOT NULL,
    reason          text          NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 1000),
    evidence_ids    text[]        NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    closed_by_kind  text          NOT NULL CHECK (closed_by_kind = 'human'),
    closed_by_id    text          NOT NULL,
    close_epoch     bigint        NOT NULL CHECK (close_epoch > 0),
    closed_at       timestamptz   NOT NULL,
    PRIMARY KEY (tenant_id, company_id, forward_id, seq),
    FOREIGN KEY (tenant_id, company_id, forward_id) REFERENCES brant_stl.fx_forward (tenant_id, company_id, forward_id)
);

-- A contract is inserted at version 1 with its first list of orders, which may be empty, and moves by one with each later
-- list and each close-out; its terms never change. Lists and close-outs are only inserted; a close-out is by another person
-- than the one who recorded the contract (independence row fx_forward.close_out).
CREATE FUNCTION brant_stl.guard_fx_forward() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_moving text[] := ARRAY['row_version', 'updated_at'];
BEGIN
    IF (TG_OP = 'INSERT' AND NEW.row_version = 1) OR (TG_OP = 'UPDATE' AND NEW.row_version = OLD.row_version + 1
            AND (to_jsonb(NEW) - v_moving) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_moving)) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.fx_forward: the terms of a contract never change' USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER fx_forward_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.fx_forward
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_fx_forward();

CREATE FUNCTION brant_stl.guard_fx_forward_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' AND (TG_TABLE_NAME <> 'fx_forward_close_out' OR NOT EXISTS (SELECT 1 FROM brant_stl.fx_forward f
            WHERE f.tenant_id = NEW.tenant_id AND f.company_id = NEW.company_id AND f.forward_id = NEW.forward_id
                AND f.recorded_by_id = NEW.closed_by_id)) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.%: what is recorded of a contract never changes, and another person closes it out', TG_TABLE_NAME
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER fx_forward_assignment_guard BEFORE UPDATE OR DELETE ON brant_stl.fx_forward_assignment
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_fx_forward_entry();
CREATE TRIGGER fx_forward_order_guard BEFORE UPDATE OR DELETE ON brant_stl.fx_forward_order
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_fx_forward_entry();
CREATE TRIGGER fx_forward_close_out_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.fx_forward_close_out
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_fx_forward_entry();

-- The conversion that delivers under a contract. The guard trigger of fund_record compares every column that does not
-- move, so the contract it names never changes.
ALTER TABLE brant_stl.fund_record
    ADD COLUMN fx_forward_id text,
    ADD CONSTRAINT fund_record_fx_forward_fkey FOREIGN KEY (tenant_id, company_id, fx_forward_id)
        REFERENCES brant_stl.fx_forward (tenant_id, company_id, forward_id),
    ADD CONSTRAINT fund_record_fx_forward_check CHECK (fx_forward_id IS NULL OR kind = 'fx_conversion');

CREATE INDEX fund_record_fx_forward ON brant_stl.fund_record (tenant_id, company_id, fx_forward_id) WHERE fx_forward_id IS NOT NULL;

-- What is left of a contract: its amount less the deliveries that stand and what was closed out.
CREATE FUNCTION brant_stl.fx_forward_left(p_tenant text, p_company text, p_forward_id text) RETURNS numeric
    LANGUAGE sql STABLE SET search_path = pg_catalog, pg_temp AS $$
    SELECT f.sold_minor
        - (SELECT coalesce(sum(d.sold_minor), 0) FROM brant_stl.fund_record d WHERE d.tenant_id = f.tenant_id AND d.company_id = f.company_id
            AND d.fx_forward_id = f.forward_id AND d.status <> 'reversed')
        - (SELECT coalesce(sum(c.amount_minor), 0) FROM brant_stl.fx_forward_close_out c WHERE c.tenant_id = f.tenant_id
            AND c.company_id = f.company_id AND c.forward_id = f.forward_id)
    FROM brant_stl.fx_forward f WHERE f.tenant_id = p_tenant AND f.company_id = p_company AND f.forward_id = p_forward_id
$$;

-- At commit, for a contract a command touched (STL-INV-026): no more is delivered and closed out than it sells; its
-- version counts its lists of orders and its close-outs, both numbered from 1 without a gap; and every list names as many
-- orders as it states and hedges no more than the contract sells.
CREATE FUNCTION brant_stl.check_fx_forward(p_tenant text, p_company text, p_forward_id text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    v_f      record;
    v_lists  record;
    v_closed record;
BEGIN
    SELECT f.row_version, f.sold_minor INTO v_f FROM brant_stl.fx_forward f
    WHERE f.tenant_id = p_tenant AND f.company_id = p_company AND f.forward_id = p_forward_id;
    SELECT count(*) AS n, coalesce(max(a.version), 0) AS last,
        count(*) FILTER (WHERE EXISTS (SELECT 1 FROM brant_stl.fx_forward_order o WHERE o.tenant_id = a.tenant_id AND o.company_id = a.company_id
            AND o.forward_id = a.forward_id AND o.version = a.version
            HAVING count(*) <> a.order_count OR coalesce(sum(o.amount_minor), 0) > v_f.sold_minor)) AS wrong INTO v_lists
    FROM brant_stl.fx_forward_assignment a WHERE a.tenant_id = p_tenant AND a.company_id = p_company AND a.forward_id = p_forward_id;
    SELECT count(*) AS n, coalesce(max(c.seq), 0) AS last INTO v_closed FROM brant_stl.fx_forward_close_out c
    WHERE c.tenant_id = p_tenant AND c.company_id = p_company AND c.forward_id = p_forward_id;
    IF v_lists.n = 0 OR v_lists.n <> v_lists.last OR v_lists.wrong > 0 OR v_closed.n <> v_closed.last
            OR v_f.row_version <> v_lists.n + v_closed.n OR brant_stl.fx_forward_left(p_tenant, p_company, p_forward_id) < 0 THEN
        RAISE EXCEPTION 'brant_stl.fx_forward: what is delivered, closed out or hedged of % does not fit it (STL-INV-026)', p_forward_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
END
$$;
CREATE FUNCTION brant_stl.check_fx_forward_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM brant_stl.check_fx_forward(NEW.tenant_id, NEW.company_id, NEW.forward_id);
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER fx_forward_content AFTER INSERT OR UPDATE ON brant_stl.fx_forward
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_fx_forward_entry();
CREATE CONSTRAINT TRIGGER fx_forward_assignment_content AFTER INSERT ON brant_stl.fx_forward_assignment
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_fx_forward_entry();
CREATE CONSTRAINT TRIGGER fx_forward_order_content AFTER INSERT ON brant_stl.fx_forward_order
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_fx_forward_entry();
CREATE CONSTRAINT TRIGGER fx_forward_close_out_content AFTER INSERT ON brant_stl.fx_forward_close_out
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_fx_forward_entry();

-- A delivery is at the contract's rate, between its currencies, on a day of its window in its time zone (STL-INV-026).
CREATE FUNCTION brant_stl.check_fx_delivery() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM brant_stl.fx_forward f WHERE f.tenant_id = NEW.tenant_id AND f.company_id = NEW.company_id
            AND f.forward_id = NEW.fx_forward_id AND f.rate = NEW.bank_rate
            AND (f.sold_currency, f.sold_minor_units, f.bought_currency, f.bought_minor_units)
                = (NEW.sold_currency, NEW.sold_minor_units, NEW.currency, NEW.minor_units)
            AND (NEW.value_date AT TIME ZONE f.time_zone)::date BETWEEN f.deliver_from AND f.deliver_until) THEN
        RAISE EXCEPTION 'brant_stl.fund_record: % does not deliver under the terms of % (STL-INV-026)', NEW.fund_record_id, NEW.fx_forward_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    PERFORM brant_stl.check_fx_forward(NEW.tenant_id, NEW.company_id, NEW.fx_forward_id);
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER fund_record_fx_delivery AFTER INSERT ON brant_stl.fund_record
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.fx_forward_id IS NOT NULL) EXECUTE FUNCTION brant_stl.check_fx_delivery();

-- Row-level security: every table on app.tenant_id and app.company_id ---------------------------------------------

ALTER TABLE brant_stl.fx_forward ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.fx_forward FORCE ROW LEVEL SECURITY;
CREATE POLICY fx_forward_scope ON brant_stl.fx_forward
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.fx_forward_assignment ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.fx_forward_assignment FORCE ROW LEVEL SECURITY;
CREATE POLICY fx_forward_assignment_scope ON brant_stl.fx_forward_assignment
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.fx_forward_order ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.fx_forward_order FORCE ROW LEVEL SECURITY;
CREATE POLICY fx_forward_order_scope ON brant_stl.fx_forward_order
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.fx_forward_close_out ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.fx_forward_close_out FORCE ROW LEVEL SECURITY;
CREATE POLICY fx_forward_close_out_scope ON brant_stl.fx_forward_close_out
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
