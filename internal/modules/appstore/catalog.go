package appstore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"saopanel/internal/appstore/index"
	"saopanel/internal/core/rt"
	"saopanel/internal/paths"
)

type catalogManager interface {
	Load(context.Context) error
	TryLoad(context.Context)
	Refresh(context.Context) (index.Status, error)
	Status() index.Status
	ManifestDir(string) string
	Configured() bool
}

func newCatalog(d Deps) *index.Manager {
	cacheDir := strings.TrimSpace(d.CacheDir)
	if cacheDir == "" {
		cacheDir = filepath.Join(paths.State(), "appstore", "manifests")
	}
	return index.New(index.Config{
		URL:       os.Getenv(index.EnvURL),
		PublicKey: os.Getenv(index.EnvPublicKey),
		CacheDir:  cacheDir,
	}, d.Logger)
}

func (m *Module) manifestDir() string {
	if m.catalog == nil {
		return m.deps.ManifestDir
	}
	return m.catalog.ManifestDir(m.deps.ManifestDir)
}

func (m *Module) startIndex() {
	if m.catalog == nil {
		return
	}
	rt.GoTimeout("appstore.index.startup", 2*time.Minute, func(ctx context.Context) {
		if err := m.catalog.Load(ctx); err != nil {
			m.deps.Logger.Warn("appstore.index.cache", "err", err)
		}
		if !m.catalog.Configured() {
			return
		}
		if _, err := m.catalog.Refresh(ctx); err != nil {
			m.deps.Logger.Warn("appstore.index.refresh", "err", err)
		}
	})
}

func (m *Module) indexStatus() index.Status {
	if m.catalog == nil {
		return index.Status{Mode: "local", Source: "local"}
	}
	return m.catalog.Status()
}

func (m *Module) refreshIndex(ctx context.Context) (index.Status, error) {
	if m.catalog == nil {
		return index.Status{Mode: "local", Source: "local"},
			indexError(index.CodeUnconfigured, "signed index is not configured")
	}
	return m.catalog.Refresh(ctx)
}

func indexError(code, msg string) error {
	return &index.Error{ErrCode: code, Msg: msg}
}
