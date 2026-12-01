//go:build !windows

package redisctl

import "os"

func secretPermissionsSafe(mode os.FileMode) bool {
	return mode.Perm()&0o077 == 0
}

func cliModeUsable(mode os.FileMode) bool {
	return mode.IsRegular() && mode.Perm()&0o111 != 0
}
