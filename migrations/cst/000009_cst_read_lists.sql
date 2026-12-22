-- CST (S7-06, owner 2026-12-22): the order and the filters of measurement.list and source_attestation.list, and of the
-- audit trail's page. Each returns the rows of one company the caller sees, a page at a time; the page boundary is the
-- pair (time, ID). No column changes: a measurement sets updated_at with every revision and withdrawal, and an
-- attestation never changes, so its time is that of its record. The filter by RFQ line has no index: under row level
-- security the application role cannot use one on the array of lines.

CREATE INDEX measurement_listing
    ON brant_cst.measurement (tenant_id, company_id, updated_at DESC, measurement_id DESC);

CREATE INDEX source_attestation_listing
    ON brant_cst.source_attestation (tenant_id, company_id, attested_at DESC, attestation_id DESC);

CREATE INDEX source_attestation_of_source
    ON brant_cst.source_attestation (tenant_id, company_id, source_id);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_cst.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_cst.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_cst.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_cst.audit_event (tenant_id, company_id, correlation_id);
