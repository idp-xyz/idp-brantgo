-- CAT (S7-06, owner 2026-12-22): the order and the filters of declaration_profile.list across SKUs and
-- item_code_mapping.list, and of the audit trail's page. Each returns the rows of one company, a page at a time; the
-- page boundary is the pair (time, ID). No column changes: a profile and a mapping set updated_at with every revision
-- saved, verified or published. The profiles of one SKU are found through declaration_profile_key (000004).

CREATE INDEX declaration_profile_listing
    ON brant_cat.declaration_profile (tenant_id, company_id, updated_at DESC, profile_id DESC);

CREATE INDEX item_code_mapping_listing
    ON brant_cat.item_code_mapping (tenant_id, company_id, updated_at DESC, mapping_id DESC);

CREATE INDEX item_code_mapping_of_party
    ON brant_cat.item_code_mapping (tenant_id, company_id, party_id);

CREATE INDEX item_code_mapping_revision_of_sku
    ON brant_cat.item_code_mapping_revision (tenant_id, company_id, sku_id) WHERE status <> 'superseded';

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_cat.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_cat.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_cat.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_cat.audit_event (tenant_id, company_id, correlation_id);
