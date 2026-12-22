-- internal/ai (S7-06, owner 2026-12-22): the order and the filters of ai.delegation.list, ai.approval_grant.list and
-- ai.proposal.list, and of the audit trail's page. Each returns the rows of one company the caller sees, a page at a
-- time; the page boundary is the pair (time, ID). No column changes: a delegation is listed by when it was granted, an
-- approval grant by when it was issued and a proposal by when it was first proposed, as none of them keeps one time of
-- its last change. The filters by agent, state, status and command have no index: they are read off the page's order, as
-- few agents hold a company's delegations. ai.task_budget.list reads its tasks by key.

CREATE INDEX delegation_listing
    ON brant_ai.delegation (tenant_id, company_id, granted_at DESC, delegation_id DESC);

CREATE INDEX delegation_of_initiator
    ON brant_ai.delegation (tenant_id, company_id, initiator_id);

CREATE INDEX approval_grant_listing
    ON brant_ai.approval_grant (tenant_id, company_id, issued_at DESC, grant_id DESC);

CREATE INDEX approval_grant_of_task
    ON brant_ai.approval_grant (tenant_id, company_id, task_id);

CREATE INDEX proposal_listing
    ON brant_ai.proposal (tenant_id, company_id, proposed_at DESC, proposal_id DESC);

CREATE INDEX proposal_of_delegation
    ON brant_ai.proposal (tenant_id, company_id, delegation_id);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_ai.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_ai.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_ai.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_ai.audit_event (tenant_id, company_id, correlation_id);
