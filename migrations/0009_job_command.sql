-- 0009_job_command: a job has to remember what it was asked to run.
--
-- The cron_run kind carried its argv only in the Spec, which lives in one
-- process for one moment. The row is what a retry, a restart and the child
-- read from, so the argv belongs there: JSON, because it is a list.
ALTER TABLE jobs ADD COLUMN command TEXT NOT NULL DEFAULT '[]';
