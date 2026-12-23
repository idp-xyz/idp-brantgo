-- PUR: the paper a supplier is sent with a purchase order (采购订单单证, S8 round 2; purchase.commitment.document.generate).
--
-- The command renders what a revision of a purchase commitment sealed — the draft's document at revision 1, the applied
-- change's after — with purchase-text/0.1.0 from a POL purchase_order_document_template revision, in that template's
-- language. The number is the purchase order's own: POL issues it for the commitment ID (number.issue, document type
-- purchase_order), the reference purchase.commitment.issue takes it for, so the two carry one number whichever command
-- runs first. It stores the binding, the bytes and the commit evidence in one row, in the transaction that holds the
-- commitment FOR UPDATE: at most one document per commitment, revision and language, for a commitment approved, issued or
-- confirmed at the revision in force. The document of an earlier revision stays, read only. The commitment's state and row
-- version do not move. Nothing here changes or is deleted.
--
-- Nothing is filled in: a purchase order issued before this file has no document until one is generated.

CREATE TABLE brant_pur.purchase_commitment_document (
    tenant_id             text        NOT NULL,
    company_id            text        NOT NULL,
    commitment_id         text        NOT NULL,
    commitment_revision   bigint      NOT NULL CHECK (commitment_revision > 0),
    language              text        NOT NULL CHECK (language IN ('zh-CN', 'en')),
    -- What the document is of: the draft's hash at revision 1, the hash of the change's document after.
    revision_hash         text        NOT NULL CHECK (revision_hash ~ '^[0-9a-f]{64}$'),
    number                text        NOT NULL CHECK (number ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    -- The number_sequence revision that issued the number: the rule of the day the purchase order took it.
    sequence_kind         text        NOT NULL CHECK (sequence_kind = 'number_sequence'),
    sequence_id           text        NOT NULL,
    sequence_revision     bigint      NOT NULL CHECK (sequence_revision > 0),
    template_kind         text        NOT NULL CHECK (template_kind = 'purchase_order_document_template'),
    template_id           text        NOT NULL,
    template_revision     bigint      NOT NULL CHECK (template_revision > 0),
    template_content_hash text        NOT NULL CHECK (template_content_hash ~ '^[0-9a-f]{64}$'),
    renderer_version      text        NOT NULL CHECK (renderer_version = 'purchase-text/0.1.0'),
    document_date         date        NOT NULL,
    generated_at          timestamptz NOT NULL,
    file_name             text        NOT NULL,
    mime_type             text        NOT NULL CHECK (mime_type = 'text/plain'),
    content_sha256        text        NOT NULL CHECK (content_sha256 ~ '^[0-9a-f]{64}$'),
    size_bytes            integer     NOT NULL CHECK (size_bytes BETWEEN 1 AND 1048576),
    content               bytea       NOT NULL,
    -- The commit evidence of purchase.commitment.document.generate.
    command               text        NOT NULL CHECK (command = 'purchase.commitment.document.generate'),
    idempotency_key       text        NOT NULL CHECK (idempotency_key ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    authority_epoch       bigint      NOT NULL CHECK (authority_epoch > 0),
    generated_by_kind     text        NOT NULL CHECK (generated_by_kind IN ('human', 'ai')),
    generated_by_id       text        NOT NULL,
    committed_at          timestamptz NOT NULL,
    -- The evidence entries as canonical JSON ([{"name": ..., "value": ...}, ...]) and their SHA-256.
    entries               text        NOT NULL CHECK (left(entries, 1) = '['),
    entries_sha256        text        NOT NULL CHECK (entries_sha256 = encode(sha256(convert_to(entries, 'UTF8')), 'hex')),
    PRIMARY KEY (tenant_id, company_id, commitment_id, commitment_revision, language),
    FOREIGN KEY (tenant_id, company_id, commitment_id) REFERENCES brant_pur.purchase_commitment (tenant_id, company_id, commitment_id),
    -- One command makes one document: a retry finds it by its key.
    UNIQUE (tenant_id, company_id, idempotency_key),
    CHECK (file_name = number || '-r' || commitment_revision::text || '-' || language || '.txt'),
    -- The bytes are the bound ones (every read verifies them again).
    CHECK (octet_length(content) = size_bytes AND encode(sha256(content), 'hex') = content_sha256)
);

-- The purchase order a number on a paper belongs to, also before it is recorded as sent (the list's ?number=).
CREATE INDEX purchase_commitment_document_number ON brant_pur.purchase_commitment_document (tenant_id, company_id, number);

-- A document is inserted for a commitment approved, issued or confirmed, at the revision in force and its hash, with the
-- number the purchase order has: that of its issue, when it was issued, and that of its other documents. Never changed or
-- deleted.
CREATE FUNCTION brant_pur.guard_purchase_commitment_document() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'brant_pur.purchase_commitment_document: purchase order documents never change'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NOT EXISTS (SELECT 1 FROM brant_pur.purchase_commitment c
            LEFT JOIN brant_pur.purchase_commitment_revision r ON r.tenant_id = c.tenant_id AND r.company_id = c.company_id
                AND r.commitment_id = c.commitment_id AND r.revision = c.revision
            WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id AND c.commitment_id = NEW.commitment_id
                AND c.status IN ('approved', 'issued', 'confirmed') AND c.revision = NEW.commitment_revision
                AND NEW.revision_hash = CASE WHEN c.revision = 1 THEN c.draft_hash ELSE r.document_hash END
                AND coalesce(c.po_number, NEW.number) = NEW.number)
        OR EXISTS (SELECT 1 FROM brant_pur.purchase_commitment_document d WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id
                AND d.commitment_id = NEW.commitment_id AND d.number <> NEW.number) THEN
        RAISE EXCEPTION 'brant_pur.purchase_commitment_document: a document binds the revision in force of a purchase order, under the order''s own number'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER purchase_commitment_document_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_pur.purchase_commitment_document
    FOR EACH ROW EXECUTE FUNCTION brant_pur.guard_purchase_commitment_document();

-- The other order of the two: an order is issued under the number its documents carry.
CREATE FUNCTION brant_pur.check_purchase_commitment_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM brant_pur.purchase_commitment_document d WHERE d.tenant_id = NEW.tenant_id AND d.company_id = NEW.company_id
            AND d.commitment_id = NEW.commitment_id AND d.number IS DISTINCT FROM NEW.po_number) THEN
        RAISE EXCEPTION 'brant_pur.purchase_commitment: commitment % is issued under the number its documents carry', NEW.commitment_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER purchase_commitment_number BEFORE UPDATE OF po_number ON brant_pur.purchase_commitment
    FOR EACH ROW WHEN (NEW.po_number IS DISTINCT FROM OLD.po_number) EXECUTE FUNCTION brant_pur.check_purchase_commitment_number();

ALTER TABLE brant_pur.purchase_commitment_document ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_pur.purchase_commitment_document FORCE ROW LEVEL SECURITY;
CREATE POLICY purchase_commitment_document_scope ON brant_pur.purchase_commitment_document
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
