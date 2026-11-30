CREATE TABLE automation_reminder_task_runs (
 rule_id BIGINT NOT NULL REFERENCES automation_rules(id),
 task_id UUID NOT NULL,
 PRIMARY KEY(rule_id,task_id)
);
