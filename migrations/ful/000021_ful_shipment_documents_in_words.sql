-- FUL (PAPERS, 2026-12-23): commercial invoices and packing lists of shipment-text/0.3.0, in the words a customer reads.
--
-- 0.3.0 prints none of our IDs, revisions and hashes; a commercial invoice of it says where to pay as one of 0.2.0 does, and a
-- packing list asks for no money. What a version printed, the bank account and its revision included, is in its content, as
-- before. A version of 0.1.0 or 0.2.0 stays as it is.
ALTER TABLE brant_ful.shipment_document DROP CONSTRAINT shipment_document_renderer_version_check;
ALTER TABLE brant_ful.shipment_document ADD CONSTRAINT shipment_document_renderer_version_check
    CHECK (renderer_version IN ('shipment-text/0.1.0', 'shipment-text/0.3.0')
        OR renderer_version = 'shipment-text/0.2.0' AND document_kind = 'commercial_invoice');
