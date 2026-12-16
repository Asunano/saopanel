package dockerbackup

// Images are deduplicated by immutable ID (digest as fallback). One tar is
// saved per image even when several services name the same bytes; the manifest
// keeps every ref so a restore can re-tag the bundle's tar.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"saopanel/internal/dockerctl"
	"saopanel/pkg/protocol"
)

func (e *Exporter) exportImages(ctx context.Context, staging string,
	refs []string) ([]stagedImage, error) {
	dir := filepath.Join(staging, "images")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, coded(err, "创建镜像暂存目录失败")
	}
	byID := map[string]int{}
	out := make([]stagedImage, 0, len(refs))
	usedNames := map[string]bool{}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := e.Docker.InspectImage(ctx, ref)
		if err != nil {
			return nil, err
		}
		key := info.ID
		if key == "" {
			key = imageDigest(info.RepoDigests)
		}
		if key == "" {
			key = ref
		}
		if idx, ok := byID[key]; ok {
			if !containsString(out[idx].Entry.Refs, ref) {
				out[idx].Entry.Refs = append(out[idx].Entry.Refs, ref)
			}
			continue
		}
		name := imageArchiveName(ref, info.ID, usedNames)
		usedNames[name] = true
		dest := filepath.Join(dir, name)
		size, err := e.Docker.ExportImage(ctx, ref, dest)
		if err != nil {
			return nil, err
		}
		sum, realSize, err := hashFile(dest)
		if err != nil {
			return nil, coded(err, "读取导出的镜像失败")
		}
		if size != realSize {
			size = realSize
		}
		entry := protocol.DockerBackupImage{
			Ref: ref, Refs: []string{ref}, ID: info.ID,
			Digest: imageDigest(info.RepoDigests), Platform: imagePlatform(info),
			Archive: "images/" + name, SHA256: sum, Bytes: size,
		}
		byID[key] = len(out)
		out = append(out, stagedImage{Entry: entry, Path: dest})
	}
	return out, nil
}

func containsString(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func imageDigest(digests []string) string {
	for _, value := range digests {
		if idx := strings.LastIndex(value, "@"); idx >= 0 && idx+1 < len(value) {
			return value[idx+1:]
		}
	}
	return ""
}

func imagePlatform(info dockerctlImageInfo) string {
	osName := strings.TrimSpace(info.OS)
	arch := strings.TrimSpace(info.Architecture)
	if osName == "" || arch == "" {
		return ""
	}
	out := osName + "/" + arch
	if variant := strings.TrimSpace(info.Variant); variant != "" {
		out += "/" + variant
	}
	return out
}

// dockerctlImageInfo is the small shape this file needs; dockerctl.ImageInfo
// satisfies it without the package's tests having to import dockerctl.
type dockerctlImageInfo = dockerctl.ImageInfo

func imageArchiveName(ref, id string, used map[string]bool) string {
	base := sanitizeArchiveToken(ref)
	if base == "" {
		base = "image"
	}
	if len(base) > 80 {
		base = base[:80]
	}
	suffix := shortImageID(id)
	name := base
	if suffix != "" {
		name += "-" + suffix
	}
	name += ".tar"
	if !used[name] {
		return name
	}
	for i := 2; i < 1000; i++ {
		candidate := fmt.Sprintf("%s-%d.tar", strings.TrimSuffix(name, ".tar"), i)
		if !used[candidate] {
			return candidate
		}
	}
	return fmt.Sprintf("image-%d.tar", len(used)+1)
}

func sanitizeArchiveToken(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case strings.ContainsRune("._-", r):
			b.WriteRune(r)
		case r == '/' || r == ':' || r == '@':
			b.WriteByte('_')
		case unicode.IsSpace(r):
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "._-")
}

func shortImageID(id string) string {
	id = strings.TrimPrefix(strings.TrimSpace(id), "sha256:")
	if len(id) > 12 {
		id = id[:12]
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'f' || r >= '0' && r <= '9' || r >= 'A' && r <= 'F') {
			return ""
		}
	}
	return id
}
