-- 0013_job_run_as: the job row remembers who the run executes as.
--
-- The scheduler resolves run_as when it submits; the agent needs it later, the
-- retry needs it after a restart, and a history view has to say whether a run
-- touched root. Empty means "the executor's own identity" (app installs and
-- backups), which is what every pre-M2 row means.
ALTER TABLE jobs ADD COLUMN run_as TEXT NOT NULL DEFAULT '';
