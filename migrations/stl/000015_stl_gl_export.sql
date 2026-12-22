-- STL: posting vouchers for the company's external general ledger, exported in batches (tactical model
-- STL-AGG-GLExportBatch, SM-STL-GL-EXPORT, STL-INV-016, STL-INV-017; Context Map R33 POL→STL and the external relationship
-- "外部 ERP／总账 → STL"; WBS S7-08). Brant is not the statutory ledger: a batch holds posting instructions (过账指令), the
-- accountant imports its files, and the ledger's own voucher numbers are recorded here.
--
-- gl_export.prepare inserts a batch with one voucher for each fact of STL recorded in its period that no standing batch
-- holds. A fact's posting event (a statement confirmed, the same statement reversed) stands in one voucher at most: of
-- two batches prepared at once, the second waits for the first and finds what it left. A voucher never changes; a
-- discarded batch gives its facts back (standing = false), a released one is final and has its files, and the ledger's
-- number of each voucher is only inserted. Nothing is deleted.

CREATE TABLE brant_stl.gl_export_batch (
    tenant_id                text        NOT NULL,
    company_id               text        NOT NULL,
    batch_id                 text        NOT NULL CHECK (batch_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,58}$'),
    status                   text        NOT NULL CHECK (status IN ('prepared', 'released', 'posted', 'discarded')),
    version                  bigint      NOT NULL CHECK (version > 0),
    posting_profile_id       text        NOT NULL,
    posting_profile_revision bigint      NOT NULL CHECK (posting_profile_revision > 0),
    posting_profile_hash     text        NOT NULL CHECK (posting_profile_hash ~ '^[0-9a-f]{64}$'),
    target_system            text        NOT NULL CHECK (target_system IN ('standard', 'kingdee', 'yonyou')),
    voucher_word             text        NOT NULL,
    time_zone                text        NOT NULL,
    book_currency            text        NOT NULL CHECK (book_currency ~ '^[A-Z]{3}$'),
    book_minor_units         smallint    NOT NULL CHECK (book_minor_units BETWEEN 0 AND 4),
    period_from              timestamptz NOT NULL,
    period_until             timestamptz NOT NULL,
    voucher_count            integer     NOT NULL CHECK (voucher_count BETWEEN 1 AND 2000),
    content_sha256           text        NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    prepared_by_kind         text        NOT NULL CHECK (prepared_by_kind = 'human'),
    prepared_by_id           text        NOT NULL,
    prepare_epoch            bigint      NOT NULL CHECK (prepare_epoch > 0),
    prepared_at              timestamptz NOT NULL,
    discarded_by_kind        text        CHECK (discarded_by_kind = 'human'),
    discarded_by_id          text,
    discard_epoch            bigint      CHECK (discard_epoch > 0),
    discarded_at             timestamptz,
    discard_reason           text        CHECK (char_length(discard_reason) BETWEEN 1 AND 1000),
    released_by_kind         text        CHECK (released_by_kind = 'human'),
    released_by_id           text,
    release_epoch            bigint      CHECK (release_epoch > 0),
    released_at              timestamptz,
    posted_by_kind           text        CHECK (posted_by_kind = 'human'),
    posted_by_id             text,
    post_epoch               bigint      CHECK (post_epoch > 0),
    posted_at                timestamptz,
    PRIMARY KEY (tenant_id, company_id, batch_id),
    CHECK (period_from < period_until AND period_until <= prepared_at),
    CHECK ((status = 'discarded') = (discarded_by_id IS NOT NULL) AND num_nonnulls(discarded_by_kind, discarded_by_id, discard_epoch,
        discarded_at, discard_reason) IN (0, 5)),
    CHECK ((status IN ('released', 'posted')) = (released_by_id IS NOT NULL) AND num_nonnulls(released_by_kind, released_by_id,
        release_epoch, released_at) IN (0, 4)),
    CHECK ((status = 'posted') = (posted_by_id IS NOT NULL) AND num_nonnulls(posted_by_kind, posted_by_id, post_epoch, posted_at) IN (0, 4)),
    -- Independence row: gl_export.release independentOf the batch's preparer.
    CHECK (released_by_id IS NULL OR released_by_id <> prepared_by_id)
);

-- The rate a batch states a foreign currency in the book currency at: a POL fx_rate revision of purpose gl_booking.
CREATE TABLE brant_stl.gl_export_rate (
    tenant_id        text           NOT NULL,
    company_id       text           NOT NULL,
    batch_id         text           NOT NULL,
    currency         text           NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units      smallint       NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    fx_rate_id       text           NOT NULL,
    fx_rate_revision bigint         NOT NULL CHECK (fx_rate_revision > 0),
    fx_rate_hash     text           NOT NULL CHECK (fx_rate_hash ~ '^[0-9a-f]{64}$'),
    rate             numeric(24,12) NOT NULL CHECK (rate > 0),
    PRIMARY KEY (tenant_id, company_id, batch_id, currency),
    FOREIGN KEY (tenant_id, company_id, batch_id) REFERENCES brant_stl.gl_export_batch (tenant_id, company_id, batch_id)
);

-- A voucher posts one event of one fact. source_seq is the resolution of a fund record's difference, 0 for any other
-- source. reverses is the voucher it takes back: one of the same fact, exported with the same posting profile.
CREATE TABLE brant_stl.gl_voucher (
    tenant_id     text     NOT NULL,
    company_id    text     NOT NULL,
    voucher_id    text     NOT NULL,
    batch_id      text     NOT NULL,
    seq           integer  NOT NULL CHECK (seq >= 1),
    source        text     NOT NULL CHECK (source IN ('settlement_statement', 'credit_note', 'payable_adjustment', 'fund_record',
        'fund_difference', 'application', 'charge')),
    source_id     text     NOT NULL,
    source_seq    integer  NOT NULL CHECK ((source = 'fund_difference') = (source_seq > 0) AND source_seq >= 0),
    event         text     NOT NULL CHECK (event IN ('recorded', 'reversed')),
    source_number text,
    voucher_date  date     NOT NULL,
    business_date date     NOT NULL,
    summary       text     NOT NULL CHECK (char_length(summary) BETWEEN 1 AND 300),
    reverses      text,
    line_count    integer  NOT NULL CHECK (line_count >= 2),
    standing      boolean  NOT NULL,
    PRIMARY KEY (tenant_id, company_id, voucher_id),
    UNIQUE (tenant_id, company_id, batch_id, seq),
    FOREIGN KEY (tenant_id, company_id, batch_id) REFERENCES brant_stl.gl_export_batch (tenant_id, company_id, batch_id),
    FOREIGN KEY (tenant_id, company_id, reverses) REFERENCES brant_stl.gl_voucher (tenant_id, company_id, voucher_id),
    CHECK (voucher_id = batch_id || ':' || lpad(seq::text, 4, '0')),
    CHECK (event = 'reversed' OR reverses IS NULL)
);

-- STL-INV-017: a posting event of a fact stands in one voucher at most.
CREATE UNIQUE INDEX gl_voucher_fact ON brant_stl.gl_voucher (tenant_id, company_id, source, source_id, source_seq, event) WHERE standing;
CREATE INDEX gl_voucher_reverses ON brant_stl.gl_voucher (tenant_id, company_id, reverses) WHERE reverses IS NOT NULL;

-- A line of a voucher: its amount in the fact's currency and the same in the batch's book currency, both below zero on a
-- reverse voucher (and on a charge adjusted down). missing names the dimensions its account takes that the fact does not
-- state.
CREATE TABLE brant_stl.gl_voucher_line (
    tenant_id    text          NOT NULL,
    company_id   text          NOT NULL,
    voucher_id   text          NOT NULL,
    seq          integer       NOT NULL CHECK (seq >= 1),
    side         text          NOT NULL CHECK (side IN ('debit', 'credit')),
    role         text          NOT NULL,
    account_code text          NOT NULL,
    currency     text          NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units  smallint      NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    amount_minor numeric(32,0) NOT NULL CHECK (amount_minor <> 0),
    book_minor   numeric(32,0) NOT NULL,
    customer_id  text,
    supplier_id  text,
    order_id     text,
    missing      text[]        NOT NULL CHECK (missing <@ ARRAY['customer', 'supplier', 'order']),
    PRIMARY KEY (tenant_id, company_id, voucher_id, seq),
    FOREIGN KEY (tenant_id, company_id, voucher_id) REFERENCES brant_stl.gl_voucher (tenant_id, company_id, voucher_id),
    CHECK (book_minor = 0 OR sign(book_minor) = sign(amount_minor))
);

-- The ledger's own voucher of an instruction, as the accountant reports it: once, never changed.
CREATE TABLE brant_stl.gl_voucher_number (
    tenant_id        text        NOT NULL,
    company_id       text        NOT NULL,
    voucher_id       text        NOT NULL,
    external_number  text        NOT NULL CHECK (char_length(external_number) BETWEEN 1 AND 64),
    posted_on        date        NOT NULL,
    recorded_by_kind text        NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id   text        NOT NULL,
    record_epoch     bigint      NOT NULL CHECK (record_epoch > 0),
    recorded_at      timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, voucher_id),
    FOREIGN KEY (tenant_id, company_id, voucher_id) REFERENCES brant_stl.gl_voucher (tenant_id, company_id, voucher_id)
);

-- The files of a released batch, written with its release: every download answers these bytes.
CREATE TABLE brant_stl.gl_export_file (
    tenant_id  text  NOT NULL,
    company_id text  NOT NULL,
    batch_id   text  NOT NULL,
    format     text  NOT NULL CHECK (format IN ('json', 'csv', 'kingdee', 'yonyou')),
    file_name  text  NOT NULL,
    media_type text  NOT NULL,
    content    bytea NOT NULL,
    sha256     text  NOT NULL CHECK (sha256 = encode(sha256(content), 'hex')),
    PRIMARY KEY (tenant_id, company_id, batch_id, format),
    FOREIGN KEY (tenant_id, company_id, batch_id) REFERENCES brant_stl.gl_export_batch (tenant_id, company_id, batch_id)
);

-- A batch is inserted prepared at version 1 and moves one version at a time along SM-STL-GL-EXPORT: discarded, or
-- released and, with the ledger's numbers, posted. What it was prepared from never changes.
CREATE FUNCTION brant_stl.guard_gl_export_batch() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_moving text[] := ARRAY['status', 'version', 'discarded_by_kind', 'discarded_by_id', 'discard_epoch', 'discarded_at', 'discard_reason',
        'released_by_kind', 'released_by_id', 'release_epoch', 'released_at', 'posted_by_kind', 'posted_by_id', 'post_epoch', 'posted_at'];
BEGIN
    IF TG_OP = 'INSERT' AND NEW.status = 'prepared' AND NEW.version = 1 THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.version = OLD.version + 1
            AND (OLD.status, NEW.status) IN (('prepared', 'discarded'), ('prepared', 'released'), ('released', 'released'), ('released', 'posted'))
            AND (OLD.status = 'prepared' OR NEW.released_at = OLD.released_at AND NEW.released_by_id = OLD.released_by_id
                AND NEW.release_epoch = OLD.release_epoch)
            AND (to_jsonb(NEW) - v_moving) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_moving) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.gl_export_batch: a batch moves only along SM-STL-GL-EXPORT' USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER gl_export_batch_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.gl_export_batch
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_gl_export_batch();

-- A voucher is inserted standing into the batch being prepared, within the number of vouchers the batch states; it only
-- stops standing, with the batch that is discarded.
CREATE FUNCTION brant_stl.guard_gl_voucher() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' AND NEW.standing AND EXISTS (SELECT 1 FROM brant_stl.gl_export_batch b WHERE b.tenant_id = NEW.tenant_id
            AND b.company_id = NEW.company_id AND b.batch_id = NEW.batch_id AND b.status = 'prepared' AND NEW.seq <= b.voucher_count) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.standing AND NOT NEW.standing AND (to_jsonb(NEW) - 'standing') IS NOT DISTINCT FROM (to_jsonb(OLD) - 'standing')
            AND EXISTS (SELECT 1 FROM brant_stl.gl_export_batch b WHERE b.tenant_id = NEW.tenant_id AND b.company_id = NEW.company_id
                AND b.batch_id = NEW.batch_id AND b.status = 'discarded') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.gl_voucher: a voucher never changes; it stops standing with its discarded batch'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER gl_voucher_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.gl_voucher
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_gl_voucher();

-- The rates and lines of a batch are inserted while it is prepared, its files and the ledger's numbers once it is
-- released; none ever changes. A voucher takes no more lines than it states.
CREATE FUNCTION brant_stl.guard_gl_export_entry() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_ok boolean := false;
BEGIN
    IF TG_OP = 'INSERT' AND TG_TABLE_NAME IN ('gl_export_rate', 'gl_export_file') THEN
        SELECT b.status = CASE TG_TABLE_NAME WHEN 'gl_export_rate' THEN 'prepared' ELSE 'released' END INTO v_ok FROM brant_stl.gl_export_batch b
        WHERE b.tenant_id = NEW.tenant_id AND b.company_id = NEW.company_id AND b.batch_id = NEW.batch_id;
    ELSIF TG_OP = 'INSERT' AND TG_TABLE_NAME = 'gl_voucher_line' THEN
        SELECT b.status = 'prepared' AND NEW.seq <= v.line_count INTO v_ok FROM brant_stl.gl_voucher v
        JOIN brant_stl.gl_export_batch b ON b.tenant_id = v.tenant_id AND b.company_id = v.company_id AND b.batch_id = v.batch_id
        WHERE v.tenant_id = NEW.tenant_id AND v.company_id = NEW.company_id AND v.voucher_id = NEW.voucher_id;
    ELSIF TG_OP = 'INSERT' THEN
        SELECT b.status IN ('released', 'posted') INTO v_ok FROM brant_stl.gl_voucher v
        JOIN brant_stl.gl_export_batch b ON b.tenant_id = v.tenant_id AND b.company_id = v.company_id AND b.batch_id = v.batch_id
        WHERE v.tenant_id = NEW.tenant_id AND v.company_id = NEW.company_id AND v.voucher_id = NEW.voucher_id;
    END IF;
    IF v_ok THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.%: what a batch exports is written once and never changes', TG_TABLE_NAME
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER gl_export_rate_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.gl_export_rate
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_gl_export_entry();
CREATE TRIGGER gl_voucher_line_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.gl_voucher_line
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_gl_export_entry();
CREATE TRIGGER gl_voucher_number_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.gl_voucher_number
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_gl_export_entry();
CREATE TRIGGER gl_export_file_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.gl_export_file
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_gl_export_entry();

-- At commit, for a batch a command touched (STL-INV-016, STL-INV-017): it has the vouchers it states, and each the lines it states;
-- every voucher debits what it credits in each currency, in that currency and in the book currency; a reverse voucher
-- takes back a standing voucher of the same fact; a discarded batch's vouchers do not stand and no standing voucher
-- reverses one; and a batch is posted exactly when each of its vouchers has the ledger's number.
CREATE FUNCTION brant_stl.check_gl_export_batch() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_n record;
BEGIN
    SELECT count(*) AS vouchers, count(n.voucher_id) AS numbered, count(*) FILTER (WHERE v.standing) AS standing,
           count(*) FILTER (WHERE v.line_count <> (SELECT count(*) FROM brant_stl.gl_voucher_line l WHERE l.tenant_id = v.tenant_id
               AND l.company_id = v.company_id AND l.voucher_id = v.voucher_id)) AS incomplete
      INTO v_n
    FROM brant_stl.gl_voucher v
    LEFT JOIN brant_stl.gl_voucher_number n ON n.tenant_id = v.tenant_id AND n.company_id = v.company_id AND n.voucher_id = v.voucher_id
    WHERE v.tenant_id = NEW.tenant_id AND v.company_id = NEW.company_id AND v.batch_id = NEW.batch_id;
    IF v_n.vouchers <> NEW.voucher_count OR v_n.incomplete > 0 OR v_n.standing <> (CASE NEW.status WHEN 'discarded' THEN 0 ELSE NEW.voucher_count END)
            OR (NEW.status = 'posted') <> (v_n.numbered = NEW.voucher_count) THEN
        RAISE EXCEPTION 'brant_stl.gl_export_batch: % does not hold the vouchers it states', NEW.batch_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF EXISTS (SELECT 1 FROM brant_stl.gl_voucher v
            JOIN brant_stl.gl_voucher_line l ON l.tenant_id = v.tenant_id AND l.company_id = v.company_id AND l.voucher_id = v.voucher_id
            WHERE v.tenant_id = NEW.tenant_id AND v.company_id = NEW.company_id AND v.batch_id = NEW.batch_id
            GROUP BY l.voucher_id, l.currency
            HAVING sum(CASE l.side WHEN 'debit' THEN l.amount_minor ELSE -l.amount_minor END) <> 0
                OR sum(CASE l.side WHEN 'debit' THEN l.book_minor ELSE -l.book_minor END) <> 0) THEN
        RAISE EXCEPTION 'brant_stl.gl_voucher: a voucher of % does not balance (STL-INV-016)', NEW.batch_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF EXISTS (SELECT 1 FROM brant_stl.gl_voucher v
            JOIN brant_stl.gl_voucher o ON o.tenant_id = v.tenant_id AND o.company_id = v.company_id AND o.voucher_id = v.reverses
            WHERE v.tenant_id = NEW.tenant_id AND v.company_id = NEW.company_id AND v.standing AND (v.batch_id = NEW.batch_id OR o.batch_id = NEW.batch_id)
                AND NOT (o.standing AND o.event = 'recorded' AND (o.source, o.source_id, o.source_seq) = (v.source, v.source_id, v.source_seq))) THEN
        RAISE EXCEPTION 'brant_stl.gl_voucher: a voucher reverses no standing voucher of its fact (batch %)', NEW.batch_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER gl_export_batch_content AFTER INSERT OR UPDATE ON brant_stl.gl_export_batch
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_gl_export_batch();

-- The ledger's last number of a batch comes with the batch's move to posted, which the command writes first.
CREATE FUNCTION brant_stl.check_gl_voucher_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM brant_stl.gl_export_batch b
            WHERE b.status = 'released' AND (b.tenant_id, b.company_id, b.batch_id) IN (SELECT v.tenant_id, v.company_id, v.batch_id FROM numbered
                    JOIN brant_stl.gl_voucher v USING (tenant_id, company_id, voucher_id))
                AND b.voucher_count = (SELECT count(*) FROM brant_stl.gl_voucher v JOIN brant_stl.gl_voucher_number n USING (tenant_id, company_id, voucher_id)
                    WHERE v.tenant_id = b.tenant_id AND v.company_id = b.company_id AND v.batch_id = b.batch_id)) THEN
        RAISE EXCEPTION 'brant_stl.gl_voucher_number: a batch is posted with the last number' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE TRIGGER gl_voucher_number_last AFTER INSERT ON brant_stl.gl_voucher_number
    REFERENCING NEW TABLE AS numbered FOR EACH STATEMENT EXECUTE FUNCTION brant_stl.check_gl_voucher_number();

-- Row-level security: every table on app.tenant_id and app.company_id ---------------------------------------------

ALTER TABLE brant_stl.gl_export_batch ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.gl_export_batch FORCE ROW LEVEL SECURITY;
CREATE POLICY gl_export_batch_scope ON brant_stl.gl_export_batch
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.gl_export_rate ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.gl_export_rate FORCE ROW LEVEL SECURITY;
CREATE POLICY gl_export_rate_scope ON brant_stl.gl_export_rate
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.gl_voucher ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.gl_voucher FORCE ROW LEVEL SECURITY;
CREATE POLICY gl_voucher_scope ON brant_stl.gl_voucher
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.gl_voucher_line ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.gl_voucher_line FORCE ROW LEVEL SECURITY;
CREATE POLICY gl_voucher_line_scope ON brant_stl.gl_voucher_line
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.gl_voucher_number ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.gl_voucher_number FORCE ROW LEVEL SECURITY;
CREATE POLICY gl_voucher_number_scope ON brant_stl.gl_voucher_number
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.gl_export_file ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.gl_export_file FORCE ROW LEVEL SECURITY;
CREATE POLICY gl_export_file_scope ON brant_stl.gl_export_file
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
