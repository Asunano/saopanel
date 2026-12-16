package dockerbackup

// Named-volume collection. A plugin or remote driver is a bundle limitation,
// not an export failure: it is named in unsupported and the rest of the
// project is still packaged.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func (e *Exporter) exportVolumes(ctx context.Context, staging string,
	refs []volumeRef, warnings, unsupported *[]string) ([]stagedVolume, error) {
	dir := filepath.Join(staging, "volumes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, coded(err, "创建卷暂存目录失败")
	}
	out := make([]stagedVolume, 0, len(refs))
	usedNames := map[string]bool{}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name, err := normalizeVolumeName(ref.Name)
		if err != nil {
			*unsupported = append(*unsupported, "卷名 "+ref.Name+" 无效，未导出")
			continue
		}
		vol, err := e.Docker.InspectVolume(ctx, name)
		if err != nil {
			if dockerctl.CodeOf(err) == protocol.CodeDockerContainerNotFound {
				*unsupported = append(*unsupported, "卷 "+name+" 不存在，未导出")
				continue
			}
			return nil, err
		}
		if !strings.EqualFold(strings.TrimSpace(vol.Driver), "local") {
			*unsupported = append(*unsupported, "卷 "+name+" 使用 "+vol.Driver+" driver，未导出")
			continue
		}
		archive := "volumes/" + uniqueVolumeName(name, usedNames)
		dest := filepath.Join(staging, archive[len("volumes/"):])
		sum, size, err := e.exportVolume(ctx, vol, dest, warnings)
		if err != nil {
			if err == errUnsupportedVolume {
				*unsupported = append(*unsupported, "卷 "+name+" 不受支持，未导出")
				continue
			}
			return nil, err
		}
		out = append(out, stagedVolume{Entry: protocol.DockerBackupVolume{
			Name: name, Driver: vol.Driver, Archive: archive, SHA256: sum, Bytes: size,
		}, Path: dest})
	}
	return out, nil
}

func uniqueVolumeName(name string, used map[string]bool) string {
	candidate := sanitizeArchiveToken(name) + ".tar.gz"
	if candidate == ".tar.gz" {
		candidate = "volume.tar.gz"
	}
	if !used[candidate] {
		used[candidate] = true
		return candidate
	}
	for i := 2; i < 1000; i++ {
		next := fmt.Sprintf("%s-%d.tar.gz", strings.TrimSuffix(candidate, ".tar.gz"), i)
		if !used[next] {
			used[next] = true
			return next
		}
	}
	return fmt.Sprintf("volume-%d.tar.gz", len(used)+1)
}
