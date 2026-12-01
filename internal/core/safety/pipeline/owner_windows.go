//go:build windows

package pipeline

import "os"

func modeMask() os.FileMode { return os.ModePerm }

// verifyOwner cannot compare an owner on Windows: os.Chown already refused the
// operation, so reaching here means there is nothing to verify.
func verifyOwner(string, int, int) error { return nil }

func restoreOwner(string, int, int) error { return nil }
