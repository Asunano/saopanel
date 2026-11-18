package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

// EntranceUpdate is the set of keys the entrance gate owns. Everything else in
// the file (data_dir, disabled_modules, comments) is left untouched: the panel
// rewrites this file at runtime when an admin resets the path, and it must not
// silently drop an operator's edits.
type EntranceUpdate struct {
	Path    string
	Epoch   int
	Enabled bool
	TTL     string
	// Port is written only when non-zero, so a reset does not need to know
	// (or risk overwriting) the listen port.
	Port int
}

// SaveEntrance writes the entrance keys back to path.
//
// It edits the YAML node tree instead of re-marshalling Config: a struct round
// trip would erase every comment and reorder the file, and an operator who
// hand-tuned config.yaml would find it rewritten after clicking "reset".
func SaveEntrance(path string, u EntranceUpdate) error {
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

	setSection(root, "http", "path", strNode(u.Path))
	if u.Port > 0 {
		setSection(root, "http", "port", intNode(u.Port))
	}
	setSection(root, "security", "path_epoch", intNode(u.Epoch))
	setSection(root, "security", "enabled", boolNode(u.Enabled))
	setSection(root, "security", "gate_ttl", strNode(u.TTL))

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return err
	}

	// In-place write, not temp-file+rename. /etc/saopanel is root:saopanel
	// 0750 — the service user may write its own config but not create files in
	// the directory, because the same directory holds agent.token (root, 0600)
	// and a creatable directory would let the panel replace it with a symlink.
	//
	// The whole document is marshalled into memory first and written with one
	// call, so a crash cannot leave a half-rewritten YAML file behind.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(out); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// setSection sets section.key, creating the section or the key when missing.
// An existing value node keeps its comments; only Value changes.
func setSection(root *yaml.Node, section, key string, value *yaml.Node) {
	sec := mappingValue(root, section)
	if sec == nil {
		sec = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		root.Content = append(root.Content, strNode(section), sec)
	}
	if sec.Kind != yaml.MappingNode {
		return
	}
	if existing := mappingValue(sec, key); existing != nil {
		existing.Tag = value.Tag
		existing.Value = value.Value
		return
	}
	sec.Content = append(sec.Content, strNode(key), value)
}

func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func strNode(v string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v}
}

func intNode(v int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(v)}
}

func boolNode(v bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(v)}
}
