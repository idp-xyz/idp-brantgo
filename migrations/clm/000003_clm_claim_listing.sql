-- CLM (S7-12 follow-up, ADR-BR-NUM-007): the order and the filters of claim.list. The list returns
-- the claims of one company the caller sees, a page at a time, most recently opened first; the page
-- boundary is the pair (opened_at, claim_id). No column changes: the claim row stores no time of a
-- later change before it is closed, and opened_at never changes. The order and the shipment are
-- found through claim_case_order and claim_case_shipment_line (000001), the formal number through
-- claim_case_number (000002), the customer through the index below.

CREATE INDEX claim_case_listing
    ON brant_clm.claim_case (tenant_id, company_id, opened_at DESC, claim_id DESC);

CREATE INDEX claim_case_of_customer
    ON brant_clm.claim_case (tenant_id, company_id, customer_party_id);
