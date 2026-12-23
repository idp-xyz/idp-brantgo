-- TSK: a person raises the budget of a task (task.raise_budget; WBS S4-03b, AI-INV-003).
--
-- Until now a task's budget was part of what it was created with and never changed: a task whose
-- agent had used it up stayed paused, and a person could only finish it. task.raise_budget gives the
-- task higher totals; it is no transition of SM-TSK-TASK, so the task keeps its lifecycle and a paused
-- one goes on by task.resume. The history row of the command holds the new totals.
--
-- A task created without a budget runs under its runner's default, which TSK did not know. The runner
-- now states it with the pause (task.pause {budget}), and it is the task's from then on: that history
-- row holds it too, and it can be raised like any other.
--
-- So the five budget columns leave the list of what never changes. What the guard holds instead:
-- a task that has a budget keeps one, no limit of it falls, one of them rises, the cost cap keeps its
-- currency and is neither added nor dropped, and it changes in an open task without a change of state
-- only; a task without one gets it as it is paused. At commit each change of the budget has its
-- history row with the same totals.

ALTER TABLE brant_tsk.task_transition
    ADD COLUMN budget_max_model_calls  integer       CHECK (budget_max_model_calls BETWEEN 1 AND 100000),
    ADD COLUMN budget_max_retries      integer       CHECK (budget_max_retries BETWEEN 0 AND 100),
    ADD COLUMN budget_cost_currency    text          CHECK (budget_cost_currency ~ '^[A-Z]{3}$'),
    ADD COLUMN budget_cost_minor_units smallint      CHECK (budget_cost_minor_units BETWEEN 0 AND 4),
    ADD COLUMN budget_cost_minor       numeric(30,0) CHECK (budget_cost_minor >= 0),
    ADD CONSTRAINT task_transition_budget_whole_check
        CHECK (num_nulls(budget_max_model_calls, budget_max_retries) IN (0, 2)
           AND num_nulls(budget_cost_currency, budget_cost_minor_units, budget_cost_minor) IN (0, 3)
           AND (budget_cost_currency IS NULL OR budget_max_model_calls IS NOT NULL)),
    ADD CONSTRAINT task_transition_budget_command_check
        CHECK (CASE command WHEN 'task.raise_budget' THEN budget_max_model_calls IS NOT NULL AND from_state = to_state AND actor_kind = 'human'
            WHEN 'task.pause' THEN budget_max_model_calls IS NULL OR actor_kind = 'system'
            ELSE budget_max_model_calls IS NULL END);

ALTER TABLE brant_tsk.task_transition DROP CONSTRAINT task_transition_command_check;
ALTER TABLE brant_tsk.task_transition ADD CONSTRAINT task_transition_command_check
    CHECK (command IN ('task.create', 'task.scope', 'task.wait', 'task.verify', 'goal.verify', 'task.pause', 'task.resume',
        'task.take_control', 'task.handoff', 'task.cancel', 'task.finish_stop', 'task.close_unfulfilled', 'task.fail', 'task.bind_object',
        'task.release', 'task.raise_budget'));

-- The guard of tsk 000001 with the rules above in place of the five fixed columns.
CREATE OR REPLACE FUNCTION brant_tsk.guard_task() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    v_fixed text[] := ARRAY['tenant_id', 'company_id', 'task_id', 'goal_code', 'goal_version', 'initiator_kind', 'initiator_id', 'owner_id',
                            'owner_team_id', 'agent_id', 'target_rfq_id', 'target_customer_id', 'source_kind', 'source_id', 'deadline',
                            'bundle_id', 'bundle_sha256', 'request_hash', 'created_at'];
    v_moves text[] := ARRAY[
        'created>scoping', 'created>paused', 'created>stopping',
        'scoping>running', 'scoping>waiting_input', 'scoping>paused', 'scoping>stopping',
        'running>running', 'running>waiting_input', 'running>waiting_approval', 'running>waiting_external', 'running>verifying',
        'running>paused', 'running>stopping', 'running>closed_unfulfilled', 'running>failed',
        'waiting_input>running', 'waiting_input>paused', 'waiting_input>stopping', 'waiting_input>closed_unfulfilled', 'waiting_input>failed',
        'waiting_approval>running', 'waiting_approval>paused', 'waiting_approval>stopping', 'waiting_approval>closed_unfulfilled',
        'waiting_approval>failed',
        'waiting_external>running', 'waiting_external>paused', 'waiting_external>stopping', 'waiting_external>closed_unfulfilled',
        'waiting_external>failed',
        'verifying>completed', 'verifying>waiting_input', 'verifying>waiting_approval', 'verifying>waiting_external', 'verifying>paused',
        'verifying>stopping', 'verifying>closed_unfulfilled', 'verifying>failed',
        'paused>running', 'paused>waiting_input', 'paused>waiting_approval', 'paused>waiting_external', 'paused>stopping',
        'paused>closed_unfulfilled', 'paused>failed', 'paused>paused',
        'stopping>paused', 'stopping>cancelled',
        'completed>completed', 'closed_unfulfilled>closed_unfulfilled', 'cancelled>cancelled', 'failed>failed'];
    -- The budget changes: a raise leaves the state as it is, in every open state but stopping.
    v_budget boolean := (NEW.budget_max_model_calls, NEW.budget_max_retries, NEW.budget_cost_currency, NEW.budget_cost_minor_units,
            NEW.budget_cost_minor) IS DISTINCT FROM (OLD.budget_max_model_calls, OLD.budget_max_retries, OLD.budget_cost_currency,
            OLD.budget_cost_minor_units, OLD.budget_cost_minor);
    v_raise boolean := v_budget AND NEW.lifecycle = OLD.lifecycle
            AND OLD.lifecycle NOT IN ('stopping', 'completed', 'closed_unfulfilled', 'cancelled', 'failed');
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'brant_tsk.business_task: tasks are never deleted' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.lifecycle <> 'created' OR NEW.task_version <> 1 OR NEW.control_epoch <> 0 OR NEW.binding_state IS NOT NULL
                OR NEW.stop_purpose IS NOT NULL OR NEW.wait_kind IS NOT NULL OR NEW.pause_cause IS NOT NULL OR NEW.scope_settled_at IS NOT NULL THEN
            RAISE EXCEPTION 'brant_tsk.business_task: a task is created in created at version 1 without control'
                USING ERRCODE = 'integrity_constraint_violation';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.task_version <> OLD.task_version + 1 THEN
        RAISE EXCEPTION 'brant_tsk.business_task: task % moves from version % to %, not by one', OLD.task_id, OLD.task_version,
            NEW.task_version USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NOT v_raise AND NOT (OLD.lifecycle || '>' || NEW.lifecycle) = ANY (v_moves) THEN
        RAISE EXCEPTION 'brant_tsk.business_task: SM-TSK-TASK has no transition % -> % (task %)', OLD.lifecycle, NEW.lifecycle,
            OLD.task_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF v_budget AND NOT (CASE WHEN OLD.budget_max_model_calls IS NULL THEN NEW.lifecycle = 'paused' AND OLD.lifecycle <> 'paused'
            ELSE v_raise AND NEW.budget_max_model_calls IS NOT NULL
                AND NEW.budget_max_model_calls >= OLD.budget_max_model_calls AND NEW.budget_max_retries >= OLD.budget_max_retries
                AND (NEW.budget_cost_currency, NEW.budget_cost_minor_units) IS NOT DISTINCT FROM
                    (OLD.budget_cost_currency, OLD.budget_cost_minor_units)
                AND coalesce(NEW.budget_cost_minor >= OLD.budget_cost_minor, true) END) THEN
        RAISE EXCEPTION 'brant_tsk.business_task: the budget of task % is raised by task.raise_budget, or stated once by its runner''s pause',
            OLD.task_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.control_epoch < OLD.control_epoch THEN
        RAISE EXCEPTION 'brant_tsk.business_task: task % records control epoch % after %', OLD.task_id, NEW.control_epoch,
            OLD.control_epoch USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF (SELECT jsonb_object_agg(k, to_jsonb(NEW) -> k) FROM unnest(v_fixed) k) IS DISTINCT FROM
            (SELECT jsonb_object_agg(k, to_jsonb(OLD) -> k) FROM unnest(v_fixed) k) THEN
        RAISE EXCEPTION 'brant_tsk.business_task: what task % was created with never changes', OLD.task_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.target_quote_id IS NOT NULL AND NEW.target_quote_id IS DISTINCT FROM OLD.target_quote_id THEN
        RAISE EXCEPTION 'brant_tsk.business_task: task % keeps its target quote %', OLD.task_id, OLD.target_quote_id
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.completion_actor IS NOT NULL AND NEW.completion_actor IS DISTINCT FROM OLD.completion_actor THEN
        RAISE EXCEPTION 'brant_tsk.business_task: task % keeps its completion', OLD.task_id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END
$$;

-- At commit, a change of the budget has its history row, with the same totals.
CREATE FUNCTION brant_tsk.check_task_budget() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM brant_tsk.task_transition h WHERE h.tenant_id = NEW.tenant_id AND h.company_id = NEW.company_id
            AND h.task_id = NEW.task_id AND h.task_version = NEW.task_version
            AND (h.budget_max_model_calls, h.budget_max_retries, h.budget_cost_currency, h.budget_cost_minor_units, h.budget_cost_minor)
                IS NOT DISTINCT FROM (NEW.budget_max_model_calls, NEW.budget_max_retries, NEW.budget_cost_currency,
                NEW.budget_cost_minor_units, NEW.budget_cost_minor)) THEN
        RAISE EXCEPTION 'brant_tsk.business_task: the budget of task % changed at version % without its history row', NEW.task_id,
            NEW.task_version USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NULL;
END
$$;
CREATE CONSTRAINT TRIGGER business_task_budget_at_commit AFTER UPDATE ON brant_tsk.business_task
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    WHEN ((NEW.budget_max_model_calls, NEW.budget_max_retries, NEW.budget_cost_currency, NEW.budget_cost_minor_units, NEW.budget_cost_minor)
        IS DISTINCT FROM (OLD.budget_max_model_calls, OLD.budget_max_retries, OLD.budget_cost_currency, OLD.budget_cost_minor_units,
        OLD.budget_cost_minor))
    EXECUTE FUNCTION brant_tsk.check_task_budget();
