-- STL: bank statements and what recorded their lines (tactical model STL-AGG-BankStatement, SM-STL-BANK-STATEMENT,
-- SM-STL-BANK-LINE; STL-INV-028, STL-INV-029; Context Map R33, R75; WBS S8-03). Python V0.50 has no STL.
--
-- A statement is one file of a bank read once: MT940, camt.053 or a table with a layout of POL. The file (EVD) stays the
-- evidence; what was read never changes. Each line is open, matched with the fund records that recorded it, or set aside
-- without one, by a person; what a person decided is taken back by another decision, never overwritten. A fund record
-- moved money once on its bank account, and a conversion also once on the account the sold currency left: each of these
-- sides belongs to one line at most. A statement that was read with the wrong account or layout is discarded: its lines
-- count for nothing and stay to be read.
--
-- Of the other party's account only the last four characters are kept; the file has it whole. File, layout and bank
-- account are plain IDs: no foreign key crosses a schema (DB2). Nothing is deleted.
--
-- NOT VERIFIED: no bank's own file was at hand.

CREATE TABLE brant_stl.bank_statement (
    tenant_id             text          NOT NULL CHECK (tenant_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    company_id            text          NOT NULL CHECK (company_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    statement_id          text          NOT NULL CHECK (statement_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,58}$'),
    status                text          NOT NULL CHECK (status IN ('imported', 'discarded')),
    version               bigint        NOT NULL CHECK (version = CASE status WHEN 'imported' THEN 1 ELSE 2 END),
    bank_account_id       text          NOT NULL CHECK (bank_account_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    bank_account_revision bigint        NOT NULL CHECK (bank_account_revision > 0),
    currency              text          NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units           smallint      NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    time_zone             text          NOT NULL CHECK (char_length(time_zone) BETWEEN 1 AND 64),
    file_id               text          NOT NULL CHECK (file_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    file_sha256           text          NOT NULL CHECK (file_sha256 ~ '^[0-9a-f]{64}$'),
    format                text          NOT NULL CHECK (format IN ('mt940', 'camt053', 'table')),
    layout_id             text          CHECK (layout_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    layout_revision       bigint        CHECK (layout_revision > 0),
    account_stated        boolean       NOT NULL,
    number                text          CHECK (char_length(number) BETWEEN 1 AND 35),
    first_day             date          NOT NULL,
    last_day              date          NOT NULL CHECK (last_day >= first_day),
    opening_minor         numeric(32,0),
    closing_minor         numeric(32,0),
    line_count            int           NOT NULL CHECK (line_count BETWEEN 0 AND 2000),
    imported_by_kind      text          NOT NULL CHECK (imported_by_kind = 'human'),
    imported_by_id        text          NOT NULL,
    import_epoch          bigint        NOT NULL CHECK (import_epoch > 0),
    imported_at           timestamptz   NOT NULL,
    discarded_by_kind     text          CHECK (discarded_by_kind = 'human'),
    discarded_by_id       text,
    discard_epoch         bigint        CHECK (discard_epoch > 0),
    discarded_at          timestamptz   CHECK (discarded_at >= imported_at),
    discard_reason        text          CHECK (char_length(discard_reason) BETWEEN 1 AND 1000),
    updated_at            timestamptz   NOT NULL CHECK (updated_at >= imported_at),
    PRIMARY KEY (tenant_id, company_id, statement_id),
    CHECK ((opening_minor IS NULL) = (closing_minor IS NULL) AND (opening_minor IS NOT NULL OR format = 'table')),
    CHECK ((format = 'table') = (layout_id IS NOT NULL) AND (layout_id IS NULL) = (layout_revision IS NULL)
        AND (format = 'table') = (number IS NULL)),
    CHECK (num_nonnulls(discarded_by_kind, discarded_by_id, discard_epoch, discarded_at, discard_reason)
        = CASE status WHEN 'imported' THEN 0 ELSE 5 END)
);

-- The same statement is imported once among those that stand: by its file, and by its number and period.
CREATE UNIQUE INDEX bank_statement_file ON brant_stl.bank_statement (tenant_id, company_id, bank_account_id, file_sha256, (coalesce(number, '')))
    WHERE status = 'imported';
CREATE UNIQUE INDEX bank_statement_number ON brant_stl.bank_statement (tenant_id, company_id, bank_account_id, number, first_day, last_day)
    WHERE status = 'imported' AND number IS NOT NULL;
CREATE INDEX bank_statement_listing ON brant_stl.bank_statement (tenant_id, company_id, updated_at DESC, statement_id DESC);
CREATE INDEX bank_statement_period ON brant_stl.bank_statement (tenant_id, company_id, bank_account_id, last_day, first_day);

-- A line by its place in the file. line_key is what makes it the movement it is (STL-INV-028): its account, booking date,
-- amount, direction and bank reference, or without one all it says; a movement stands once on an account.
CREATE TABLE brant_stl.bank_statement_line (
    tenant_id        text          NOT NULL,
    company_id       text          NOT NULL,
    statement_id     text          NOT NULL,
    line_no          int           NOT NULL CHECK (line_no BETWEEN 1 AND 2000),
    line_id          text          NOT NULL CHECK (line_id = statement_id || ':' || to_char(line_no, 'FM0000')),
    bank_account_id  text          NOT NULL,
    booking_date     date          NOT NULL,
    value_date       date          NOT NULL,
    direction        text          NOT NULL CHECK (direction IN ('in', 'out')),
    amount_minor     numeric(32,0) NOT NULL CHECK (amount_minor > 0),
    balance_minor    numeric(32,0),
    bank_reference   text          CHECK (char_length(bank_reference) BETWEEN 1 AND 64),
    owner_reference  text          CHECK (char_length(owner_reference) BETWEEN 1 AND 64),
    record_reference text          CHECK (record_reference ~ '^[A-Za-z0-9][A-Za-z0-9._:/-]{0,63}$'),
    counterparty     text          CHECK (char_length(counterparty) BETWEEN 1 AND 200),
    counterparty_end text          CHECK (char_length(counterparty_end) BETWEEN 1 AND 4),
    details          text          CHECK (char_length(details) BETWEEN 1 AND 1000),
    line_key         text          NOT NULL CHECK (line_key ~ '^[0-9a-f]{64}$'),
    state            text          NOT NULL CHECK (state IN ('open', 'matched', 'set_aside', 'discarded')),
    version          bigint        NOT NULL CHECK (version >= 1),
    updated_at       timestamptz   NOT NULL,
    PRIMARY KEY (tenant_id, company_id, statement_id, line_no),
    UNIQUE (tenant_id, company_id, line_id),
    FOREIGN KEY (tenant_id, company_id, statement_id) REFERENCES brant_stl.bank_statement (tenant_id, company_id, statement_id)
);

CREATE UNIQUE INDEX bank_statement_line_once ON brant_stl.bank_statement_line (tenant_id, company_id, bank_account_id, line_key)
    WHERE state <> 'discarded';
CREATE INDEX bank_statement_line_state ON brant_stl.bank_statement_line (tenant_id, company_id, statement_id, state);
CREATE INDEX bank_statement_line_listing ON brant_stl.bank_statement_line (tenant_id, company_id, state, updated_at DESC, line_id DESC);
CREATE INDEX bank_statement_line_value ON brant_stl.bank_statement_line (tenant_id, company_id, bank_account_id, value_date);

-- A decision on a line and the version it brought the line to. note is the note of a line set aside, or the reason why a
-- decision was taken back; fund_record_id the reversed fund record that released a match.
CREATE TABLE brant_stl.bank_statement_decision (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    statement_id    text        NOT NULL,
    line_no         int         NOT NULL,
    version         bigint      NOT NULL CHECK (version >= 2),
    kind            text        NOT NULL CHECK (kind IN ('matched', 'set_aside', 'reopened', 'released')),
    category        text        CHECK (category IN ('bank_charge', 'interest', 'own_transfer', 'other')),
    note            text        CHECK (char_length(note) BETWEEN 1 AND 1000),
    fund_record_id  text,
    decided_by_kind text        NOT NULL CHECK (decided_by_kind = 'human'),
    decided_by_id   text        NOT NULL,
    decide_epoch    bigint      NOT NULL CHECK (decide_epoch > 0),
    decided_at      timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, statement_id, line_no, version),
    FOREIGN KEY (tenant_id, company_id, statement_id, line_no)
        REFERENCES brant_stl.bank_statement_line (tenant_id, company_id, statement_id, line_no),
    FOREIGN KEY (tenant_id, company_id, fund_record_id) REFERENCES brant_stl.fund_record (tenant_id, company_id, fund_record_id),
    CHECK ((kind = 'set_aside') = (category IS NOT NULL) AND (kind = 'matched') = (note IS NULL)
        AND (kind = 'released') = (fund_record_id IS NOT NULL))
);

-- The fund records a decision matched its line with, each by the side that moved money on the statement's account. A match
-- stands until a later decision on the line, released_version, ends it.
CREATE TABLE brant_stl.bank_statement_match (
    tenant_id        text          NOT NULL,
    company_id       text          NOT NULL,
    statement_id     text          NOT NULL,
    line_no          int           NOT NULL,
    version          bigint        NOT NULL,
    fund_record_id   text          NOT NULL,
    side             text          NOT NULL CHECK (side IN ('account', 'sold')),
    amount_minor     numeric(32,0) NOT NULL CHECK (amount_minor > 0),
    released_version bigint        CHECK (released_version > version),
    PRIMARY KEY (tenant_id, company_id, statement_id, line_no, version, fund_record_id),
    FOREIGN KEY (tenant_id, company_id, statement_id, line_no, version)
        REFERENCES brant_stl.bank_statement_decision (tenant_id, company_id, statement_id, line_no, version),
    FOREIGN KEY (tenant_id, company_id, fund_record_id) REFERENCES brant_stl.fund_record (tenant_id, company_id, fund_record_id)
);

CREATE UNIQUE INDEX bank_statement_match_once ON brant_stl.bank_statement_match (tenant_id, company_id, fund_record_id, side)
    WHERE released_version IS NULL;

-- A fund record made from a line names it, and the statement's file is evidence of it: then it needs no other. The guard
-- trigger of fund_record compares every column that does not move, so the line it names never changes.
ALTER TABLE brant_stl.fund_record
    ADD COLUMN statement_id text,
    ADD COLUMN statement_line int,
    ADD CONSTRAINT fund_record_statement_line_fkey FOREIGN KEY (tenant_id, company_id, statement_id, statement_line)
        REFERENCES brant_stl.bank_statement_line (tenant_id, company_id, statement_id, line_no),
    ADD CONSTRAINT fund_record_statement_line_check CHECK ((statement_id IS NULL) = (statement_line IS NULL)),
    DROP CONSTRAINT fund_record_evidence_ids_check,
    ADD CONSTRAINT fund_record_evidence_ids_check CHECK (cardinality(evidence_ids) <= 20
        AND (cardinality(evidence_ids) >= 1 OR statement_id IS NOT NULL));

CREATE INDEX fund_record_account_value ON brant_stl.fund_record (tenant_id, company_id, bank_account_id, value_date);

-- What was read never changes. Of a statement only its discarding is written, once, and the time of its last change; of a
-- line its state, its version, one more for each decision, and that time. A statement has all its lines when it is imported
-- (check_bank_statement), so a line above its count is one too many.
CREATE FUNCTION brant_stl.guard_bank_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_moving text[] := ARRAY['status', 'version', 'updated_at', 'discarded_by_kind', 'discarded_by_id', 'discard_epoch', 'discarded_at',
        'discard_reason'];
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.status = 'imported' THEN
            RETURN NEW;
        END IF;
    ELSIF TG_OP = 'UPDATE' AND OLD.status = 'imported' AND NEW.updated_at >= OLD.updated_at
            AND (to_jsonb(NEW) - v_moving) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_moving) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.bank_statement: what was read of % never changes, and it is discarded once', coalesce(NEW.statement_id, OLD.statement_id)
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER bank_statement_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.bank_statement
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_bank_statement();

CREATE FUNCTION brant_stl.guard_bank_statement_line() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_moving text[] := ARRAY['state', 'version', 'updated_at'];
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.state = 'open' AND NEW.version = 1 AND NEW.line_no <= (SELECT s.line_count FROM brant_stl.bank_statement s
                WHERE s.tenant_id = NEW.tenant_id AND s.company_id = NEW.company_id AND s.statement_id = NEW.statement_id) THEN
            RETURN NEW;
        END IF;
    ELSIF TG_OP = 'UPDATE' AND (to_jsonb(NEW) - v_moving) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_moving) AND (CASE
            WHEN OLD.state = 'open' AND NEW.state = 'discarded' THEN NEW.version = OLD.version
            WHEN OLD.state = 'open' THEN NEW.state IN ('matched', 'set_aside') AND NEW.version = OLD.version + 1
            WHEN OLD.state IN ('matched', 'set_aside') THEN NEW.state = 'open' AND NEW.version = OLD.version + 1
            ELSE false END) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.bank_statement_line: line % of % does not move so (SM-STL-BANK-LINE)', coalesce(NEW.line_no, OLD.line_no),
        coalesce(NEW.statement_id, OLD.statement_id) USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER bank_statement_line_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.bank_statement_line
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_bank_statement_line();

CREATE FUNCTION brant_stl.guard_bank_statement_decision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'brant_stl.bank_statement_decision: a decision is taken back by another one, never changed'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER bank_statement_decision_guard BEFORE UPDATE OR DELETE ON brant_stl.bank_statement_decision
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_bank_statement_decision();

-- A match is what the fund record moved on the statement's account, in its currency and the line's direction; afterwards it
-- only ends.
CREATE FUNCTION brant_stl.guard_bank_statement_match() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.released_version IS NULL AND EXISTS (SELECT 1 FROM brant_stl.bank_statement_line l
                JOIN brant_stl.bank_statement s ON (s.tenant_id, s.company_id, s.statement_id) = (l.tenant_id, l.company_id, l.statement_id)
                JOIN brant_stl.fund_record f ON (f.tenant_id, f.company_id, f.fund_record_id) = (l.tenant_id, l.company_id, NEW.fund_record_id)
                LEFT JOIN brant_stl.fund_record o ON (o.tenant_id, o.company_id, o.fund_record_id) = (f.tenant_id, f.company_id, f.source_fund_record_id)
                WHERE l.tenant_id = NEW.tenant_id AND l.company_id = NEW.company_id AND l.statement_id = NEW.statement_id AND l.line_no = NEW.line_no
                    AND f.status <> 'reversed' AND CASE NEW.side
                        WHEN 'account' THEN (f.bank_account_id, f.currency, f.minor_units, f.direction, f.received_minor)
                            = (s.bank_account_id, s.currency, s.minor_units, l.direction, NEW.amount_minor)
                        ELSE f.kind = 'fx_conversion' AND (o.bank_account_id, f.sold_currency, f.sold_minor_units, 'out', f.sold_minor)
                            = (s.bank_account_id, s.currency, s.minor_units, l.direction, NEW.amount_minor) END) THEN
            RETURN NEW;
        END IF;
    ELSIF TG_OP = 'UPDATE' AND OLD.released_version IS NULL AND NEW.released_version IS NOT NULL
            AND (to_jsonb(NEW) - 'released_version') IS NOT DISTINCT FROM (to_jsonb(OLD) - 'released_version') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.bank_statement_match: % is not what line % of % says, or its match ended (STL-INV-029)',
        coalesce(NEW.fund_record_id, OLD.fund_record_id), coalesce(NEW.line_no, OLD.line_no), coalesce(NEW.statement_id, OLD.statement_id)
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER bank_statement_match_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.bank_statement_match
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_bank_statement_match();

-- At commit, for a statement that was imported or discarded (STL-INV-028): it has the lines it counts, and they lead from
-- its opening to its closing balance; the lines of a discarded one are discarded, and of no other.
CREATE FUNCTION brant_stl.check_bank_statement() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_l record;
    v_s record;
BEGIN
    SELECT s.status INTO v_s FROM brant_stl.bank_statement s
    WHERE s.tenant_id = NEW.tenant_id AND s.company_id = NEW.company_id AND s.statement_id = NEW.statement_id;
    SELECT count(*) AS n, coalesce(sum(CASE l.direction WHEN 'in' THEN l.amount_minor ELSE -l.amount_minor END), 0) AS moved,
        count(*) FILTER (WHERE (l.state = 'discarded') <> (v_s.status = 'discarded')) AS wrong,
        count(*) FILTER (WHERE l.bank_account_id <> NEW.bank_account_id) AS strange INTO v_l
    FROM brant_stl.bank_statement_line l
    WHERE l.tenant_id = NEW.tenant_id AND l.company_id = NEW.company_id AND l.statement_id = NEW.statement_id;
    IF v_l.n <> NEW.line_count OR v_l.wrong > 0 OR v_l.strange > 0 OR NEW.opening_minor + v_l.moved <> NEW.closing_minor THEN
        RAISE EXCEPTION 'brant_stl.bank_statement: the lines of % do not lead from its opening to its closing balance (STL-INV-028)', NEW.statement_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER bank_statement_content AFTER INSERT ON brant_stl.bank_statement
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_bank_statement();
CREATE CONSTRAINT TRIGGER bank_statement_discarded AFTER UPDATE ON brant_stl.bank_statement
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.status = 'discarded') EXECUTE FUNCTION brant_stl.check_bank_statement();

-- At commit, for a line a decision touched (STL-INV-029): its version counts its decisions, its state is what the last one
-- says, discarded exactly when its statement is, and the fund records that stand matched with it add up to its amount
-- exactly, or there are none.
CREATE FUNCTION brant_stl.check_bank_statement_line() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_l record;
    v_d record;
    v_m record;
BEGIN
    SELECT l.state, l.version, l.amount_minor, s.status INTO v_l FROM brant_stl.bank_statement_line l
    JOIN brant_stl.bank_statement s ON (s.tenant_id, s.company_id, s.statement_id) = (l.tenant_id, l.company_id, l.statement_id)
    WHERE l.tenant_id = NEW.tenant_id AND l.company_id = NEW.company_id AND l.statement_id = NEW.statement_id AND l.line_no = NEW.line_no;
    SELECT count(*) AS n, coalesce(max(d.version), 1) AS last, (array_agg(d.kind ORDER BY d.version DESC))[1] AS kind INTO v_d
    FROM brant_stl.bank_statement_decision d
    WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id AND d.statement_id = NEW.statement_id AND d.line_no = NEW.line_no;
    SELECT count(*) AS n, coalesce(sum(m.amount_minor), 0) AS total, count(*) FILTER (WHERE m.version <> v_l.version) AS old INTO v_m
    FROM brant_stl.bank_statement_match m
    WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.statement_id = NEW.statement_id AND m.line_no = NEW.line_no
        AND m.released_version IS NULL;
    IF v_l.version <> v_d.last OR v_l.version <> v_d.n + 1 OR (v_l.state = 'discarded') <> (v_l.status = 'discarded')
            OR v_l.state NOT IN (CASE v_d.kind WHEN 'matched' THEN 'matched' WHEN 'set_aside' THEN 'set_aside' ELSE 'open' END,
                CASE WHEN v_d.kind IS NULL OR v_d.kind IN ('reopened', 'released') THEN 'discarded' END)
            OR (v_l.state = 'matched') <> (v_m.n > 0) OR v_m.old > 0 OR (v_m.n > 0 AND v_m.total <> v_l.amount_minor) THEN
        RAISE EXCEPTION 'brant_stl.bank_statement_line: line % of % is not what was decided on it (STL-INV-029)', NEW.line_no, NEW.statement_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER bank_statement_line_decided AFTER UPDATE ON brant_stl.bank_statement_line
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_bank_statement_line();
CREATE CONSTRAINT TRIGGER bank_statement_decision_line AFTER INSERT ON brant_stl.bank_statement_decision
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_bank_statement_line();
CREATE CONSTRAINT TRIGGER bank_statement_match_line AFTER INSERT OR UPDATE ON brant_stl.bank_statement_match
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_bank_statement_line();

-- At commit: a fund record made from a line is matched with it from the start and states the line's value date, in the
-- company's time zone, and its bank reference; a reversed one is matched with none.
CREATE FUNCTION brant_stl.check_fund_record_line() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' AND NOT EXISTS (SELECT 1 FROM brant_stl.bank_statement_match m
            JOIN brant_stl.bank_statement s ON (s.tenant_id, s.company_id, s.statement_id) = (m.tenant_id, m.company_id, m.statement_id)
            JOIN brant_stl.bank_statement_line l ON (l.tenant_id, l.company_id, l.statement_id, l.line_no)
                = (m.tenant_id, m.company_id, m.statement_id, m.line_no)
            WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.statement_id = NEW.statement_id
                AND m.line_no = NEW.statement_line AND m.fund_record_id = NEW.fund_record_id AND m.side = 'account'
                AND (NEW.value_date AT TIME ZONE s.time_zone)::date = l.value_date
                AND NEW.bank_reference = coalesce(l.record_reference, NEW.bank_reference))
        OR TG_OP = 'UPDATE' AND EXISTS (SELECT 1 FROM brant_stl.bank_statement_match m WHERE m.tenant_id = NEW.tenant_id
            AND m.company_id = NEW.company_id AND m.fund_record_id = NEW.fund_record_id AND m.released_version IS NULL) THEN
        RAISE EXCEPTION 'brant_stl.fund_record: % does not state the line it is made from, or is reversed and matched (STL-INV-029)', NEW.fund_record_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER fund_record_from_line AFTER INSERT ON brant_stl.fund_record
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.statement_id IS NOT NULL) EXECUTE FUNCTION brant_stl.check_fund_record_line();
CREATE CONSTRAINT TRIGGER fund_record_reversed_line AFTER UPDATE ON brant_stl.fund_record
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.status = 'reversed') EXECUTE FUNCTION brant_stl.check_fund_record_line();

-- Row-level security: every table on app.tenant_id and app.company_id ---------------------------------------------

ALTER TABLE brant_stl.bank_statement ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.bank_statement FORCE ROW LEVEL SECURITY;
CREATE POLICY bank_statement_scope ON brant_stl.bank_statement
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.bank_statement_line ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.bank_statement_line FORCE ROW LEVEL SECURITY;
CREATE POLICY bank_statement_line_scope ON brant_stl.bank_statement_line
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.bank_statement_decision ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.bank_statement_decision FORCE ROW LEVEL SECURITY;
CREATE POLICY bank_statement_decision_scope ON brant_stl.bank_statement_decision
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.bank_statement_match ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.bank_statement_match FORCE ROW LEVEL SECURITY;
CREATE POLICY bank_statement_match_scope ON brant_stl.bank_statement_match
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
