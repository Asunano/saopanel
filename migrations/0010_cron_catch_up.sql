-- 0010_cron_catch_up: a missed window is recorded, not replayed.
ALTER TABLE sp_cron_tasks ADD COLUMN catch_up INTEGER NOT NULL DEFAULT 0;
