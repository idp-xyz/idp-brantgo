-- STK (S7-12 follow-up, ADR-BR-NUM-007): the order and the filters of stock.movement.list over HTTP.
-- The list returns the stock movements of one company the caller sees, a page at a time, most
-- recent first; the page boundary is the pair (at, movement_id). No column changes: a movement is
-- never updated, so its time is its last change. The formal number is found through
-- stock_movement_number (000002); a balance's movements (also those of ListMovements, the movements
-- of one balance) and the movements that cite a source (a shipment, a purchase commitment, a
-- supplier delivery, a handover) through the indexes below.

CREATE INDEX stock_movement_listing
    ON brant_stk.stock_movement (tenant_id, company_id, at DESC, movement_id DESC);

CREATE INDEX stock_movement_of_balance
    ON brant_stk.stock_movement (tenant_id, company_id, sku_id, location_id, batch_id, custody_kind, at DESC);

CREATE INDEX stock_movement_of_source
    ON brant_stk.stock_movement (tenant_id, company_id, source_id) WHERE source_id IS NOT NULL;
