-- internal/ai: what a person found out about a model call of unknown outcome (ai.model_call.correct;
-- internal/ai/executionevidence).
--
-- Migration 000007 charges a call whose outcome the system does not learn its reservation, by assumption,
-- and settles nothing out of unknown: the system cannot find out more. The provider's bill or log can. A
-- person who holds it states here what it shows, once for a call:
--
--   outcome        executed: the provider served the call, which costs what the provider charged
--                  (cost_minor, in the call's currency; it may be more than was reserved) and used the
--                  tokens the provider states (NULL when it states none);
--                  not_executed: the provider has no such call, which costs nothing;
--   evidence_ids   the EVD sources that show it;
--   reason, corrected_by_id, corrected_epoch, corrected_at
--                  why, who, under which authority epoch, and when.
--
-- The call's own row does not change and its guard stays as it is: the row keeps state unknown, the cause
-- and the assumption with its basis, rule and time. What the task has used counts the correction where
-- there is one and the assumption where there is none.
CREATE TABLE brant_ai.model_call_correction (
    tenant_id       text           NOT NULL,
    company_id      text           NOT NULL,
    call_id         text           NOT NULL,
    outcome         text           NOT NULL CHECK (outcome IN ('executed', 'not_executed')),
    input_tokens    bigint         CHECK (input_tokens >= 0),
    output_tokens   bigint         CHECK (output_tokens >= 0),
    cost_minor      numeric(38, 0) NOT NULL CHECK (cost_minor >= 0),
    evidence_ids    text[]         NOT NULL CHECK (cardinality(evidence_ids) BETWEEN 1 AND 20 AND array_position(evidence_ids, NULL) IS NULL),
    reason          text           NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
    corrected_by_id text           NOT NULL CHECK (corrected_by_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    owner_team_id   text           CHECK (owner_team_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    corrected_epoch bigint         NOT NULL CHECK (corrected_epoch > 0),
    corrected_at    timestamptz    NOT NULL,
    PRIMARY KEY (tenant_id, company_id, call_id),
    FOREIGN KEY (tenant_id, company_id, call_id) REFERENCES brant_ai.model_call (tenant_id, company_id, call_id),
    CHECK ((input_tokens IS NULL) = (output_tokens IS NULL)),
    CHECK (outcome = 'executed' OR (cost_minor = 0 AND input_tokens IS NULL))
);

-- Only a call of unknown outcome is corrected, and a correction is never changed or deleted.
CREATE FUNCTION brant_ai.guard_model_call_correction() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' AND EXISTS (SELECT 1 FROM brant_ai.model_call c WHERE c.tenant_id = NEW.tenant_id AND c.company_id = NEW.company_id
            AND c.call_id = NEW.call_id AND c.state = 'unknown') THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_ai.model_call_correction: a model call of unknown outcome is corrected once, and the correction never changes'
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
CREATE TRIGGER model_call_correction_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_ai.model_call_correction
    FOR EACH ROW EXECUTE FUNCTION brant_ai.guard_model_call_correction();

ALTER TABLE brant_ai.model_call_correction ENABLE ROW LEVEL SECURITY;
ALTER TABLE brant_ai.model_call_correction FORCE ROW LEVEL SECURITY;
CREATE POLICY model_call_correction_scope ON brant_ai.model_call_correction
    USING (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true))
    WITH CHECK (tenant_id = current_setting('app.tenant_id', true) AND company_id = current_setting('app.company_id', true));
