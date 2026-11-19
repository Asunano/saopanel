package loop

// The tool catalogue handed to the model (08 §6 ⑧).
//
// Two parts, because repeating 16 roots on 15 tools is how a 24k budget
// disappears: the roots are written once per module, then only the tools are
// listed. Schemas are trimmed to the required parameters plus at most one
// optional one; title, default and example never reach the model.

import (
	"encoding/json"
	"sort"
	"strings"

	"saopanel/internal/ai/client"
	aitools "saopanel/internal/ai/tools"
)

// maxOptional is how many optional parameters survive the trim.
const maxOptional = 1

// ToolBlock renders the human-readable half of the catalogue. It is also what a
// test weighs against the 2KB budget.
func ToolBlock(list []aitools.Tool) string {
	var b strings.Builder
	lastModule := ""
	for _, t := range list {
		module := moduleOf(t.Name)
		if module != lastModule {
			lastModule = module
			b.WriteString("模块 " + module)
			if len(t.Resources.Roots) > 0 {
				b.WriteString(" roots=" + strings.Join(t.Resources.Roots, ","))
			}
			b.WriteString("\n")
		}
		b.WriteString("  " + t.Name + "(" + paramLine(t.Schema) + ") " + t.Desc + "\n")
	}
	return b.String()
}

// ToolSpecs renders the machine-readable half: the provider's function
// catalogue, trimmed the same way so the two halves agree.
func ToolSpecs(list []aitools.Tool) []client.Tool {
	out := make([]client.Tool, 0, len(list))
	for _, t := range list {
		out = append(out, client.Tool{
			Name:        t.Name,
			Description: t.Desc,
			Parameters:  compactSchema(t.Schema),
		})
	}
	return out
}

func moduleOf(tool string) string {
	if i := strings.IndexByte(tool, '.'); i > 0 {
		return tool[:i]
	}
	return "other"
}

// schemaShape is the part of a JSON schema the catalogue keeps.
type schemaShape struct {
	Required   []string                  `json:"required"`
	Properties map[string]map[string]any `json:"properties"`
}

func parseShape(raw json.RawMessage) schemaShape {
	var s schemaShape
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

// paramLine is the parenthesised parameter list: required first, then one
// optional with a trailing "?".
func paramLine(raw json.RawMessage) string {
	shape := parseShape(raw)
	required := append([]string{}, shape.Required...)
	sort.Strings(required)
	parts := make([]string, 0, len(required)+1)
	parts = append(parts, required...)
	if opt := firstOptional(shape, required); opt != "" {
		parts = append(parts, opt+"?")
	}
	return strings.Join(parts, ",")
}

// firstOptional returns the alphabetically first optional property, so the
// catalogue is stable between turns (prompt caching).
func firstOptional(shape schemaShape, required []string) string {
	taken := map[string]bool{}
	for _, r := range required {
		taken[r] = true
	}
	var names []string
	for name := range shape.Properties {
		if !taken[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// compactSchema rebuilds the JSON schema with only the kept properties. Types
// are preserved; title, default, example and everything else are dropped.
func compactSchema(raw json.RawMessage) json.RawMessage {
	shape := parseShape(raw)
	kept := map[string]any{}
	required := append([]string{}, shape.Required...)
	sort.Strings(required)
	for _, name := range required {
		kept[name] = leaf(shape.Properties[name])
	}
	if opt := firstOptional(shape, required); opt != "" {
		kept[opt] = leaf(shape.Properties[opt])
	}
	if len(kept) == 0 {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	out := map[string]any{"type": "object", "properties": kept}
	if len(required) > 0 {
		out["required"] = required
	}
	b, err := json.Marshal(out)
	if err != nil {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return b
}

// leaf keeps only the type (and enum) of a property.
func leaf(prop map[string]any) map[string]any {
	out := map[string]any{}
	if t, ok := prop["type"]; ok {
		out["type"] = t
	} else {
		out["type"] = "string"
	}
	if e, ok := prop["enum"]; ok {
		out["enum"] = e
	}
	return out
}
