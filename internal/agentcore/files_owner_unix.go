//go:build !windows

package agentcore

import (
	"io/fs"
	"syscall"
)

// fileOwner reads the numeric owner from the inode. A FileInfo that is not a
// syscall.Stat_t (a test double) keeps 0/0, which is also what root reports.
func fileOwner(info fs.FileInfo) (uint32, uint32) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return 0, 0
	}
	return st.Uid, st.Gid
}
