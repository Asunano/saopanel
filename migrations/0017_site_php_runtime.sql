-- 0017_site_php_runtime: persist the PHP version a site renders against.
--
-- S2 accepted php_version on the request and rendered the fastcgi_pass from
-- it, but the value had no column, so the next GET lost it. A PHP site then
-- could not be updated or reconciled faithfully. The socket itself remains a
-- deployment detail derived from this version; it is never stored here.
ALTER TABLE sp_sites ADD COLUMN php_version TEXT NOT NULL DEFAULT '';
