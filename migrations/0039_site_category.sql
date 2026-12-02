-- Site categories are operator-defined labels, not a separate taxonomy table.
-- Existing rows get the default category, so an upgrade never leaves a site
-- with an empty label in the list.
ALTER TABLE sp_sites ADD COLUMN category TEXT NOT NULL DEFAULT '默认分类';

CREATE INDEX IF NOT EXISTS idx_sp_sites_category ON sp_sites(category);
