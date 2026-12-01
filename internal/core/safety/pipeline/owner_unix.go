//go:build !windows

package pipeline

import (
	"fmt"
	"os"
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
