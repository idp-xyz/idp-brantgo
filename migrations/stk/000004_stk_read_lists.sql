-- STK (S7-06, owner 2026-12-22): when a stock balance and a reservation last changed, and the order and the filters of
-- stock.balance.list, reservation.list and the audit trail's page.
--
-- Neither table stored a time. updated_at is the database's clock when the row was written, stamped by a trigger, so
-- that STK's commands and stock_availability_issue_v1 are covered alike. It orders the lists and decides nothing. The
-- rows already stored take the last thing STK recorded of them: a balance its latest movement, a reservation the latest
-- command that names it (a shipment or an issue that took from it left no time of its own); without either, now.

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_stk.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_stk.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_stk.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_stk.audit_event (tenant_id, company_id, correlation_id);

CREATE FUNCTION brant_stk.stamp_change() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := pg_catalog.clock_timestamp();
    RETURN NEW;
END
$$;

ALTER TABLE brant_stk.stock_balance ADD COLUMN updated_at timestamptz;
ALTER TABLE brant_stk.stock_reservation ADD COLUMN updated_at timestamptz;

-- The migrator owns the tables, and FORCE ROW LEVEL SECURITY would hide their rows from it.
ALTER TABLE brant_stk.stock_balance NO FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_stk.stock_reservation NO FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_stk.stock_movement NO FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_stk.audit_event NO FORCE ROW LEVEL SECURITY;
UPDATE brant_stk.stock_balance b SET updated_at = coalesce((SELECT max(m.at) FROM brant_stk.stock_movement m
    WHERE m.tenant_id = b.tenant_id AND m.company_id = b.company_id AND m.sku_id = b.sku_id AND m.location_id = b.location_id
      AND m.batch_id = b.batch_id AND m.custody_kind = b.custody_kind), now());
UPDATE brant_stk.stock_reservation r SET updated_at = coalesce((SELECT max(a.recorded_at) FROM brant_stk.audit_event a
    WHERE a.tenant_id = r.tenant_id AND a.company_id = r.company_id AND a.object_id = r.reservation_id AND a.outcome = 'succeeded'), now());
ALTER TABLE brant_stk.stock_balance FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_stk.stock_reservation FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_stk.stock_movement FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_stk.audit_event FORCE ROW LEVEL SECURITY;

ALTER TABLE brant_stk.stock_balance ALTER COLUMN updated_at SET NOT NULL;
ALTER TABLE brant_stk.stock_reservation ALTER COLUMN updated_at SET NOT NULL;
CREATE TRIGGER stock_balance_changed BEFORE INSERT OR UPDATE ON brant_stk.stock_balance
    FOR EACH ROW EXECUTE FUNCTION brant_stk.stamp_change();
CREATE TRIGGER stock_reservation_changed BEFORE INSERT OR UPDATE ON brant_stk.stock_reservation
    FOR EACH ROW EXECUTE FUNCTION brant_stk.stamp_change();

-- The page boundary of the balances is the pair (time, digest of the key): the digest only orders those of one instant.
CREATE INDEX stock_balance_listing
    ON brant_stk.stock_balance (tenant_id, company_id, updated_at DESC);

CREATE INDEX stock_balance_of_batch
    ON brant_stk.stock_balance (tenant_id, company_id, batch_id);

CREATE INDEX stock_reservation_listing
    ON brant_stk.stock_reservation (tenant_id, company_id, updated_at DESC, reservation_id DESC);

CREATE INDEX stock_reservation_of_sku
    ON brant_stk.stock_reservation (tenant_id, company_id, sku_id);

CREATE INDEX stock_reservation_of_order
    ON brant_stk.stock_reservation (tenant_id, company_id, order_id) WHERE order_id IS NOT NULL;
