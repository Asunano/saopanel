-- 0019_site_upstream: persist the proxy upstream.
--
-- S2 rendered proxy_pass from a request field but never stored it, so the row
-- lost the upstream after the first list. A backup/restore of a proxy site
-- cannot be correct while the row cannot describe itself.
ALTER TABLE sp_sites ADD COLUMN upstream TEXT NOT NULL DEFAULT '';
