//go:build windows

package auth

// Windows has no O_NOFOLLOW in the Go syscall package. The file is still
// created with O_EXCL and 0600; the production target is Linux, where the
// symlink refusal is active.
const noFollowFlag = 0
