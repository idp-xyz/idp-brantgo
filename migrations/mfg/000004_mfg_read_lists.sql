-- MFG (S7-06, owner 2026-12-22): the order and the filters of collaboration_plan.list and of the audit trail's page.
-- Each returns the rows of one company the caller sees, a page at a time; the page boundary is the pair (time, ID). No
-- column changes: a plan stores when it was opened and no time of a later change, so it keeps its place. The plans that
-- serve one order are found through the subcontracts of the order (000003).

CREATE INDEX collaboration_plan_listing
    ON brant_mfg.collaboration_plan (tenant_id, company_id, opened_at DESC, plan_id DESC);

CREATE INDEX collaboration_plan_of_factory
    ON brant_mfg.collaboration_plan (tenant_id, company_id, factory_party_id);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_mfg.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_mfg.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_mfg.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_mfg.audit_event (tenant_id, company_id, correlation_id);
