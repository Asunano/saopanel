package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// loadFile reads and normalizes one YAML file. Split from config.go to keep
// the type definitions and the loader inside their line budgets.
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
	if err := normalizeLoaded(&cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func normalizeLoaded(cfg *Config) error {
	cfg.Token = strings.TrimSpace(cfg.Token)
	for i, name := range cfg.DisabledModules {
		cfg.DisabledModules[i] = strings.TrimSpace(name)
	}
	cfg.DataDir = strings.TrimSpace(cfg.DataDir)
	cfg.Listen = strings.TrimSpace(cfg.Listen)
	cfg.LogLevel = strings.TrimSpace(cfg.LogLevel)
	cfg.Server = strings.TrimSpace(cfg.Server)
	cfg.Panel.ID = strings.TrimSpace(cfg.Panel.ID)
	cfg.PanelTLS.Listen = strings.TrimSpace(cfg.PanelTLS.Listen)
	cfg.PanelTLS.CertFile = strings.TrimSpace(cfg.PanelTLS.CertFile)
	cfg.PanelTLS.KeyFile = strings.TrimSpace(cfg.PanelTLS.KeyFile)
	cfg.Agent.API.Transport = strings.TrimSpace(cfg.Agent.API.Transport)
	cfg.Agent.API.CertFile = strings.TrimSpace(cfg.Agent.API.CertFile)
	cfg.Agent.API.KeyFile = strings.TrimSpace(cfg.Agent.API.KeyFile)
	cfg.Agent.API.ClientCAFile = strings.TrimSpace(cfg.Agent.API.ClientCAFile)
	cfg.Nodes.MTLS.CertFile = strings.TrimSpace(cfg.Nodes.MTLS.CertFile)
	cfg.Nodes.MTLS.KeyFile = strings.TrimSpace(cfg.Nodes.MTLS.KeyFile)
	cfg.Nodes.MTLS.CAFile = strings.TrimSpace(cfg.Nodes.MTLS.CAFile)
	cfg.Security.ACME.Email = strings.TrimSpace(cfg.Security.ACME.Email)
	cfg.Security.ACME.Directory = strings.TrimSpace(cfg.Security.ACME.Directory)
	var err error
	cfg.Security.AllowedIPs, err = NormalizeIPList("security.allowed_ips", cfg.Security.AllowedIPs)
	if err != nil {
		return err
	}
	cfg.Security.TrustedProxies, err = NormalizeIPList("security.trusted_proxies", cfg.Security.TrustedProxies)
	if err != nil {
		return err
	}
	cfg.Site.CertDir = strings.TrimSpace(cfg.Site.CertDir)
	cfg.Site.AcmeRoot = strings.TrimSpace(cfg.Site.AcmeRoot)
	cfg.Docker.Socket = strings.TrimSpace(cfg.Docker.Socket)
	cfg.Docker.AllowedContainers = trimList(cfg.Docker.AllowedContainers)
	cfg.LogLifecycle.Dirs = trimList(cfg.LogLifecycle.Dirs)
	cfg.LogLifecycle.Schedule = strings.ToLower(strings.TrimSpace(cfg.LogLifecycle.Schedule))
	cfg.SelfBackup.Dir = strings.TrimSpace(cfg.SelfBackup.Dir)
	cfg.SelfBackup.At = strings.TrimSpace(cfg.SelfBackup.At)
	cfg.Backup.normalize()
	cfg.Update.Channel = strings.ToLower(strings.TrimSpace(cfg.Update.Channel))
	cfg.Update.PubKey = strings.TrimSpace(cfg.Update.PubKey)
	if cfg.Update.URL != nil {
		trimmed := strings.TrimSpace(*cfg.Update.URL)
		cfg.Update.URL = &trimmed
	}
	cfg.HTTP.Path = strings.TrimSpace(cfg.HTTP.Path)
	cfg.Security.GateTTL = strings.TrimSpace(cfg.Security.GateTTL)
	cfg.Security.Entrance.Path = strings.TrimSpace(cfg.Security.Entrance.Path)
	cfg.Security.Entrance.GateTTL = strings.TrimSpace(cfg.Security.Entrance.GateTTL)
	cfg.migrateEntranceKeys()
	if cfg.Security.Entrance.PathEpoch < 0 {
		return fmt.Errorf("security.entrance.path_epoch must not be negative")
	}
	return nil
}

func (c Config) defaultRemoteLocalDir() string {
	if strings.TrimSpace(c.DataDir) == "" {
		return ""
	}
	return filepath.Join(c.DataDir, "state", "backups", "remote")
}

func trimList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}
