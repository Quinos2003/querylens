-- SELECT-only role used by querylens for EXPLAIN and query execution.
CREATE ROLE querylens_ro LOGIN PASSWORD 'querylens_ro';
ALTER ROLE querylens_ro SET default_transaction_read_only = on;
ALTER ROLE querylens_ro SET statement_timeout = '10s';

GRANT CONNECT ON DATABASE querylens TO querylens_ro;
GRANT USAGE ON SCHEMA public TO querylens_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO querylens_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO querylens_ro;
