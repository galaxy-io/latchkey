-- Latchkey database boundary. Run once at install, by a DBA or the
-- installer, against the database Latchkey uses, as a superuser or, on
-- PostgreSQL 16 with default createrole_self_grant, as a role with CREATEROLE,
-- INHERIT, and CREATE on the database:
--
--   psql "$DSN" -v owner_pw=... -v app_pw=... -f datastore/postgres/install.sql
--
-- It creates one schema and three roles. Runtime code never holds DDL rights,
-- and product roles get exactly one function. See docs/pages/guides/deployment/overview.mdx.
--
--   latchkey_owner     LOGIN    owns schema latchkey and every object in it;
--                               runs migrations and audit pruning
--   latchkey_app       LOGIN    runtime role: read and write on policy
--                               tables, read and insert on audit_log, no DDL
--   latchkey_purger    NOLOGIN  EXECUTE on latchkey.purge_resource only;
--                               granted to each product role

\set ON_ERROR_STOP on

CREATE ROLE latchkey_owner  LOGIN PASSWORD :'owner_pw';
CREATE ROLE latchkey_app    LOGIN PASSWORD :'app_pw';
CREATE ROLE latchkey_purger NOLOGIN;

-- Postgres 16+ gives a CREATEROLE installer only ADMIN on the roles it
-- creates, not the right to act as them, which CREATE SCHEMA AUTHORIZATION
-- and ALTER DEFAULT PRIVILEGES FOR ROLE need. Borrow it for this script.
GRANT latchkey_owner TO CURRENT_USER;

CREATE SCHEMA latchkey AUTHORIZATION latchkey_owner;
REVOKE ALL ON SCHEMA latchkey FROM PUBLIC;
GRANT USAGE ON SCHEMA latchkey TO latchkey_app, latchkey_purger;
ALTER ROLE latchkey_app   SET search_path = latchkey;
ALTER ROLE latchkey_owner SET search_path = latchkey;

ALTER DEFAULT PRIVILEGES FOR ROLE latchkey_owner IN SCHEMA latchkey
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO latchkey_app;
ALTER DEFAULT PRIVILEGES FOR ROLE latchkey_owner IN SCHEMA latchkey
  GRANT USAGE, SELECT ON SEQUENCES TO latchkey_app;
-- Not IN SCHEMA: a per-schema default can only add to the global defaults,
-- so it cannot take away PUBLIC's EXECUTE. latchkey_owner creates objects
-- only in schema latchkey, so the global form has the same reach.
ALTER DEFAULT PRIVILEGES FOR ROLE latchkey_owner
  REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;

-- Each product role that shares this database (embedded mode) purges
-- bindings inside its own delete transaction. In service mode products call
-- the PurgeResource RPC instead and need no database access. One line per
-- product role, e.g.
--
--   GRANT latchkey_purger TO filament_app;

REVOKE latchkey_owner FROM CURRENT_USER;
