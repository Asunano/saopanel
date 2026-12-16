//go:build !windows

package sshtargets

import "syscall"

// noFollowFlag refuses to follow a symlink planted in the secrets directory.
const noFollowFlag = syscall.O_NOFOLLOW
