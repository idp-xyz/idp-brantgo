-- STK (S7-12, batch 3): a goods receipt, a goods issue and a stock adjustment have a formal number.
--
-- stock.receive, stock.issue and stock.adjust each record one movement — kind receive, issue,
-- adjust_in or adjust_out — and have POL issue it a number of document type stock_receipt,
-- stock_issue or stock_adjustment (NumberIssue v1, Context Map R92; business reference the movement
-- ID) before STK's transaction; the movement is inserted with it and, the table being append-only,
-- never changes. The movements FUL's shipment.confirm writes through StockAvailability v1 (kind
-- shipment_issue: they name the shipment and its line, whose number is their reference) and those
-- of a handover (handover_*) take none. A movement recorded before this file keeps none.
--
-- For the operator: this file is released with qlt/000005, ful/000015, cnx/000011 and clm/000002,
-- whose release steps are in the header of ful/000015 and in the README. Of this file alone:
--  - Before the release, every company that has STK enabled publishes numbering rules for goods
--    receipts (stock_receipt), goods issues (stock_issue) and stock adjustments (stock_adjustment)
--    in 设置 › 单据编号; without them stock.receive, stock.issue and stock.adjust are refused
--    CONFIG_NOT_ACTIVE at /args/movement_id (no fallback, owner decision 2026-12-02). A company
--    with STK disabled is refused DEPENDENCY_NOT_SUPPORTED as before, and asks POL nothing. An actor
--    granted one of the commands directly, not through the purchaser's or the administrator's role,
--    needs number.issue too (PERMISSION_DENIED at /args/movement_id otherwise).
--  - The binary before this file does not run on the schema after it: the trigger below refuses
--    its insert of a receipt, an issue or an adjustment (it names no number). Its shipment issues
--    (through StockAvailability v1) and handovers name none and go through. The binary with this
--    file does not run on the schema before it (the column is missing).
--  - The file holds ACCESS EXCLUSIVE on stock_movement from the ALTER TABLE to its commit, through
--    the check of the new column's constraints and the building of the unique index (a scan of the
--    table each): no stock is received, issued, adjusted, handed over or shipped from stock until it
--    commits.
--  - deploy/postgres/10_app_grants.sql needs nothing new for this file: the number is written by
--    the insert (INSERT is granted on the table), and the table is never updated.

ALTER TABLE brant_stk.stock_movement
    ADD COLUMN number text CHECK (number ~ '^[A-Z0-9][A-Z0-9-]{0,63}$');

-- One movement per number in a company (POL issues a number once; this holds it here too).
CREATE UNIQUE INDEX stock_movement_number ON brant_stk.stock_movement (tenant_id, company_id, number) WHERE number IS NOT NULL;

-- A goods receipt, goods issue or stock adjustment is recorded with its number; no other movement
-- has one. (stock_movement_append_only keeps it: a movement is never updated.)
CREATE FUNCTION brant_stk.guard_movement_number() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.kind IN ('receive', 'issue', 'adjust_in', 'adjust_out') THEN
        IF NEW.number IS NULL THEN
            RAISE EXCEPTION 'brant_stk: a goods receipt, goods issue or stock adjustment is recorded with its number'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
    ELSIF NEW.number IS NOT NULL THEN
        RAISE EXCEPTION 'brant_stk: a % movement takes no number of its own', NEW.kind USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER stock_movement_number_guard BEFORE INSERT ON brant_stk.stock_movement
    FOR EACH ROW EXECUTE FUNCTION brant_stk.guard_movement_number();
