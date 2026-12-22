-- EVD (S7-07 standard mail): FUL's issued commercial invoices and packing lists registered as business
-- files (Context Map R96 FUL→EVD, Published Language events, no guard lock), as migration 000004 registers
-- TRD's formal documents. FUL renders a version in one or two languages and keeps the bytes in its own
-- schema; EVD's Inbox consumer evd.formal_files reads each language of an issued version through FUL's read
-- before its own transaction and registers the bytes as an ordinary business file, with a shipment_file row
-- that records which document it holds. One file per language of a version; one event issues several. Files
-- issued before this migration are not registered: their events were delivered already.
--
-- Everything stays immutable (EVD-INV-001): the trigger refuses UPDATE and DELETE and brant_app holds only
-- SELECT and INSERT.

CREATE TABLE brant_evd.shipment_file (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    file_id         text        NOT NULL,
    document_set_id text        NOT NULL CHECK (document_set_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    document_kind   text        NOT NULL CHECK (document_kind IN ('commercial_invoice', 'packing_list')),
    version         bigint      NOT NULL CHECK (version >= 1),
    language        text        NOT NULL CHECK (language IN ('en', 'zh-CN')),
    shipment_id     text        NOT NULL CHECK (shipment_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    order_id        text        NOT NULL CHECK (order_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    order_revision  bigint      NOT NULL CHECK (order_revision >= 1),
    number          text        NOT NULL CHECK (char_length(number) BETWEEN 1 AND 64),
    document_sha256 text        NOT NULL CHECK (document_sha256 ~ '^[0-9a-f]{64}$'),
    size_bytes      int         NOT NULL CHECK (size_bytes BETWEEN 1 AND 10485760),
    event_id        text        NOT NULL CHECK (char_length(event_id) BETWEEN 1 AND 128),
    registered_at   timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, file_id),
    UNIQUE (tenant_id, company_id, document_set_id, document_kind, version, language),
    FOREIGN KEY (tenant_id, company_id, file_id, document_sha256)
        REFERENCES brant_evd.business_file (tenant_id, company_id, file_id, sha256)
);

-- The stored bytes are the ones FUL issued: their SHA-256 and size, recomputed, whoever writes the row.
CREATE FUNCTION brant_evd.guard_shipment_file() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM brant_evd.business_file f
            WHERE f.tenant_id = NEW.tenant_id AND f.company_id = NEW.company_id AND f.file_id = NEW.file_id
              AND encode(sha256(f.content), 'hex') = NEW.document_sha256 AND f.byte_size = NEW.size_bytes
              AND f.supersedes_file_id IS NULL) THEN
        RAISE EXCEPTION 'brant_evd.shipment_file: the business file holds other bytes than the document FUL issued (R96)'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER shipment_file_issued_bytes BEFORE INSERT ON brant_evd.shipment_file
    FOR EACH ROW EXECUTE FUNCTION brant_evd.guard_shipment_file();
CREATE TRIGGER shipment_file_immutable BEFORE UPDATE OR DELETE ON brant_evd.shipment_file
    FOR EACH ROW EXECUTE FUNCTION brant_evd.refuse_change();

ALTER TABLE brant_evd.shipment_file ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_evd.shipment_file FORCE ROW LEVEL SECURITY;
CREATE POLICY shipment_file_scope ON brant_evd.shipment_file
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
