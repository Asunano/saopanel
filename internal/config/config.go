// Package config loads the panel/agent configuration file.
//
// The file is YAML (gopkg.in/yaml.v3, allowed for configuration only — never
// for manifests or stored data). Unknown keys are rejected through
// KnownFields so a typo fails at startup instead of silently doing nothing.
//
// Precedence: defaults < flags < config file < environment, i.e. -config is
// authoritative when it sets a key that -data/-listen also set, and the
// SAOPANEL_* variables (06 §2) win over both. The container image bakes the
// file in and lets compose adjust it without rewriting it.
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
	// Server is the panel's /agent endpoint, used by the agent only. The agent
	// gets its own file (/etc/saopanel/agent.yaml) because data_dir differs: the
	// panel owns the database, the agent only needs a place for its node id.
	Server string `yaml:"server"`
	// DisabledModules hides modules from the menu and from invoke. Names must
	// exist: a typo fails startup instead of silently keeping a module on.
	DisabledModules []string `yaml:"disabled_modules"`
}

// Load reads path. A missing file is not an error: the panel must start on a
// fresh machine with flags only.
func Load(path string) (Config, error) {
	cfg, err := loadFile(path)
	if err != nil {
		return cfg, err
	}
	cfg.applyEnv(os.LookupEnv)
	return cfg, nil
}

// applyEnv overlays SAOPANEL_DATA / SAOPANEL_LISTEN / SAOPANEL_LOG_LEVEL.
// An empty value counts as unset: an exported-but-blank variable must not blank
// the listen address and make the panel unreachable.
func (c *Config) applyEnv(lookup func(string) (string, bool)) {
	override := func(key string, dst *string) {
		if v, ok := lookup(key); ok {
			if v = strings.TrimSpace(v); v != "" {
				*dst = v
			}
		}
	}
	override("SAOPANEL_DATA", &c.DataDir)
	override("SAOPANEL_LISTEN", &c.Listen)
	override("SAOPANEL_LOG_LEVEL", &c.LogLevel)
}

func loadFile(path string) (Config, error) {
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
	cfg.Server = strings.TrimSpace(cfg.Server)
	return cfg, nil
}
