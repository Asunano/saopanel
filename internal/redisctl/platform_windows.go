//go:build windows

package redisctl

import "os"

// Windows has no POSIX owner/group permission bits on ordinary files; the
// deployment target is Linux and the agent still rejects symlinks and
// non-regular files.
func secretPermissionsSafe(os.FileMode) bool { return true }

func cliModeUsable(mode os.FileMode) bool { return mode.IsRegular() }
