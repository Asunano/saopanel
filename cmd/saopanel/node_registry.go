package main

// Panel-side node registry wiring. Kept out of serve.go so the P1-4 integration
// owner can merge router/serve changes without touching the registry setup.

import (
	"context"
	"fmt"

	"saopanel/internal/core/nodehub"
	"saopanel/internal/core/store"
)

// newNodeRegistry builds the durable node table on the panel database and
// loads it. Failing to load is a startup error: serving with an empty registry
// would silently drop every node on the next restart.
func newNodeRegistry(ctx context.Context, b *boot, db *store.DB) (*nodehub.Registry, error) {
	reg := nodehub.NewRegistry(nodehub.RegistryOptions{
		DB:     db,
		Logger: b.logger,
	})
	if err := reg.Load(ctx); err != nil {
		return nil, fmt.Errorf("load node registry: %w", err)
	}
	return reg, nil
}
