-- POL (S7-11, the workbench's 单据编号 page): the order of issued_number.list. The list returns the
-- issued numbers of one company, most recently issued first, a page at a time; the page boundary is
-- the pair (issued_at, document_number). No column changes; a number found by its text uses the
-- table's key, and one found by business reference and document type its unique key. The counters
-- need no index: a company has one row per document type and period.

CREATE INDEX issued_number_listing
    ON brant_pol.issued_number (tenant_id, company_id, issued_at DESC, document_number DESC);
