-- 0011_cron_boot: @reboot means once per boot, not once per panel start.
ALTER TABLE sp_cron_tasks ADD COLUMN last_boot_id TEXT NOT NULL DEFAULT '';
