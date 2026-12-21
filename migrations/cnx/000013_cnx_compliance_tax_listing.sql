-- CNX (the workbench's pages 贸易合规, 出口许可 and 退税与进项发票, owner 2026-12-21): the order and the filters of
-- trade_compliance.list (new: the checks across orders), export_license.list, purchase_invoice.list,
-- tax_refund_case.list and tax_opening.list, the last four of which until now returned every object of the company at
-- once. Each returns a page at a time, most recently changed first; the page boundary is the pair (last change, ID).
-- No column changes: a check, a licence, an invoice and a case already store updated_at, which their commands set with
-- every evaluation, decision and reopening, every allocation and release, the decision and the reversal, every
-- allocation, result and rebinding; an opening item never changes, so its list is ordered by recorded_at. Indexes
-- only.
--
-- Found through earlier indexes: a check's order (trade_compliance_check_order, 000001), its evaluations by sequence
-- and its decisions (their unique keys), its reopenings (trade_compliance_reopening_check); a licence's allocations to
-- a shipment or to an export lot of it (the allocation's unique key of the target, export_license_allocation_shipment,
-- 000008); an invoice's matches to a commitment (purchase_invoice_match_line, 000003); a case's export lot (its unique
-- key with the attempt) and results (tax_refund_result_case, 000003); an opening item's cutoff (tax_opening_cutoff),
-- invoice, case and source document (their unique keys, 000006).

CREATE INDEX trade_compliance_check_listing
    ON brant_cnx.trade_compliance_check (tenant_id, company_id, updated_at DESC, check_id DESC);

CREATE INDEX export_license_listing
    ON brant_cnx.export_license (tenant_id, company_id, updated_at DESC, license_id DESC);

CREATE INDEX purchase_invoice_listing
    ON brant_cnx.purchase_invoice (tenant_id, company_id, updated_at DESC, purchase_invoice_id DESC);

CREATE INDEX tax_refund_case_listing
    ON brant_cnx.tax_refund_case (tenant_id, company_id, updated_at DESC, case_id DESC);

CREATE INDEX tax_refund_case_order
    ON brant_cnx.tax_refund_case (tenant_id, company_id, order_id);

CREATE INDEX tax_opening_listing
    ON brant_cnx.tax_opening (tenant_id, company_id, recorded_at DESC, opening_id DESC);
