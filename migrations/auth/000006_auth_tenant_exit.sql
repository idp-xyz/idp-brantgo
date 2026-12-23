-- foundation/tenantexit (WBS S8-04): the exit of a tenant, from its closing to its erasure. The record is what stays of an
-- erased tenant: who closed it, verified its export and erased it, when and why, the SHA-256 of the export's manifest and
-- how many rows each table had. It names the tenant in the column tenant, not tenant_id, because it is the operator's
-- record and not the tenant's data: an export leaves it out and the erasure leaves it standing.
--
--   closing   people and AI actors have lost their grants; the events in the outbox are still being published
--   closed    nobody acts for the tenant; erasable_from is when the waiting time ends
--   reopened  the grants the closing ended are back (an ended record)
--   erasing   rows of the tenant are gone; the erasure can only be finished
--   erased    no table holds a row of the tenant (an ended record)
--
-- While a record is closing, closed or erasing, foundation/authorization changes no grant and provisions no company of the
-- tenant; once it is closed nothing writes in it (authorization.Exited).
CREATE TABLE brant_auth.tenant_exit (
    tenant          text        NOT NULL CHECK (tenant ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    closing_at      timestamptz NOT NULL,
    state           text        NOT NULL CHECK (state IN ('closing', 'closed', 'reopened', 'erasing', 'erased')),
    closed_by       text        NOT NULL,
    close_reason    text        NOT NULL,
    waiting_days    integer     NOT NULL CHECK (waiting_days >= 30),
    -- company -> its authority epoch before the closing: a grant that ended after it is one the closing ended.
    epochs          jsonb       NOT NULL CHECK (jsonb_typeof(epochs) = 'object'),
    closed_at       timestamptz CHECK (closed_at >= closing_at),
    erasable_from   timestamptz CHECK (erasable_from > closed_at),
    -- what was under way when the tenant was closed, kind -> number.
    left_open       jsonb       CHECK (jsonb_typeof(left_open) = 'object'),
    manifest_sha256 text        CHECK (manifest_sha256 ~ '^[0-9a-f]{64}$'),
    -- schema.table -> rows, of the tables that have any: in the verified export, and deleted by the erasure.
    exported_rows   jsonb       CHECK (jsonb_typeof(exported_rows) = 'object'),
    verified_at     timestamptz,
    verified_by     text,
    reopened_at     timestamptz,
    reopened_by     text,
    reopen_reason   text,
    erasing_at      timestamptz,
    erased_by       text,
    -- why the erasure did not wait until erasable_from, or which erasure it repeats after a restore.
    erase_reason    text,
    erased_rows     jsonb       CHECK (jsonb_typeof(erased_rows) = 'object'),
    erased_at       timestamptz CHECK (erased_at >= erasing_at),
    PRIMARY KEY (tenant, closing_at),
    CHECK (num_nulls(closed_at, erasable_from, left_open) IN (0, 3)),
    CHECK (num_nulls(manifest_sha256, exported_rows, verified_at, verified_by) IN (0, 4)),
    CHECK (num_nulls(reopened_at, reopened_by, reopen_reason) IN (0, 3)),
    CHECK (num_nulls(erasing_at, erased_by, erased_rows) IN (0, 3)),
    CHECK ((state = 'closing') = (closed_at IS NULL) OR state = 'reopened'),
    CHECK (manifest_sha256 IS NULL OR closed_at IS NOT NULL),
    CHECK ((state = 'reopened') = (reopened_at IS NOT NULL)),
    CHECK ((state IN ('erasing', 'erased')) = (erasing_at IS NOT NULL)),
    CHECK (erasing_at IS NULL OR manifest_sha256 IS NOT NULL),
    CHECK ((state = 'erased') = (erased_at IS NOT NULL))
);

-- A tenant leaves one exit at a time.
CREATE UNIQUE INDEX tenant_exit_current ON brant_auth.tenant_exit (tenant) WHERE state IN ('closing', 'closed', 'erasing');

CREATE FUNCTION brant_auth.guard_tenant_exit() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF TG_OP = 'DELETE' OR OLD.state IN ('reopened', 'erased')
       OR (NEW.tenant, NEW.closing_at, NEW.closed_by, NEW.close_reason, NEW.waiting_days)
          IS DISTINCT FROM (OLD.tenant, OLD.closing_at, OLD.closed_by, OLD.close_reason, OLD.waiting_days)
       OR (OLD.state <> 'closing' AND NEW.epochs <> OLD.epochs) THEN
        RAISE EXCEPTION 'brant_auth.tenant_exit: the record of an exit stays, and an ended one does not change' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.state <> OLD.state AND (OLD.state, NEW.state) NOT IN (
            ('closing', 'closed'), ('closing', 'reopened'), ('closed', 'reopened'), ('closed', 'erasing'), ('erasing', 'erased')) THEN
        RAISE EXCEPTION 'brant_auth.tenant_exit: % does not follow %', NEW.state, OLD.state USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER tenant_exit_guard BEFORE UPDATE OR DELETE ON brant_auth.tenant_exit
    FOR EACH ROW EXECUTE FUNCTION brant_auth.guard_tenant_exit();

ALTER TABLE brant_auth.tenant_exit ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_auth.tenant_exit FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_exit_scope ON brant_auth.tenant_exit
    USING (tenant = current_setting('app.tenant_id', true))
    WITH CHECK (tenant = current_setting('app.tenant_id', true));
