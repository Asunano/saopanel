//go:build windows

package backup

import "errors"

// ErrDiskLow is returned when a backup must not start.
var ErrDiskLow = errors.New("insufficient disk for backup")

// CheckDisk is a no-op on the development host. Production is Linux; the
// guard is exercised by the Linux tests and the acceptance script.
func CheckDisk(string, int64) error { return nil }
