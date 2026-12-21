-- Run only against the private reporting cluster. Credentials come via stdin.
\set ON_ERROR_STOP on
SELECT pg_advisory_lock(78271561);
SELECT format('CREATE ROLE %I LOGIN CONNECTION LIMIT 2 PASSWORD %L', role_name, secret)
FROM (VALUES ('health_apple', :'apple'), ('health_huawei', :'huawei'),
             ('health_grafana', :'grafana')) AS r(role_name,secret)
WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname=role_name) \gexec
SELECT 'CREATE DATABASE notes_health' WHERE NOT EXISTS
 (SELECT FROM pg_database WHERE datname='notes_health') \gexec
REVOKE ALL ON DATABASE notes_health FROM PUBLIC;
GRANT CONNECT ON DATABASE notes_health TO health_apple, health_huawei, health_grafana;
ALTER ROLE health_grafana IN DATABASE notes_health SET default_transaction_read_only TO on;
ALTER ROLE health_grafana IN DATABASE notes_health SET statement_timeout TO '10s';
SELECT pg_advisory_unlock(78271561);
