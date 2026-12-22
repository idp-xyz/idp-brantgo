-- EVD (S7-06, owner 2026-12-22): the order and the filters of source.list and file.list, and of the audit trail's page.
-- Each returns the rows of one company the caller sees, a page at a time; the page boundary is the pair (time, ID). No
-- column changes: a source and a business file are immutable, so their time is that of their registration. The sources
-- of one provider are found through the unique key of the channel (000001), the extracts of one file through
-- file_extract's unique key (000003), a file's successor through business_file_one_successor (000002).

CREATE INDEX source_origin_listing
    ON brant_evd.source_origin (tenant_id, company_id, registered_at DESC, origin_id DESC);

CREATE INDEX source_origin_of_extract
    ON brant_evd.source_origin (tenant_id, company_id, extract_id) WHERE extract_id IS NOT NULL;

CREATE INDEX business_file_listing
    ON brant_evd.business_file (tenant_id, company_id, registered_at DESC, file_id DESC);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_evd.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_evd.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_evd.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_evd.audit_event (tenant_id, company_id, correlation_id);
