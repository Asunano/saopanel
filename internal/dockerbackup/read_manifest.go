package dockerbackup

// Manifest validation. The document is untrusted: every field that names a
// file, an archive prefix or a target is checked here, before the scan accepts
// a single entry. Anything the exporter would not have written is refused
// rather than repaired.

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

// expectedFile is one archive entry the manifest promises. Kind selects how
// the entry is allowed to appear.
type expectedFile struct {
	Kind   string
	SHA256 string
	Bytes  int64
}

func parseManifest(body []byte) (protocol.DockerBackupManifest, error) {
	var manifest protocol.DockerBackupManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return protocol.DockerBackupManifest{}, invalid("manifest.json 不是有效 JSON")
	}
	if err := validateManifest(&manifest); err != nil {
		return protocol.DockerBackupManifest{}, err
	}
	return manifest, nil
}

func validateManifest(m *protocol.DockerBackupManifest) error {
	if m.Format != protocol.DockerBackupFormatV1 {
		return invalid("不支持的备份格式：" + m.Format)
	}
	if _, err := validProject(m.Project); err != nil {
		return invalid("manifest 中的项目名无效")
	}
	if strings.TrimSpace(m.Source.Arch) == "" {
		return invalid("manifest 缺少源机器架构，无法校验兼容性")
	}
	if err := validateBundleKind(m); err != nil {
		return err
	}
	if m.CreatedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, m.CreatedAt); err != nil {
			return invalid("manifest 的 created_at 不是 RFC3339 时间")
		}
	}
	if err := validateFiles(m); err != nil {
		return err
	}
	if err := validateImages(m); err != nil {
		return err
	}
	if err := validateVolumes(m); err != nil {
		return err
	}
	return validateBinds(m)
}

// validateBundleKind accepts the original project shape (empty), an explicit
// project kind and the container kind. A container bundle must name the
// original container; the generated compose depends on that name.
func validateBundleKind(m *protocol.DockerBackupManifest) error {
	switch m.Kind {
	case "", protocol.DockerBackupKindProject:
		return nil
	case protocol.DockerBackupKindContainer:
	default:
		return invalid("不支持的备份类型：" + m.Kind)
	}
	if _, err := dockerctl.NormalizeContainerRef(m.ContainerName); err != nil {
		return invalid("容器备份缺少有效的原始容器名")
	}
	return nil
}

func validateFiles(m *protocol.DockerBackupManifest) error {
	seen := map[string]bool{}
	composeSHA := ""
	for _, file := range m.Files {
		name, ok := composeSideName(file.Path)
		if !ok || seen[name] {
			return invalid("manifest 含无效或重复的 compose 文件：" + file.Path)
		}
		if !validSHA256(file.SHA256) || file.Bytes < 0 || file.Bytes > maxComposeSideFile {
			return invalid("manifest 的 compose 文件摘要无效：" + file.Path)
		}
		seen[name] = true
		if name == composeMainFile {
			composeSHA = file.SHA256
		}
	}
	if composeSHA == "" {
		return invalid("manifest 未包含 compose.yaml")
	}
	if m.ComposeSHA256 != "" && m.ComposeSHA256 != composeSHA {
		return invalid("manifest 的 compose_sha256 与文件清单不符")
	}
	return nil
}

func composeSideName(declared string) (string, bool) {
	rest, ok := strings.CutPrefix(declared, "compose/")
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return "", false
	}
	for _, allowed := range composeSideFiles {
		if rest == allowed {
			return rest, true
		}
	}
	return "", false
}

func validateImages(m *protocol.DockerBackupManifest) error {
	seen := map[string]bool{}
	for _, image := range m.Images {
		if strings.TrimSpace(image.Ref) == "" {
			return invalid("manifest 的镜像条目缺少引用")
		}
		if !archiveUnder("images/", image.Archive, ".tar") || seen[image.Archive] {
			return invalid("manifest 的镜像归档路径无效：" + image.Archive)
		}
		if !validSHA256(image.SHA256) || image.Bytes < 0 {
			return invalid("manifest 的镜像摘要无效：" + image.Ref)
		}
		for _, ref := range image.Refs {
			if strings.TrimSpace(ref) == "" {
				return invalid("manifest 的镜像引用列表含空值")
			}
		}
		seen[image.Archive] = true
	}
	return nil
}

func validateVolumes(m *protocol.DockerBackupManifest) error {
	seen := map[string]bool{}
	for _, volume := range m.Volumes {
		if _, err := dockerctl.NormalizeStorageName(volume.Name, "存储卷名"); err != nil {
			return invalid("manifest 的卷名无效：" + volume.Name)
		}
		if !strings.EqualFold(strings.TrimSpace(volume.Driver), "local") {
			return invalid("只支持 local driver 的命名卷：" + volume.Name)
		}
		if !archiveUnder("volumes/", volume.Archive, ".tar.gz") || seen[volume.Archive] {
			return invalid("manifest 的卷归档路径无效：" + volume.Archive)
		}
		if !validSHA256(volume.SHA256) || volume.Bytes < 0 {
			return invalid("manifest 的卷摘要无效：" + volume.Name)
		}
		seen[volume.Archive] = true
	}
	return nil
}

func validateBinds(m *protocol.DockerBackupManifest) error {
	seen := map[string]bool{}
	for _, bind := range m.Binds {
		if _, ok := cleanBindRel(bind.Source); !ok {
			return invalid("manifest 的 bind 源路径无效：" + bind.Source)
		}
		if !validBindArchive(bind.Archive) {
			return invalid("manifest 的 bind 归档路径无效：" + bind.Archive)
		}
		if seen[bind.Archive] {
			return invalid("manifest 的 bind 归档路径重复：" + bind.Archive)
		}
		if _, err := strconv.ParseUint(strings.TrimSpace(bind.Mode), 8, 32); err != nil {
			return invalid("manifest 的 bind 模式无效：" + bind.Source)
		}
		if !validSHA256(bind.SHA256) || bind.Bytes < 0 || bind.Files < 0 {
			return invalid("manifest 的 bind 摘要无效：" + bind.Source)
		}
		seen[bind.Archive] = true
	}
	return nil
}

// archiveUnder accepts "<prefix><token><suffix>" where token is one path
// segment without a slash, a dot segment or a control character.
func archiveUnder(prefix, declared, suffix string) bool {
	rest, ok := strings.CutPrefix(declared, prefix)
	if !ok || rest == "" || strings.Contains(rest, "/") {
		return false
	}
	if suffix != "" {
		if !strings.HasSuffix(rest, suffix) || len(rest) <= len(suffix) {
			return false
		}
		rest = strings.TrimSuffix(rest, suffix)
	}
	if rest == "" || rest == "." || rest == ".." {
		return false
	}
	for _, ch := range rest {
		if ch < 0x20 || ch == 0x7f || ch == '\\' {
			return false
		}
	}
	return true
}

// validBindArchive accepts "binds" (a bind of the project root) and any
// relative prefix under binds/. Nested prefixes are part of the documented
// layout (binds/<relative-path>/...) and a generated container project uses
// binds/<n>; every segment is checked so a ".." cannot become a target.
func validBindArchive(archive string) bool {
	if archive == "binds" {
		return true
	}
	rest, ok := strings.CutPrefix(archive, "binds/")
	if !ok || rest == "" {
		return false
	}
	for _, part := range strings.Split(rest, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
		for _, ch := range part {
			if ch < 0x20 || ch == 0x7f || ch == '\\' {
				return false
			}
		}
	}
	return true
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// expectedFiles indexes every promised entry by archive name.
func expectedFiles(m protocol.DockerBackupManifest) map[string]expectedFile {
	out := make(map[string]expectedFile, len(m.Files)+len(m.Images)+len(m.Volumes))
	for _, file := range m.Files {
		out[file.Path] = expectedFile{Kind: "compose", SHA256: file.SHA256, Bytes: file.Bytes}
	}
	for _, image := range m.Images {
		out[image.Archive] = expectedFile{Kind: "image", SHA256: image.SHA256, Bytes: image.Bytes}
	}
	for _, volume := range m.Volumes {
		out[volume.Archive] = expectedFile{Kind: "volume", SHA256: volume.SHA256, Bytes: volume.Bytes}
	}
	return out
}

// cleanBindRel turns a compose bind spelling ("./data", "data/./x") into the
// cleaned relative path it may be restored to. A "." bind is the project root.
func cleanBindRel(source string) (string, bool) {
	clean := path.Clean(filepathSlash(source))
	if clean == "." {
		return ".", true
	}
	if strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || clean == ".." {
		return "", false
	}
	for _, part := range strings.Split(clean, "/") {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	return clean, true
}

func filepathSlash(value string) string {
	return strings.ReplaceAll(strings.TrimSpace(value), `\`, "/")
}

func describeConflict(kind, name, detail string) protocol.DockerBackupConflict {
	return protocol.DockerBackupConflict{Kind: kind, Name: name, Detail: detail}
}

func formatMode(mode uint32) string { return fmt.Sprintf("%04o", mode&0o777) }
