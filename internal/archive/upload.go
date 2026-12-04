package archive

// Upload staging. The panel receives an archive (an image export, a build
// context) and has to put it somewhere before the agent can read it. That file
// is panel-owned scratch under the state tree, exactly like the staging
// directories this package already owns: it is never a user path, so it does not
// belong to the file pipeline's snapshot/approval machinery.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// ErrUploadTooLarge is returned when the body exceeds the caller's limit.
var ErrUploadTooLarge = errors.New("archive: upload exceeds the size limit")

// Stage copies r into a fresh file in dir and returns its path and size. limit
// caps the body; a zero limit means no cap.
func Stage(dir string, r io.Reader, suffix string, limit int64) (string, int64, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	var name [8]byte
	if _, err := rand.Read(name[:]); err != nil {
		return "", 0, err
	}
	path := filepath.Join(dir, hex.EncodeToString(name[:])+suffix)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	reader := r
	if limit > 0 {
		reader = io.LimitReader(r, limit+1)
	}
	n, copyErr := io.Copy(file, reader)
	closeErr := file.Close()
	if copyErr != nil {
		Discard(path)
		return "", 0, copyErr
	}
	if closeErr != nil {
		Discard(path)
		return "", 0, closeErr
	}
	if limit > 0 && n > limit {
		Discard(path)
		return "", 0, ErrUploadTooLarge
	}
	return path, n, nil
}

// Discard removes one staged upload. It is best effort: the agent also deletes
// the file once it has consumed it.
func Discard(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
}
