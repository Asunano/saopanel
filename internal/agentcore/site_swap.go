package agentcore

// File-level half of a backup restore or clone. The backup job extracts the
// archive into a staging tree; this operation is the atomic rename that makes
// that tree the site root, and the inverse that puts the old tree back when the
// configuration step fails.
//
// The panel cannot do either rename: the panel account has no write access to
// /www. The agent is root, so the paths are checked against its own WebRoot
// before anything is touched.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SwapFiles moves StagedRoot into TargetRoot. The previous root is renamed to
// OldRoot, never deleted. StagingDir is removed only after the move succeeds.
func (m *SiteManager) SwapFiles(req SiteSwapRequest) SiteSwapResult {
	if err := m.checkSwapPaths(req.TargetRoot, req.StagedRoot, req.OldRoot, req.StagingDir); err != nil {
		return SiteSwapResult{Code: "args_invalid", Msg: err.Error()}
	}
	if !req.HadOld {
		if _, err := os.Lstat(req.TargetRoot); err == nil {
			return SiteSwapResult{Code: "root_exists", Msg: "target root already exists"}
		} else if !os.IsNotExist(err) {
			return SiteSwapResult{Code: "read_failed", Msg: err.Error()}
		}
	}
	if err := os.MkdirAll(filepath.Dir(req.TargetRoot), 0o755); err != nil {
		return SiteSwapResult{Code: "swap_failed", Msg: "create root parent: " + err.Error()}
	}
	info, err := os.Lstat(req.StagedRoot)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return SiteSwapResult{Code: "args_invalid", Msg: "staged root is not a directory"}
	}
	if req.HadOld {
		if _, err := os.Lstat(req.OldRoot); err == nil {
			return SiteSwapResult{Code: "root_exists", Msg: "old root already exists"}
		} else if !os.IsNotExist(err) {
			return SiteSwapResult{Code: "read_failed", Msg: err.Error()}
		}
		if err := os.Rename(req.TargetRoot, req.OldRoot); err != nil {
			return SiteSwapResult{Code: "swap_failed", Msg: "move old root: " + err.Error()}
		}
	}
	if err := os.Rename(req.StagedRoot, req.TargetRoot); err != nil {
		if req.HadOld {
			_ = os.Rename(req.OldRoot, req.TargetRoot)
		}
		return SiteSwapResult{Code: "swap_failed", Msg: "move staged root: " + err.Error()}
	}
	if req.StagingDir != "" {
		_ = os.RemoveAll(req.StagingDir)
	}
	return SiteSwapResult{OK: true, OldRoot: req.OldRoot}
}

// RollbackSwap is the error path: put OldRoot back and move the rejected tree
// aside. A clone has no old root, so its new tree is moved aside as well.
func (m *SiteManager) RollbackSwap(req SiteRollbackSwapRequest) SiteRollbackSwapResult {
	if err := m.checkSwapPaths(req.TargetRoot, req.FailedRoot, req.OldRoot); err != nil {
		return SiteRollbackSwapResult{Code: "args_invalid", Msg: err.Error()}
	}
	if _, err := os.Lstat(req.FailedRoot); err == nil {
		return SiteRollbackSwapResult{Code: "root_exists", Msg: "failed root already exists"}
	} else if !os.IsNotExist(err) {
		return SiteRollbackSwapResult{Code: "read_failed", Msg: err.Error()}
	}
	if _, err := os.Lstat(req.TargetRoot); err == nil {
		if err := os.Rename(req.TargetRoot, req.FailedRoot); err != nil {
			return SiteRollbackSwapResult{Code: "rollback_failed", Msg: err.Error()}
		}
	}
	if !req.HadOld {
		return SiteRollbackSwapResult{OK: true}
	}
	if err := os.Rename(req.OldRoot, req.TargetRoot); err != nil {
		return SiteRollbackSwapResult{Code: "rollback_failed", Msg: "restore old root: " + err.Error()}
	}
	return SiteRollbackSwapResult{OK: true}
}

// RemoveRoot discards a tree this feature created. The name check is the
// guard: an arbitrary path under /www is not this operation's to delete.
func (m *SiteManager) RemoveRoot(req SiteRemoveRootRequest) SiteRemoveRootResult {
	if err := m.checkSwapPaths(req.Path); err != nil {
		return SiteRemoveRootResult{Code: "args_invalid", Msg: err.Error()}
	}
	base := filepath.Base(req.Path)
	if !strings.Contains(base, ".saopanel-old-") &&
		!strings.Contains(base, ".saopanel-failed-") &&
		!strings.Contains(base, ".saopanel-staging-") {
		return SiteRemoveRootResult{Code: "args_invalid", Msg: "path is not a saopanel temporary tree"}
	}
	if err := os.RemoveAll(req.Path); err != nil {
		return SiteRemoveRootResult{Code: "remove_failed", Msg: err.Error()}
	}
	return SiteRemoveRootResult{OK: true}
}

func (m *SiteManager) checkSwapPaths(paths ...string) error {
	for _, p := range paths {
		if p == "" {
			continue
		}
		clean := filepath.Clean(p)
		if !filepath.IsAbs(clean) || clean != p {
			return fmt.Errorf("path %q is not clean and absolute", p)
		}
		if clean == filepath.Clean(m.opts.WebRoot) ||
			!strings.HasPrefix(clean, filepath.Clean(m.opts.WebRoot)+string(os.PathSeparator)) {
			return fmt.Errorf("path %q is outside %s", p, m.opts.WebRoot)
		}
		if strings.Contains(clean, "..") {
			return fmt.Errorf("path %q contains ..", p)
		}
	}
	if len(paths) > 0 && paths[0] != "" {
		if info, err := os.Lstat(paths[0]); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return errors.New("target root is a symlink")
		}
	}
	return nil
}
