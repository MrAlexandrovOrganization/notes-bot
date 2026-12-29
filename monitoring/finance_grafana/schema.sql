REVOKE ALL ON DATABASE postgres FROM PUBLIC;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA IF NOT EXISTS finance;
CREATE TABLE IF NOT EXISTS finance.balances(day date, bank text, account text, product text, amount bigint, principal bigint, interest bigint, coverage text, as_of date);
CREATE TABLE IF NOT EXISTS finance.flows(day date, bank text, category text, kind text, amount bigint CHECK(amount>=0), n integer CHECK(n>0));
CREATE TABLE IF NOT EXISTS finance.edges(day date, src text, dst text, kind text, amount bigint CHECK(amount>=0), n integer CHECK(n>0));
CREATE TABLE IF NOT EXISTS finance.quality(day date, state text, n integer CHECK(n>0));
CREATE TABLE IF NOT EXISTS finance.coverage(bank text, account text, start_day date, end_day date, state text, n integer);
CREATE TABLE IF NOT EXISTS finance.broker(as_of date, currency text, balance bigint, available bigint, history_from date, history_through date);
CREATE TABLE IF NOT EXISTS finance.status(as_of date, refreshed_at timestamptz DEFAULT now(), entries int, pairs int, groups int, snapshots int);
DO $$
BEGIN
 IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname='finance_reader') THEN
    CREATE ROLE finance_reader LOGIN CONNECTION LIMIT 6;
 END IF;
END $$;
ALTER ROLE finance_reader SET default_transaction_read_only = on;
ALTER ROLE finance_reader SET statement_timeout = '10s';
GRANT CONNECT ON DATABASE postgres TO finance_reader;
GRANT USAGE ON SCHEMA finance TO finance_reader;
GRANT SELECT ON finance.balances, finance.flows, finance.edges, finance.quality,
 finance.coverage, finance.broker, finance.status TO finance_reader;
CREATE TABLE IF NOT EXISTS finance.candidates(
 alias text NOT NULL, suggestion text NOT NULL, n integer CHECK(n>0),
 first_day date NOT NULL, last_day date NOT NULL CHECK(last_day>=first_day)
);
GRANT SELECT ON finance.candidates TO finance_reader;
CREATE TABLE IF NOT EXISTS finance.deposit_gaps (
  contract_day date NOT NULL, returned_day date NOT NULL CHECK(returned_day>=contract_day),
  n integer NOT NULL CHECK(n>0), PRIMARY KEY(contract_day,returned_day)
);
GRANT SELECT ON finance.deposit_gaps TO finance_reader;
CREATE TABLE IF NOT EXISTS finance.split_daily (
 day date PRIMARY KEY, opening bigint NOT NULL CHECK(opening>=0),
 closing bigint CHECK(closing>=0), delta bigint, accrued bigint, paid bigint,
 CHECK ((closing IS NULL) = (delta IS NULL)),
 CHECK (closing = opening + delta)
);
GRANT SELECT ON finance.split_daily TO finance_reader;
CREATE TABLE IF NOT EXISTS finance.broker_reports (
 product text, period_start date, period_end date, cash_rows integer, trades integer, positions integer,
 PRIMARY KEY(product,period_start,period_end)
);
CREATE TABLE IF NOT EXISTS finance.broker_cash (
 day date, product text, currency text, kind text, amount bigint, n integer,
 PRIMARY KEY(day,product,currency,kind)
);
GRANT SELECT ON finance.broker_reports, finance.broker_cash TO finance_reader;
CREATE TABLE IF NOT EXISTS finance.bank_history (
 day date, product text, observed bigint, grace bigint, estimate bigint,
 PRIMARY KEY(day,product), CHECK (coalesce(observed,grace,estimate) IS NOT NULL)
);
GRANT SELECT ON finance.bank_history TO finance_reader;
