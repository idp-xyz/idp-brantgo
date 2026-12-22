-- EVD (S7-07 standard mail over IMAP and SMTP): mail that came in, archived as evidence, and mail people
-- send (tactical model EVD-AGG-MailMessage, SM-EVD-MAIL-MESSAGE, EVD-INV-002; EVD-AGG-OutgoingMail,
-- SM-EVD-OUTGOING-MAIL, EVD-INV-003; Context Map R94 PTY→EVD, R95 POL→EVD, R96 FUL→EVD, R65 TRD→EVD,
-- R16 EVD→TRD).
--
-- mail_account      a mailbox of the company the mail worker opened: its address and what it is used for. It
--                   says that the channel exists. No server, user name or password is in the database.
-- mail_message      a message as it came: what it says of itself, and what it is filed as now. The same
--                   message found again, in whatever place, is the same row (content_sha256).
-- mail_filing       every filing of a message, the first one included; row_version counts them.
-- mail_message_raw  the message as the server gave it, byte for byte; one above the limit has none.
-- mail_location     where a message lies on the server (mailbox, UIDVALIDITY, UID). A place is archived once,
--                   whoever fetches it, and the highest UID archived is where the next fetch begins.
-- mail_part         what a message holds and what became of it: a source, a file, or refused and why.
-- outgoing_mail     a mail a person prepared. Its content never changes; its state does.
-- outgoing_mail_attempt  one release of it by a person, and what became of that sending.
-- mail_report       what a delivery report (a bounce) says about a mail we sent.
--
-- The author of a message, its date and its Message-ID are what the message says. The results of SPF, DKIM and
-- DMARC are what one of its headers states; nobody here checked them.

CREATE TABLE brant_evd.mail_account (
    tenant_id   text        NOT NULL,
    company_id  text        NOT NULL,
    account_ref text        NOT NULL CHECK (account_ref ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    address     text        NOT NULL CHECK (char_length(address) BETWEEN 3 AND 254),
    receives    boolean     NOT NULL,
    sends       boolean     NOT NULL,
    row_version bigint      NOT NULL CHECK (row_version > 0),
    opened_at   timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, account_ref)
);

CREATE TABLE brant_evd.outgoing_mail (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    mail_id         text        NOT NULL CHECK (mail_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    account_ref     text        NOT NULL,
    from_address    text        NOT NULL CHECK (char_length(from_address) BETWEEN 3 AND 254),
    to_addresses    text[]      NOT NULL CHECK (cardinality(to_addresses) BETWEEN 1 AND 20),
    cc_addresses    text[]      NOT NULL CHECK (cardinality(cc_addresses) <= 20),
    subject         text        NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 200),
    body_text       text        NOT NULL CHECK (char_length(body_text) BETWEEN 1 AND 50000),
    object_type     text        NOT NULL CHECK (object_type IN ('quote', 'order', 'shipment_document_set')),
    object_id       text        NOT NULL CHECK (object_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    object_revision bigint      CHECK (object_revision >= 1),
    content_sha256  text        NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    -- The Message-ID of every attempt: a reader who got the mail twice can tell that it is one mail.
    header_id       text        NOT NULL CHECK (char_length(header_id) BETWEEN 3 AND 320),
    status          text        NOT NULL CHECK (status IN ('prepared', 'released', 'sending', 'sent', 'refused', 'not_sent', 'unknown', 'cancelled')),
    attempt         int         NOT NULL CHECK (attempt >= 0),
    sent_at         timestamptz,
    returned_at     timestamptz,
    cancelled_by_id text,
    cancel_epoch    bigint      CHECK (cancel_epoch > 0),
    cancelled_at    timestamptz,
    cancel_reason   text        CHECK (char_length(cancel_reason) BETWEEN 1 AND 1000),
    row_version     bigint      NOT NULL CHECK (row_version > 0),
    prepared_by_id  text        NOT NULL,
    prepared_epoch  bigint      NOT NULL CHECK (prepared_epoch > 0),
    prepared_at     timestamptz NOT NULL,
    owner_actor_id  text        NOT NULL,
    owner_team_id   text,
    updated_at      timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, mail_id),
    UNIQUE (tenant_id, company_id, header_id),
    FOREIGN KEY (tenant_id, company_id, account_ref) REFERENCES brant_evd.mail_account (tenant_id, company_id, account_ref),
    CHECK ((object_type = 'shipment_document_set') = (object_revision IS NULL)),
    CHECK ((status = 'sent') = (sent_at IS NOT NULL)),
    CHECK (attempt > 0 OR status IN ('prepared', 'cancelled')),
    CHECK (num_nonnulls(cancelled_by_id, cancel_epoch, cancelled_at, cancel_reason) = CASE status WHEN 'cancelled' THEN 4 ELSE 0 END)
);
CREATE INDEX outgoing_mail_listing ON brant_evd.outgoing_mail (tenant_id, company_id, updated_at DESC, mail_id DESC);
CREATE INDEX outgoing_mail_of_object ON brant_evd.outgoing_mail (tenant_id, company_id, object_type, object_id, updated_at DESC, mail_id DESC);
-- What the mail worker looks for: released, being sent, and of unknown result.
CREATE INDEX outgoing_mail_open ON brant_evd.outgoing_mail (tenant_id, company_id, account_ref, status, updated_at)
    WHERE status IN ('released', 'sending', 'unknown');

CREATE TABLE brant_evd.outgoing_mail_attachment (
    tenant_id   text NOT NULL,
    company_id  text NOT NULL,
    mail_id     text NOT NULL,
    seq         int  NOT NULL CHECK (seq >= 1),
    file_id     text NOT NULL,
    file_sha256 text NOT NULL,
    PRIMARY KEY (tenant_id, company_id, mail_id, seq),
    UNIQUE (tenant_id, company_id, mail_id, file_id),
    FOREIGN KEY (tenant_id, company_id, mail_id) REFERENCES brant_evd.outgoing_mail (tenant_id, company_id, mail_id),
    FOREIGN KEY (tenant_id, company_id, file_id, file_sha256) REFERENCES brant_evd.business_file (tenant_id, company_id, file_id, sha256)
);
CREATE INDEX outgoing_mail_attachment_file ON brant_evd.outgoing_mail_attachment (tenant_id, company_id, file_id);

CREATE TABLE brant_evd.outgoing_mail_attempt (
    tenant_id        text        NOT NULL,
    company_id       text        NOT NULL,
    mail_id          text        NOT NULL,
    attempt          int         NOT NULL CHECK (attempt >= 1),
    operation_id     text        NOT NULL CHECK (operation_id ~ '^op-[0-9a-f]{40}$'),
    -- The content the person who released it confirmed.
    content_sha256   text        NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    released_by_id   text        NOT NULL,
    released_epoch   bigint      NOT NULL CHECK (released_epoch > 0),
    released_at      timestamptz NOT NULL,
    started_at       timestamptz,
    outcome          text        CHECK (outcome IN ('sent', 'refused', 'not_sent', 'unknown')),
    settled_at       timestamptz,
    stage            text        CHECK (stage IN ('check', 'connect', 'tls', 'auth', 'sender', 'recipient', 'data', 'end')),
    reply_code       int         CHECK (reply_code BETWEEN 200 AND 599),
    status_code      text        CHECK (char_length(status_code) BETWEEN 1 AND 20),
    detail           text        CHECK (char_length(detail) BETWEEN 1 AND 500),
    recipient        text        CHECK (char_length(recipient) BETWEEN 1 AND 320),
    -- The copy found in the account's mailbox of sent mail: evidence that the server took the mail.
    copy_mailbox     text        CHECK (char_length(copy_mailbox) BETWEEN 1 AND 255),
    copy_uid         bigint      CHECK (copy_uid BETWEEN 1 AND 4294967295),
    copy_found_at    timestamptz,
    -- What a person found out about an unknown result.
    reconciled_as    text        CHECK (reconciled_as IN ('delivered', 'not_delivered')),
    evidence         text        CHECK (char_length(evidence) BETWEEN 1 AND 1000),
    reconciled_by_id text,
    reconciled_epoch bigint      CHECK (reconciled_epoch > 0),
    reconciled_at    timestamptz,
    PRIMARY KEY (tenant_id, company_id, mail_id, attempt),
    UNIQUE (tenant_id, company_id, operation_id),
    FOREIGN KEY (tenant_id, company_id, mail_id) REFERENCES brant_evd.outgoing_mail (tenant_id, company_id, mail_id),
    CHECK ((outcome IS NULL) = (settled_at IS NULL)),
    CHECK (num_nonnulls(copy_mailbox, copy_uid, copy_found_at) IN (0, 3)),
    CHECK (num_nonnulls(reconciled_as, evidence, reconciled_by_id, reconciled_epoch, reconciled_at) IN (0, 5)),
    CHECK (reconciled_as IS NULL OR outcome = 'unknown')
);

CREATE TABLE brant_evd.mail_message (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    message_id      text        NOT NULL CHECK (message_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    account_ref     text        NOT NULL,
    -- What the message says: Message-ID, date, people, subject and body as they were written.
    content_sha256  text        NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    header_id       text        CHECK (char_length(header_id) BETWEEN 1 AND 998),
    size_bytes      bigint      NOT NULL CHECK (size_bytes >= 0),
    received_at     timestamptz NOT NULL,
    stated_date     timestamptz,
    in_reply_to     text[]      NOT NULL,
    reference_ids   text[]      NOT NULL,
    -- The first author's name and address, as a list shows and finds them.
    sender          text        NOT NULL CHECK (char_length(sender) <= 600),
    from_list       jsonb       NOT NULL,
    to_list         jsonb       NOT NULL,
    cc_list         jsonb       NOT NULL,
    subject         text        NOT NULL CHECK (char_length(subject) <= 998),
    from_html       boolean     NOT NULL,
    text_note       text        NOT NULL,
    authentication  jsonb,
    -- The mail of ours it answers or reports on.
    answers_mail_id text,
    archived_at     timestamptz NOT NULL,
    -- What it is filed as now: the filing of its row_version.
    status          text        NOT NULL CHECK (status IN ('unfiled', 'filed', 'dismissed')),
    customer_id     text        CHECK (customer_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    object_type     text        CHECK (object_type ~ '^[a-z][a-z0-9_]{0,39}$'),
    object_id       text        CHECK (object_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    row_version     bigint      NOT NULL CHECK (row_version > 0),
    owner_actor_id  text        NOT NULL,
    owner_team_id   text,
    updated_at      timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, message_id),
    UNIQUE (tenant_id, company_id, account_ref, content_sha256),
    FOREIGN KEY (tenant_id, company_id, account_ref) REFERENCES brant_evd.mail_account (tenant_id, company_id, account_ref),
    FOREIGN KEY (tenant_id, company_id, answers_mail_id) REFERENCES brant_evd.outgoing_mail (tenant_id, company_id, mail_id),
    CHECK ((object_type IS NULL) = (object_id IS NULL)),
    CHECK ((status = 'filed') = (customer_id IS NOT NULL OR object_id IS NOT NULL))
);
-- mail_message.list: the latest first, and the narrower lists of a worklist, a customer and an object.
CREATE INDEX mail_message_listing ON brant_evd.mail_message (tenant_id, company_id, received_at DESC, message_id DESC);
CREATE INDEX mail_message_of_status ON brant_evd.mail_message (tenant_id, company_id, status, received_at DESC, message_id DESC);
CREATE INDEX mail_message_of_customer ON brant_evd.mail_message (tenant_id, company_id, customer_id, received_at DESC, message_id DESC)
    WHERE customer_id IS NOT NULL;
CREATE INDEX mail_message_of_object ON brant_evd.mail_message (tenant_id, company_id, object_type, object_id, received_at DESC, message_id DESC)
    WHERE object_id IS NOT NULL;

CREATE TABLE brant_evd.mail_filing (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    message_id      text        NOT NULL,
    version         bigint      NOT NULL CHECK (version > 0),
    status          text        NOT NULL CHECK (status IN ('unfiled', 'filed', 'dismissed')),
    -- sender: the address of one customer's contact; report: a delivery report about a mail of ours.
    basis           text        CHECK (basis IN ('sender', 'report', 'person')),
    customer_id     text        CHECK (customer_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    contact_id      text        CHECK (contact_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    object_type     text        CHECK (object_type ~ '^[a-z][a-z0-9_]{0,39}$'),
    object_id       text        CHECK (object_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    object_revision bigint      CHECK (object_revision >= 1),
    object_number   text        CHECK (char_length(object_number) BETWEEN 1 AND 64),
    reason          text        CHECK (char_length(reason) BETWEEN 1 AND 1000),
    filed_by_kind   text        NOT NULL CHECK (filed_by_kind IN ('human', 'system')),
    filed_by_id     text        NOT NULL,
    filed_epoch     bigint      NOT NULL CHECK (filed_epoch > 0),
    filed_at        timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, message_id, version),
    FOREIGN KEY (tenant_id, company_id, message_id) REFERENCES brant_evd.mail_message (tenant_id, company_id, message_id),
    CHECK ((object_type IS NULL) = (object_id IS NULL)),
    CHECK (object_id IS NOT NULL OR (object_revision IS NULL AND object_number IS NULL)),
    CHECK (contact_id IS NULL OR customer_id IS NOT NULL),
    CHECK ((status = 'filed') = (customer_id IS NOT NULL OR object_id IS NOT NULL)),
    CHECK (CASE WHEN filed_by_kind = 'human' THEN basis IS NOT DISTINCT FROM 'person' AND status <> 'unfiled' AND (status = 'filed' OR reason IS NOT NULL)
        ELSE version = 1 AND status <> 'dismissed' AND (basis IS NOT NULL) = (status = 'filed') AND basis IS DISTINCT FROM 'person' END)
);

CREATE TABLE brant_evd.mail_message_raw (
    tenant_id  text  NOT NULL,
    company_id text  NOT NULL,
    message_id text  NOT NULL,
    sha256     text  NOT NULL,
    content    bytea NOT NULL CHECK (octet_length(content) BETWEEN 1 AND 26214400),
    PRIMARY KEY (tenant_id, company_id, message_id),
    FOREIGN KEY (tenant_id, company_id, message_id) REFERENCES brant_evd.mail_message (tenant_id, company_id, message_id),
    CHECK (encode(sha256(content), 'hex') = sha256)
);

CREATE TABLE brant_evd.mail_location (
    tenant_id    text        NOT NULL,
    company_id   text        NOT NULL,
    account_ref  text        NOT NULL,
    mailbox      text        NOT NULL CHECK (char_length(mailbox) BETWEEN 1 AND 255),
    uid_validity bigint      NOT NULL CHECK (uid_validity BETWEEN 1 AND 4294967295),
    uid          bigint      NOT NULL CHECK (uid BETWEEN 1 AND 4294967295),
    message_id   text        NOT NULL,
    archived_at  timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, account_ref, mailbox, uid_validity, uid),
    FOREIGN KEY (tenant_id, company_id, message_id) REFERENCES brant_evd.mail_message (tenant_id, company_id, message_id)
);
CREATE INDEX mail_location_of_message ON brant_evd.mail_location (tenant_id, company_id, message_id);

CREATE TABLE brant_evd.mail_part (
    tenant_id     text    NOT NULL,
    company_id    text    NOT NULL,
    message_id    text    NOT NULL,
    seq           int     NOT NULL CHECK (seq >= 1),
    kind          text    NOT NULL CHECK (kind IN ('message', 'body', 'attachment')),
    part_path     text    NOT NULL CHECK (char_length(part_path) <= 100),
    name          text    NOT NULL CHECK (char_length(name) <= 255),
    declared_type text    NOT NULL CHECK (char_length(declared_type) <= 255),
    content_type  text    NOT NULL CHECK (char_length(content_type) <= 255),
    size_bytes    bigint  NOT NULL CHECK (size_bytes >= 0),
    outcome       text    NOT NULL CHECK (outcome IN ('archived', 'refused')),
    reason        text    CHECK (reason IN ('type', 'size', 'encrypted', 'empty', 'parts', 'charset', 'encoding', 'malformed', 'conflict')),
    detail        text    CHECK (char_length(detail) BETWEEN 1 AND 500),
    source_id     text,
    file_id       text,
    -- The archive of this message registered the source or the file: whoever sees the message sees it.
    -- False for a source that was registered before the message came, which keeps its owner.
    registered    boolean NOT NULL,
    PRIMARY KEY (tenant_id, company_id, message_id, seq),
    FOREIGN KEY (tenant_id, company_id, message_id) REFERENCES brant_evd.mail_message (tenant_id, company_id, message_id),
    FOREIGN KEY (tenant_id, company_id, source_id) REFERENCES brant_evd.source_origin (tenant_id, company_id, origin_id),
    FOREIGN KEY (tenant_id, company_id, file_id) REFERENCES brant_evd.business_file (tenant_id, company_id, file_id),
    CHECK (CASE outcome WHEN 'archived' THEN num_nonnulls(source_id, file_id) = 1 AND reason IS NULL
        ELSE source_id IS NULL AND file_id IS NULL AND reason IS NOT NULL AND NOT registered END)
);
CREATE UNIQUE INDEX mail_part_source ON brant_evd.mail_part (tenant_id, company_id, source_id) WHERE registered AND source_id IS NOT NULL;
CREATE UNIQUE INDEX mail_part_file ON brant_evd.mail_part (tenant_id, company_id, file_id) WHERE registered AND file_id IS NOT NULL;

CREATE TABLE brant_evd.mail_report (
    tenant_id   text        NOT NULL,
    company_id  text        NOT NULL,
    message_id  text        NOT NULL,
    seq         int         NOT NULL CHECK (seq >= 1),
    mail_id     text        NOT NULL,
    recipient   text        NOT NULL CHECK (char_length(recipient) <= 320),
    action      text        NOT NULL CHECK (action IN ('failed', 'delayed', 'delivered', 'relayed', 'expanded')),
    status_code text        NOT NULL CHECK (char_length(status_code) <= 20),
    detail      text        NOT NULL CHECK (char_length(detail) <= 500),
    reported_at timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, message_id, seq),
    FOREIGN KEY (tenant_id, company_id, message_id) REFERENCES brant_evd.mail_message (tenant_id, company_id, message_id),
    FOREIGN KEY (tenant_id, company_id, mail_id) REFERENCES brant_evd.outgoing_mail (tenant_id, company_id, mail_id)
);
CREATE INDEX mail_report_of_mail ON brant_evd.mail_report (tenant_id, company_id, mail_id);

-- EVD-INV-002: what was archived of a message never changes; what it is filed as, and with it its owner, does.
CREATE FUNCTION brant_evd.guard_mail_message() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    filing CONSTANT text[] := ARRAY['status', 'customer_id', 'object_type', 'object_id', 'row_version', 'owner_actor_id', 'owner_team_id', 'updated_at'];
BEGIN
    IF TG_OP = 'DELETE' OR to_jsonb(NEW) - filing IS DISTINCT FROM to_jsonb(OLD) - filing THEN
        RAISE EXCEPTION 'brant_evd.mail_message: an archived message does not change (EVD-INV-002)' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.row_version <> OLD.row_version + 1 OR NEW.status = 'unfiled' THEN
        RAISE EXCEPTION 'brant_evd.mail_message: a filing gives way to another filing only (EVD-INV-002)' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER mail_message_guard BEFORE UPDATE OR DELETE ON brant_evd.mail_message
    FOR EACH ROW EXECUTE FUNCTION brant_evd.guard_mail_message();

-- EVD-INV-003: the content of a prepared mail never changes, and nothing leaves twice by itself: sending
-- begins only from a release, and an unknown result ends only with what the server said after all or with
-- what a person found out.
CREATE FUNCTION brant_evd.guard_outgoing_mail() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    state CONSTANT text[] := ARRAY['status', 'attempt', 'sent_at', 'returned_at', 'cancelled_by_id', 'cancel_epoch', 'cancelled_at', 'cancel_reason',
        'row_version', 'updated_at'];
BEGIN
    IF TG_OP = 'DELETE' OR to_jsonb(NEW) - state IS DISTINCT FROM to_jsonb(OLD) - state OR NEW.row_version <> OLD.row_version + 1 THEN
        RAISE EXCEPTION 'brant_evd.outgoing_mail: a prepared mail does not change (EVD-INV-003)' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.status <> OLD.status AND (OLD.status, NEW.status) NOT IN (
            ('prepared', 'released'), ('not_sent', 'released'), ('refused', 'released'),
            ('prepared', 'cancelled'), ('released', 'cancelled'), ('not_sent', 'cancelled'), ('refused', 'cancelled'),
            ('released', 'sending'), ('released', 'not_sent'),
            ('sending', 'sent'), ('sending', 'refused'), ('sending', 'not_sent'), ('sending', 'unknown'),
            ('unknown', 'sent'), ('unknown', 'refused'), ('unknown', 'not_sent'))
       OR NEW.attempt <> OLD.attempt + (CASE WHEN NEW.status = 'released' AND OLD.status <> 'released' THEN 1 ELSE 0 END) THEN
        RAISE EXCEPTION 'brant_evd.outgoing_mail: % does not follow % (EVD-INV-003)', NEW.status, OLD.status
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER outgoing_mail_guard BEFORE UPDATE OR DELETE ON brant_evd.outgoing_mail
    FOR EACH ROW EXECUTE FUNCTION brant_evd.guard_outgoing_mail();

-- What an attempt states is never restated, except that an unknown outcome nobody reconciled gives way to
-- the server's answer.
CREATE FUNCTION brant_evd.guard_outgoing_mail_attempt() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    result CONSTANT text[] := ARRAY['outcome', 'settled_at', 'stage', 'reply_code', 'status_code', 'detail', 'recipient'];
BEGIN
    IF TG_OP = 'DELETE' OR EXISTS (SELECT 1 FROM jsonb_each(to_jsonb(OLD)) o WHERE o.value <> 'null'::jsonb
            AND o.value IS DISTINCT FROM to_jsonb(NEW) -> o.key
            AND NOT (o.key = ANY (result) AND OLD.outcome = 'unknown' AND OLD.reconciled_as IS NULL)) THEN
        RAISE EXCEPTION 'brant_evd.outgoing_mail_attempt: what an attempt states does not change (EVD-INV-003)'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER outgoing_mail_attempt_guard BEFORE UPDATE OR DELETE ON brant_evd.outgoing_mail_attempt
    FOR EACH ROW EXECUTE FUNCTION brant_evd.guard_outgoing_mail_attempt();

CREATE TRIGGER mail_filing_immutable BEFORE UPDATE OR DELETE ON brant_evd.mail_filing
    FOR EACH ROW EXECUTE FUNCTION brant_evd.refuse_change();
CREATE TRIGGER mail_message_raw_immutable BEFORE UPDATE OR DELETE ON brant_evd.mail_message_raw
    FOR EACH ROW EXECUTE FUNCTION brant_evd.refuse_change();
CREATE TRIGGER mail_location_immutable BEFORE UPDATE OR DELETE ON brant_evd.mail_location
    FOR EACH ROW EXECUTE FUNCTION brant_evd.refuse_change();
CREATE TRIGGER mail_part_immutable BEFORE UPDATE OR DELETE ON brant_evd.mail_part
    FOR EACH ROW EXECUTE FUNCTION brant_evd.refuse_change();
CREATE TRIGGER outgoing_mail_attachment_immutable BEFORE UPDATE OR DELETE ON brant_evd.outgoing_mail_attachment
    FOR EACH ROW EXECUTE FUNCTION brant_evd.refuse_change();
CREATE TRIGGER mail_report_immutable BEFORE UPDATE OR DELETE ON brant_evd.mail_report
    FOR EACH ROW EXECUTE FUNCTION brant_evd.refuse_change();

ALTER TABLE brant_evd.mail_account ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.mail_account FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_account_scope ON brant_evd.mail_account
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.outgoing_mail ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.outgoing_mail FORCE ROW LEVEL SECURITY;
CREATE POLICY outgoing_mail_scope ON brant_evd.outgoing_mail
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.outgoing_mail_attachment ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.outgoing_mail_attachment FORCE ROW LEVEL SECURITY;
CREATE POLICY outgoing_mail_attachment_scope ON brant_evd.outgoing_mail_attachment
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.outgoing_mail_attempt ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.outgoing_mail_attempt FORCE ROW LEVEL SECURITY;
CREATE POLICY outgoing_mail_attempt_scope ON brant_evd.outgoing_mail_attempt
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.mail_message ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.mail_message FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_message_scope ON brant_evd.mail_message
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.mail_filing ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.mail_filing FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_filing_scope ON brant_evd.mail_filing
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.mail_message_raw ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.mail_message_raw FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_message_raw_scope ON brant_evd.mail_message_raw
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.mail_location ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.mail_location FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_location_scope ON brant_evd.mail_location
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.mail_part ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.mail_part FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_part_scope ON brant_evd.mail_part
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_evd.mail_report ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.mail_report FORCE ROW LEVEL SECURITY;
CREATE POLICY mail_report_scope ON brant_evd.mail_report
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
