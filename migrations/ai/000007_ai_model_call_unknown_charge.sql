-- internal/ai (brant_ai): what a model call of unknown outcome is charged (owner decision 2026-12-10;
-- product baseline 17.4 "未知费用留待对账…标识为估算…实际推理与工具费用全部计量", 17.2 and 18.2
-- "不把超时当未发生"; AI-INV-003).
--
-- A call is settled unknown when its request was sent, or may have been, and the answer was not
-- read whole: the client's timeout, the runner's stop cutting the call, an answer that broke off or
-- could not be read, a runner that ended before it recorded what came of the call. The system
-- cannot find out afterwards whether the provider did the work and charged: the request carries no
-- identifier the provider could be asked about, and the provider offers no such question. So
-- nothing "reconciles" such a call later. The rule (ai.unknown_call_charge.v1):
--
--   the task pays for the call as if it ran — one of its allowed model calls and the cost reserved
--   for it — from the moment its outcome is recorded as unknown, and for good. Nothing is given
--   back, whatever the cause, the runner's own stop included.
--
-- The charge is an assumption and the row says so. It stays state unknown, which is the truth about
-- the outcome, and cost_minor stays NULL: no cost is known. Beside that it records
--
--   unknown_cause   timeout (the client's deadline), stop (cut by the runner's stop),
--                   incomplete_answer (sent, and the answer broke off or could not be read),
--                   interrupted (reserved, and never settled by the runner that made the call: it
--                   was killed or its settlement failed; a later turn records it once the call can
--                   no longer be in flight) or not_recorded (a row settled unknown before this
--                   migration: the ledger did not keep the cause then, and it cannot be told now;
--                   only this file writes it);
--   charge_basis    assumed_reservation: the amount charged is reserved_minor, an assumption, not
--                   what the provider reported;
--   charge_rule     the rule that says so;
--   assumed_at      when the assumption was made: the settlement (settled_at) for a call settled
--                   from now on, this migration for the rows it found.
--
-- Until now the reservation of an unknown call was counted as "open", like a call still in flight,
-- and the table said "until a later settlement". For those rows the numbers do not change: one call
-- and its reservation were counted before and are counted now. What changes is that the row is
-- final and says what it is.
--
-- settle_by is when a reserved model call stops being in flight: the reserving runner states, with
-- the reservation, the instant after which it will no longer settle the call itself (the timeout of
-- its model port, the grace of a stop, and a minute for clocks that differ and a settlement that
-- waits). A call still reserved after it was never settled by its runner, and any runner's next
-- turn on the task records it as interrupted. The deadline is the reserving runner's own, so
-- workers that run with different timeouts need not agree on anything. It is part of the
-- reservation and never changes. It lies within a day of the reservation — a deadline that never
-- comes ('infinity', or years on) would leave the call reserved for ever, which is what the column is
-- there to end — so the longest model timeout a runner may have is a day less the grace and the
-- minute; the runner refuses a longer one before it reserves anything. NULL: a tool call, or a call
-- reserved before this file or by a runner that knows no timeout; a runner that takes such a call
-- for interrupted goes by the age of the reservation against its own timeout.
--
-- Final: from this file on nothing settles a call out of unknown. The guard took one such move
-- before (to succeeded, failed or unavailable); no code ever made it, and as it stood it would have
-- let the application role release a charge or record any cost with no record of who did. A person
-- replacing the assumption with what the provider's statement shows is decided in principle and not
-- built; the migration that builds it opens the move again together with the columns that say who
-- corrected, from which statement, and what the row said before.
--
-- Deployment. This file and the binaries change together:
--
--   1. stop brant-worker -agent and brant-api (the new API's read of the ledger names the new
--      columns; the earlier one would go on reading without them);
--   2. apply this file (brant-migrate);
--   3. apply deploy/postgres/10_app_grants.sql: without its grant on the four columns every
--      settlement of the new binary fails, of model and tool calls alike, not only of unknown ones
--      (the one UPDATE that settles a call names them);
--   4. start the new binaries.
--
-- A worker of the earlier binary on this schema cannot record an unknown outcome (the check below
-- refuses an unknown row without its charge): its turn fails, the call stays reserved, and every
-- later pass makes a new, real model call for the task until max_model_calls is used. Do not run
-- one.

ALTER TABLE brant_ai.model_call
    ADD COLUMN unknown_cause text CHECK (unknown_cause IN ('timeout', 'stop', 'incomplete_answer', 'interrupted', 'not_recorded')),
    ADD COLUMN charge_basis  text CHECK (charge_basis IN ('assumed_reservation')),
    ADD COLUMN charge_rule   text CHECK (charge_rule IN ('ai.unknown_call_charge.v1')),
    ADD COLUMN assumed_at    timestamptz,
    ADD COLUMN settle_by     timestamptz,
    ADD CONSTRAINT model_call_settle_by_bound CHECK (settle_by >= reserved_at AND settle_by <= reserved_at + interval '1 day'),
    ADD CONSTRAINT model_call_settle_by_check CHECK (settle_by IS NULL OR kind = 'model');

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

-- An unknown call has all four, and no other call has any.
ALTER TABLE brant_ai.model_call ADD CONSTRAINT model_call_assumed_charge_check
    CHECK (CASE WHEN state = 'unknown'
        THEN unknown_cause IS NOT NULL AND charge_basis IS NOT NULL AND charge_rule IS NOT NULL AND assumed_at IS NOT NULL
        ELSE unknown_cause IS NULL AND charge_basis IS NULL AND charge_rule IS NULL AND assumed_at IS NULL END);

COMMENT ON COLUMN brant_ai.model_call.unknown_cause IS
    'why the outcome is unknown: timeout, stop, incomplete_answer, interrupted; not_recorded for a row settled unknown before ai 000007';
COMMENT ON COLUMN brant_ai.model_call.charge_basis IS
    'assumed_reservation: the call is charged reserved_minor by assumption (ai.unknown_call_charge.v1); cost_minor stays NULL';
COMMENT ON COLUMN brant_ai.model_call.charge_rule IS 'the rule under which the assumed charge was made';
COMMENT ON COLUMN brant_ai.model_call.assumed_at IS 'when the assumption was made';
COMMENT ON COLUMN brant_ai.model_call.settle_by IS
    'a model call''s reservation: the instant after which the reserving runner no longer settles it; still reserved then, it is interrupted';

-- The guard. A call is settled from reserved once and never again:
--
--   to unknown, with its assumed charge in the same statement — a cause the ledger can state
--   (never not_recorded), the basis and the rule above, and assumed_at the time of the settlement;
--   to succeeded, failed, unavailable or waiting, with none of the four.
--
-- Nothing changes a settled call, an unknown one included; and nothing changes a reservation, its
-- settle_by included (it is none of the columns a settlement may write).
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
            IF NEW.unknown_cause IS NOT DISTINCT FROM 'not_recorded' OR NEW.assumed_at IS DISTINCT FROM NEW.settled_at THEN
                RAISE EXCEPTION 'brant_ai.model_call: call % is settled unknown with its cause and its charge assumed at the settlement', OLD.call_id
                    USING ERRCODE = 'integrity_constraint_violation';
            END IF;
            RETURN NEW;
        END IF;
        IF OLD.state = 'reserved' AND NEW.state IN ('succeeded', 'failed', 'unavailable', 'waiting')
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
