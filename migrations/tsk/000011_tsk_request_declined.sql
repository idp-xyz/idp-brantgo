-- A task whose agent asked for something a person declined (ai.proposal.decline) is paused for its owner
-- with a cause of its own, request_declined: nothing is broken and nothing conflicts, the owner decides
-- whether the agent goes on.
ALTER TABLE brant_tsk.business_task
    DROP CONSTRAINT business_task_pause_cause_check,
    ADD CONSTRAINT business_task_pause_cause_check CHECK (pause_cause IN ('budget_exhausted', 'model_unavailable', 'tool_unavailable',
        'conflict', 'operator', 'request_declined'));
