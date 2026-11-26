-- FUL (S7-03, ADR-BR-EXT-007, design 5.3): shipping within a contract's delivery tolerance. A
-- shipment of an apparel order keeps, from the order it binds, the two over ratios of the order's
-- delivery tolerance and the total quantity its order revision orders, so that its own
-- transactions and the rules below judge the caps without reading TRD:
--
--   one line, over the order's confirmed shipments: at most floor(ordered × (1 + line over ratio)),
--   every line of the order together:               at most floor(total ordered × (1 + over ratio)),
--
-- and never less than the ordered quantity itself (a quantity that is not a whole number ships in
-- full under a ratio of 0). A generic shipment holds zeros and no total: every rule below then reads
-- exactly as it did (FUL-INV-001, never more than ordered). Applied files 000001–000013 are not
-- edited; this file shares no column and no function with the packing migration.

ALTER TABLE brant_ful.shipment
    ADD COLUMN tolerance_over_pct      numeric(9,8)  NOT NULL DEFAULT 0 CHECK (tolerance_over_pct BETWEEN 0 AND 0.2),
    ADD COLUMN tolerance_line_over_pct numeric(9,8)  NOT NULL DEFAULT 0 CHECK (tolerance_line_over_pct BETWEEN 0 AND 0.2),
    ADD COLUMN order_total_quantity    numeric(18,6) CHECK (order_total_quantity > 0),
    ADD CONSTRAINT shipment_tolerance_profile CHECK (document_profile = 'apparel'
        OR (tolerance_over_pct = 0 AND tolerance_line_over_pct = 0 AND order_total_quantity IS NULL)),
    ADD CONSTRAINT shipment_tolerance_total CHECK ((tolerance_over_pct = 0 AND tolerance_line_over_pct = 0)
        OR order_total_quantity IS NOT NULL);

-- brant_ful.over_cap is the most that may ship of a quantity ordered under an over ratio.
CREATE FUNCTION brant_ful.over_cap(p_ordered numeric, p_ratio numeric) RETURNS numeric
    LANGUAGE sql IMMUTABLE SET search_path = pg_catalog, pg_temp
AS $$ SELECT GREATEST(p_ordered, pg_catalog.floor(p_ordered * (1 + p_ratio))) $$;

-- A shipment line never ships more than its order line orders: the table check of 000001. With a
-- tolerance the bound is the line's cap, which only the parent shipment knows, so the check moves
-- into a trigger. The parent row is inserted before its lines in the same transaction.
ALTER TABLE brant_ful.shipment_line DROP CONSTRAINT shipment_line_check;

CREATE FUNCTION brant_ful.guard_shipment_line_quantity() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_ratio numeric;
BEGIN
    SELECT s.tolerance_line_over_pct INTO v_ratio FROM brant_ful.shipment s
        WHERE s.tenant_id = NEW.tenant_id AND s.company_id = NEW.company_id AND s.shipment_id = NEW.shipment_id;
    IF NEW.quantity > brant_ful.over_cap(NEW.order_line_quantity, coalesce(v_ratio, 0)) THEN
        RAISE EXCEPTION 'brant_ful.shipment_line: shipment % line % ships % of an order line that orders % (FUL-INV-001, delivery tolerance %)',
            NEW.shipment_id, NEW.line_id, NEW.quantity, NEW.order_line_quantity, coalesce(v_ratio, 0)
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER shipment_line_quantity BEFORE INSERT ON brant_ful.shipment_line
    FOR EACH ROW EXECUTE FUNCTION brant_ful.guard_shipment_line_quantity();

-- guard_shipment as 000001 wrote it, with the confirmation's FUL-INV-001 judged against the caps:
-- every order line of the shipment within its line cap over the order's confirmed shipments, and,
-- when the shipment holds its order's total, every line of the order together within the order's
-- cap. With zeros and no total both read as before.
CREATE OR REPLACE FUNCTION brant_ful.guard_shipment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_packing text[] := ARRAY['row_version', 'packing_records'];
    v_confirm text[] := ARRAY['status', 'row_version', 'confirmed_by_kind', 'confirmed_by_id', 'confirm_epoch', 'confirmed_at',
                              'confirm_evidence_ids', 'guard_entries', 'guard_entries_sha256', 'unchecked_guards'];
    v_cancel  text[] := ARRAY['status', 'row_version', 'cancelled_by_kind', 'cancelled_by_id', 'cancel_epoch', 'cancelled_at',
                              'cancel_reason'];
    v_line    text;
    v_shipped numeric;
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_ful.shipment: shipments are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.status <> 'prepared' OR NEW.row_version <> 1 THEN
            RAISE EXCEPTION 'brant_ful.shipment: a shipment is inserted prepared at row version 1'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF OLD.status = 'prepared' AND NEW.row_version = OLD.row_version + 1 THEN
        IF NEW.status = 'prepared' AND NEW.packing_records = OLD.packing_records + 1
                AND (to_jsonb(NEW) - v_packing) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_packing) THEN
            RETURN NEW;
        END IF;
        IF NEW.status = 'cancelled' AND (to_jsonb(NEW) - v_cancel) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_cancel) THEN
            RETURN NEW;
        END IF;
        IF NEW.status = 'confirmed' AND (to_jsonb(NEW) - v_confirm) IS NOT DISTINCT FROM (to_jsonb(OLD) - v_confirm) THEN
            SELECT l.order_line_id INTO v_line
            FROM (SELECT m.order_line_id, sum(m.quantity) AS shipping, min(m.order_line_quantity) AS ordered
                  FROM brant_ful.shipment_line m
                  WHERE m.tenant_id = NEW.tenant_id AND m.company_id = NEW.company_id AND m.shipment_id = NEW.shipment_id
                  GROUP BY m.order_line_id) l
            WHERE l.shipping + coalesce((SELECT sum(o.quantity) FROM brant_ful.shipment_line o
                    JOIN brant_ful.shipment s ON s.tenant_id = o.tenant_id AND s.company_id = o.company_id AND s.shipment_id = o.shipment_id
                    WHERE o.tenant_id = NEW.tenant_id AND o.company_id = NEW.company_id AND s.order_id = NEW.order_id
                        AND s.status = 'confirmed' AND o.order_line_id = l.order_line_id), 0)
                > brant_ful.over_cap(l.ordered, NEW.tolerance_line_over_pct)
            ORDER BY l.order_line_id COLLATE "C"
            LIMIT 1;
            IF FOUND THEN
                RAISE EXCEPTION 'brant_ful.shipment: confirming shipment % ships more of order line % than the line orders (FUL-INV-001)',
                    NEW.shipment_id, v_line USING ERRCODE = 'integrity_constraint_violation';
            END IF;
            IF NEW.order_total_quantity IS NOT NULL THEN
                SELECT coalesce(sum(o.quantity), 0) INTO v_shipped
                FROM brant_ful.shipment_line o
                JOIN brant_ful.shipment s ON s.tenant_id = o.tenant_id AND s.company_id = o.company_id AND s.shipment_id = o.shipment_id
                WHERE o.tenant_id = NEW.tenant_id AND o.company_id = NEW.company_id AND s.order_id = NEW.order_id
                    AND (s.status = 'confirmed' OR s.shipment_id = NEW.shipment_id);
                IF v_shipped > brant_ful.over_cap(NEW.order_total_quantity, NEW.tolerance_over_pct) THEN
                    RAISE EXCEPTION 'brant_ful.shipment: confirming shipment % ships % of an order that orders % (delivery tolerance %)',
                        NEW.shipment_id, v_shipped, NEW.order_total_quantity, NEW.tolerance_over_pct
                        USING ERRCODE = 'integrity_constraint_violation';
                END IF;
            END IF;
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'brant_ful.shipment: shipment % changes only by a packing record, its confirmation or its cancellation, once (SM-FUL-SHIPMENT)',
        OLD.shipment_id USING ERRCODE = 'integrity_constraint_violation';
END
$$;
