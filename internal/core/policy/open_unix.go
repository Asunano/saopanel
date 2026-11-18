//go:build unix

package policy

import (
	"errors"
	"syscall"
)

// oNoFollow prevents the final component from being followed. It guards the
// window between Decide and open: a file swapped for a symlink in that window
// yields ELOOP instead of an escape.
const oNoFollow = syscall.O_NOFOLLOW

func isELOOP(err error) bool { return errors.Is(err, syscall.ELOOP) }
