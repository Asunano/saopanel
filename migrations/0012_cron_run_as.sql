-- 0012_cron_run_as: a task runs as a user, and the default is not root.
--
-- Every cron run used to inherit the agent's identity (root), so a task could
-- read /root by accident and nothing in the row said so. The column makes the
-- executor explicit: 'saopanel' unless a human chose 'root' through the
-- approval gate. Existing rows keep the old behaviour only where they were
-- already written by hand; the default for new rows is the unprivileged user.
ALTER TABLE sp_cron_tasks ADD COLUMN run_as TEXT NOT NULL DEFAULT 'saopanel';
