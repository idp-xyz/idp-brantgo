-- CAT (S7-06 read models): the order of item.list and sample_approval.list. A list returns the
-- styles or the sample approvals of one company, most recently changed first, a page at a time;
-- the page boundary is the pair (updated_at, id). No column changes: both roots set updated_at on
-- every write. A search by style code is a case-insensitive scan of the company's rows in this
-- order; sample_approval.list by SKU uses the unique key sample_approval_sku_stage (000006).

CREATE INDEX item_listing
    ON brant_cat.item (tenant_id, company_id, updated_at DESC, item_id DESC);

CREATE INDEX sample_approval_listing
    ON brant_cat.sample_approval (tenant_id, company_id, updated_at DESC, sample_approval_id DESC);
