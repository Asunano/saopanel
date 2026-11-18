// Package config loads the panel/agent config file.
//
// The file is a flat `key: value` list so M0 needs no YAML dependency. Only
// three keys exist for now (data_dir, listen, log_level); unknown keys are
// rejected so typos surface at startup instead of being silently ignored.
//
// Precedence (01 §3.3 / M0-1 correction #7): defaults < flags < config file,
// i.e. -config is authoritative when it sets a key that -data/-listen also set.
package config

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Key names accepted in the config file.
const (
	KeyDataDir  = "data_dir"
	KeyListen   = "listen"
	KeyLogLevel = "log_level"
)

// Config is the resolved configuration. Empty fields mean "not set here", so
// the caller keeps whatever the flag or default provided.
type Config struct {
	Path     string
	DataDir  string
	Listen   string
	LogLevel string
}

// Load reads path. A missing file is not an error: the panel must start with
// pure flags on a fresh machine.
func Load(path string) (Config, error) {
	cfg := Config{Path: path}

	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}

	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, value, ok := strings.Cut(text, ":")
		if !ok {
			return cfg, fmt.Errorf("line %d: expected `key: value`", line)
		}
		key = strings.TrimSpace(key)
		value = unquote(strings.TrimSpace(value))
		switch key {
		case KeyDataDir:
			cfg.DataDir = value
		case KeyListen:
			cfg.Listen = value
		case KeyLogLevel:
			cfg.LogLevel = value
		default:
			return cfg, fmt.Errorf("line %d: unknown key %q", line, key)
		}
	}
	if err := sc.Err(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func unquote(s string) string {
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
