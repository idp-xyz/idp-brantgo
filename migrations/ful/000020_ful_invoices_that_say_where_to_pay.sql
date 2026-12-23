-- FUL (PAYBANK, 2026-12-23): commercial invoices of shipment-text/0.2.0, which say where to pay.
--
-- 0.2.0 is 0.1.0 with the section bank: the company's receiving account in the order's currency, as it is in force when the
-- version is prepared. The version's content holds the account and its revision. A packing list has no 0.2.0, and a version of
-- 0.1.0 stays as it is.
ALTER TABLE brant_ful.shipment_document DROP CONSTRAINT shipment_document_renderer_version_check;
ALTER TABLE brant_ful.shipment_document ADD CONSTRAINT shipment_document_renderer_version_check
    CHECK (renderer_version = 'shipment-text/0.1.0' OR renderer_version = 'shipment-text/0.2.0' AND document_kind = 'commercial_invoice');
