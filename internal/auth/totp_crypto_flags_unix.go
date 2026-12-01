//go:build !windows

package auth

import "syscall"

// noFollowFlag refuses to follow a symlink planted in the secrets directory.
const noFollowFlag = syscall.O_NOFOLLOW
