package backup

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

// RemoteMeta is stored beside a legacy database dump, which predates the
// catalog columns. It is metadata only and never contains credentials.
type RemoteMeta struct {
	Provider   string    `json:"provider"`
	Key        string    `json:"key"`
	SHA256     string    `json:"sha256,omitempty"`
	UploadedAt time.Time `json:"uploaded_at,omitempty"`
	Error      string    `json:"error,omitempty"`
}

// RemoteMetaSuffix is the sidecar name for one local artifact.
const RemoteMetaSuffix = ".remote.json"

// ReadRemoteMeta returns the zero value when the sidecar is absent.
func ReadRemoteMeta(artifact string) (RemoteMeta, error) {
	raw, err := os.ReadFile(artifact + RemoteMetaSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return RemoteMeta{}, nil
	}
	if err != nil {
		return RemoteMeta{}, err
	}
	var meta RemoteMeta
	return meta, json.Unmarshal(raw, &meta)
}

// WriteRemoteMeta replaces the sidecar atomically.
func WriteRemoteMeta(artifact string, meta RemoteMeta) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	path := artifact + RemoteMetaSuffix
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// RemoveRemoteMeta is idempotent.
func RemoveRemoteMeta(artifact string) error {
	err := os.Remove(artifact + RemoteMetaSuffix)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
