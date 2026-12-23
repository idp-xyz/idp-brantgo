-- TRD (PAYBANK, 2026-12-23): sales contracts and proforma invoices of order-text/0.2.0, which say where to pay.
--
-- 0.2.0 is 0.1.0 with the section bank: the company's receiving account in the order's currency, as it is in force when the
-- document is rendered. The rendered bytes are the document and hold the account and its revision, so nothing else is stored
-- of it. A document of 0.1.0 stays as it is.
ALTER TABLE brant_trd.sales_order_document DROP CONSTRAINT sales_order_document_renderer_version_check;
ALTER TABLE brant_trd.sales_order_document ADD CONSTRAINT sales_order_document_renderer_version_check
    CHECK (renderer_version IN ('order-text/0.1.0', 'order-text/0.2.0'));
