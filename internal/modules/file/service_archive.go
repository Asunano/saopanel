package file

// Compression and extraction. The archive is built in (or unpacked to) a
// panel-owned scratch area, and only the finished artefact crosses the user
// boundary through pipeline OpWrite / OpRestore.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/archive"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/safety/pipeline"
	"saopanel/internal/paths"
)

const maxCompressSources = 1000

func (m *Module) workDir() string {
	base := strings.TrimSpace(m.deps.DataDir)
	if base == "" {
		base = paths.Root()
	}
	return filepath.Join(base, "state", "work")
}

func (m *Module) resolveCreate(path string) (string, error) {
	d := m.deps.Policy.DecideCreate(path, policy.ModeWrite)
	if d.Allowed {
		return d.Path, nil
	}
	return "", &policy.DeniedError{Path: d.Path, Reason: d.Reason, Zone: d.Zone}
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func (m *Module) compress(ctx context.Context, a compressArgs) (any, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	if len(a.Paths) == 0 || len(a.Paths) > maxCompressSources {
		return nil, &toolError{code: "args_invalid", msg: fmt.Sprintf("paths must contain 1-%d items", maxCompressSources)}
	}
	dest, err := m.resolveCreate(a.Dest)
	if err != nil {
		return nil, err
	}
	format, err := archiveFormat(a.Format, dest)
	if err != nil {
		return nil, err
	}
	sources, err := m.compressSources(a.Paths, dest)
	if err != nil {
		return nil, err
	}
	tmp, cleanup, err := archive.TempFile(m.workDir())
	if err != nil {
		return nil, err
	}
	defer cleanup()
	defer tmp.Close()
	stats, err := archive.Compress(ctx, tmp, format, sources)
	if err != nil {
		return nil, err
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		return nil, err
	}
	res, err := m.deps.Pipeline.Run(ctx, pipeline.Request{
		Tool: "file.compress", Actor: actorFrom(ctx), ApprovalID: approval.IDFrom(ctx),
		Ops: []pipeline.Op{{Kind: pipeline.OpWrite, Path: dest, Reader: tmp, Mode: 0o644}},
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": dest, "format": string(format), "stats": stats,
		"bytes": res.Bytes, "sha256": res.SHA256, "snapshot_id": res.SnapshotID}, nil
}

func archiveFormat(raw, dest string) (archive.Format, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return archive.Detect(dest)
	case "tar.gz", "tgz", "tar":
		return archive.FormatTarGz, nil
	case "zip":
		return archive.FormatZip, nil
	default:
		return "", &toolError{code: "args_invalid", msg: "format must be tar.gz or zip"}
	}
}

func (m *Module) compressSources(paths []string, dest string) ([]archive.Source, error) {
	seen := make(map[string]bool, len(paths))
	sources := make([]archive.Source, 0, len(paths))
	for _, raw := range paths {
		real, err := m.resolve(raw, policy.ModeRead)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(real)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, &toolError{code: "args_invalid", msg: "symlinks cannot be archived: " + real}
		}
		if inside(real, dest) {
			return nil, &toolError{code: "args_invalid", msg: "archive destination must not live inside a source: " + dest}
		}
		// The archive is built in state/work. If that directory is inside a
		// selected tree the walk would consume its own output, so refuse the
		// selection instead of producing a growing, corrupt archive.
		if inside(real, m.workDir()) {
			return nil, &toolError{code: "args_invalid", msg: "cannot archive the panel work directory: " + real}
		}
		name := filepath.Base(real)
		if name == "." || name == string(filepath.Separator) || seen[name] {
			return nil, &toolError{code: "args_invalid", msg: "sources must have distinct names: " + name}
		}
		seen[name] = true
		sources = append(sources, archive.Source{Path: real, Name: name})
	}
	return sources, nil
}

func (m *Module) extract(ctx context.Context, a extractArgs) (any, error) {
	if err := m.ready(); err != nil {
		return nil, err
	}
	src, err := m.resolve(a.Path, policy.ModeRead)
	if err != nil {
		return nil, err
	}
	format, err := archive.Detect(src)
	if err != nil {
		return nil, &toolError{code: "args_invalid", msg: err.Error()}
	}
	dest, err := m.resolveCreate(a.Dest)
	if err != nil {
		return nil, err
	}
	if info, err := os.Lstat(dest); err == nil && !info.IsDir() {
		return nil, &toolError{code: "args_invalid", msg: "extract destination is not a directory"}
	}
	f, err := m.deps.Policy.Open(src, policy.ModeRead)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, &toolError{code: "args_invalid", msg: "archive is not a regular file"}
	}
	staging, cleanup, err := archive.TempDir(m.workDir())
	if err != nil {
		return nil, err
	}
	defer cleanup()
	stats, err := archive.Extract(ctx, f, info.Size(), format, staging)
	if err != nil {
		return nil, &toolError{code: "extract_invalid", msg: err.Error()}
	}
	ops, err := m.extractOps(staging, dest)
	if err != nil {
		return nil, err
	}
	if len(ops) == 0 {
		return map[string]any{"dest": dest, "stats": stats}, nil
	}
	res, err := m.deps.Pipeline.Run(ctx, pipeline.Request{
		Tool: "file.extract", Actor: actorFrom(ctx), ApprovalID: approval.IDFrom(ctx), Ops: ops,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"dest": dest, "format": string(format), "stats": stats,
		"snapshot_id": res.SnapshotID}, nil
}

func (m *Module) extractOps(staging, dest string) ([]pipeline.Op, error) {
	var ops []pipeline.Op
	if _, err := os.Lstat(dest); os.IsNotExist(err) {
		ops = append(ops, pipeline.Op{Kind: pipeline.OpMkdir, Path: dest, Mode: 0o755})
	}
	top, err := archive.TopLevel(staging)
	if err != nil {
		return nil, err
	}
	for _, src := range top {
		target := filepath.Join(dest, filepath.Base(src))
		if _, err := os.Lstat(target); err == nil {
			return nil, &toolError{code: "extract_target_exists", msg: "target already exists: " + target}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		ops = append(ops, pipeline.Op{Kind: pipeline.OpRestore, Path: src, Dest: target})
	}
	return ops, nil
}
