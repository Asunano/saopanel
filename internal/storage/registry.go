package storage

import (
	"fmt"
	"strings"
	"sync"
)

// Factory builds one provider from a validated config.
type Factory func(Config) (Provider, error)

var (
	registryMu sync.RWMutex
	registry   = map[string]Factory{}
)

// Register adds a provider. The registration surface is intentionally tiny:
// an unregistered provider never appears in configuration or UI.
func Register(name string, f Factory) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || f == nil {
		return fmt.Errorf("storage: provider name and factory are required")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registry[name]; exists {
		return fmt.Errorf("storage: provider %q is already registered", name)
	}
	registry[name] = f
	return nil
}

// Names returns the registered provider names in a stable order.
func Names() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return []string{"local", "s3", "webdav", "rclone"}
}

// New opens the configured provider. Disabled configuration is not an error:
// callers get nil and keep their local-only behaviour.
func New(cfg Config) (Provider, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	name := cfg.provider()
	registryMu.RLock()
	f := registry[name]
	registryMu.RUnlock()
	if f == nil {
		return nil, fmt.Errorf("storage: provider %q is not registered", name)
	}
	return f(cfg)
}

func init() {
	for name, factory := range map[string]Factory{
		"local":  newLocal,
		"s3":     newS3,
		"webdav": newWebDAV,
		"rclone": newRclone,
	} {
		if err := Register(name, factory); err != nil {
			panic(err)
		}
	}
}
