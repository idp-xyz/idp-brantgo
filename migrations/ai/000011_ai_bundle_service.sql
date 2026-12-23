-- internal/ai: which ExecutionBundle a runner serves a company with, as the runner itself says it.
--
-- A person who creates an AI task names its bundle and hash (task.create execution_bundle), and only the
-- runner knows which ones it serves: they change with its prompt, tools, model and plugins. The runner says
-- so when it starts and again every minute it runs, once for each of its agents: brant_ai.execution_bundle
-- holds what the bundle is, this table when a runner first and last said that it serves it. An industry
-- bundle is said only where the company activated its plugin. The row names a bundle and an agent and
-- nothing of the runner's deployment: no endpoint, no key.
--
-- ai.execution_bundle.list reads it, the bundle first served last on top; of the bundles of one agent and
-- bundle ID the one served last is the one to name. A company has a few rows for each release, so its order
-- needs no index.
CREATE TABLE brant_ai.bundle_service (
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    agent_id        text        NOT NULL CHECK (agent_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    bundle_id       text        NOT NULL,
    sha256          text        NOT NULL,
    seq             bigint      GENERATED ALWAYS AS IDENTITY,
    first_served_at timestamptz NOT NULL,
    last_served_at  timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, company_id, agent_id, bundle_id, sha256),
    FOREIGN KEY (tenant_id, company_id, bundle_id, sha256)
        REFERENCES brant_ai.execution_bundle (tenant_id, company_id, bundle_id, sha256),
    CHECK (last_served_at >= first_served_at)
);

-- The only thing that changes is when the bundle was last served, and only forward; nothing is deleted.
CREATE FUNCTION brant_ai.guard_bundle_service() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_ai.bundle_service: what a runner served is never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF (to_jsonb(OLD) - 'last_served_at') <> (to_jsonb(NEW) - 'last_served_at') OR NEW.last_served_at < OLD.last_served_at THEN
        RAISE EXCEPTION 'brant_ai.bundle_service: only the time a bundle was last served moves, and only forward'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;
CREATE TRIGGER bundle_service_guard BEFORE UPDATE OR DELETE ON brant_ai.bundle_service
    FOR EACH ROW EXECUTE FUNCTION brant_ai.guard_bundle_service();

ALTER TABLE brant_ai.bundle_service ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ai.bundle_service FORCE ROW LEVEL SECURITY;
CREATE POLICY bundle_service_scope ON brant_ai.bundle_service
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
