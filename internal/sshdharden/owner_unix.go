//go:build !windows

package sshdharden

import (
	"os"
	"syscall"
)

func ownedBy(info os.FileInfo, u User) (bool, string) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return true, ""
	}
	if uid := int(st.Uid); uid != 0 && uid != u.UID {
		return false, "所有者不是该用户或 root"
	}
	return true, ""
}

func secureMode(info os.FileInfo) bool { return info.Mode().Perm()&0o022 == 0 }
