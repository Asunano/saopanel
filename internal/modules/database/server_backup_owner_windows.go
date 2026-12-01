//go:build windows

package database

import "os"

func serverBackupFileOwner(os.FileInfo) (int, int, bool) { return 0, 0, false }
