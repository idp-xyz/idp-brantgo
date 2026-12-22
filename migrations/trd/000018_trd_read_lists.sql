-- TRD (S7-06, owner 2026-12-22): the filter of order.list by customer, and the audit trail's page. An order's customer
-- is the one its acceptance names, a plain column: the customer's acceptances are found by the first index and the
-- orders prepared from them by the second. An index on a member of a stored document (quote_revision_customer, 000014)
-- does not serve the application role: under row level security only a leakproof comparison becomes an index condition.
-- No column changes.

CREATE INDEX acceptance_of_customer
    ON brant_trd.acceptance (tenant_id, company_id, customer_party_id);

CREATE INDEX sales_order_of_acceptance
    ON brant_trd.sales_order (tenant_id, company_id, acceptance_id);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_trd.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_trd.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_trd.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_trd.audit_event (tenant_id, company_id, correlation_id);
