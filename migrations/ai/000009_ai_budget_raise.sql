-- internal/ai (brant_ai): the budget an AI task runs under follows a raise (TSK's task.raise_budget;
-- AI-INV-003).
--
-- The row was recorded with the task's first reservation and never changed, so a budget TSK raised
-- would have counted for nothing. From now on a reservation that finds a limit of the task's budget
-- higher than the recorded one records the higher one, on the row it has locked, before it counts.
-- The limits are totals over the whole task, so doing it twice changes nothing.
--
-- What stays: the task, the currency its calls are charged in and when the row was made. No limit falls,
-- a cost cap is neither added nor dropped, and what was raised comes from the task (source task).
CREATE FUNCTION brant_ai.guard_task_budget() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        RETURN NEW;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.source = 'task'
            AND (NEW.tenant_id, NEW.company_id, NEW.task_id, NEW.currency, NEW.minor_units, NEW.created_at)
                = (OLD.tenant_id, OLD.company_id, OLD.task_id, OLD.currency, OLD.minor_units, OLD.created_at)
            AND NEW.max_model_calls >= OLD.max_model_calls AND NEW.max_retries >= OLD.max_retries
            AND (NEW.max_cost_minor IS NULL) = (OLD.max_cost_minor IS NULL) AND coalesce(NEW.max_cost_minor >= OLD.max_cost_minor, true)
            AND (NEW.max_model_calls, NEW.max_retries, NEW.max_cost_minor)
                IS DISTINCT FROM (OLD.max_model_calls, OLD.max_retries, OLD.max_cost_minor) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'brant_ai.task_budget: the budget of task % is only raised, and never deleted', OLD.task_id
        USING ERRCODE = 'integrity_constraint_violation';
END
$$;
DROP TRIGGER task_budget_guard ON brant_ai.task_budget;
CREATE TRIGGER task_budget_guard BEFORE INSERT OR UPDATE OR DELETE ON brant_ai.task_budget
    FOR EACH ROW EXECUTE FUNCTION brant_ai.guard_task_budget();
