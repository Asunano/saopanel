package agentcore

// P12 standalone-container backup half of the local Docker manager. The
// container export uses the generated-project writer in dockerbackup and the
// Engine's own stop/start calls; it does not need the Compose manager, but the
// agent's install layout still owns the backup root, so the tree stays in one
// place.

import (
	"context"
	"errors"

	"saopanel/internal/dockerbackup"
	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func (d *agentDocker) containerBackupExporter() (*dockerbackup.ContainerExporter, error) {
	if d == nil || d.client == nil || d.compose == nil {
		return nil, dockerctl.Coded(protocol.CodeDockerUnavailable, "Docker 备份后端未初始化")
	}
	layout := d.compose.layout
	return &dockerbackup.ContainerExporter{
		Docker:       d.client,
		BackupRoot:   layout.ContainerBackupsRoot(),
		PanelVersion: d.backupVersion,
		DockerVersion: func(ctx context.Context) (string, error) {
			version, _, err := d.client.Probe(ctx)
			return version, err
		},
	}, nil
}

// ExportContainerBackup packages one standalone container. The container ref
// is resolved by the Engine; the archive is stored under the resolved name and
// the result carries that name for the download route.
func (d *agentDocker) ExportContainerBackup(ctx context.Context, container string,
	req protocol.DockerBackupExportRequest) (protocol.DockerBackupContainerExportResult, error) {
	exporter, err := d.containerBackupExporter()
	if err != nil {
		return protocol.DockerBackupContainerExportResult{}, err
	}
	result, err := exporter.ExportContainer(ctx, container, dockerbackup.ExportOptions{
		Password: req.Password, Stop: req.ShouldStop(),
	})
	if err != nil {
		return protocol.DockerBackupContainerExportResult{}, err
	}
	return protocol.DockerBackupContainerExportResult{
		Container: result.Manifest.ContainerName, Name: result.Name, Bytes: result.Bytes,
		SHA256: result.SHA256, Encrypted: result.Encrypted, Manifest: result.Manifest,
	}, nil
}

// ContainerBackupArchivePath resolves a generated container archive.
func (d *agentDocker) ContainerBackupArchivePath(container, name string) (string, error) {
	exporter, err := d.containerBackupExporter()
	if err != nil {
		return "", err
	}
	path, err := exporter.ArchivePath(container, name)
	if errors.Is(err, dockerbackup.ErrArchiveNotFound) {
		return "", dockerctl.Coded(protocol.CodeDockerBackupNotFound, "备份文件不存在")
	}
	return path, err
}
