package agentcore

// Installing a Web App payload. The panel downloads and prepares the tree;
// the agent owns the one operation the panel cannot do, which is making it
// appear under /www. Nothing here renders nginx or starts a unit.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	webAppMarker     = ".saopanel-webapp"
	webAppMaxFile    = 128 << 20
	webAppMarkerMode = 0o644
)

// StageWebApp copies PayloadDir into TargetRoot. The copy is staged beside the
// target and renamed, so a failure never leaves a half-written application
// serving. An existing root is replaced only when it carries this app's marker;
// anything else is the operator's data and is refused.
func (m *SiteManager) StageWebApp(req SiteWebAppRequest) SiteWebAppResult {
	if !validSiteID(req.ID) {
		return SiteWebAppResult{Code: "args_invalid", Msg: "bad site id"}
	}
	if err := m.checkWebAppPaths(req.PayloadDir, req.TargetRoot); err != nil {
		return SiteWebAppResult{Code: "args_invalid", Msg: err.Error()}
	}
	info, err := os.Lstat(req.PayloadDir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return SiteWebAppResult{Code: "args_invalid", Msg: "payload is not a directory"}
	}
	hadOld, err := webAppRootOwned(req.TargetRoot, req.ID)
	if err != nil {
		return SiteWebAppResult{Code: "root_exists", Msg: err.Error()}
	}
	stamp := time.Now().UnixNano()
	staging := fmt.Sprintf("%s.saopanel-staging-%d", req.TargetRoot, stamp)
	old := fmt.Sprintf("%s.saopanel-old-%d", req.TargetRoot, stamp)
	if err := os.MkdirAll(filepath.Dir(req.TargetRoot), 0o755); err != nil {
		return SiteWebAppResult{Code: "write_failed", Msg: err.Error()}
	}
	if err := copyTree(req.PayloadDir, staging); err != nil {
		_ = os.RemoveAll(staging)
		return SiteWebAppResult{Code: "copy_failed", Msg: err.Error()}
	}
	if err := os.WriteFile(filepath.Join(staging, webAppMarker), []byte(req.ID+"\n"), webAppMarkerMode); err != nil {
		_ = os.RemoveAll(staging)
		return SiteWebAppResult{Code: "write_failed", Msg: err.Error()}
	}
	m.ownWebAppTree(staging)
	if hadOld {
		if err := os.Rename(req.TargetRoot, old); err != nil {
			_ = os.RemoveAll(staging)
			return SiteWebAppResult{Code: "swap_failed", Msg: "move old root: " + err.Error()}
		}
	}
	if err := os.Rename(staging, req.TargetRoot); err != nil {
		if hadOld {
			_ = os.Rename(old, req.TargetRoot)
		}
		_ = os.RemoveAll(staging)
		return SiteWebAppResult{Code: "swap_failed", Msg: "move payload: " + err.Error()}
	}
	if hadOld {
		_ = os.RemoveAll(old)
	}
	return SiteWebAppResult{OK: true, Root: req.TargetRoot,
		Marker: filepath.Join(req.TargetRoot, webAppMarker)}
}

// RemoveWebAppRoot deletes a root this feature installed, and only that: the
// marker has to name the same app.
func (m *SiteManager) RemoveWebAppRoot(req SiteWebAppRequest) SiteWebAppResult {
	if !validSiteID(req.ID) {
		return SiteWebAppResult{Code: "args_invalid", Msg: "bad site id"}
	}
	if err := m.checkWebAppPaths("", req.TargetRoot); err != nil {
		return SiteWebAppResult{Code: "args_invalid", Msg: err.Error()}
	}
	owned, err := webAppRootOwned(req.TargetRoot, req.ID)
	if err != nil {
		return SiteWebAppResult{Code: "args_invalid", Msg: err.Error()}
	}
	if !owned {
		return SiteWebAppResult{Code: "args_invalid", Msg: "root was not installed by this Web App"}
	}
	if err := os.RemoveAll(req.TargetRoot); err != nil {
		return SiteWebAppResult{Code: "remove_failed", Msg: err.Error()}
	}
	return SiteWebAppResult{OK: true}
}

func (m *SiteManager) checkWebAppPaths(payload, target string) error {
	cleanTarget := filepath.Clean(target)
	if !filepath.IsAbs(cleanTarget) || cleanTarget != target {
		return fmt.Errorf("target root %q is not clean and absolute", target)
	}
	base := filepath.Clean(m.opts.WebRoot)
	if cleanTarget == base || !strings.HasPrefix(cleanTarget, base+string(os.PathSeparator)) {
		return fmt.Errorf("target root %q is outside %s", target, base)
	}
	if info, err := os.Lstat(cleanTarget); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return errors.New("target root is a symlink")
	}
	if payload == "" {
		return nil
	}
	cleanPayload := filepath.Clean(payload)
	if !filepath.IsAbs(cleanPayload) || cleanPayload != payload {
		return fmt.Errorf("payload %q is not clean and absolute", payload)
	}
	apps := filepath.Clean(m.opts.AppsRoot)
	if cleanPayload != apps && !strings.HasPrefix(cleanPayload, apps+string(os.PathSeparator)) {
		return fmt.Errorf("payload %q is outside %s", payload, apps)
	}
	return nil
}

func webAppRootOwned(root, id string) (bool, error) {
	info, err := os.Lstat(root)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("target root is not a directory")
	}
	raw, err := os.ReadFile(filepath.Join(root, webAppMarker))
	if err != nil {
		return false, errors.New("target root already exists and was not installed by saopanel")
	}
	if strings.TrimSpace(string(raw)) != id {
		return false, errors.New("target root belongs to another Web App")
	}
	return true, nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		target := filepath.Join(dst, rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("payload contains a symlink: %s", rel)
		case info.IsDir():
			return os.MkdirAll(target, 0o755)
		case info.Mode().IsRegular():
			if info.Size() > webAppMaxFile {
				return fmt.Errorf("payload file %s is larger than %d bytes", rel, webAppMaxFile)
			}
			return copyFile(path, target, info.Size(), info.Mode().Perm())
		default:
			return fmt.Errorf("payload contains a special file: %s", rel)
		}
	})
}

func copyFile(src, dst string, size int64, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, size)); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if mode == 0 {
		mode = 0o644
	}
	return os.Chmod(dst, mode)
}

func (m *SiteManager) ownWebAppTree(root string) {
	u, err := m.lookupUser(m.opts.ServiceUser)
	if err != nil || u == nil {
		m.log.Warn("webapp.chown.no_user", "user", m.opts.ServiceUser, "err", err)
		return
	}
	uid, gid := atoi(u.Uid), atoi(u.Gid)
	if uid < 0 || gid < 0 {
		return
	}
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e := os.Chown(path, uid, gid); e != nil && !errors.Is(e, os.ErrPermission) {
			return e
		}
		return nil
	})
	if err != nil {
		m.log.Warn("webapp.chown", "root", root, "err", err)
	}
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}
