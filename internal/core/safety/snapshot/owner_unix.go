//go:build !windows

package snapshot

import (
	"os"
	"syscall"
)

// ownerOf reports the numeric owner from the Unix stat buffer. Capturing it is
// what lets a failed chown be rolled back instead of silently keeping the new
// owner.
func ownerOf(info os.FileInfo) (int, int, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}
