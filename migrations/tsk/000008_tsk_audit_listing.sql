-- TSK (S7-06, owner 2026-12-22): the page of the audit trail, the rows of one company most recently recorded first, and its
-- filters by object, actor and correlation. The page boundary is the pair (time, sequence number). The filters by command
-- and outcome have no index: they are read off the page's order. No column changes.
CREATE INDEX audit_event_listing
    ON brant_tsk.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_tsk.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_tsk.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_tsk.audit_event (tenant_id, company_id, correlation_id);
