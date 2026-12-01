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
//
// Every write uses the documented keys (security.entrance.*). The M0-6b flat
// keys are removed in the same pass, so the file never holds two answers for
// the same question.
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

	setNested(root, []string{"security", "entrance", "path"}, strNode(u.Path))
	setNested(root, []string{"security", "entrance", "path_epoch"}, intNode(u.Epoch))
	setNested(root, []string{"security", "entrance", "enabled"}, boolNode(u.Enabled))
	setNested(root, []string{"security", "entrance", "gate_ttl"}, strNode(u.TTL))
	if u.Port > 0 {
		setNested(root, []string{"http", "port"}, intNode(u.Port))
	}
	dropLegacyEntrance(root)

	return writeYAMLDocument(path, &doc)
}

// dropLegacyEntrance removes the M0-6b spellings after they have been written
// in their documented place. Only our own keys are touched; comments on
// unrelated keys survive because the nodes are removed, not rebuilt.
func dropLegacyEntrance(root *yaml.Node) {
	if sec := mappingValue(root, "security"); sec != nil {
		dropKey(sec, "enabled")
		dropKey(sec, "gate_ttl")
		dropKey(sec, "path_epoch")
	}
	if http := mappingValue(root, "http"); http != nil {
		dropKey(http, "path")
	}
}

// setNested sets a.b.c=value, creating intermediate mappings. An existing
// value node keeps its comments; only its tag and value change.
func setNested(root *yaml.Node, keys []string, value *yaml.Node) {
	m := root
	for _, key := range keys[:len(keys)-1] {
		next := mappingValue(m, key)
		if next == nil || next.Kind != yaml.MappingNode {
			next = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			setMapping(m, key, next)
		}
		m = next
	}
	setMapping(m, keys[len(keys)-1], value)
}

func setMapping(m *yaml.Node, key string, value *yaml.Node) {
	if existing := mappingValue(m, key); existing != nil {
		if existing.Kind == value.Kind {
			// Keep the node so its comments and quoting style survive; only
			// the value changes ("path: "abc"" stays quoted).
			existing.Tag = value.Tag
			if existing.Kind == yaml.SequenceNode {
				existing.Content = value.Content
				return
			}
			existing.Value = value.Value
			return
		}
		*existing = *value
		return
	}
	m.Content = append(m.Content, strNode(key), value)
}

func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func dropKey(m *yaml.Node, key string) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != key {
			continue
		}
		m.Content = append(m.Content[:i], m.Content[i+2:]...)
		return
	}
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

func strListNode(values []string) *yaml.Node {
	n := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	n.Content = make([]*yaml.Node, 0, len(values))
	for _, value := range values {
		n.Content = append(n.Content, strNode(value))
	}
	return n
}

// writeYAMLDocument writes the document with one in-place call.
//
// In-place, not temp-file+rename: /etc/saopanel is root:saopanel 0750 — the
// service user may write its own config but not create files in the directory,
// because the same directory holds agent credentials (root, 0600) and a
// creatable directory would let the panel replace them.
func writeYAMLDocument(path string, doc *yaml.Node) error {
	out, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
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
