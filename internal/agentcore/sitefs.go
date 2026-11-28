package agentcore

// The filesystem edge of the site surface: one directory, one file, and the
// include pointer that ties them to nginx.
//
// Every write here is atomic (temp file + rename) and every path is derived from
// the configured roots, never from a caller's string.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ensureLogDir creates the per-site log directory, owned by the account that
// owns its parent.
//
// This is not cosmetic. nginx opens access_log/error_log while reloading, as the
// account the unit runs as (saopanel — the panel's nginx never runs as root),
// and a directory created root:root 0755 makes every reload fail asynchronously
// with
//
//	open() "<site log dir>/blog.access.log" failed (13: Permission denied)
//
// while the master keeps serving the old configuration. The apply that caused it
// reports success, because `nginx -s reload` only delivers a signal: the failure
// happens afterwards, in the master. The clean-machine drill found it as a site
// that existed in `nginx -T` and answered 404 on :80.
//
// The parent of the site log directory is chowned to the service user by
// install.sh, so its owner is by definition the account nginx runs as.
//
// The same argument applies to the log files already in it: an older build ran
// the config test as root, which created them root:root, and a 0644 file root
// owns cannot be reopened by the account that serves. Re-owning them here makes
// the next save repair a machine that already hit the bug.
func ensureLogDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	fi, err := os.Stat(filepath.Dir(dir))
	if err != nil {
		return nil
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	uid, gid := int(st.Uid), int(st.Gid)
	if err := os.Chown(dir, uid, gid); err != nil && !errors.Is(err, syscall.EPERM) {
		return fmt.Errorf("own log dir: %w", err)
	}
	return ownLogFiles(dir, uid, gid)
}

// ownLogFiles hands the files nginx writes back to the account that writes them.
func ownLogFiles(dir string, uid, gid int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if err := os.Chown(p, uid, gid); err != nil && !errors.Is(err, syscall.EPERM) {
			return fmt.Errorf("own log file %s: %w", e.Name(), err)
		}
	}
	return nil
}

// ensureRoot creates the web root, and - only when it created the directory -
// drops a placeholder index.html.
//
// The distinction is the whole point: an existing directory belongs to the
// operator and may hold a site that is merely not indexed yet. A directory the
// panel just created holds nothing, and a fresh site that answers 403 because
// the root is empty looks broken to the person who just clicked "create".
// owner is a uid/gid pair; a negative uid means "leave the ownership alone".
type owner struct {
	uid int
	gid int
}

// webOwner resolves the account site files belong to.
//
// WebUser first, then ServiceUser. The isolated account is created by the
// deployment's installer, so a checkout, a container or a test without it can
// still create a site; the fallback is what keeps "the account is missing" from
// becoming "the site cannot be created".
func (m *SiteManager) webOwner() owner {
	for _, name := range []string{m.opts.WebUser, m.opts.ServiceUser} {
		if name == "" || m.lookupUser == nil {
			continue
		}
		u, err := m.lookupUser(name)
		if err != nil {
			continue
		}
		uid, err := strconv.Atoi(u.Uid)
		if err != nil {
			continue
		}
		gid, err := strconv.Atoi(u.Gid)
		if err != nil {
			continue
		}
		return owner{uid: uid, gid: gid}
	}
	return owner{uid: -1, gid: -1}
}

func ensureRoot(root, id string, o owner) error {
	created := false
	if fi, err := os.Stat(root); os.IsNotExist(err) {
		created = true
		_ = fi
	} else if err != nil {
		return fmt.Errorf("inspect web root: %w", err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		// EROFS is not a permissions problem the operator can fix with chmod:
		// the unit lists the web root in ReadWritePaths, a path that does not
		// exist when the unit starts stays read-only, and install.sh is what
		// creates it. Say so instead of leaving a bare "read-only file system".
		if errors.Is(err, syscall.EROFS) {
			return fmt.Errorf("create web root: %w: %s does not exist and cannot be created from here; "+
				"create it before saopanel-agent starts (install.sh does)", err, root)
		}
		return fmt.Errorf("create web root: %w", err)
	}
	if !created {
		return nil
	}
	index := filepath.Join(root, "index.html")
	body := "<!doctype html>\n<html><head><meta charset=\"utf-8\">" +
		"<title>" + id + "</title></head>\n<body><h1>" + id + "</h1>" +
		"<p>This site is served by saopanel. Replace this file with your own index.html.</p>" +
		"</body></html>\n"
	if err := writeAtomic(index, []byte(body), 0o644); err != nil {
		return fmt.Errorf("write index.html: %w", err)
	}
	// A root we created belongs to the account that serves it. Left as
	// root:root, every upload fails with EACCES while the page still renders,
	// and the operator has no file to point at.
	if o.uid < 0 {
		return nil
	}
	if err := os.Chown(root, o.uid, o.gid); err != nil && !errors.Is(err, syscall.EPERM) {
		return fmt.Errorf("own web root: %w", err)
	}
	// 2770: the web account owns it, the panel's account is in its group and
	// writes through it (path-model §4), and everyone else is out. setgid keeps
	// the group on the subdirectories PHP creates below it.
	if err := os.Chmod(root, 0o770|os.ModeSetgid); err != nil {
		return fmt.Errorf("mode web root: %w", err)
	}
	if err := os.Chown(index, o.uid, o.gid); err != nil && !errors.Is(err, syscall.EPERM) {
		return fmt.Errorf("own index.html: %w", err)
	}
	return nil
}

// writeAtomic writes to a temp file in the same directory and renames it, so a
// reader never sees half a config.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".saopanel-tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// ensureTrashDir creates the directory a deleted site's configuration waits
// in.
//
// The trash lives next to the site files rather than under the web root: the
// web root is the operator's data and the panel does not write there at all,
// and the agent's unit grants the state directory for writing but grants the
// web root only for the site roots it created.
func ensureTrashDir(dir string) error {
	return os.MkdirAll(dir, 0o700)
}

// trashPath is where a site's configuration goes when it is archived.
//
// The name carries the site id and the time, so two archives of the same site
// do not collide and the order they happened in is readable from the name.
func trashPath(dir, id string, at time.Time) string {
	return filepath.Join(dir, fmt.Sprintf("%s.%d.conf", id, at.UnixNano()))
}

// moveFile moves a file from one place to another.
//
// A rename is the cheap path and the one that cannot leave a half-copied
// file behind. It fails across filesystems, though, and the trash may well be
// on another mount from the site directory. So the fallback copies and then
// removes, and it is written so that a copy that fails leaves the original
// where it was: losing the file is the one failure this cannot recover from.
func moveFile(from, to string) error {
	if err := os.Rename(from, to); err == nil {
		return nil
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := writeAtomic(to, data, 0o600); err != nil {
		return err
	}
	if err := os.Remove(from); err != nil {
		// The copy is in place and the original is still there. Leaving both
		// is better than removing the copy and having neither.
		_ = os.Remove(to)
		return fmt.Errorf("remove the original after copying: %w", err)
	}
	return nil
}
