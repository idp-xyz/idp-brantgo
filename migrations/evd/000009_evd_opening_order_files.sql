-- EVD: the S/C or PI of an opening order names no quote (TRD order.opening.record; R65).
--
-- An order that converts a quote states the quote's revision and hash with its document, and keeps doing so. An open
-- order of the system a company comes from has none: TRD's OrderDocumentGenerated and FormalDocument leave the three
-- members out, and so does the row. A quote's own document always names them, and they come together or not at all.

ALTER TABLE brant_evd.formal_file
    ALTER COLUMN quote_id DROP NOT NULL,
    ALTER COLUMN business_revision DROP NOT NULL,
    ALTER COLUMN business_hash DROP NOT NULL,
    ADD CONSTRAINT formal_file_quote_members CHECK (num_nulls(quote_id, business_revision, business_hash) = 0
        OR document_kind <> 'quote' AND num_nonnulls(quote_id, business_revision, business_hash) = 0);
