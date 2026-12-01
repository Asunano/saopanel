-- M2: scheduled tasks are no longer only a shell argv.
--
-- Old rows keep running exactly as they did: 'shell' plus an empty params
-- object is the argv path, so no data migration is needed beyond the defaults.
ALTER TABLE sp_cron_tasks ADD COLUMN type TEXT NOT NULL DEFAULT 'shell';
ALTER TABLE sp_cron_tasks ADD COLUMN params TEXT NOT NULL DEFAULT '{}';
