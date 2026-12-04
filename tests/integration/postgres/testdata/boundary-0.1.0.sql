-- What v0.1.0's install.sql set up beyond today's: the grants and default
-- privileges, given FOR ROLE latchkey_owner by the installer. Migrate must
-- take over a database installed this way unchanged.
REVOKE ALL ON SCHEMA latchkey FROM PUBLIC;
GRANT USAGE ON SCHEMA latchkey TO latchkey_app, latchkey_purger;
ALTER DEFAULT PRIVILEGES FOR ROLE latchkey_owner IN SCHEMA latchkey
  GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO latchkey_app;
ALTER DEFAULT PRIVILEGES FOR ROLE latchkey_owner IN SCHEMA latchkey
  GRANT USAGE, SELECT ON SEQUENCES TO latchkey_app;
ALTER DEFAULT PRIVILEGES FOR ROLE latchkey_owner
  REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
