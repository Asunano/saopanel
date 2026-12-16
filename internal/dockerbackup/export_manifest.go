package dockerbackup

// Manifest assembly and the warnings that describe consistency. Split from
// export.go so the orchestration file stays within the architecture budget.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"saopanel/pkg/protocol"
)

func bundleNotes(plan composePlan, envPresent, consistent, wasRunning, encrypted bool) ([]string, []string) {
	warnings := append([]string{}, plan.warnings...)
	if consistent {
		if wasRunning {
			warnings = append(warnings,
				"导出期间已停止 Compose 项目容器；卷和 bind 数据保持一致，导出完成后项目会重新启动")
		} else {
			warnings = append(warnings,
				"项目导出时没有运行中的容器；卷和 bind 数据保持一致")
		}
	} else {
		warnings = append(warnings,
			"在线导出：未停止项目容器，卷和 bind 数据可能与运行中的服务不一致")
	}
	warnings = append(warnings,
		"不包含容器内存、进程状态或可写层")
	if envPresent {
		warnings = append(warnings, "包含 .env，可能含明文密码；归档下载仅限管理员")
	}
	if encrypted {
		warnings = append(warnings, "归档已使用密码加密，导入时需要同一密码")
	}
	return warnings, append([]string{}, plan.unsupported...)
}

func (e *Exporter) buildManifest(ctx context.Context, project, dir string, compose composeInputs,
	plan composePlan, images []stagedImage, volumes []stagedVolume, binds []stagedBind,
	warnings, unsupported []string, consistent bool) (protocol.DockerBackupManifest, error) {
	files := make([]protocol.DockerBackupFile, 0, len(compose.files))
	composeSHA := ""
	for _, item := range compose.files {
		sum := sha256Hex(item.Content)
		files = append(files, protocol.DockerBackupFile{
			Path: "compose/" + item.Name, SHA256: sum, Bytes: int64(len(item.Content)),
		})
		if item.Name == composeMainFile {
			composeSHA = sum
		}
	}
	source := protocol.DockerBackupSource{
		Hostname: e.Hostname, PanelVersion: e.PanelVersion, Arch: e.Arch,
	}
	if source.Hostname == "" {
		source.Hostname, _ = os.Hostname()
	}
	if source.Arch == "" {
		source.Arch = runtime.GOARCH
	}
	if e.DockerVersion != nil {
		version, err := e.DockerVersion(ctx)
		if err != nil {
			warnings = append(warnings, "无法读取 Docker 版本："+err.Error())
		}
		source.DockerVersion = version
	}
	imageEntries := make([]protocol.DockerBackupImage, 0, len(images))
	for _, item := range images {
		imageEntries = append(imageEntries, item.Entry)
	}
	volumeEntries := make([]protocol.DockerBackupVolume, 0, len(volumes))
	for _, item := range volumes {
		volumeEntries = append(volumeEntries, item.Entry)
	}
	bindEntries := make([]protocol.DockerBackupBind, 0, len(binds))
	for _, item := range binds {
		bindEntries = append(bindEntries, item.Entry)
	}
	now := time.Now().UTC()
	if e.Now != nil {
		now = e.Now().UTC()
	}
	return protocol.DockerBackupManifest{
		Format: protocol.DockerBackupFormatV1, CreatedAt: now.Format(time.RFC3339Nano),
		Source: source, Project: project, ProjectDir: dir, Services: plan.services,
		Files: files, Images: imageEntries, Volumes: volumeEntries, Binds: bindEntries,
		ComposeSHA256: composeSHA, Consistent: consistent,
		Warnings: dedupeStrings(warnings), Unsupported: dedupeStrings(unsupported),
	}, nil
}

// checkBundleEntries applies the reader's whole-bundle entry budget before the
// archive is written, so an export never publishes a bundle the importer would
// refuse for its total entry count (each bind and volume is bounded on its own
// while it is collected).
func checkBundleEntries(compose []composeFile, images []stagedImage, volumes []stagedVolume,
	binds []stagedBind, budget int) error {
	total := 1 + len(compose) + len(images) + len(volumes)
	for _, bind := range binds {
		total += len(bind.Nodes)
	}
	if total > budget {
		return invalid("备份条目总数 " + itoa(total) + " 超过上限 " + itoa(budget) + "，未导出")
	}
	return nil
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func dedupeStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}
