-- REF (S7-06, owner 2026-12-22): the order and the filters of the audit trail's page. It returns the rows of one company,
-- a page at a time; the page boundary is the pair (time, ID). No column changes. screening_list.list and
-- country_programme_list.list need no index: a company imports a handful of lists, found through their primary keys.

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_ref.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_ref.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_ref.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_ref.audit_event (tenant_id, company_id, correlation_id);
