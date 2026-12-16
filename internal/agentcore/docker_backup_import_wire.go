package agentcore

// P12-3: the Docker manager's half of the import surface. The API talks to
// this interface; the manager owns one backupImportManager (staging) and one
// dockerbackup.Restorer (Engine calls), so the HTTP layer never assembles a
// path and never decides the restore order itself.

import (
	"context"
	"io"
	"path/filepath"
	"runtime"
	"time"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// dockerBackupImporter is the optional import half of the Docker backend. The
// route fakes that only implement Do stay valid; a backend without it answers
// 503 on this surface.
type dockerBackupImporter interface {
	BackupImportCreate(ctx context.Context,
		req agentapi.DockerBackupImportInitRequest) (agentapi.DockerBackupImportInitResult, error)
	BackupImportChunk(ctx context.Context, id string,
		index int, body io.Reader) (agentapi.UploadChunkResult, error)
	BackupImportComplete(ctx context.Context, id,
		password string) (protocol.DockerBackupImportStatus, error)
	BackupImportStatus(ctx context.Context, id string) (protocol.DockerBackupImportStatus, error)
	BackupImportCancel(ctx context.Context, id string) (agentapi.UploadCancelResult, error)
	BackupImportRestore(ctx context.Context, id string,
		req protocol.DockerBackupRestoreRequest) (protocol.DockerBackupRestoreResult, error)
}

func (d *agentDocker) backupImportManager() (*backupImportManager, error) {
	if d == nil || d.client == nil || d.compose == nil || d.imports == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 导入后端未初始化")
	}
	return d.imports, nil
}

// BackupImportCreate starts one upload session.
func (d *agentDocker) BackupImportCreate(_ context.Context,
	req agentapi.DockerBackupImportInitRequest) (agentapi.DockerBackupImportInitResult, error) {
	manager, err := d.backupImportManager()
	if err != nil {
		return agentapi.DockerBackupImportInitResult{}, err
	}
	return manager.Create(req)
}

// BackupImportChunk appends one ordered slice.
func (d *agentDocker) BackupImportChunk(_ context.Context, id string, index int,
	body io.Reader) (agentapi.UploadChunkResult, error) {
	manager, err := d.backupImportManager()
	if err != nil {
		return agentapi.UploadChunkResult{}, err
	}
	return manager.AppendChunk(id, index, body)
}

// BackupImportComplete validates the staged archive into a bundle.
func (d *agentDocker) BackupImportComplete(ctx context.Context, id,
	password string) (protocol.DockerBackupImportStatus, error) {
	manager, err := d.backupImportManager()
	if err != nil {
		return protocol.DockerBackupImportStatus{}, err
	}
	return manager.Complete(ctx, id, password)
}

// BackupImportStatus reports one session.
func (d *agentDocker) BackupImportStatus(_ context.Context,
	id string) (protocol.DockerBackupImportStatus, error) {
	manager, err := d.backupImportManager()
	if err != nil {
		return protocol.DockerBackupImportStatus{}, err
	}
	status, err := manager.Status(id)
	if err != nil {
		return protocol.DockerBackupImportStatus{}, err
	}
	return status, nil
}

// BackupImportCancel discards the staged bytes.
func (d *agentDocker) BackupImportCancel(_ context.Context,
	id string) (agentapi.UploadCancelResult, error) {
	manager, err := d.backupImportManager()
	if err != nil {
		return agentapi.UploadCancelResult{}, err
	}
	return manager.Cancel(id)
}

// BackupImportRestore is synchronous: one preflight, one restore, one answer.
// The caller bounds it with a context; the import session records the outcome
// for a lost 200.
func (d *agentDocker) BackupImportRestore(ctx context.Context, id string,
	req protocol.DockerBackupRestoreRequest) (protocol.DockerBackupRestoreResult, error) {
	manager, err := d.backupImportManager()
	if err != nil {
		return protocol.DockerBackupRestoreResult{}, err
	}
	restorer, err := d.backupRestorer()
	if err != nil {
		return protocol.DockerBackupRestoreResult{}, err
	}
	bundle, err := manager.Claim(id)
	if err != nil {
		return protocol.DockerBackupRestoreResult{}, err
	}
	// The request is additive: a caller that sends only project/start behaves
	// exactly as before, and every option it does send is validated by the
	// restore service before anything is written.
	result, restoreErr := restorer.Restore(ctx, bundle, dockerbackup.RestoreOptions{
		Project: req.Project, Start: req.Start, VolumePolicy: req.VolumePolicy,
		PortOverrides: req.PortOverrides, UID: req.UID, GID: req.GID,
		BindOwnership: req.BindOwnership, VolumeOwnership: req.VolumeOwnership,
	})
	result.ImportID = id
	manager.Finish(id, result, restoreErr)
	return result, restoreErr
}

// backupRestorer binds the restore service to this node's compose tree and
// Docker client. Arch is the agent's own GOARCH: cross-architecture restore is
// refused, not converted.
func (d *agentDocker) backupRestorer() (*dockerbackup.Restorer, error) {
	if d == nil || d.client == nil || d.compose == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 恢复后端未初始化")
	}
	compose := d.compose
	layout := compose.layout
	return &dockerbackup.Restorer{
		Docker:      d.client,
		ProjectRoot: layout.ComposeRoot(),
		Arch:        runtime.GOARCH,
		DiskFree:    dockerbackup.DiskFree,
		PortProbe:   dockerbackup.ProbeHostPort,
		Limits:      dockerbackup.DefaultLimits(),
		ComposeUp: func(ctx context.Context, dir, project string) (string, error) {
			return compose.runIn(ctx, dir, project, "up", "-d", "--remove-orphans")
		},
		Persist: func(ctx context.Context, project, dir string) error {
			return compose.persistProjectDir(ctx, project, dir, sourceDirDefault)
		},
		ProjectExists: func(ctx context.Context, project string) (bool, error) {
			_, found, err := compose.lookup(ctx, project)
			return found, err
		},
		// The two rollback halves. Forget undoes the registration Persist
		// wrote, without touching the directory on disk. ComposeDown takes
		// down what a failed `up -d` already created — containers and networks,
		// never volumes — so the volumes this run created can be removed.
		Forget: func(ctx context.Context, project string) error {
			return compose.forgetProjectDir(ctx, project)
		},
		ComposeDown: func(ctx context.Context, dir, project string) error {
			return compose.downProjectDir(ctx, dir, project)
		},
	}, nil
}

// verifyBackupBundle is the production verifier: the reader validates and
// extracts the staged archive, so complete fails before any Docker call.
func verifyBackupBundle(ctx context.Context, archive, dest,
	password string) (dockerbackup.Bundle, error) {
	return dockerbackup.ReadBundle(ctx, archive, dest, dockerbackup.DefaultLimits(), password)
}

// newNodeBackupImportManager builds the one staging manager of this node. The
// staging directory is swept here and only here: this runs once per agent
// process, before any session exists, so nothing live can be removed.
func newNodeBackupImportManager(root string) *backupImportManager {
	manager := &backupImportManager{
		dir:      filepath.Join(root, "docker", "imports"),
		now:      time.Now,
		verify:   verifyBackupBundle,
		limits:   dockerbackup.DefaultLimits(),
		sessions: map[string]*backupImportSession{},
	}
	manager.sweepStaging()
	return manager
}
