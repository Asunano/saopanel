-- 0029_site_trash_bindings: keep the site/database relationships with a
-- deleted site.
--
-- sp_site_databases cascades on sp_sites deletion, which is correct while a
-- site is gone. The recycle bin therefore has to carry the relationship
-- snapshot itself. This is data for a restore, not a second source of truth:
-- the catalog still decides whether the server and database exist.

ALTER TABLE sp_site_trash
    ADD COLUMN bindings_json TEXT NOT NULL DEFAULT '[]';
