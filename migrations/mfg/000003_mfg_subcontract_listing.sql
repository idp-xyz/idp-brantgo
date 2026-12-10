-- MFG (S7-12 follow-up, ADR-BR-NUM-007): the order and the filters of subcontract_order.list. The
-- list returns the subcontract orders of one company the caller sees, a page at a time, most
-- recently issued first; the page boundary is the pair (opened_at, subcontract_id). No column
-- changes: the subcontract row stores no time of a later change, and opened_at, its issue, never
-- changes. The plan is found through subcontract_order_plan (000001) and the formal number through
-- subcontract_order_number (000002); the factory, the sales order a subcontract serves and the
-- purchase commitment it cites through the indexes below.

CREATE INDEX subcontract_order_listing
    ON brant_mfg.subcontract_order (tenant_id, company_id, opened_at DESC, subcontract_id DESC);

CREATE INDEX subcontract_order_of_factory
    ON brant_mfg.subcontract_order (tenant_id, company_id, factory_party_id);

CREATE INDEX subcontract_order_of_order
    ON brant_mfg.subcontract_order (tenant_id, company_id, order_id);

CREATE INDEX subcontract_order_of_commitment
    ON brant_mfg.subcontract_order (tenant_id, company_id, commitment_id) WHERE commitment_id IS NOT NULL;
