-- CST (S7-06 read models): the order and the filters of costing_context.list, cost_scenario.list,
-- cost_snapshot.list (the page read) and cost_bom.list. A list returns the objects of one company
-- the caller sees, most recently changed first, a page at a time; the page boundary is the pair
-- (updated_at, id). No column changes: the three roots set updated_at on every write, and a cost
-- snapshot never changes, so its last change is frozen_at.

CREATE INDEX costing_context_listing
    ON brant_cst.costing_context (tenant_id, company_id, updated_at DESC, context_id DESC);

CREATE INDEX cost_scenario_listing
    ON brant_cst.cost_scenario (tenant_id, company_id, updated_at DESC, scenario_id DESC);

CREATE INDEX cost_snapshot_listing
    ON brant_cst.cost_snapshot (tenant_id, company_id, frozen_at DESC, snapshot_id DESC);

CREATE INDEX cost_bom_listing
    ON brant_cst.cost_bom (tenant_id, company_id, updated_at DESC, bom_id DESC);

-- The three costing lists are narrowed by the customer RFQ a costing context revision names, which
-- is a member of its stored content (a working revision has no bound RFQ columns yet), and the
-- scenario list by the costing context a scenario names, a member of its stored draft. The queries
-- use exactly these expressions (adapters/postgres/lists.go: revisionRfq, scenarioContext).
CREATE INDEX costing_context_revision_of_rfq
    ON brant_cst.costing_context_revision (tenant_id, company_id, ((data #>> '{rfq_ref,id}')));

CREATE INDEX cost_scenario_of_context
    ON brant_cst.cost_scenario (tenant_id, company_id, ((data #>> '{context_ref,context_id}')));

-- cost_bom.list by the style or the SKU a cost BOM is bound to. A scenario's snapshot and a
-- context's snapshots are found through cost_snapshot's unique key on scenario_id and
-- cost_snapshot_by_context (000003).
CREATE INDEX cost_bom_of_item
    ON brant_cst.cost_bom (tenant_id, company_id, item_id);

CREATE INDEX cost_bom_of_sku
    ON brant_cst.cost_bom (tenant_id, company_id, sku_id);
