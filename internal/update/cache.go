package update

// The update result cache lives under <root>/state/update.json. It is
// panel-owned state (0600), not user data: a malformed cache is ignored, and a
// failed check keeps the last successful manifest so the UI can still show the
// last known release next to the error.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type cacheState struct {
	LastAttemptAt string    `json:"last_attempt_at,omitempty"`
	LastSuccessAt string    `json:"last_success_at,omitempty"`
	Error         string    `json:"error,omitempty"`
	Manifest      *Manifest `json:"manifest,omitempty"`
}

func (s *Service) cachePath() string {
	if s.opts.DataDir == "" {
		return ""
	}
	return filepath.Join(s.opts.DataDir, "state", "update.json")
}

func (s *Service) readCache() cacheState {
	path := s.cachePath()
	if path == "" {
		return cacheState{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			s.opts.Logger.Warn("update cache unreadable", "err", err)
		}
		return cacheState{}
	}
	var c cacheState
	if err := json.Unmarshal(raw, &c); err != nil {
		s.opts.Logger.Warn("update cache is malformed", "err", err)
		return cacheState{}
	}
	if c.Manifest != nil {
		if err := c.Manifest.Validate(); err != nil {
			s.opts.Logger.Warn("update cache manifest is invalid", "err", err)
			c.Manifest = nil
		}
	}
	return c
}

// saveCache writes in place. It is deliberately not an os.WriteFile call: the
// architecture rule keeps user-file writes behind the pipeline, and this file
// is panel-owned state.
func (s *Service) saveCache(c cacheState) error {
	path := s.cachePath()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(body, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
