-- foundation/accounts (S7-06, owner 2026-12-22): the audit trail of the reads that belong to no bounded context — the
-- accounts and roles of a company (permission auth.read) and the dead letters a person may replay (dead_letter.replay).
-- It has the shape of every context's trail (internal/foundation/action, ResultsDDL); as the platform runs no command
-- through a ledger, there is no action_result beside it.
CREATE TABLE brant_auth.audit_event (
    seq             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    tenant_id       text        NOT NULL,
    company_id      text        NOT NULL,
    event_id        text        NOT NULL UNIQUE,
    actor_kind      text        NOT NULL CHECK (actor_kind IN ('human', 'ai', 'system')),
    actor_id        text        NOT NULL,
    command         text        NOT NULL,
    object_id       text,
    outcome         text        NOT NULL CHECK (outcome IN ('succeeded', 'replayed', 'rejected', 'read')),
    code            text,
    correlation_id  text        NOT NULL,
    recorded_at     timestamptz NOT NULL,
    reason          text,
    authority_epoch bigint,
    CHECK ((outcome = 'rejected') = (code IS NOT NULL))
);

ALTER TABLE brant_auth.audit_event ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_auth.audit_event FORCE ROW LEVEL SECURITY;
CREATE POLICY audit_event_scope ON brant_auth.audit_event
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

-- The order of auth.account.list: the page boundary is the pair (changed_at, actor_id). Its filters by kind, activity and
-- role have no index: a company has few accounts, and they are read off the page's order.
CREATE INDEX actor_grant_listing
    ON brant_auth.actor_grant (tenant_id, company_id, changed_at DESC, actor_id DESC);

-- The audit trail's page, most recently recorded first, and its filters by object, actor and correlation. Its filters
-- by command and outcome have no index: they are read off the page's order.
CREATE INDEX audit_event_listing
    ON brant_auth.audit_event (tenant_id, company_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_object
    ON brant_auth.audit_event (tenant_id, company_id, object_id, recorded_at DESC, seq DESC) WHERE object_id IS NOT NULL;

CREATE INDEX audit_event_of_actor
    ON brant_auth.audit_event (tenant_id, company_id, actor_id, recorded_at DESC, seq DESC);

CREATE INDEX audit_event_of_correlation
    ON brant_auth.audit_event (tenant_id, company_id, correlation_id);
