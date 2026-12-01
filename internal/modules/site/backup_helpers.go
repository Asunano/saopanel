package site

// Small pieces shared by the backup, restore and clone services: job polling,
// the agent swap calls, retention and path helpers.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"saopanel/internal/backup"
	"saopanel/internal/jobs"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/protocol"
)

func (m *Module) submitBackup(ctx context.Context, kind jobs.Kind, b *protocol.BackupRun) (string, error) {
	spec := jobs.Spec{
		Kind: kind, Target: b.SiteID, Priority: jobs.PriorityManual,
		RuntimeMaxSec: 30 * 60, Backup: b,
	}
	job, _, err := m.jobs.Submit(ctx, spec)
	if err != nil {
		return "", err
	}
	return job.ID, nil
}

func (m *Module) insertBackupRow(ctx context.Context, site sitemodel.Site, conf, id, archive,
	actor, tool, approvalID string) (BackupStore, sitemodel.Backup, error) {
	bs, err := m.backupStore()
	if err != nil {
		return nil, sitemodel.Backup{}, err
	}
	row := sitemodel.Backup{
		ID: id, SiteID: site.ID, Node: "local", State: sitemodel.BackupCreating,
		Path: archive, SiteJSON: sitemodel.SiteSnapshot(site), Conf: conf,
		Actor: actor, Tool: tool, ApprovalID: approvalID, CreatedAt: time.Now().UTC(),
	}
	if err := bs.InsertBackup(ctx, row); err != nil {
		return nil, sitemodel.Backup{}, err
	}
	return bs, row, nil
}

func (m *Module) waitJob(ctx context.Context, id string) (jobs.Job, error) {
	deadline := time.NewTimer(30 * time.Minute)
	defer deadline.Stop()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		job, err := m.jobs.Get(ctx, id)
		if err != nil {
			return jobs.Job{}, err
		}
		if job.Status.Terminal() {
			return job, nil
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-deadline.C:
			return job, errors.New("backup job did not finish within 30 minutes")
		case <-tick.C:
		}
	}
}

func (m *Module) backupConf(ctx context.Context, site sitemodel.Site) (string, error) {
	if versions, err := m.versionStore(); err == nil {
		if v, err := versions.CurrentVersion(ctx, site.ID); err == nil && v.Conf != "" {
			return v.Conf, nil
		}
	}
	raw, err := os.ReadFile(m.confPath(site.ID))
	if err != nil {
		return "", coded("backup_conf_unavailable", "cannot read the site configuration: "+err.Error())
	}
	return string(raw), nil
}

func (m *Module) applyBackupRetention(ctx context.Context, siteID string) {
	keep := m.deps.BackupKeep
	if keep <= 0 {
		keep = 7
	}
	bs, err := m.backupStore()
	if err != nil {
		return
	}
	list, err := bs.ReadyBackups(ctx, siteID)
	if err != nil {
		m.log().Warn("site.backup.retention", "id", siteID, "err", err)
		return
	}
	for i := keep; i < len(list); i++ {
		row, err := bs.GetBackup(ctx, list[i].ID)
		if err != nil {
			continue
		}
		if err := m.removeBackupFiles(row.Path); err != nil {
			m.log().Warn("site.backup.retention.remove", "id", row.ID, "err", err)
			continue
		}
		if err := bs.MarkBackupDeleted(ctx, row.ID, time.Now().UTC()); err != nil {
			m.log().Warn("site.backup.retention.mark", "id", row.ID, "err", err)
		}
	}
}

func (m *Module) removeBackupFiles(path string) error {
	return backup.RemoveArtifact(path)
}

func (m *Module) stagingPath(backupID string) string {
	return filepath.Join(m.webRoot(), ".saopanel-staging-"+backupID)
}

func (m *Module) swapFiles(ctx context.Context, target, staged, stagingDir, old string, hadOld bool) error {
	return m.callAgentJSON(ctx, "site.swapFiles", map[string]any{
		"target_root": target, "staged_root": staged, "staging_dir": stagingDir,
		"old_root": old, "had_old": hadOld,
	}, nil)
}

func (m *Module) rollbackFiles(ctx context.Context, target, old, failed string, hadOld bool) {
	if err := m.callAgentJSON(ctx, "site.rollbackSwap", map[string]any{
		"target_root": target, "old_root": old, "failed_root": failed, "had_old": hadOld,
	}, nil); err != nil {
		m.log().Error("site.backup.rollback", "target", target, "err", err)
		return
	}
	m.removeRoot(ctx, failed)
}

func (m *Module) rollbackClone(ctx context.Context, target, failed string) {
	if err := m.callAgentJSON(ctx, "site.rollbackSwap", map[string]any{
		"target_root": target, "old_root": "", "failed_root": failed, "had_old": false,
	}, nil); err != nil {
		m.log().Error("site.backup.clone_rollback", "target", target, "err", err)
		return
	}
	m.removeRoot(ctx, failed)
}

func (m *Module) removeRoot(ctx context.Context, path string) {
	if path == "" {
		return
	}
	if err := m.callAgentJSON(ctx, "site.removeRoot", map[string]string{"path": path}, nil); err != nil {
		m.log().Warn("site.backup.remove_root", "path", path, "err", err)
	}
}

// callAgentJSON is the small envelope decoder for the backup's agent calls.
func (m *Module) callAgentJSON(ctx context.Context, name string, args any, out any) error {
	c, err := m.caller()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	_, data, err := c.Call(ctx, name, raw)
	if err != nil {
		return linkError(name, err)
	}
	var env struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if len(data) > 0 {
		_ = json.Unmarshal(data, &env)
	}
	if !env.OK {
		code := env.Code
		if code == "" {
			code = "backup_failed"
		}
		msg := env.Msg
		if msg == "" {
			msg = name + " failed"
		}
		return coded(code, msg)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func newBackupID() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("b%d", time.Now().UnixNano())
	}
	return "b" + time.Now().UTC().Format("20060102T150405") + hex.EncodeToString(buf[:])
}

func backupError(err error) error {
	if errors.Is(err, sitemodel.ErrBackupNotFound) {
		return coded(CodeBackupNotFound, err.Error())
	}
	return err
}

func jobMessage(j jobs.Job, err error) string {
	if j.Message != "" {
		return j.Message
	}
	if err != nil {
		return err.Error()
	}
	return "job failed"
}
