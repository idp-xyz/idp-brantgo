-- STL: letters of credit (信用证) and the presentations of a shipment's documents (交单), under a letter of credit or as a
-- documentary collection (托收) (tactical model STL-AGG-LetterOfCredit, SM-STL-LETTER-OF-CREDIT, STL-INV-019, STL-INV-020,
-- STL-AGG-Presentation, SM-STL-PRESENTATION, STL-INV-021, STL-INV-022; Context Map R30, R32, R45; WBS S8-01), and
-- PaymentConditionGuard v2, which judges a payment stage by what the customer pays it by.
--
-- A stage without an instrument is paid by remittance, as every stage recorded before this file.

ALTER TABLE brant_stl.order_account_stage ADD COLUMN instrument text NOT NULL DEFAULT ''
    CHECK (instrument IN ('', 'letter_of_credit', 'documents_against_payment', 'documents_against_acceptance'));

-- A letter of credit. revision is the revision of its terms that counts: the accepted one, or the last received while none
-- is accepted; number and issuing_bic are that revision's.
CREATE TABLE brant_stl.letter_of_credit (
    tenant_id           text          NOT NULL,
    company_id          text          NOT NULL,
    letter_of_credit_id text          NOT NULL,
    status              text          NOT NULL CHECK (status IN ('received', 'accepted', 'closed')),
    row_version         bigint        NOT NULL CHECK (row_version > 0),
    revision            integer       NOT NULL CHECK (revision > 0),
    number              text          NOT NULL CHECK (char_length(number) BETWEEN 1 AND 35),
    issuing_bic         text          NOT NULL CHECK (issuing_bic ~ '^[A-Z0-9]{8}([A-Z0-9]{3})?$'),
    owner_actor_id      text          NOT NULL,
    owner_team_id       text          NOT NULL,
    recorded_at         timestamptz   NOT NULL,
    updated_at          timestamptz   NOT NULL,
    outcome             text          CHECK (outcome IN ('used_up', 'expired', 'cancelled')),
    unused_minor        numeric(24,0) CHECK (unused_minor >= 0),
    close_evidence_ids  text[],
    closed_by_kind      text          CHECK (closed_by_kind = 'human'),
    closed_by_id        text,
    close_epoch         bigint        CHECK (close_epoch > 0),
    closed_at           timestamptz,
    close_reason        text          CHECK (char_length(close_reason) BETWEEN 1 AND 1000),
    PRIMARY KEY (tenant_id, company_id, letter_of_credit_id),
    CHECK ((status = 'closed') = (outcome IS NOT NULL) AND num_nonnulls(outcome, unused_minor, close_evidence_ids, closed_by_kind,
        closed_by_id, close_epoch, closed_at, close_reason) IN (0, 8)),
    CHECK (outcome <> 'cancelled' OR cardinality(close_evidence_ids) > 0)
);

-- The issuing bank numbers a letter of credit once: it stands once.
CREATE UNIQUE INDEX letter_of_credit_number ON brant_stl.letter_of_credit (tenant_id, company_id, issuing_bic, number) WHERE status <> 'closed';
CREATE INDEX letter_of_credit_listing ON brant_stl.letter_of_credit (tenant_id, company_id, updated_at DESC, letter_of_credit_id DESC);

-- A revision of the terms: as issued, or as amendment amendment_no leaves them. terms is the JSON whose SHA-256 is
-- terms_sha256; what the guard and the lists read of it stands in columns of its own, which agree with it.
CREATE TABLE brant_stl.letter_of_credit_revision (
    tenant_id           text          NOT NULL,
    company_id          text          NOT NULL,
    letter_of_credit_id text          NOT NULL,
    revision            integer       NOT NULL CHECK (revision > 0),
    kind                text          NOT NULL CHECK (kind IN ('issue', 'amendment')),
    amendment_no        integer       NOT NULL CHECK ((kind = 'amendment') = (amendment_no > 0) AND amendment_no >= 0),
    received_on         date          NOT NULL,
    terms               text          NOT NULL,
    terms_sha256        text          NOT NULL CHECK (terms_sha256 = encode(sha256(convert_to(terms, 'UTF8')), 'hex')),
    applicant_id        text          NOT NULL,
    currency            text          NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units         smallint      NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    amount_minor        numeric(24,0) NOT NULL CHECK (amount_minor > 0),
    latest_shipment_on  date,
    expires_on          date          NOT NULL,
    evidence_ids        text[]        NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    status              text          NOT NULL CHECK (status IN ('received', 'accepted', 'rejected', 'superseded')),
    recorded_by_kind    text          NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id      text          NOT NULL,
    record_epoch        bigint        NOT NULL CHECK (record_epoch > 0),
    recorded_at         timestamptz   NOT NULL,
    decided_by_kind     text          CHECK (decided_by_kind = 'human'),
    decided_by_id       text,
    decide_epoch        bigint        CHECK (decide_epoch > 0),
    decided_at          timestamptz,
    decision_reason     text          CHECK (char_length(decision_reason) <= 1000),
    PRIMARY KEY (tenant_id, company_id, letter_of_credit_id, revision),
    FOREIGN KEY (tenant_id, company_id, letter_of_credit_id) REFERENCES brant_stl.letter_of_credit (tenant_id, company_id, letter_of_credit_id),
    CHECK ((applicant_id, currency, minor_units, amount_minor, latest_shipment_on, expires_on) IS NOT DISTINCT FROM
        (terms::jsonb ->> 'applicant_id', terms::jsonb ->> 'currency', (terms::jsonb ->> 'minor_units')::smallint,
        (terms::jsonb ->> 'amount_minor')::numeric, (terms::jsonb ->> 'latest_shipment_on')::date, (terms::jsonb ->> 'expires_on')::date)),
    CHECK (num_nonnulls(decided_by_kind, decided_by_id, decide_epoch, decided_at, decision_reason) IN (0, 5)
        AND (status IN ('received', 'superseded') OR decided_by_id IS NOT NULL)),
    -- STL-INV-020: whoever recorded a revision does not accept it.
    CHECK (status <> 'accepted' OR decided_by_id <> recorded_by_id)
);

CREATE UNIQUE INDEX letter_of_credit_accepted ON brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id) WHERE status = 'accepted';

-- The orders a revision covers, each with the part of its amount that pays for it.
CREATE TABLE brant_stl.letter_of_credit_order (
    tenant_id           text          NOT NULL,
    company_id          text          NOT NULL,
    letter_of_credit_id text          NOT NULL,
    revision            integer       NOT NULL,
    order_id            text          NOT NULL,
    amount_minor        numeric(24,0) NOT NULL CHECK (amount_minor > 0),
    PRIMARY KEY (tenant_id, company_id, letter_of_credit_id, revision, order_id),
    FOREIGN KEY (tenant_id, company_id, letter_of_credit_id, revision)
        REFERENCES brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id, revision)
);

CREATE INDEX letter_of_credit_of_order ON brant_stl.letter_of_credit_order (tenant_id, company_id, order_id);

-- What a review or a person found between the terms and an order.
CREATE TABLE brant_stl.letter_of_credit_finding (
    tenant_id           text        NOT NULL,
    company_id          text        NOT NULL,
    letter_of_credit_id text        NOT NULL,
    finding             integer     NOT NULL CHECK (finding > 0),
    revision            integer     NOT NULL,
    source              text        NOT NULL CHECK (source IN ('server', 'person')),
    code                text        NOT NULL,
    order_id            text        NOT NULL,
    must_amend          boolean     NOT NULL,
    stated              text        NOT NULL,
    expected            text        NOT NULL,
    detail              text        NOT NULL,
    status              text        NOT NULL CHECK (status IN ('open', 'cleared', 'waived')),
    found_by_kind       text        NOT NULL CHECK (found_by_kind = 'human'),
    found_by_id         text        NOT NULL,
    find_epoch          bigint      NOT NULL CHECK (find_epoch > 0),
    found_at            timestamptz NOT NULL,
    settled_by_kind     text        CHECK (settled_by_kind = 'human'),
    settled_by_id       text,
    settle_epoch        bigint      CHECK (settle_epoch > 0),
    settled_at          timestamptz,
    settle_reason       text        CHECK (char_length(settle_reason) <= 1000),
    PRIMARY KEY (tenant_id, company_id, letter_of_credit_id, finding),
    FOREIGN KEY (tenant_id, company_id, letter_of_credit_id, revision)
        REFERENCES brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id, revision),
    CHECK ((status = 'open') = (settled_by_id IS NULL) AND num_nonnulls(settled_by_kind, settled_by_id, settle_epoch, settled_at, settle_reason) IN (0, 5)),
    -- A waiver has a reason; a letter of credit in another currency than the order's is never waived.
    CHECK (status <> 'waived' OR (settle_reason <> '' AND code <> 'currency'))
);

-- The reviews: which revision was compared with which revision of each order. orders is [{order_id, order_revision,
-- order_hash, needed_minor}].
CREATE TABLE brant_stl.letter_of_credit_review (
    tenant_id           text        NOT NULL,
    company_id          text        NOT NULL,
    letter_of_credit_id text        NOT NULL,
    review              integer     NOT NULL CHECK (review > 0),
    revision            integer     NOT NULL,
    orders              jsonb       NOT NULL CHECK (jsonb_typeof(orders) = 'array'),
    reviewed_by_kind    text        NOT NULL CHECK (reviewed_by_kind = 'human'),
    reviewed_by_id      text        NOT NULL,
    review_epoch        bigint      NOT NULL CHECK (review_epoch > 0),
    reviewed_at         timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, letter_of_credit_id, review),
    FOREIGN KEY (tenant_id, company_id, letter_of_credit_id, revision)
        REFERENCES brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id, revision)
);

-- The amendments asked of the customer; answered_by is the revision received next.
CREATE TABLE brant_stl.letter_of_credit_request (
    tenant_id           text        NOT NULL,
    company_id          text        NOT NULL,
    letter_of_credit_id text        NOT NULL,
    request             integer     NOT NULL CHECK (request > 0),
    revision            integer     NOT NULL,
    findings            integer[]   NOT NULL CHECK (cardinality(findings) > 0),
    detail              text        NOT NULL CHECK (char_length(detail) BETWEEN 1 AND 4000),
    requested_by_kind   text        NOT NULL CHECK (requested_by_kind = 'human'),
    requested_by_id     text        NOT NULL,
    request_epoch       bigint      NOT NULL CHECK (request_epoch > 0),
    requested_at        timestamptz NOT NULL,
    answered_by         integer,
    PRIMARY KEY (tenant_id, company_id, letter_of_credit_id, request),
    FOREIGN KEY (tenant_id, company_id, letter_of_credit_id, revision)
        REFERENCES brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id, revision),
    FOREIGN KEY (tenant_id, company_id, letter_of_credit_id, answered_by)
        REFERENCES brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id, revision),
    CHECK (answered_by > revision)
);

-- A presentation of the documents of one shipment. last_day is the last day to present; a collection has none.
CREATE TABLE brant_stl.presentation (
    tenant_id              text          NOT NULL,
    company_id             text          NOT NULL,
    presentation_id        text          NOT NULL,
    status                 text          NOT NULL CHECK (status IN ('prepared', 'presented', 'honoured', 'accepted', 'deferred', 'refused', 'cancelled')),
    row_version            bigint        NOT NULL CHECK (row_version > 0),
    instrument             text          NOT NULL CHECK (instrument IN ('letter_of_credit', 'documents_against_payment', 'documents_against_acceptance')),
    letter_of_credit_id    text,
    letter_revision        integer,
    collection             jsonb,
    shipment_id            text          NOT NULL,
    order_id               text          NOT NULL,
    order_revision         bigint        NOT NULL CHECK (order_revision > 0),
    currency               text          NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    minor_units            smallint      NOT NULL CHECK (minor_units BETWEEN 0 AND 4),
    amount_minor           numeric(24,0) NOT NULL CHECK (amount_minor > 0),
    shipped_on             date,
    last_day               date,
    owner_actor_id         text          NOT NULL,
    owner_team_id          text          NOT NULL,
    prepared_by_kind       text          NOT NULL CHECK (prepared_by_kind = 'human'),
    prepared_by_id         text          NOT NULL,
    prepare_epoch          bigint        NOT NULL CHECK (prepare_epoch > 0),
    prepared_at            timestamptz   NOT NULL,
    updated_at             timestamptz   NOT NULL,
    presented_on           date,
    bank_reference         text          CHECK (char_length(bank_reference) BETWEEN 1 AND 128),
    presented_evidence_ids text[],
    presented_by_kind      text          CHECK (presented_by_kind = 'human'),
    presented_by_id        text,
    present_epoch          bigint        CHECK (present_epoch > 0),
    presented_at           timestamptz,
    answered_on            date,
    matures_on             date,
    answer_evidence_ids    text[],
    answer_reason          text          CHECK (char_length(answer_reason) <= 1000),
    answered_by_kind       text          CHECK (answered_by_kind = 'human'),
    answered_by_id         text,
    answer_epoch           bigint        CHECK (answer_epoch > 0),
    answered_at            timestamptz,
    cancelled_by_kind      text          CHECK (cancelled_by_kind = 'human'),
    cancelled_by_id        text,
    cancel_epoch           bigint        CHECK (cancel_epoch > 0),
    cancelled_at           timestamptz,
    cancel_reason          text          CHECK (char_length(cancel_reason) BETWEEN 1 AND 1000),
    PRIMARY KEY (tenant_id, company_id, presentation_id),
    FOREIGN KEY (tenant_id, company_id, letter_of_credit_id, letter_revision)
        REFERENCES brant_stl.letter_of_credit_revision (tenant_id, company_id, letter_of_credit_id, revision),
    CHECK ((instrument = 'letter_of_credit') = (letter_of_credit_id IS NOT NULL) AND num_nonnulls(letter_of_credit_id, letter_revision, last_day) IN (0, 3)
        AND (collection IS NULL) = (letter_of_credit_id IS NOT NULL)),
    CHECK (num_nonnulls(presented_on, bank_reference, presented_evidence_ids, presented_by_kind, presented_by_id, present_epoch, presented_at) IN (0, 7)
        AND (status IN ('prepared', 'cancelled') OR presented_on IS NOT NULL) AND (status <> 'prepared' OR presented_on IS NULL)),
    CHECK (num_nonnulls(answered_on, answer_evidence_ids, answer_reason, answered_by_kind, answered_by_id, answer_epoch, answered_at) IN (0, 7)
        AND (status IN ('honoured', 'accepted', 'deferred', 'refused')) = (answered_on IS NOT NULL)),
    CHECK ((status IN ('accepted', 'deferred')) = (matures_on IS NOT NULL) AND matures_on >= answered_on),
    CHECK (num_nonnulls(cancelled_by_kind, cancelled_by_id, cancel_epoch, cancelled_at, cancel_reason) IN (0, 5)
        AND (status = 'cancelled') = (cancelled_by_id IS NOT NULL))
);

-- STL-INV-021: one presentation of a shipment stands under a letter of credit, or as a collection of a kind.
CREATE UNIQUE INDEX presentation_standing ON brant_stl.presentation (tenant_id, company_id, shipment_id, instrument, coalesce(letter_of_credit_id, ''))
    WHERE status NOT IN ('refused', 'cancelled');
CREATE INDEX presentation_listing ON brant_stl.presentation (tenant_id, company_id, updated_at DESC, presentation_id DESC);
CREATE INDEX presentation_of_letter ON brant_stl.presentation (tenant_id, company_id, letter_of_credit_id) WHERE letter_of_credit_id IS NOT NULL;
CREATE INDEX presentation_of_order ON brant_stl.presentation (tenant_id, company_id, order_id);

-- A document presented: a version of FUL's document set or an EVD source, and what data can compare of it.
CREATE TABLE brant_stl.presentation_document (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    presentation_id text        NOT NULL,
    seq             integer     NOT NULL CHECK (seq > 0),
    kind            text        NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_]{0,63}$'),
    version         bigint      NOT NULL CHECK (version >= 0),
    number          text        NOT NULL,
    sha256          text        NOT NULL CHECK (sha256 = '' OR sha256 ~ '^[0-9a-f]{64}$'),
    source_id       text        NOT NULL,
    originals       integer     NOT NULL CHECK (originals BETWEEN 0 AND 99),
    copies          integer     NOT NULL CHECK (copies BETWEEN 0 AND 99 AND originals + copies > 0),
    states          jsonb       NOT NULL,
    added_by_kind   text        NOT NULL CHECK (added_by_kind = 'human'),
    added_by_id     text        NOT NULL,
    add_epoch       bigint      NOT NULL CHECK (add_epoch > 0),
    added_at        timestamptz NOT NULL,
    replaced        boolean     NOT NULL,
    PRIMARY KEY (tenant_id, company_id, presentation_id, seq),
    FOREIGN KEY (tenant_id, company_id, presentation_id) REFERENCES brant_stl.presentation (tenant_id, company_id, presentation_id),
    CHECK ((version > 0) = (source_id = '') AND (version > 0) = (sha256 <> ''))
);

CREATE UNIQUE INDEX presentation_document_kind ON brant_stl.presentation_document (tenant_id, company_id, presentation_id, kind) WHERE NOT replaced;

-- A discrepancy (不符点) of a presentation.
CREATE TABLE brant_stl.presentation_discrepancy (
    tenant_id        text        NOT NULL,
    company_id       text        NOT NULL,
    presentation_id  text        NOT NULL,
    discrepancy      integer     NOT NULL CHECK (discrepancy > 0),
    code             text        NOT NULL,
    source           text        NOT NULL CHECK (source IN ('server', 'person', 'bank')),
    stated           text        NOT NULL,
    found            text        NOT NULL,
    detail           text        NOT NULL,
    status           text        NOT NULL CHECK (status IN ('open', 'resolved')),
    raised_by_kind   text        NOT NULL CHECK (raised_by_kind = 'human'),
    raised_by_id     text        NOT NULL,
    raise_epoch      bigint      NOT NULL CHECK (raise_epoch > 0),
    raised_at        timestamptz NOT NULL,
    resolution       text        CHECK (resolution IN ('corrected', 'accepted_by_bank', 'accepted_by_applicant', 'not_a_discrepancy')),
    corrected_on     date,
    evidence_ids     text[],
    resolved_by_kind text        CHECK (resolved_by_kind = 'human'),
    resolved_by_id   text,
    resolve_epoch    bigint      CHECK (resolve_epoch > 0),
    resolved_at      timestamptz,
    resolve_reason   text        CHECK (char_length(resolve_reason) <= 1000),
    PRIMARY KEY (tenant_id, company_id, presentation_id, discrepancy),
    FOREIGN KEY (tenant_id, company_id, presentation_id) REFERENCES brant_stl.presentation (tenant_id, company_id, presentation_id),
    CHECK ((status = 'open') = (resolution IS NULL) AND num_nonnulls(resolution, evidence_ids, resolved_by_kind, resolved_by_id, resolve_epoch,
        resolved_at, resolve_reason) IN (0, 7)),
    CHECK ((resolution = 'corrected') = (corrected_on IS NOT NULL)),
    CHECK (resolution NOT IN ('accepted_by_bank', 'accepted_by_applicant') OR cardinality(evidence_ids) > 0),
    CHECK (resolution <> 'not_a_discrepancy' OR source <> 'bank')
);

-- The bank's answers to a presentation.
CREATE TABLE brant_stl.presentation_response (
    tenant_id        text        NOT NULL,
    company_id       text        NOT NULL,
    presentation_id  text        NOT NULL,
    response         integer     NOT NULL CHECK (response > 0),
    outcome          text        NOT NULL CHECK (outcome IN ('complying', 'discrepant')),
    received_on      date        NOT NULL,
    evidence_ids     text[]      NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20),
    recorded_by_kind text        NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id   text        NOT NULL,
    record_epoch     bigint      NOT NULL CHECK (record_epoch > 0),
    recorded_at      timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, presentation_id, response),
    FOREIGN KEY (tenant_id, company_id, presentation_id) REFERENCES brant_stl.presentation (tenant_id, company_id, presentation_id)
);

-- A root is inserted at version 1 in its first state and moves one version at a time along its state machine; what it was
-- recorded with never changes. Arguments: the first state, the moves, and the columns that move.
CREATE FUNCTION brant_stl.guard_letter_root() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' AND NEW.row_version = 1 AND NEW.status = TG_ARGV[0] THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.row_version = OLD.row_version + 1 AND OLD.status || '>' || NEW.status = ANY (string_to_array(TG_ARGV[1], ' '))
            AND (to_jsonb(NEW) - string_to_array(TG_ARGV[2], ' ')) IS NOT DISTINCT FROM (to_jsonb(OLD) - string_to_array(TG_ARGV[2], ' ')) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.%: it moves only along its state machine', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER letter_of_credit_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.letter_of_credit
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_root('received',
        'received>received received>accepted received>closed accepted>accepted accepted>closed',
        'status row_version revision number issuing_bic updated_at outcome unused_minor close_evidence_ids closed_by_kind closed_by_id close_epoch closed_at close_reason');
CREATE TRIGGER presentation_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.presentation
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_root('prepared',
        'prepared>prepared prepared>presented prepared>cancelled presented>presented presented>honoured presented>accepted presented>deferred presented>refused presented>cancelled',
        'status row_version shipped_on last_day updated_at presented_on bank_reference presented_evidence_ids presented_by_kind presented_by_id present_epoch presented_at answered_on matures_on answer_evidence_ids answer_reason answered_by_kind answered_by_id answer_epoch answered_at cancelled_by_kind cancelled_by_id cancel_epoch cancelled_at cancel_reason');

-- An entry is inserted once and never changes, or is inserted undecided and decided once. Arguments of the latter: the column
-- that decides, its value while undecided, and the columns the decision writes. An accepted revision is superseded once more.
CREATE FUNCTION brant_stl.guard_letter_entry() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' AND (TG_NARGS = 0 OR coalesce(to_jsonb(NEW) ->> TG_ARGV[0], '') = TG_ARGV[1]) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND TG_NARGS > 0 AND coalesce(to_jsonb(OLD) ->> TG_ARGV[0], '') = TG_ARGV[1]
            AND (to_jsonb(NEW) - string_to_array(TG_ARGV[2], ' ')) IS NOT DISTINCT FROM (to_jsonb(OLD) - string_to_array(TG_ARGV[2], ' ')) THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND TG_TABLE_NAME = 'letter_of_credit_revision' AND to_jsonb(OLD) ->> 'status' = 'accepted'
            AND to_jsonb(NEW) = to_jsonb(OLD) || '{"status": "superseded"}' THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_stl.%: an entry is written once and decided once', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER letter_of_credit_revision_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.letter_of_credit_revision
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry('status', 'received',
        'status decided_by_kind decided_by_id decide_epoch decided_at decision_reason');
CREATE TRIGGER letter_of_credit_order_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.letter_of_credit_order
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry();
CREATE TRIGGER letter_of_credit_finding_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.letter_of_credit_finding
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry('status', 'open',
        'status settled_by_kind settled_by_id settle_epoch settled_at settle_reason');
CREATE TRIGGER letter_of_credit_review_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.letter_of_credit_review
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry();
CREATE TRIGGER letter_of_credit_request_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.letter_of_credit_request
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry('answered_by', '', 'answered_by');
CREATE TRIGGER presentation_document_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.presentation_document
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry('replaced', 'false', 'replaced');
CREATE TRIGGER presentation_discrepancy_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.presentation_discrepancy
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry('status', 'open',
        'status resolution corrected_on evidence_ids resolved_by_kind resolved_by_id resolve_epoch resolved_at resolve_reason');
CREATE TRIGGER presentation_response_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_stl.presentation_response
    FOR EACH ROW EXECUTE FUNCTION brant_stl.guard_letter_entry();

-- At commit, for a letter of credit a command touched: its orders are covered for at most its amount (STL-INV-019); the
-- revision that counts is the accepted one, or the last received while none is, with the number and the bank the root names;
-- it is accepted exactly when a revision is; no presentation the bank has not got yet stands on other terms than the
-- accepted ones (STL-INV-021); and a revision is accepted with nothing open that has to be amended (STL-INV-020; a later
-- review of it may find more).
CREATE FUNCTION brant_stl.check_letter_of_credit() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_r record;
BEGIN
    SELECT r.status, r.amount_minor, r.terms::jsonb AS terms, r.decided_at,
        (SELECT coalesce(sum(o.amount_minor), 0) FROM brant_stl.letter_of_credit_order o WHERE o.tenant_id = r.tenant_id
            AND o.company_id = r.company_id AND o.letter_of_credit_id = r.letter_of_credit_id AND o.revision = r.revision) AS covered,
        (SELECT coalesce(max(x.revision) FILTER (WHERE x.status = 'accepted'), max(x.revision) FILTER (WHERE x.status = 'received'))
            FROM brant_stl.letter_of_credit_revision x WHERE x.tenant_id = r.tenant_id AND x.company_id = r.company_id
                AND x.letter_of_credit_id = r.letter_of_credit_id) AS counts
      INTO v_r
    FROM brant_stl.letter_of_credit_revision r
    WHERE r.tenant_id = NEW.tenant_id AND r.company_id = NEW.company_id AND r.letter_of_credit_id = NEW.letter_of_credit_id AND r.revision = NEW.revision;
    IF NOT FOUND OR v_r.covered NOT BETWEEN 1 AND v_r.amount_minor OR NEW.revision IS DISTINCT FROM v_r.counts
            OR (NEW.number, NEW.issuing_bic) IS DISTINCT FROM (v_r.terms ->> 'number', v_r.terms #>> '{issuing_bank,bic}')
            OR (NEW.status <> 'closed' AND NEW.status <> v_r.status) THEN
        RAISE EXCEPTION 'brant_stl.letter_of_credit: % does not stand on the terms that count', NEW.letter_of_credit_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.status = 'accepted' AND EXISTS (SELECT 1 FROM brant_stl.presentation p WHERE p.tenant_id = NEW.tenant_id AND p.company_id = NEW.company_id
            AND p.letter_of_credit_id = NEW.letter_of_credit_id AND p.status = 'prepared' AND p.letter_revision <> NEW.revision) THEN
        RAISE EXCEPTION 'brant_stl.letter_of_credit: a presentation under % is prepared by other terms (STL-INV-021)', NEW.letter_of_credit_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.status = 'accepted' AND v_r.decided_at = NEW.updated_at AND EXISTS (SELECT 1 FROM brant_stl.letter_of_credit_finding f
            WHERE f.tenant_id = NEW.tenant_id AND f.company_id = NEW.company_id AND f.letter_of_credit_id = NEW.letter_of_credit_id
                AND f.status = 'open' AND f.must_amend) THEN
        RAISE EXCEPTION 'brant_stl.letter_of_credit: % is accepted with a finding open (STL-INV-020)', NEW.letter_of_credit_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER letter_of_credit_terms AFTER INSERT OR UPDATE ON brant_stl.letter_of_credit
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_letter_of_credit();

-- At commit, for a presentation a command touched (STL-INV-022): an undertaking stands on no open discrepancy, a refusal
-- excepted, and whoever prepared the presentation judged none of its discrepancies to be none.
CREATE FUNCTION brant_stl.check_presentation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM brant_stl.presentation_discrepancy d WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id
            AND d.presentation_id = NEW.presentation_id AND ((d.status = 'open' AND NEW.status IN ('honoured', 'accepted', 'deferred'))
                OR (d.resolution = 'not_a_discrepancy' AND d.resolved_by_id = NEW.prepared_by_id))) THEN
        RAISE EXCEPTION 'brant_stl.presentation: a discrepancy of % is not settled as it has to be (STL-INV-022)', NEW.presentation_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER presentation_discrepancies AFTER INSERT OR UPDATE ON brant_stl.presentation
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION brant_stl.check_presentation();

-- PaymentConditionGuard v2 (R45), next to v1, which stays: the condition of an order revision for a scope and a shipment. Its
-- first columns are v1's, and where no stage the scope asks for names an instrument the answer is v1's. Otherwise:
--
--   shipment   A stage paid by letter of credit has to be covered: what the order's accepted letters of credit still give on
--              the day of p_at (UTC; latest shipment date and expiry not passed), and what other shipments drew and was not
--              paid yet, reach what of the stage is not paid. The plus tolerance does not count. What this shipment's own
--              presentation draws is not used up: the goods have not left. Blocked: letter_of_credit_insufficient,
--              letter_of_credit_late, letter_of_credit_not_accepted or letter_of_credit_missing.
--   documents  A stage paid by letter of credit or by documents against payment needs a presentation of this shipment that
--              stands, with no discrepancy open. One the bank has not got yet has to be in time on the day of p_at (UTC), or
--              late with acceptance: past its last day the documents would leave with a discrepancy. Blocked: discrepancy_open,
--              presentation_late, presentation_refused or presentation_missing, before any stage that is only unpaid, because
--              no exception covers them. A stage that is paid needs no presentation, but a discrepancy blocks it too: what a
--              bank paid in spite of one it may ask back.
--
-- secured_minor is what of required_minor is not applied and stands on the instruments. letter_of_credit_ids and
-- presentation_ids name those the answer rests on, bill_of_lading_versions the versions of the bill of lading they present: the
-- caller releases no other. Locks, FOR SHARE and in ID order, after the account v1 locks: the order's letters of credit, then
-- for documents the shipment's presentations. Every STL command that changes one of them locks the letter of credit, then the
-- presentation, FOR UPDATE.
CREATE FUNCTION brant_stl.guard_payment_condition_v2(p_order_id text, p_order_revision bigint, p_scope text, p_shipment_id text, p_at timestamptz)
    RETURNS TABLE (status text, reason text, order_revision bigint, order_hash text, currency text, required_minor numeric,
                   applied_minor numeric, stage_id text, stage_trigger text, stage_due_minor numeric, stage_applied_minor numeric,
                   shortfall_minor numeric, checked_at timestamptz, code text, stage_instrument text, secured_minor numeric,
                   letter_of_credit_ids text[], presentation_ids text[], bill_of_lading_versions bigint[])
    LANGUAGE plpgsql VOLATILE SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    v_tenant        text := pg_catalog.current_setting('app.tenant_id', true);
    v_company       text := pg_catalog.current_setting('app.company_id', true);
    v_day           date := (p_at AT TIME ZONE 'UTC')::date;
    v_g             record;
    v_l             record;
    v_p             record;
    v_s             record;
    v_pool          numeric := 0;
    v_uncovered     text := '';
    v_letters       text[];
    v_presentations text[];
    v_ladings       bigint[];
    v_required      numeric := 0;
    v_applied       numeric := 0;
    v_secured       numeric := 0;
    v_left          numeric;
    v_taken         numeric;
    v_reason        text;
    v_blocked       text := '';
    v_first         record;
BEGIN
    IF p_shipment_id IS NULL THEN
        RAISE EXCEPTION 'brant_stl.guard_payment_condition_v2: shipment_id is required' USING ERRCODE = 'null_value_not_allowed';
    END IF;
    SELECT * INTO v_g FROM brant_stl.guard_payment_condition_v1(p_order_id, p_order_revision, p_scope, p_at);
    IF v_g.reason IN ('no_account', 'revision_mismatch') OR NOT EXISTS (SELECT 1 FROM brant_stl.order_account_stage s
            WHERE s.tenant_id = v_tenant AND s.company_id = v_company AND s.order_id = p_order_id AND s.order_revision = v_g.order_revision
                AND (s.instrument = 'letter_of_credit' OR (p_scope = 'documents' AND s.instrument = 'documents_against_payment'))) THEN
        RETURN QUERY SELECT v_g.status, v_g.reason, v_g.order_revision, v_g.order_hash, v_g.currency, v_g.required_minor, v_g.applied_minor,
            v_g.stage_id, v_g.stage_trigger, v_g.stage_due_minor, v_g.stage_applied_minor, v_g.shortfall_minor, v_g.checked_at, v_g.code,
            NULL::text, NULL::numeric, NULL::text[], NULL::text[], NULL::bigint[];
        RETURN;
    END IF;

    PERFORM 1 FROM brant_stl.letter_of_credit l
    WHERE l.tenant_id = v_tenant AND l.company_id = v_company AND l.letter_of_credit_id IN (SELECT o.letter_of_credit_id
        FROM brant_stl.letter_of_credit_order o WHERE o.tenant_id = v_tenant AND o.company_id = v_company AND o.order_id = p_order_id)
    ORDER BY l.letter_of_credit_id FOR SHARE;
    IF p_scope = 'documents' THEN
        PERFORM 1 FROM brant_stl.presentation p
        WHERE p.tenant_id = v_tenant AND p.company_id = v_company AND p.shipment_id = p_shipment_id
        ORDER BY p.presentation_id FOR SHARE;
        -- A refused presentation counts no more once the documents are presented again.
        SELECT array_agg(p.presentation_id ORDER BY p.presentation_id),
            array_agg(DISTINCT p.letter_of_credit_id ORDER BY p.letter_of_credit_id) FILTER (WHERE p.letter_of_credit_id IS NOT NULL)
          INTO v_presentations, v_letters
        FROM brant_stl.presentation p
        WHERE p.tenant_id = v_tenant AND p.company_id = v_company AND p.shipment_id = p_shipment_id AND p.status <> 'cancelled'
            AND p.instrument <> 'documents_against_acceptance' AND (p.status <> 'refused' OR NOT EXISTS (SELECT 1 FROM brant_stl.presentation x
                WHERE x.tenant_id = p.tenant_id AND x.company_id = p.company_id AND x.shipment_id = p.shipment_id AND x.instrument = p.instrument
                    AND x.status NOT IN ('refused', 'cancelled')));
        SELECT array_agg(DISTINCT d.version ORDER BY d.version) INTO v_ladings
        FROM brant_stl.presentation p JOIN brant_stl.presentation_document d ON d.tenant_id = p.tenant_id AND d.company_id = p.company_id
            AND d.presentation_id = p.presentation_id AND d.kind = 'bill_of_lading' AND NOT d.replaced
        WHERE p.tenant_id = v_tenant AND p.company_id = v_company AND p.shipment_id = p_shipment_id AND p.status NOT IN ('refused', 'cancelled')
            AND p.instrument <> 'documents_against_acceptance';
    ELSE
        -- What each letter of credit gives the order: at most what is left of the order's part, and of the whole.
        SELECT coalesce(sum(x.room) FILTER (WHERE x.standing AND x.in_time), 0) AS room,
            array_agg(x.letter_of_credit_id ORDER BY x.letter_of_credit_id) FILTER (WHERE x.standing AND x.in_time) AS in_force,
            array_agg(x.letter_of_credit_id ORDER BY x.letter_of_credit_id) FILTER (WHERE x.standing AND NOT x.in_time) AS late,
            array_agg(x.letter_of_credit_id ORDER BY x.letter_of_credit_id) FILTER (WHERE x.status = 'received') AS waiting
          INTO v_l
        FROM (SELECT l.letter_of_credit_id, l.status, l.status = 'accepted' AS standing,
                r.expires_on >= v_day AND (r.latest_shipment_on IS NULL OR r.latest_shipment_on >= v_day) AS in_time,
                greatest(0, least(o.amount_minor - d.for_order, r.amount_minor - d.in_all)) AS room
            FROM brant_stl.letter_of_credit l
            JOIN brant_stl.letter_of_credit_revision r ON r.tenant_id = l.tenant_id AND r.company_id = l.company_id
                AND r.letter_of_credit_id = l.letter_of_credit_id AND r.revision = l.revision AND r.currency = v_g.currency
            JOIN brant_stl.letter_of_credit_order o ON o.tenant_id = l.tenant_id AND o.company_id = l.company_id
                AND o.letter_of_credit_id = l.letter_of_credit_id AND o.revision = l.revision AND o.order_id = p_order_id
            CROSS JOIN LATERAL (SELECT coalesce(sum(p.amount_minor), 0) AS in_all,
                    coalesce(sum(p.amount_minor) FILTER (WHERE p.order_id = p_order_id), 0) AS for_order
                FROM brant_stl.presentation p WHERE p.tenant_id = l.tenant_id AND p.company_id = l.company_id
                    AND p.letter_of_credit_id = l.letter_of_credit_id AND p.shipment_id <> p_shipment_id
                    AND p.status NOT IN ('refused', 'cancelled')) d
            WHERE l.tenant_id = v_tenant AND l.company_id = v_company) x;
        v_uncovered := CASE WHEN v_l.in_force IS NOT NULL THEN 'letter_of_credit_insufficient' WHEN v_l.late IS NOT NULL THEN 'letter_of_credit_late'
            WHEN v_l.waiting IS NOT NULL THEN 'letter_of_credit_not_accepted' ELSE 'letter_of_credit_missing' END;
        v_letters := coalesce(v_l.in_force, v_l.late, v_l.waiting);
        -- What other shipments drew for the order pays the stage as it is paid: what was paid of it is applied already.
        SELECT v_l.room + greatest(0, (SELECT coalesce(sum(p.amount_minor), 0) FROM brant_stl.presentation p WHERE p.tenant_id = v_tenant
                AND p.company_id = v_company AND p.order_id = p_order_id AND p.instrument = 'letter_of_credit' AND p.shipment_id <> p_shipment_id
                AND p.status NOT IN ('refused', 'cancelled'))
            - (SELECT coalesce(sum(least(s.amount_minor, (SELECT coalesce(sum(x.amount_minor), 0) FROM brant_stl.application x
                    WHERE x.tenant_id = s.tenant_id AND x.company_id = s.company_id AND x.order_id = s.order_id AND x.order_revision <= s.order_revision
                        AND x.stage_id = s.stage_id AND x.status = 'applied'))), 0) FROM brant_stl.order_account_stage s WHERE s.tenant_id = v_tenant
                AND s.company_id = v_company AND s.order_id = p_order_id AND s.order_revision = v_g.order_revision AND s.instrument = 'letter_of_credit'))
          INTO v_pool;
    END IF;

    FOR v_s IN
        SELECT s.stage_id, s.stage_trigger, s.amount_minor, s.instrument,
            (SELECT coalesce(sum(x.amount_minor), 0) FROM brant_stl.application x WHERE x.tenant_id = s.tenant_id AND x.company_id = s.company_id
                AND x.order_id = s.order_id AND x.order_revision <= s.order_revision AND x.stage_id = s.stage_id AND x.status = 'applied') AS applied
        FROM brant_stl.order_account_stage s
        WHERE s.tenant_id = v_tenant AND s.company_id = v_company AND s.order_id = p_order_id AND s.order_revision = v_g.order_revision
            AND (s.stage_trigger IN ('order_confirmed', 'before_shipment') OR s.instrument = 'letter_of_credit'
                OR (p_scope = 'documents' AND s.stage_trigger IN ('after_shipment', 'after_invoice') AND s.release_control = 'documents'))
        ORDER BY s.seq
    LOOP
        v_required := v_required + v_s.amount_minor;
        v_applied := v_applied + least(v_s.applied, v_s.amount_minor);
        v_left := greatest(0, v_s.amount_minor - v_s.applied);
        v_taken := 0;
        v_reason := CASE WHEN v_left > 0 THEN 'stage_unpaid' ELSE '' END;
        IF v_s.instrument <> '' AND p_scope = 'shipment' THEN
            v_taken := least(v_left, v_pool);
            v_pool := v_pool - v_taken;
            v_reason := CASE WHEN v_taken < v_left THEN v_uncovered ELSE '' END;
        ELSIF v_s.instrument <> '' THEN
            SELECT count(*) FILTER (WHERE p.status <> 'refused') AS standing, count(*) FILTER (WHERE p.status = 'refused') AS refused,
                count(*) FILTER (WHERE p.status <> 'refused' AND EXISTS (SELECT 1 FROM brant_stl.presentation_discrepancy d WHERE d.tenant_id = p.tenant_id
                    AND d.company_id = p.company_id AND d.presentation_id = p.presentation_id AND d.status = 'open')) AS discrepant,
                count(*) FILTER (WHERE p.status = 'prepared' AND p.last_day < v_day AND NOT EXISTS (SELECT 1 FROM brant_stl.presentation_discrepancy d
                    WHERE d.tenant_id = p.tenant_id AND d.company_id = p.company_id AND d.presentation_id = p.presentation_id
                        AND d.code = 'presented_late' AND d.resolution <> 'corrected')) AS late
              INTO v_p
            FROM brant_stl.presentation p WHERE p.tenant_id = v_tenant AND p.company_id = v_company AND p.shipment_id = p_shipment_id
                AND p.instrument = v_s.instrument AND p.status <> 'cancelled';
            v_reason := CASE WHEN v_p.discrepant > 0 THEN 'discrepancy_open' WHEN v_left = 0 THEN '' WHEN v_p.late > 0 THEN 'presentation_late'
                WHEN v_p.standing > 0 THEN '' WHEN v_p.refused > 0 THEN 'presentation_refused' ELSE 'presentation_missing' END;
            v_taken := CASE v_reason WHEN '' THEN v_left ELSE 0 END;
        END IF;
        v_secured := v_secured + v_taken;
        IF v_reason <> '' AND (v_blocked = '' OR (p_scope = 'documents' AND v_blocked = 'stage_unpaid' AND v_reason <> 'stage_unpaid')) THEN
            SELECT v_s.stage_id AS stage_id, v_s.stage_trigger AS stage_trigger, v_s.amount_minor AS amount_minor, v_s.applied AS applied,
                v_s.instrument AS instrument, v_left - v_taken AS shortfall INTO v_first;
            v_blocked := v_reason;
        END IF;
    END LOOP;
    IF v_blocked <> '' THEN
        RETURN QUERY SELECT 'blocked'::text, v_blocked, v_g.order_revision, v_g.order_hash, v_g.currency, v_required, v_applied, v_first.stage_id,
            v_first.stage_trigger, v_first.amount_minor, v_first.applied, v_first.shortfall, p_at, 'COMMERCIAL_RELEASE_BLOCKED'::text,
            nullif(v_first.instrument, ''), v_secured, v_letters, v_presentations, v_ladings;
        RETURN;
    END IF;
    RETURN QUERY SELECT 'satisfied'::text, ''::text, v_g.order_revision, v_g.order_hash, v_g.currency, v_required, v_applied, NULL::text, NULL::text,
        NULL::numeric, NULL::numeric, NULL::numeric, p_at, NULL::text, NULL::text, v_secured, v_letters, v_presentations, v_ladings;
END
$$;

REVOKE ALL ON FUNCTION brant_stl.guard_payment_condition_v2(text, bigint, text, text, timestamptz) FROM PUBLIC;

-- Row-level security: every table on app.tenant_id and app.company_id ---------------------------------------------

ALTER TABLE brant_stl.letter_of_credit ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.letter_of_credit FORCE ROW LEVEL SECURITY;
CREATE POLICY letter_of_credit_scope ON brant_stl.letter_of_credit
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.letter_of_credit_revision ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.letter_of_credit_revision FORCE ROW LEVEL SECURITY;
CREATE POLICY letter_of_credit_revision_scope ON brant_stl.letter_of_credit_revision
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.letter_of_credit_order ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.letter_of_credit_order FORCE ROW LEVEL SECURITY;
CREATE POLICY letter_of_credit_order_scope ON brant_stl.letter_of_credit_order
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.letter_of_credit_finding ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.letter_of_credit_finding FORCE ROW LEVEL SECURITY;
CREATE POLICY letter_of_credit_finding_scope ON brant_stl.letter_of_credit_finding
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.letter_of_credit_review ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.letter_of_credit_review FORCE ROW LEVEL SECURITY;
CREATE POLICY letter_of_credit_review_scope ON brant_stl.letter_of_credit_review
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.letter_of_credit_request ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.letter_of_credit_request FORCE ROW LEVEL SECURITY;
CREATE POLICY letter_of_credit_request_scope ON brant_stl.letter_of_credit_request
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.presentation ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.presentation FORCE ROW LEVEL SECURITY;
CREATE POLICY presentation_scope ON brant_stl.presentation
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.presentation_document ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.presentation_document FORCE ROW LEVEL SECURITY;
CREATE POLICY presentation_document_scope ON brant_stl.presentation_document
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.presentation_discrepancy ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.presentation_discrepancy FORCE ROW LEVEL SECURITY;
CREATE POLICY presentation_discrepancy_scope ON brant_stl.presentation_discrepancy
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_stl.presentation_response ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_stl.presentation_response FORCE ROW LEVEL SECURITY;
CREATE POLICY presentation_response_scope ON brant_stl.presentation_response
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
