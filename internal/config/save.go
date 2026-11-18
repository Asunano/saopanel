package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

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

	// Atomic replace, same directory: a crash mid-write must not leave the
	// panel without a config on the next boot.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.yaml")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil {
		_ = os.Chown(tmpName, ownerUID(st), ownerGID(st))
	}
	return os.Rename(tmpName, path)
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

// ownerUID/ownerGID keep the file readable by the service user after a rename.
// Chown(-1, -1) is a no-op, so a non-unix build degrades to "keep the mode".
func ownerUID(fi os.FileInfo) int {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid)
	}
	return -1
}

func ownerGID(fi os.FileInfo) int {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Gid)
	}
	return -1
}
