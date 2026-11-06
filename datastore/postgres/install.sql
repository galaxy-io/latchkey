-- Latchkey database boundary. Run once at install, by a DBA or the
-- installer, as a role with CREATEROLE, against the database Latchkey uses:
--
--   psql "$DSN" -v migrator_pw=... -v app_pw=... -f datastore/postgres/install.sql
--
-- It creates one schema and four roles. Runtime code never holds DDL rights,
-- and product roles get exactly one function. See docs/pages/guides/deployment/overview.mdx.
--
--   latchkey_owner     NOLOGIN  owns schema latchkey and every object in it
--   latchkey_migrator  LOGIN    member of latchkey_owner; runs migrations
--                               with SET ROLE latchkey_owner
--   latchkey_app       LOGIN    runtime role: read and write on policy
--                               tables, insert only on audit_log, no DDL
--   latchkey_purger    NOLOGIN  EXECUTE on latchkey.purge_resource only;
--                               granted to each product role

\set ON_ERROR_STOP on

CREATE ROLE latchkey_owner    NOLOGIN;
CREATE ROLE latchkey_purger   NOLOGIN;
CREATE ROLE latchkey_migrator LOGIN PASSWORD :'migrator_pw' IN ROLE latchkey_owner;
CREATE ROLE latchkey_app      LOGIN PASSWORD :'app_pw';

CREATE SCHEMA latchkey AUTHORIZATION latchkey_owner;
REVOKE ALL ON SCHEMA latchkey FROM PUBLIC;
GRANT USAGE ON SCHEMA latchkey TO latchkey_app, latchkey_purger;
ALTER ROLE latchkey_app      SET search_path = latchkey;
ALTER ROLE latchkey_migrator SET search_path = latchkey;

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
