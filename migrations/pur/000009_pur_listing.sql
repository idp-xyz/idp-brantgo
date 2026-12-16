-- PUR (the workbench's pages 采购 and 供应商交货, owner 2026-12-15): the order and the filters of
-- purchase.draft.list, purchase.commitment.list and supplier_delivery.list. Each returns the objects
-- of one company the caller sees, a page at a time; the page boundary is the pair (time, ID).
-- No column changes. Commitments and deliveries are ordered by their last change (updated_at);
-- a draft row stores no time of a later change but its voiding, so drafts are ordered by their
-- preparation (prepared_at), which never changes.
--
-- The sales order of a draft and of a commitment is found through purchase_draft_order (000001) and
-- purchase_commitment_order (000002), a commitment's purchase order number through
-- purchase_commitment_po_number (000002), the commitment of a delivery through
-- supplier_delivery_commitment (000003) and a delivery's number through supplier_delivery_number
-- (000008); the supplier, and the sales order of a delivery, through the indexes below.

CREATE INDEX purchase_draft_listing
    ON brant_pur.purchase_draft (tenant_id, company_id, prepared_at DESC, draft_id DESC);

CREATE INDEX purchase_draft_of_supplier
    ON brant_pur.purchase_draft (tenant_id, company_id, supplier_id);

CREATE INDEX purchase_commitment_listing
    ON brant_pur.purchase_commitment (tenant_id, company_id, updated_at DESC, commitment_id DESC);

CREATE INDEX purchase_commitment_of_supplier
    ON brant_pur.purchase_commitment (tenant_id, company_id, supplier_id);

CREATE INDEX supplier_delivery_listing
    ON brant_pur.supplier_delivery (tenant_id, company_id, updated_at DESC, delivery_id DESC);

CREATE INDEX supplier_delivery_of_supplier
    ON brant_pur.supplier_delivery (tenant_id, company_id, supplier_id);

CREATE INDEX supplier_delivery_of_order
    ON brant_pur.supplier_delivery (tenant_id, company_id, order_id);
