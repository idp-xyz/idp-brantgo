-- FUL (the workbench's page 出运, owner 2026-12-15): the order and the filters of shipment.list. The
-- list returns the shipments of one company the caller sees, a page at a time, most recently
-- prepared first; the page boundary is the pair (prepared_at, shipment_id). No column changes: the
-- shipment row stores no time of its last change, and prepared_at never changes. The sales order is
-- found through shipment_order (000001) and the formal number through shipment_number (000015); the
-- purchase commitment, supplier delivery and quality release of a line through
-- shipment_line_commitment (000010), shipment_line_delivery and shipment_line_release (000001); the
-- customer through the index below.

CREATE INDEX shipment_listing
    ON brant_ful.shipment (tenant_id, company_id, prepared_at DESC, shipment_id DESC);

CREATE INDEX shipment_of_customer
    ON brant_ful.shipment (tenant_id, company_id, customer_id);
