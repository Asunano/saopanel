package archive

// Temporary staging lives in the panel's own work directory. This package is
// allowed to create and remove it (lint-arch write exemption): it is not user
// data, and the final move into a user path always goes through the pipeline.

import (
	"os"
	"path/filepath"
)

// TempFile creates an archive scratch file and a cleanup function.
func TempFile(dir string) (*os.File, func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	f, err := os.CreateTemp(dir, ".archive-*.tmp")
	if err != nil {
		return nil, nil, err
	}
	name := f.Name()
	return f, func() { os.Remove(name) }, nil
}

// TempDir creates a fresh extraction directory and a cleanup function.
func TempDir(parent string) (string, func(), error) {
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(parent, ".extract-*")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { os.RemoveAll(dir) }, nil
}

// TopLevel lists the first path component of every staged entry. The caller
// moves these through the pipeline so the user path is policy-checked.
func TopLevel(staging string) ([]string, error) {
	des, err := os.ReadDir(staging)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(des))
	for _, de := range des {
		out = append(out, filepath.Join(staging, de.Name()))
	}
	return out, nil
}
