//go:build windows

package pipeline

import "os"

func modeMask() os.FileMode { return os.ModePerm }

// verifyOwner cannot compare an owner on Windows: os.Chown already refused the
// operation, so reaching here means there is nothing to verify.
func verifyOwner(string, int, int) error { return nil }

func restoreOwner(string, int, int) error { return nil }

// ParentOwner has no meaning on Windows: there is no uid/gid to inherit and
// Chown is a no-op, so every caller gets the "nothing to apply" answer.
func ParentOwner(string) (int, int, bool) { return -1, -1, false }
