ALTER TABLE automation_workflows
    DROP CONSTRAINT automation_workflows_trigger_kind_check,
    ADD CONSTRAINT automation_workflows_trigger_kind_check
        CHECK (trigger_kind IN ('place', 'task', 'reminder_task', 'workflow_task'));

CREATE TABLE automation_workflow_task_outputs (
    run_id BIGINT NOT NULL REFERENCES automation_workflow_runs(id),
    step_id UUID NOT NULL,
    operation_id UUID NOT NULL UNIQUE,
    reminder BOOLEAN NOT NULL,
    PRIMARY KEY (run_id, step_id)
);
