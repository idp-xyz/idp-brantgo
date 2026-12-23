-- TSK (brant-worker -tasks): the tasks the task clerk looks at every few seconds. They are few: the open
-- tasks in a state the system moves on; the ended and the waiting ones stay out of the index. The page is in
-- task ID order, so a task that stays (a stop whose external result is unknown) never hides the others.
-- No column changes.

CREATE INDEX business_task_for_clerk
    ON brant_tsk.business_task (tenant_id, company_id, task_id)
    WHERE lifecycle IN ('created', 'scoping', 'running', 'verifying', 'stopping');
