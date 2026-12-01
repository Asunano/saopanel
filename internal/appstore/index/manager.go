package index

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"time"
)

// New builds a manager. Invalid configuration does not fail construction: the
// module must still start, list local manifests and explain the error in its
// index status.
func New(c Config, logger *slog.Logger) *Manager {
	if logger == nil {
		logger = slog.Default()
	}
	now := c.Now
	if now == nil {
		now = time.Now
	}
	client := c.Client
	if client == nil {
		client = defaultClient(c.Timeout)
	}
	cfg := parseSource(c)
	return &Manager{
		cfg: cfg, client: client, log: logger, now: now,
		status: initialStatus(cfg),
	}
}

// Configured reports whether both source variables form a usable pair.
func (m *Manager) Configured() bool { return m.cfg.configured() }

// CacheDir is where generations and current.json live.
func (m *Manager) CacheDir() string { return m.cfg.cacheDir }

// Status returns a snapshot. An active cached generation always wins over the
// local mode, even when the most recent refresh failed.
func (m *Manager) Status() Status {
	m.mu.RLock()
	st := m.status
	dir, active := m.activeDir, m.active
	m.mu.RUnlock()
	st.Configured = m.cfg.configured()
	if dir == "" {
		st.Cached = false
		st.Mode = m.localMode(st.Mode)
		return st
	}
	st.Mode = "signed"
	st.Cached = true
	st.Source = active.Source
	st.GeneratedAt = active.GeneratedAt
	st.LastRefreshAt = active.RefreshedAt
	st.ManifestCount = active.Count
	return st
}

func (m *Manager) localMode(current string) string {
	if current != "" {
		return current
	}
	if m.cfg.err != nil && !m.cfg.configured() {
		return "unconfigured"
	}
	return "local"
}

// ManifestDir returns the active signed generation, or fallback for local
// packaged manifests. It never triggers network I/O.
func (m *Manager) ManifestDir(fallback string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeDir != "" {
		return m.activeDir
	}
	return fallback
}

// Load reads and verifies current.json once. A missing cache is not an error;
// a corrupt cache is reported and leaves the local manifests in use.
func (m *Manager) Load(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.loadLocked(ctx)
}

// TryLoad is Load for read handlers: it never waits behind a network refresh.
func (m *Manager) TryLoad(ctx context.Context) {
	if !m.opMu.TryLock() {
		return
	}
	defer m.opMu.Unlock()
	_ = m.loadLocked(ctx)
}

func (m *Manager) loadLocked(context.Context) error {
	if m.loaded {
		return nil
	}
	m.loaded = true
	if !m.cfg.configured() {
		return nil
	}
	dir, meta, err := m.loadCache()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		m.setError(coded(CodeCacheInvalid, "cached application index is invalid", err))
		return err
	}
	m.setActive(dir, meta)
	return nil
}

// Refresh downloads, verifies and atomically activates a new generation. The
// previous generation stays active and readable on every failure path.
func (m *Manager) Refresh(ctx context.Context) (Status, error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	_ = m.loadLocked(ctx)
	if err := m.cfg.err; err != nil {
		m.setError(err)
		return m.Status(), err
	}
	if !m.cfg.configured() {
		err := coded(CodeUnconfigured,
			"set "+EnvURL+" and "+EnvPublicKey+" to enable a signed index", nil)
		m.setError(err)
		return m.Status(), err
	}

	idx, indexBytes, sigBytes, base, err := m.fetchIndex(ctx)
	if err != nil {
		m.setError(err)
		return m.Status(), err
	}
	meta, dir, err := m.stageGeneration(ctx, idx, indexBytes, sigBytes, base)
	if err != nil {
		m.setError(err)
		return m.Status(), err
	}
	if err := m.commitCurrent(meta); err != nil {
		_ = os.RemoveAll(dir)
		err = coded(CodeCacheWriteFailed, "cannot activate the refreshed index", err)
		m.setError(err)
		return m.Status(), err
	}
	m.setActive(dir, meta)
	m.clearError()
	m.log.Info("appstore.index.refreshed",
		"apps", meta.Count, "generated_at", meta.GeneratedAt,
		"source_host", m.cfg.url.Host)
	return m.Status(), nil
}

func (m *Manager) setActive(dir string, meta cacheMeta) {
	m.mu.Lock()
	m.activeDir, m.active = dir, meta
	m.mu.Unlock()
}

func (m *Manager) setError(err error) {
	if err == nil {
		return
	}
	code := "internal"
	var codedErr *Error
	if errors.As(err, &codedErr) {
		code = codedErr.ErrCode
	}
	m.mu.Lock()
	m.status.LastError = err.Error()
	m.status.LastErrorCode = code
	m.mu.Unlock()
}

func (m *Manager) clearError() {
	m.mu.Lock()
	m.status.LastError = ""
	m.status.LastErrorCode = ""
	m.mu.Unlock()
}
