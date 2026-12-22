-- CRM (S7-06, owner 2026-12-22): the order and the filters of lead.list, opportunity.list and follow_up.list, and of the
-- audit trail's page. Each returns the rows of one company the caller sees, a page at a time; the page boundary is the
-- pair (time, ID). No column changes: a lead and a follow-up are never revised, so their time is that of their capture
-- and their record; an opportunity sets updated_at on every write. A follow-up is seen with its opportunity, and those
-- of one opportunity are found through follow_up_opportunity (000001). An owner filter has no index, as in every list.

CREATE INDEX lead_listing
    ON brant_crm.lead (tenant_id, company_id, created_at DESC, lead_id DESC);

CREATE INDEX opportunity_listing
    ON brant_crm.opportunity (tenant_id, company_id, updated_at DESC, opportunity_id DESC);

CREATE INDEX opportunity_of_lead
    ON brant_crm.opportunity (tenant_id, company_id, lead_id) WHERE lead_id IS NOT NULL;

CREATE INDEX opportunity_of_customer
    ON brant_crm.opportunity (tenant_id, company_id, customer_id) WHERE customer_id IS NOT NULL;

CREATE INDEX follow_up_listing
    ON brant_crm.follow_up (tenant_id, company_id, recorded_at DESC, follow_up_id DESC);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_crm.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_crm.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_crm.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_crm.audit_event (tenant_id, company_id, correlation_id);
