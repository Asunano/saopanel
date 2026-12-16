package agentcore

// P12-1: the project bundle half of the local Docker manager. Kept out of
// docker_tool.go so that file stays inside the architecture budget and the
// bundle's dependencies (the compose manager's project directory, the agent's
// backup tree) are visible in one place.

import (
	"context"
	"errors"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// projectBackupExporter is the P12 project bundle writer. It is lazy so the
// Docker manager stays useful when no data root is configured (the exporter
// answers unavailable rather than panicking).
func (d *agentDocker) projectBackupExporter() (*dockerbackup.Exporter, error) {
	if d == nil || d.client == nil || d.compose == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 备份后端未初始化")
	}
	layout := d.compose.layout
	return &dockerbackup.Exporter{
		Docker: d.client,
		// One control per export: it restarts only the services that were
		// running when it stopped the project (docker_compose_backup_control.go).
		Compose:      &projectBackupControl{manager: d.compose},
		BackupRoot:   layout.ProjectBackupsRoot(),
		Hostname:     "",
		PanelVersion: d.backupVersion,
		Arch:         "",
		DockerVersion: func(ctx context.Context) (string, error) {
			version, _, err := d.client.Probe(ctx)
			return version, err
		},
	}, nil
}

// ExportProjectBackup packages one panel-managed compose project. The project
// directory is resolved by the same compose manager that owns the file, never
// supplied by the caller. A password wraps the finished tar.gz; stop defaults
// to true on the wire, and the compose manager stops only this project and
// starts again only the services that were running.
func (d *agentDocker) ExportProjectBackup(ctx context.Context, project string,
	req protocol.DockerBackupExportRequest) (protocol.DockerBackupExportResult, error) {
	exporter, err := d.projectBackupExporter()
	if err != nil {
		return protocol.DockerBackupExportResult{}, err
	}
	dir, _, err := d.compose.projectDir(ctx, project)
	if err != nil {
		return protocol.DockerBackupExportResult{}, err
	}
	result, err := exporter.Export(ctx, project, dir, dockerbackup.ExportOptions{
		Password: req.Password, Stop: req.ShouldStop(),
	})
	if err != nil {
		return protocol.DockerBackupExportResult{}, err
	}
	return protocol.DockerBackupExportResult{
		Project: result.Manifest.Project, Name: result.Name, Bytes: result.Bytes,
		SHA256: result.SHA256, Encrypted: result.Encrypted, Manifest: result.Manifest,
	}, nil
}

// BackupArchivePath resolves a generated bundle for download.
func (d *agentDocker) BackupArchivePath(project, name string) (string, error) {
	exporter, err := d.projectBackupExporter()
	if err != nil {
		return "", err
	}
	path, err := exporter.ArchivePath(project, name)
	if errors.Is(err, dockerbackup.ErrArchiveNotFound) {
		return "", dockerctl.Coded(protocol.CodeDockerBackupNotFound, "备份文件不存在")
	}
	return path, err
}
