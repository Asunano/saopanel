//go:build windows

package agentcore

import "io/fs"

// fileOwner has no uid/gid on Windows; the Explorer columns stay at 0.
func fileOwner(fs.FileInfo) (uint32, uint32) { return 0, 0 }
