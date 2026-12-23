-- INQ: rfq.list finds the RFQs that cite one CRM opportunity (its filter opportunity_id). The column is 000004's; an RFQ
-- that cites none is not in the index.

CREATE INDEX customer_rfq_of_opportunity
    ON brant_inq.customer_rfq (tenant_id, company_id, opportunity_id) WHERE opportunity_id IS NOT NULL;
