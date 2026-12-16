package agentcore

// P9-2 M-4: the database half of a scheduled task.
//
// A database_backup cron task is not a shell command and not a child-runable
// typed payload: it creates a catalogue row from registry ids and then runs the
// same database dump executor a manual click uses. That keeps one dump path and
// one state machine; the cron row only chooses the target and the retention.
//
// The target is resolved freshly at every run:
//   - database_id names one schema; its parent server comes from the row.
//   - server_id (or app_id, which is the installed program's server id) names a
//     whole instance.
//
// Only archives this task created are pruned: their display name starts with
// cronDatabaseBackupNamePrefix, so a manual backup is never deleted by a
// retention policy the operator set for a schedule.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"saopanel/internal/core/databaserepo"
	"saopanel/internal/core/store"
	"saopanel/pkg/protocol"
)

const (
	// cronDatabaseBackupNamePrefix marks archives a schedule created. Retention
	// only ever removes rows with this prefix.
	cronDatabaseBackupNamePrefix = "cron-"
	// cronDatabaseBackupLabel prefixes the task's job errors.
	cronDatabaseBackupLabel = "cron database_backup"
)

// databaseCronBackup runs one database_backup cron task. dumper is the same
// executor a manual dump uses; repo is the catalogue it writes.
type databaseCronBackup struct {
	root   string
	repo   *databaserepo.Repo
	dumper *databaseDumper
	log    *slog.Logger
	now    func() time.Time
}

// cronDatabaseBackupFor wires the database cron half from the agent's node
// database. A nil result (no agent or no registry) leaves ordinary cron tasks
// working and makes a database task fail with an explicit message.
func cronDatabaseBackupFor(a *Agent, db *store.DB) *databaseCronBackup {
	if a == nil || db == nil || db.SQL() == nil {
		return nil
	}
	repo := databaserepo.New(db.SQL(), a.NodeID(), time.Now)
	log := a.log
	if log == nil {
		log = slog.Default()
	}
	return &databaseCronBackup{
		root: a.opts.Root, repo: repo,
		dumper: newDatabaseDumper(repo, a.opts.Root), log: log, now: time.Now,
	}
}

// run resolves the target, writes the queued catalogue row and runs the dump.
// The returned result is the cron executor's (the job row is written by the
// runner from it); a failure before the dump marks the catalogue row failed so a
// client never watches a queued row behind a dead job.
func (c *databaseCronBackup) run(ctx context.Context, jc *JobContext, task protocol.CronTask) protocol.JobResult {
	db, srv, instance, err := c.resolve(ctx, task)
	if err != nil {
		return cronDatabaseResult(jc.Job.ID, err)
	}
	backupID := databaseBackupIDPrefix + randomID()
	target := db.Name
	if instance {
		target = srv.ID
	}
	stored, err := c.repo.CreateBackup(ctx, databaserepo.Backup{
		ID: backupID, ServerID: srv.ID, DatabaseID: db.ID,
		Name:  cronDatabaseBackupNamePrefix + target + "-" + c.now().UTC().Format("20060102-150405"),
		Scope: backupScope(instance), State: databaserepo.BackupQueued,
	})
	if err != nil {
		return cronDatabaseResult(jc.Job.ID, fmt.Errorf("%s: create catalogue row: %w",
			cronDatabaseBackupLabel, err))
	}
	spec := databaseDumpSpec{BackupID: stored.ID, Operation: databaseDumpOperation}
	plan := c.dumper.plan
	if instance {
		spec.ServerID, spec.Operation = stored.ServerID, databaseExportOperation
		plan = c.dumper.planServer
	} else {
		spec.DatabaseID = stored.DatabaseID
	}
	res, err := c.dumper.dumpBackup(ctx, jc, spec, plan)
	if err != nil {
		return cronDatabaseResult(jc.Job.ID, err)
	}
	c.prune(ctx, stored, instance, task.Keep)
	return protocol.JobResult{ID: jc.Job.ID, OK: true, ExitCode: res.ExitCode, Msg: res.Message}
}

// resolve maps the task's ids to the two registry rows. A schema task may name
// only its database; an instance task names its server or the installed app id
// (the P9-2 registrar uses the app id as the server id).
func (c *databaseCronBackup) resolve(ctx context.Context,
	task protocol.CronTask) (databaserepo.Database, databaserepo.Server, bool, error) {
	databaseID := strings.TrimSpace(task.DatabaseID)
	serverID := strings.TrimSpace(task.ServerID)
	appID := strings.TrimSpace(task.AppID)
	if databaseID == "" {
		if serverID == "" {
			serverID = appID
		}
		if serverID == "" {
			return databaserepo.Database{}, databaserepo.Server{},
				true, errors.New(cronDatabaseBackupLabel + ": the task names no server or database")
		}
		srv, err := c.repo.GetServer(ctx, serverID)
		if err != nil {
			return databaserepo.Database{}, databaserepo.Server{},
				true, fmt.Errorf("%s: %w", cronDatabaseBackupLabel, err)
		}
		return databaserepo.Database{}, srv, true, nil
	}
	db, err := c.repo.GetDatabase(ctx, databaseID)
	if err != nil {
		return databaserepo.Database{}, databaserepo.Server{},
			false, fmt.Errorf("%s: %w", cronDatabaseBackupLabel, err)
	}
	if serverID != "" && serverID != db.ServerID {
		return databaserepo.Database{}, databaserepo.Server{}, false, fmt.Errorf(
			"%s: database %s belongs to server %s, not %s",
			cronDatabaseBackupLabel, db.ID, db.ServerID, serverID)
	}
	srv, err := c.repo.GetServer(ctx, db.ServerID)
	if err != nil {
		return databaserepo.Database{}, databaserepo.Server{},
			false, fmt.Errorf("%s: %w", cronDatabaseBackupLabel, err)
	}
	return db, srv, false, nil
}

// prune keeps the newest keep cron-created archives of the same target. It runs
// after a successful dump and never fails the job: a leftover archive is litter,
// not a failed backup. The archive file is removed only through the same
// directory guard a restore uses.
func (c *databaseCronBackup) prune(ctx context.Context, current databaserepo.Backup,
	instance bool, keep int) {
	if keep < 1 {
		keep = 1
	}
	var (
		rows []databaserepo.Backup
		err  error
	)
	if instance {
		rows, err = c.repo.ListInstanceBackups(ctx, current.ServerID)
	} else {
		rows, err = c.repo.ListBackups(ctx, current.DatabaseID)
	}
	if err != nil {
		c.log.Warn("cron database_backup prune list", "backup", current.ID, "err", err)
		return
	}
	// The run's own row always survives, even if two rows share a millisecond
	// and the id tie-break would sort it below an older one.
	seen := 1
	for _, row := range rows {
		if row.ID == current.ID {
			continue
		}
		if !strings.HasPrefix(row.Name, cronDatabaseBackupNamePrefix) {
			continue
		}
		seen++
		if seen <= keep {
			continue
		}
		if err := c.repo.DeleteBackup(ctx, row.ID); err != nil {
			c.log.Warn("cron database_backup prune row", "backup", row.ID, "err", err)
			continue
		}
		if path, err := databaseArchiveFile(c.root, row.Path); err == nil {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				c.log.Warn("cron database_backup prune archive", "backup", row.ID, "err", err)
			}
		}
	}
}

// backupScope maps the resolved target to the catalogue scope.
func backupScope(instance bool) databaserepo.BackupScope {
	if instance {
		return databaserepo.BackupScopeInstance
	}
	return databaserepo.BackupScopeDatabase
}

// cronDatabaseResult wraps one failure in the result shape the cron executor
// records. A catalogue row is marked failed by dumpBackup; this only names the
// job result.
func cronDatabaseResult(id string, err error) protocol.JobResult {
	return protocol.JobResult{ID: id, Code: "cron_database_backup_failed", Msg: err.Error()}
}
