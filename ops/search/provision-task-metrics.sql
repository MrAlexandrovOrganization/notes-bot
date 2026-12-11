-- Run as the PostgreSQL instance administrator, connected to the search database.
\set ON_ERROR_STOP on
\getenv reader_password NOTES_SEARCH_TASK_METRICS_PASSWORD

BEGIN;

SELECT format(
    'CREATE ROLE notes_task_metrics_grafana LOGIN NOINHERIT CONNECTION LIMIT 3 PASSWORD %L',
    :'reader_password'
)
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'notes_task_metrics_grafana') \gexec

SELECT format(
    'GRANT CONNECT ON DATABASE %I TO notes_task_metrics_grafana',
    current_database()
) \gexec
GRANT USAGE ON SCHEMA public TO notes_task_metrics_grafana;
GRANT SELECT ON public.completed_tasks_by_day TO notes_task_metrics_grafana;
SELECT format(
    'ALTER ROLE notes_task_metrics_grafana IN DATABASE %I SET default_transaction_read_only TO on',
    current_database()
) \gexec
SELECT format(
    'ALTER ROLE notes_task_metrics_grafana IN DATABASE %I SET statement_timeout TO %L',
    current_database(), '10s'
) \gexec

COMMIT;
