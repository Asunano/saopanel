-- 0026_database_server_auth_mode: how the panel authenticates to a server.
--
-- A managed local server uses the packaged database's own `saopanel` account
-- over a group-protected unix socket. Adopted and read-only servers keep a
-- 0600 admin DSN in the panel's secret directory. The default keeps every
-- pre-existing row on the secret path; the test phase has no migration for
-- rows that predate this column.

ALTER TABLE sp_database_servers
    ADD COLUMN auth_mode TEXT NOT NULL DEFAULT 'secret';
