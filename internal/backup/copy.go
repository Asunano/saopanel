package backup

import (
	"fmt"
	"io"
	"os"
)

// CopyFileAtomic copies one regular file to a new path. The destination is
// published only after the bytes are synced, so a crash cannot leave a
// half-written dump that looks ready to the restore job.
func CopyFileAtomic(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("backup: source %s is not a regular file", src)
	}
	if mode == 0 {
		mode = 0o600
	}
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		_ = out.Close()
		if !published {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	published = true
	return nil
}
