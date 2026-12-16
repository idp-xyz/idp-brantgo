-- QLT (the workbench's page 检验与放行, owner 2026-12-15): the order and the filters of
-- inspection.list and quality_release.list. Each returns the objects of one company the caller
-- sees, a page at a time; the page boundary is the pair (time, ID). No column changes: neither row
-- stores a time of its last change, so inspections are ordered by their record (recorded_at) and
-- releases by their grant (granted_at), which never change.
--
-- The subject of an inspection is found through the unique key of its place in the subject
-- (000001), its formal number through inspection_number (000005), the subject of a release through
-- quality_release_subject (000001); the supplier and the sales order through the indexes below.

CREATE INDEX inspection_listing
    ON brant_qlt.inspection (tenant_id, company_id, recorded_at DESC, inspection_id DESC);

CREATE INDEX inspection_of_supplier
    ON brant_qlt.inspection (tenant_id, company_id, supplier_id);

CREATE INDEX inspection_of_order
    ON brant_qlt.inspection (tenant_id, company_id, order_id);

CREATE INDEX quality_release_listing
    ON brant_qlt.quality_release (tenant_id, company_id, granted_at DESC, release_id DESC);

CREATE INDEX quality_release_of_supplier
    ON brant_qlt.quality_release (tenant_id, company_id, supplier_id);

CREATE INDEX quality_release_of_order
    ON brant_qlt.quality_release (tenant_id, company_id, order_id);
