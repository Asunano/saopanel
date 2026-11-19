package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// LogLimit and LogKeep are 01 §2.8: 20MB per file, three files per job.
const (
	LogLimit = 20 << 20
	LogKeep  = 3
)

// Rotating is an append-only writer that renames the file when it reaches the
// limit. keep counts the current file: 3 means job.log, .1 and .2, so one
// pathological job cannot fill the disk.
type Rotating struct {
	mu   sync.Mutex
	path string
	max  int64
	keep int
	f    *os.File
	size int64
}

// OpenLog opens (or creates) path.
func OpenLog(path string, max int64, keep int) (*Rotating, error) {
	if max <= 0 {
		max = LogLimit
	}
	if keep < 1 {
		keep = LogKeep
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Rotating{path: path, max: max, keep: keep, f: f, size: info.Size()}, nil
}

// Write appends p, rotating first when it would cross the limit. A single
// write larger than the limit is truncated to keep the file bound honest.
func (r *Rotating) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size+int64(len(p)) > r.max {
		if err := r.rotate(); err != nil {
			return 0, err
		}
	}
	if int64(len(p)) > r.max {
		p = p[:r.max]
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// Close closes the current file.
func (r *Rotating) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// rotate shifts path -> .1 -> .2 ... and drops the oldest. keep is the total
// number of files, so keep=3 removes .2 before shifting.
func (r *Rotating) rotate() error {
	if err := r.f.Close(); err != nil {
		return err
	}
	if r.keep == 1 {
		if err := os.Remove(r.path); err != nil && !os.IsNotExist(err) {
			return err
		}
	} else {
		_ = os.Remove(fmt.Sprintf("%s.%d", r.path, r.keep-1))
		for i := r.keep - 2; i >= 1; i-- {
			_ = os.Rename(fmt.Sprintf("%s.%d", r.path, i), fmt.Sprintf("%s.%d", r.path, i+1))
		}
		if err := os.Rename(r.path, r.path+".1"); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	r.f = f
	r.size = 0
	return nil
}
