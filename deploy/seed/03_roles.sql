-- SELECT-only role used by querylens for EXPLAIN and query execution.
-- querylens-index seed sets querylens.ro_role and querylens.ro_password; docker compose init uses the local defaults.
DO $$
DECLARE
    ro text := coalesce(nullif(current_setting('querylens.ro_role', true), ''), 'querylens_ro');
    pw text := coalesce(nullif(current_setting('querylens.ro_password', true), ''), 'querylens_ro');
BEGIN
    IF ro = current_user OR EXISTS (
        SELECT 1 FROM pg_roles
        WHERE rolname = ro AND (rolsuper OR rolcreaterole OR rolcreatedb OR rolbypassrls)
    ) THEN
        RAISE EXCEPTION 'refusing to use role % as the read-only role: it is the connecting user or has elevated privileges', ro;
    END IF;
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = ro) THEN
        EXECUTE format('ALTER ROLE %I LOGIN PASSWORD %L', ro, pw);
    ELSE
        EXECUTE format('CREATE ROLE %I LOGIN PASSWORD %L', ro, pw);
    END IF;
    EXECUTE format('ALTER ROLE %I SET default_transaction_read_only = on', ro);
    EXECUTE format('ALTER ROLE %I SET statement_timeout = %L', ro, '10s');
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO %I', current_database(), ro);
    EXECUTE format('GRANT USAGE ON SCHEMA public TO %I', ro);
    EXECUTE format('GRANT SELECT ON ALL TABLES IN SCHEMA public TO %I', ro);
    EXECUTE format('ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO %I', ro);
END
$$;
