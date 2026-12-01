-- 0027_site_databases: which databases a site uses.
--
-- The association is a relationship, not ownership: removing either side
-- removes the link and leaves the other resource alone. The foreign keys make
-- that cleanup explicit in the schema instead of leaving orphan rows behind
-- after a site or database catalog entry is removed. The site delete path
-- snapshots these rows into sp_site_trash.bindings_json before the cascade, so
-- a trash restore can rebuild them when their targets still exist.

CREATE TABLE IF NOT EXISTS sp_site_databases (
    site_id     TEXT    NOT NULL,
    database_id TEXT    NOT NULL,
    purpose     TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (site_id, database_id),
    FOREIGN KEY (site_id) REFERENCES sp_sites(id) ON DELETE CASCADE,
    FOREIGN KEY (database_id) REFERENCES sp_databases(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS sp_site_databases_database
    ON sp_site_databases(database_id);
