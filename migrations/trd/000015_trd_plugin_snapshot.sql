-- TRD: the plugin snapshot of a quote revision and the approval of its findings (WBS S7-03;
-- design 5.2, 7.1 point 3; baseline 5.3).
--
-- quote.freeze and quote.activate (and quote.replace) of a quote with an industry document profile
-- call the profile's quote validator after TRD's own checks. A rejecting finding refuses the
-- command, so nothing of it is stored. Otherwise every finding, a pass included, is stored with the
-- revision once per stage, in quote_plugin_snapshot: the plugin's ID, version, contract version and
-- manifest hash (what ran), the business hash the findings are of, the company policy they were
-- judged under, the merged verdict (pass or requires_approval) and the findings, as one canonical
-- JSON document whose SHA-256 is snapshot_sha256. The rows are never changed or deleted, so a
-- quote stays readable with its findings after the plugin is disabled.
--
-- A requires_approval finding is covered by the approval of the revision, explicitly:
-- quote.review.decide restates the freeze snapshot's hash and the rule IDs it approves, stored in
-- quote_plugin_approval beside the approval and bound to that snapshot row. At activation every
-- requires_approval finding must be one that snapshot holds.
--
-- The tables are this file's alone: it adds no column to an existing table and no function another
-- file of the directory knows, so it applies before or after the other files of S7-03.

CREATE TABLE brant_trd.quote_plugin_snapshot (
    tenant_id        text        NOT NULL,
    company_id       text        NOT NULL,
    quote_id         text        NOT NULL,
    revision         bigint      NOT NULL,
    stage            text        NOT NULL CHECK (stage IN ('freeze', 'activate')),
    plugin_id        text        NOT NULL CHECK (plugin_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    plugin_version   text        NOT NULL CHECK (char_length(plugin_version) BETWEEN 1 AND 64),
    contract_version text        NOT NULL CHECK (char_length(contract_version) BETWEEN 1 AND 64),
    manifest_sha256  text        NOT NULL CHECK (manifest_sha256 ~ '^[0-9a-f]{64}$'),
    business_hash    text        NOT NULL CHECK (business_hash ~ '^[0-9a-f]{64}$'),
    verdict          text        NOT NULL CHECK (verdict IN ('pass', 'requires_approval')),
    document         text        NOT NULL CHECK (octet_length(document) BETWEEN 2 AND 1048576),
    snapshot_sha256  text        NOT NULL CHECK (snapshot_sha256 = encode(sha256(convert_to(document, 'UTF8')), 'hex')),
    recorded_by_kind text        NOT NULL CHECK (recorded_by_kind = 'human'),
    recorded_by_id   text        NOT NULL,
    authority_epoch  bigint      NOT NULL CHECK (authority_epoch > 0),
    recorded_at      timestamptz NOT NULL,
    root_version     bigint      NOT NULL CHECK (root_version > 0),
    PRIMARY KEY (tenant_id, company_id, quote_id, revision, stage),
    FOREIGN KEY (tenant_id, company_id, quote_id, revision)
        REFERENCES brant_trd.quote_revision (tenant_id, company_id, quote_id, revision),
    CHECK (document::jsonb ->> 'plugin_id' = plugin_id AND document::jsonb ->> 'plugin_version' = plugin_version
        AND document::jsonb ->> 'manifest_sha256' = manifest_sha256 AND document::jsonb ->> 'business_hash' = business_hash
        AND document::jsonb ->> 'stage' = stage AND document::jsonb ->> 'verdict' = verdict)
);

CREATE TABLE brant_trd.quote_plugin_approval (
    tenant_id       text   NOT NULL,
    company_id      text   NOT NULL,
    quote_id        text   NOT NULL,
    approval_id     text   NOT NULL,
    revision        bigint NOT NULL,
    stage           text   NOT NULL DEFAULT 'freeze' CHECK (stage = 'freeze'),
    snapshot_sha256 text   NOT NULL CHECK (snapshot_sha256 ~ '^[0-9a-f]{64}$'),
    rule_ids        text[] NOT NULL CHECK (cardinality(rule_ids) BETWEEN 1 AND 100),
    PRIMARY KEY (tenant_id, company_id, quote_id, approval_id),
    FOREIGN KEY (tenant_id, company_id, quote_id, approval_id)
        REFERENCES brant_trd.quote_approval (tenant_id, company_id, quote_id, approval_id),
    FOREIGN KEY (tenant_id, company_id, quote_id, revision, stage)
        REFERENCES brant_trd.quote_plugin_snapshot (tenant_id, company_id, quote_id, revision, stage)
);

-- Both tables are insert-only. An approval of findings binds the approval's revision and the hash
-- of that revision's freeze snapshot, which requires approval.
CREATE FUNCTION brant_trd.guard_quote_plugin_rows() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'brant_trd.%: plugin snapshots and their approvals never change', TG_TABLE_NAME
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_TABLE_NAME = 'quote_plugin_approval' THEN
        IF NOT EXISTS (SELECT 1 FROM brant_trd.quote_approval a WHERE a.tenant_id = NEW.tenant_id AND a.company_id = NEW.company_id
                AND a.quote_id = NEW.quote_id AND a.approval_id = NEW.approval_id AND a.revision = NEW.revision)
            OR NOT EXISTS (SELECT 1 FROM brant_trd.quote_plugin_snapshot s WHERE s.tenant_id = NEW.tenant_id
                AND s.company_id = NEW.company_id AND s.quote_id = NEW.quote_id AND s.revision = NEW.revision AND s.stage = 'freeze'
                AND s.snapshot_sha256 = NEW.snapshot_sha256 AND s.verdict = 'requires_approval') THEN
            RAISE EXCEPTION 'brant_trd.quote_plugin_approval: an approval of findings binds its revision''s freeze snapshot'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER quote_plugin_snapshot_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_trd.quote_plugin_snapshot
    FOR EACH ROW EXECUTE FUNCTION brant_trd.guard_quote_plugin_rows();
CREATE TRIGGER quote_plugin_approval_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_trd.quote_plugin_approval
    FOR EACH ROW EXECUTE FUNCTION brant_trd.guard_quote_plugin_rows();

ALTER TABLE brant_trd.quote_plugin_snapshot ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_trd.quote_plugin_snapshot FORCE ROW LEVEL SECURITY;
CREATE POLICY quote_plugin_snapshot_scope ON brant_trd.quote_plugin_snapshot
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));

ALTER TABLE brant_trd.quote_plugin_approval ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_trd.quote_plugin_approval FORCE ROW LEVEL SECURITY;
CREATE POLICY quote_plugin_approval_scope ON brant_trd.quote_plugin_approval
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
