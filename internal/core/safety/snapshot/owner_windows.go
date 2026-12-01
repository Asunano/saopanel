//go:build windows

package snapshot

import "os"

// Windows has no numeric uid/gid in FileInfo; ownership is captured as an
// opaque SID that os.Chown cannot restore, so the snapshot records no owner.
func ownerOf(os.FileInfo) (int, int, bool) { return 0, 0, false }
