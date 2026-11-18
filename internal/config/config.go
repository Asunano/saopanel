// Package config loads the panel/agent configuration file.
//
// The file is YAML (gopkg.in/yaml.v3, allowed for configuration only — never
// for manifests or stored data). Unknown keys are rejected through
// KnownFields so a typo fails at startup instead of silently doing nothing.
//
// Precedence: defaults < flags < config file, i.e. -config is authoritative
// when it sets a key that -data/-listen also set.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config is the resolved configuration. Empty fields mean "not set here", so
// the caller keeps whatever the flag or default provided.
type Config struct {
	Path     string `yaml:"-"`
	DataDir  string `yaml:"data_dir"`
	Listen   string `yaml:"listen"`
	LogLevel string `yaml:"log_level"`
	// Token is the node token, read by the agent. The panel ignores it (it
	// owns <data_dir>/agent.token instead).
	Token string `yaml:"token"`
	// DisabledModules hides modules from the menu and from invoke. Names must
	// exist: a typo fails startup instead of silently keeping a module on.
	DisabledModules []string `yaml:"disabled_modules"`
}

// Load reads path. A missing file is not an error: the panel must start on a
// fresh machine with flags only.
func Load(path string) (Config, error) {
	cfg := Config{Path: path}

	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}

	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true) // reject unknown keys: typos are startup errors
	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return cfg, nil // empty file is a valid empty config
		}
		return cfg, fmt.Errorf("line-level parse failed: %w", err)
	}

	cfg.Token = strings.TrimSpace(cfg.Token)
	for i, name := range cfg.DisabledModules {
		cfg.DisabledModules[i] = strings.TrimSpace(name)
	}
	cfg.DataDir = strings.TrimSpace(cfg.DataDir)
	cfg.Listen = strings.TrimSpace(cfg.Listen)
	cfg.LogLevel = strings.TrimSpace(cfg.LogLevel)
	return cfg, nil
}
