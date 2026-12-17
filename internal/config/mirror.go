package config

// Download-origin policy for GitHub release assets and update checks.
//
// auto (the default) tries GitHub directly and falls back to the official
// mirrors when the direct attempt times out or fails. direct and mirror force
// one side. The setting lives in panel.yaml because the installer, updater and
// panel checker all share the same answer.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"gopkg.in/yaml.v3"

	"saopanel/internal/core/mirror"
)

// Mirror is the YAML shape. An absent or empty mode resolves to auto.
type Mirror struct {
	Mode string `yaml:"mode"`
}

// MirrorSettings is the persisted setting exposed to the settings API.
type MirrorSettings struct {
	Mode string `json:"mode"`
}

func (c *Config) normalizeMirror() error {
	mode, err := mirror.NormalizeMode(c.Mirror.Mode)
	if err != nil {
		return err
	}
	c.Mirror.Mode = mode
	return nil
}

// ResolvedMirrorMode returns the normalized mirror mode, defaulting to auto.
func (c Config) ResolvedMirrorMode() string {
	return mirror.ModeOrDefault(c.Mirror.Mode)
}

// ValidateMirrorMode accepts auto, direct or mirror (empty means auto).
func ValidateMirrorMode(mode string) error {
	_, err := mirror.NormalizeMode(mode)
	return err
}

// ReadMirrorSettings returns the persisted mirror mode without applying
// environment overrides. An absent file or key means auto. Unknown keys are
// tolerated here so a settings read does not hide behind a startup validation
// error from an unrelated block.
func ReadMirrorSettings(path string) (MirrorSettings, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return MirrorSettings{Mode: mirror.DefaultMode}, nil
	}
	if err != nil {
		return MirrorSettings{}, err
	}
	var doc struct {
		Mirror Mirror `yaml:"mirror"`
	}
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return MirrorSettings{}, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	mode, err := mirror.NormalizeMode(doc.Mirror.Mode)
	if err != nil {
		return MirrorSettings{}, err
	}
	return MirrorSettings{Mode: mode}, nil
}

// SaveMirrorSettings validates and writes only mirror.mode. It edits the YAML
// node tree so comments, unrelated keys and unknown keys survive.
func SaveMirrorSettings(path, mode string) error {
	norm, err := mirror.NormalizeMode(mode)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var doc yaml.Node
	if len(raw) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if doc.Kind == 0 {
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("%s: unexpected YAML document shape", path)
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("%s: top level must be a mapping", path)
	}
	setNested(root, []string{"mirror", "mode"}, strNode(norm))
	return writeYAMLDocument(path, &doc)
}
