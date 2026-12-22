-- STL (S7-06, owner 2026-12-22): the order and the filters of order_account.list, and of the audit trail's page. The
-- order accounts of one company the caller sees are read a page at a time, most recently changed first; the page
-- boundary is the pair (updated_at, order_id). No column changes: updated_at moves when the account is opened, moves to
-- another order revision or its review is settled; an application on a stage does not move it. The filter for accounts
-- with an open stage adds up the applications of each account it passes (application_order, 000002).
--
-- Found through earlier indexes: an order's payment plan reviews by their primary key, a counterparty's statements and
-- fund records (settlement_statement_party, 000004; fund_record_of_counterparty, 000013), the results last closed in a
-- period (order_result_snapshot_closed, 000014). The aging reads a company's statements and fund records whole.

CREATE INDEX order_account_listing
    ON brant_stl.order_account (tenant_id, company_id, updated_at DESC, order_id DESC);

CREATE INDEX order_account_of_party
    ON brant_stl.order_account (tenant_id, company_id, party_id);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_stl.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_stl.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_stl.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_stl.audit_event (tenant_id, company_id, correlation_id);
