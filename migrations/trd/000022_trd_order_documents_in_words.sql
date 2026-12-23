-- TRD (PAPERS, 2026-12-23): sales contracts and proforma invoices of order-text/0.3.0, in the words a customer reads.
--
-- 0.3.0 has the sections of 0.2.0 and prints none of our IDs, revisions and hashes. The day it prints is counted in the time
-- zone of its number sequence, so it is kept: other papers refer to the contract by its number and that day. Which revision of
-- the bank account it printed is in the commit evidence (POL's guard of it), as it is for 0.2.0. A document of 0.1.0 or 0.2.0
-- stays as it is; it prints its instant in UTC and has no day of its own.
ALTER TABLE brant_trd.sales_order_document DROP CONSTRAINT sales_order_document_renderer_version_check;
ALTER TABLE brant_trd.sales_order_document ADD CONSTRAINT sales_order_document_renderer_version_check
    CHECK (renderer_version IN ('order-text/0.1.0', 'order-text/0.2.0', 'order-text/0.3.0'));
ALTER TABLE brant_trd.sales_order_document ADD COLUMN document_date date;
ALTER TABLE brant_trd.sales_order_document ADD CONSTRAINT sales_order_document_document_date_check
    CHECK ((renderer_version IN ('order-text/0.1.0', 'order-text/0.2.0')) = (document_date IS NULL));
