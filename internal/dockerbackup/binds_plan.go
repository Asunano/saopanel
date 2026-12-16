package dockerbackup

// Project-relative bind collection. The compose source is resolved against the
// project directory and then checked again after EvalSymlinks, so neither ".."
// nor a symlink can pull an outside tree into the bundle.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"saopanel/pkg/protocol"
)

func (e *Exporter) exportBinds(ctx context.Context, projectDir string,
	refs []bindRef, warnings, unsupported *[]string) ([]stagedBind, error) {
	out := make([]stagedBind, 0, len(refs))
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		item, ok, err := e.collectBind(projectDir, ref, warnings)
		if err != nil {
			return nil, err
		}
		if !ok {
			*unsupported = append(*unsupported,
				"服务 "+ref.Service+" 的 bind "+ref.Source+" 未导出")
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func (e *Exporter) collectBind(projectDir string, ref bindRef,
	warnings *[]string) (stagedBind, bool, error) {
	path := projectDir
	if ref.Path != "." {
		path = filepath.Join(projectDir, ref.Path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		if os.IsNotExist(err) {
			*warnings = append(*warnings, "bind "+ref.Source+" 不存在，未打包")
			return stagedBind{}, false, nil
		}
		return stagedBind{}, false, coded(err, "读取 bind 失败")
	}
	resolved = filepath.Clean(resolved)
	if !pathWithin(projectDir, resolved) {
		*warnings = append(*warnings, "bind "+ref.Source+" 经符号链接指向项目目录之外，未打包")
		return stagedBind{}, false, nil
	}
	info, err := os.Lstat(resolved)
	if err != nil {
		return stagedBind{}, false, coded(err, "读取 bind 失败")
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		*warnings = append(*warnings, "bind "+ref.Source+" 不是普通文件或目录，未打包")
		return stagedBind{}, false, nil
	}
	nodes, err := scanBind(resolved, ref.Source, warnings)
	if err != nil {
		return stagedBind{}, false, err
	}
	sum, size, err := bindDigest(nodes)
	if err != nil {
		return stagedBind{}, false, coded(err, "计算 bind 摘要失败")
	}
	files := 0
	for _, node := range nodes {
		if !node.IsDir {
			files++
		}
	}
	archive := "binds"
	if ref.Path != "." {
		archive = "binds/" + filepath.ToSlash(ref.Path)
	}
	uid, gid := fileUIDGID(info)
	entry := protocol.DockerBackupBind{
		Source: ref.Source, Archive: archive,
		Mode: fmt.Sprintf("%04o", info.Mode().Perm()), UID: uid, GID: gid,
		SHA256: sum, Bytes: size, Files: files,
	}
	return stagedBind{Entry: entry, Nodes: nodes}, true, nil
}
