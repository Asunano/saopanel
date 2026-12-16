package dockerbackup

// Tar entry policy and the bounded writer shared by the bundle reader and the
// nested volume extractor. The policy is deliberately narrow: a backup bundle
// only ever contains regular files and directories, so everything else is
// refused instead of tolerated with a warning.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// checkEntryType refuses links, devices, FIFOs and special mode bits.
func checkEntryType(header *tar.Header) error {
	switch header.Typeflag {
	case tar.TypeReg, tar.TypeRegA, tar.TypeDir:
	case tar.TypeSymlink, tar.TypeLink:
		return invalid("备份归档含符号链接或硬链接，已拒绝：" + header.Name)
	case tar.TypeChar, tar.TypeBlock:
		return invalid("备份归档含设备节点，已拒绝：" + header.Name)
	case tar.TypeFifo:
		return invalid("备份归档含命名管道，已拒绝：" + header.Name)
	default:
		return invalid("备份归档含不支持的条目类型，已拒绝：" + header.Name)
	}
	if header.Mode&0o7000 != 0 {
		return invalid("备份归档含 setuid/setgid/sticky 条目，已拒绝：" + header.Name)
	}
	return nil
}

// writeEntryFile creates target and copies exactly one tar entry into it. sink
// receives the same bytes (the bind digest), or nil when unused. The file is
// created 0600 and only then chmod'ed to the archived permission, so a wide
// mode never exists while the content is incomplete.
func writeEntryFile(tr *tar.Reader, target string, header *tar.Header,
	sink io.Writer) (string, error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return "", coded(err, "创建暂存目录失败")
	}
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", coded(err, "写入暂存文件失败")
	}
	hasher := sha256.New()
	writers := []io.Writer{file, hasher}
	if sink != nil {
		writers = append(writers, sink)
	}
	written, copyErr := io.Copy(io.MultiWriter(writers...), tr)
	closeErr := file.Close()
	if copyErr != nil || written != header.Size {
		_ = os.Remove(target)
		if copyErr != nil {
			return "", coded(copyErr, "读取备份归档条目失败")
		}
		return "", invalid("备份归档条目长度与头部不符：" + header.Name)
	}
	if closeErr != nil {
		_ = os.Remove(target)
		return "", coded(closeErr, "写入暂存文件失败")
	}
	if err := os.Chmod(target, os.FileMode(header.Mode&0o777)); err != nil {
		return "", coded(err, "设置暂存文件权限失败")
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// entryOwner is the ownership one extracted entry is given. apply false leaves
// the file owned by this process (the staging artifacts a validate-only import
// writes); otherwise a nil uid/gid keeps the archived value.
type entryOwner struct {
	apply    bool
	uid, gid *int
}

// archiveEntryOwner reproduces the ownership recorded in the tar headers.
func archiveEntryOwner() entryOwner { return entryOwner{apply: true} }

// owner answers the uid/gid of one entry and whether to set it at all.
func (o entryOwner) owner(header *tar.Header) (int, int, bool) {
	if !o.apply {
		return 0, 0, false
	}
	uid, gid := header.Uid, header.Gid
	if o.uid != nil {
		uid = *o.uid
	}
	if o.gid != nil {
		gid = *o.gid
	}
	return uid, gid, true
}

// ExtractStats counts what one volume extraction wrote and owned.
type ExtractStats struct {
	Entries int
	Owned   int
	Skipped int
}

// ExtractVolumeTar unpacks one nested volume tar.gz into the Docker-reported
// mountpoint, reproducing the archived ownership.
func ExtractVolumeTar(ctx context.Context, archivePath, dest string, limits Limits) error {
	_, err := ExtractVolumeTarOwned(ctx, archivePath, dest, limits, archiveEntryOwner())
	return err
}

// ExtractVolumeTarOwned unpacks one nested volume tar.gz into the Docker-reported
// mountpoint. The archive is untrusted too: the same entry policy, the same
// lexical name check and the same free-space guard apply. owner decides the
// ownership of every entry, and stats reports what could not be applied.
func ExtractVolumeTarOwned(ctx context.Context, archivePath, dest string, limits Limits,
	owner entryOwner) (ExtractStats, error) {
	limits = normalizeLimits(limits)
	file, err := os.Open(archivePath)
	if err != nil {
		return ExtractStats{}, coded(err, "读取卷归档失败")
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return ExtractStats{}, invalid("卷归档不是有效的 gzip")
	}
	defer gz.Close()
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return ExtractStats{}, coded(err, "创建卷目录失败")
	}
	guard := newExtractGuard(dest, limits, owner)
	tr := tar.NewReader(gz)
	for {
		if err := ctx.Err(); err != nil {
			return guard.stats, err
		}
		header, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			return guard.stats, guard.finishDirs()
		}
		if nextErr != nil {
			return guard.stats, invalid("卷归档已损坏")
		}
		if err := guard.entry(tr, header); err != nil {
			return guard.stats, err
		}
	}
}

type extractGuard struct {
	dest   string
	limits Limits
	owner  entryOwner
	stats  ExtractStats
	free   int64
	next   int64
	wrote  int64
	dirs   []extractDir
}

// extractDir is one directory whose archived mode is applied once the whole
// tree exists.
type extractDir struct {
	target string
	mode   os.FileMode
}

// newExtractGuard probes the free space before the first entry, so the very
// first file is guarded like every later one.
func newExtractGuard(dest string, limits Limits, owner entryOwner) *extractGuard {
	free, _ := limits.FreeSpace(dest)
	return &extractGuard{dest: dest, limits: limits, owner: owner,
		free: free, next: freeCheckEvery}
}

// finishDirs gives every extracted directory its archived mode, children first:
// a read-only directory would refuse the entries written below it.
func (g *extractGuard) finishDirs() error {
	for i := len(g.dirs) - 1; i >= 0; i-- {
		if err := os.Chmod(g.dirs[i].target, g.dirs[i].mode); err != nil {
			return coded(err, "设置卷目录权限失败")
		}
	}
	return nil
}

func (g *extractGuard) entry(tr *tar.Reader, header *tar.Header) error {
	isDir := header.Typeflag == tar.TypeDir
	name, err := cleanBundleName(header.Name, isDir)
	if err != nil {
		return err
	}
	if err := checkEntryType(header); err != nil {
		return err
	}
	g.stats.Entries++
	if g.stats.Entries > g.limits.MaxEntries {
		return invalid("卷归档条目超过上限")
	}
	target, err := bundleTarget(g.dest, name)
	if err != nil {
		return err
	}
	if isDir {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return coded(err, "创建卷目录失败")
		}
		g.dirs = append(g.dirs, extractDir{target: target,
			mode: os.FileMode(header.Mode & 0o777)})
		return g.applyOwner(target, header)
	}
	if g.wrote+header.Size+g.limits.ReserveBytes > g.free && g.free > 0 {
		return invalid("目标磁盘剩余空间不足，恢复已停止")
	}
	if _, err := writeEntryFile(tr, target, header, nil); err != nil {
		return err
	}
	if err := g.applyOwner(target, header); err != nil {
		return err
	}
	g.wrote += header.Size
	if g.wrote >= g.next {
		g.free, _ = g.limits.FreeSpace(g.dest)
		g.next = g.wrote + freeCheckEvery
	}
	return nil
}

// applyOwner sets one entry's owner and counts the entries this process may not
// chown. A denied chown is not a failed extraction: it is reported to the caller.
func (g *extractGuard) applyOwner(target string, header *tar.Header) error {
	uid, gid, ok := g.owner.owner(header)
	if !ok {
		return nil
	}
	changed, err := chownTo(target, uid, gid)
	switch {
	case errors.Is(err, errOwnershipDenied):
		g.stats.Skipped++
	case err != nil:
		return coded(err, "设置卷条目属主失败")
	case changed:
		g.stats.Owned++
	}
	return nil
}

func trimSlash(name string) string { return strings.TrimSuffix(name, "/") }
