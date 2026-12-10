-- internal/ai (brant_ai): what a model call of unknown outcome is charged (owner decision 2026-12-10;
-- product baseline 17.4 "未知费用留待对账…标识为估算…实际推理与工具费用全部计量", 17.2 and 18.2
-- "不把超时当未发生"; AI-INV-003).
--
-- A call is settled unknown when the request was sent, or may have been, and the answer was not
-- read whole: the client's timeout, the runner's stop cutting the call, an answer that broke off or
-- could not be read. The system cannot find out afterwards whether the provider did the work and
-- charged: the request carries no identifier the provider could be asked about, and the provider
-- offers no such question. So nothing "reconciles" such a call later. The rule
-- (ai.unknown_call_charge.v1):
--
--   the task pays for the call as if it ran — one of its allowed model calls and the cost reserved
--   for it — from the moment its outcome is recorded as unknown, and for good. Nothing is given
--   back, whatever the cause, the runner's own stop included.
--
-- The charge is an assumption and the row says so. It stays state unknown, which is the truth about
-- the outcome, and cost_minor stays NULL: no cost is known. Beside that it records
--
--   unknown_cause   timeout (the client's deadline), stop (cut by the runner's stop),
--                   incomplete_answer (sent, and the answer broke off or could not be read) or
--                   not_recorded (a row settled unknown before this migration: the ledger did not
--                   keep the cause then, and it cannot be told now);
--   charge_basis    assumed_reservation: the amount charged is reserved_minor, an assumption, not
--                   what the provider reported;
--   charge_rule     the rule that says so;
--   assumed_at      when the assumption was made: the settlement for a call settled from now on,
--                   this migration for the rows it found.
--
-- Until now the reservation of an unknown call was counted as "open", like a call still in flight,
-- and the table said "until a later settlement". The numbers do not change: one call and its
-- reservation were counted before and are counted now. What changes is that the row is final and
-- says what it is.
--
-- A person may still replace the assumption with what the provider's statement shows: the guard
-- keeps the one move out of unknown (to succeeded, failed or unavailable, with a known cost), and
-- these four columns then stay as the record of the assumption that was replaced. No command does
-- that yet.

ALTER TABLE brant_ai.model_call
    ADD COLUMN unknown_cause text CHECK (unknown_cause IN ('timeout', 'stop', 'incomplete_answer', 'not_recorded')),
    ADD COLUMN charge_basis  text CHECK (charge_basis IN ('assumed_reservation')),
    ADD COLUMN charge_rule   text CHECK (charge_rule ~ '^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$'),
    ADD COLUMN assumed_at    timestamptz;

-- The rows already unknown fall under the rule: every tenant's, so FORCE row level security, which
-- binds the owner too, is lifted for this statement only (the migration runs in one transaction),
-- and the guard, which refuses every change of a settled row, is off for it.
ALTER TABLE brant_ai.model_call DISABLE TRIGGER model_call_guard;
ALTER TABLE brant_ai.model_call NO FORCE ROW LEVEL SECURITY;
UPDATE brant_ai.model_call SET unknown_cause = 'not_recorded', charge_basis = 'assumed_reservation',
    charge_rule = 'ai.unknown_call_charge.v1', assumed_at = now()
    WHERE state = 'unknown';
ALTER TABLE brant_ai.model_call FORCE ROW LEVEL SECURITY;
ALTER TABLE brant_ai.model_call ENABLE TRIGGER model_call_guard;

-- The four are recorded together or not at all; an unknown call always has them; a call that never
-- was unknown never does (the guard below: they are set only by the settlement to unknown).
ALTER TABLE brant_ai.model_call ADD CONSTRAINT model_call_assumed_charge_check
    CHECK (CASE WHEN unknown_cause IS NULL
        THEN charge_basis IS NULL AND charge_rule IS NULL AND assumed_at IS NULL AND state <> 'unknown'
        ELSE charge_basis IS NOT NULL AND charge_rule IS NOT NULL AND assumed_at IS NOT NULL AND state <> 'reserved' END);

COMMENT ON COLUMN brant_ai.model_call.unknown_cause IS
    'why the outcome is unknown: timeout, stop, incomplete_answer; not_recorded for a row settled unknown before ai 000007';
COMMENT ON COLUMN brant_ai.model_call.charge_basis IS
    'assumed_reservation: the call is charged reserved_minor by assumption (ai.unknown_call_charge.v1); cost_minor stays NULL';
COMMENT ON COLUMN brant_ai.model_call.charge_rule IS 'the rule under which the assumed charge was made';
COMMENT ON COLUMN brant_ai.model_call.assumed_at IS 'when the assumption was made';

-- The guard, as before with one addition: the assumed charge is written by the settlement from
-- reserved to unknown and by nothing else. A settlement to a known outcome leaves the four columns
-- as they are: NULL for a call settled from reserved, and the record of the replaced assumption for
-- a call a person settles from unknown.
CREATE OR REPLACE FUNCTION brant_ai.guard_execution_evidence() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    settled constant text[] := ARRAY['state', 'model_returned', 'input_sha256', 'output_sha256', 'input_tokens',
        'output_tokens', 'latency_ms', 'finish_reason', 'action_id', 'code', 'cost_minor', 'settled_at',
        'refusal_path', 'refusal_reason'];
    assumed constant text[] := ARRAY['unknown_cause', 'charge_basis', 'charge_rule', 'assumed_at'];
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION '%: execution evidence is never deleted', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_TABLE_NAME = 'model_call' THEN
        IF TG_OP = 'INSERT' THEN
            IF NEW.state <> 'reserved' THEN
                RAISE EXCEPTION 'brant_ai.model_call: a call is reserved before it is made' USING ERRCODE = 'integrity_constraint_violation';
            END IF;
            RETURN NEW;
        END IF;
        IF OLD.state = 'reserved' AND NEW.state = 'unknown'
                AND (to_jsonb(OLD) - settled - assumed) = (to_jsonb(NEW) - settled - assumed) THEN
            RETURN NEW;
        END IF;
        IF ((OLD.state = 'reserved' AND NEW.state IN ('succeeded', 'failed', 'unavailable', 'waiting'))
                OR (OLD.state = 'unknown' AND NEW.state IN ('succeeded', 'failed', 'unavailable')))
                AND (to_jsonb(OLD) - settled) = (to_jsonb(NEW) - settled) THEN
            RETURN NEW;
        END IF;
        RAISE EXCEPTION 'brant_ai.model_call: call % is %; its reservation never changes and it is settled once', OLD.call_id, OLD.state
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION '%: recorded once, never changed', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END
$$;
