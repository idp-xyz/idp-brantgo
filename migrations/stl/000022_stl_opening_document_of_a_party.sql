-- STL: an opening item's source document stands once per party that wrote it (STL-INV-012; S8, 2026-12-22).
--
-- 000007 let a document stand once per kind. A receivable's document is the company's own invoice: its number is taken
-- whichever customer it names, and stays so. A payable's document is the supplier's invoice, and two suppliers may both
-- have an invoice 2026-001; the same goes for the papers of a prepayment. Those stand once per counterparty.
--
-- What stands already keeps standing: each new index is no stricter than the old one.

CREATE UNIQUE INDEX opening_balance_own_document ON brant_stl.opening_balance (tenant_id, company_id, source_document)
    WHERE status = 'recorded' AND kind = 'receivable';
CREATE UNIQUE INDEX opening_balance_party_document ON brant_stl.opening_balance (tenant_id, company_id, kind, counterparty_id, source_document)
    WHERE status = 'recorded' AND kind <> 'receivable';
DROP INDEX brant_stl.opening_balance_source;
