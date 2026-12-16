//go:build !windows

package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// modeMask is the set of bits chmod may change. Comparing only these keeps a
// verify from failing because the OS added a bit of its own (for example a
// file that became executable through an ACL is still the same permission
// mask).
func modeMask() os.FileMode {
	return os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky
}

func verifyOwner(path string, uid, gid int) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if uid >= 0 && int(st.Uid) != uid {
		return fmt.Errorf("%s uid %d, want %d", path, st.Uid, uid)
	}
	if gid >= 0 && int(st.Gid) != gid {
		return fmt.Errorf("%s gid %d, want %d", path, st.Gid, gid)
	}
	return nil
}

func restoreOwner(path string, uid, gid int) error { return os.Chown(path, uid, gid) }

// ParentOwner reports the owner a new entry created at path should inherit:
// the uid/gid of the directory that holds it. It never stats the leaf, only
// the parent, because the leaf is the file about to be created.
//
// ok is false when the agent may not change an owner (not root) or the parent
// cannot be stat'ed. Callers then pass -1/-1 to the pipeline, which leaves the
// owner the operating system already gave the new entry.
func ParentOwner(path string) (uid, gid int, ok bool) {
	if os.Geteuid() != 0 {
		return -1, -1, false
	}
	info, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return -1, -1, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return -1, -1, false
	}
	return int(st.Uid), int(st.Gid), true
}
