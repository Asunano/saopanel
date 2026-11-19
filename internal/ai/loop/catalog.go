package loop

// The tool catalogue handed to the model (08 §6 ⑧).
//
// Two parts, because repeating 16 roots on 15 tools is how a 24k budget
// disappears: the roots are written once per module, then only the tools are
// listed. Schemas are trimmed to the required parameters plus at most one
// optional one; title, default and example never reach the model.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"saopanel/internal/ai/client"
	aitools "saopanel/internal/ai/tools"
)

// maxOptional is how many optional parameters survive the trim.
const maxOptional = 1

// ToolBlock renders the human-readable half of the catalogue: a root legend,
// then one header per module, then one line per tool.
//
// Roots are deduplicated across modules because they usually are identical
// (every file-backed module works in the same rings). At 60 tools that repetition
// is the difference between fitting the budget and not.
func ToolBlock(list []aitools.Tool) string {
	var b strings.Builder
	legend := rootLegend(list)
	if len(legend) > 0 {
		b.WriteString("roots:\n")
		for _, line := range legend {
			b.WriteString("  " + line + "\n")
		}
	}
	lastModule := ""
	for _, t := range list {
		module := moduleOf(t.Name)
		if module != lastModule {
			lastModule = module
			b.WriteString("模块 " + module)
			if sel := legendRef(legend, t.Resources.Roots); sel != "" {
				b.WriteString(" " + sel)
			}
			b.WriteString("\n")
		}
		b.WriteString("  " + t.Name + "(" + paramLine(t.Schema) + ") " + t.Desc + "\n")
	}
	return b.String()
}

// rootLegend numbers the distinct root sets, most used first.
func rootLegend(list []aitools.Tool) []string {
	keys := map[string][]string{}
	for _, t := range list {
		if len(t.Resources.Roots) == 0 {
			continue
		}
		key := strings.Join(t.Resources.Roots, ",")
		keys[key] = t.Resources.Roots
	}
	out := make([]string, 0, len(keys))
	for i, key := range sortedKeys(keys) {
		out = append(out, fmt.Sprintf("#%d=%s", i+1, key))
	}
	return out
}

func legendRef(legend []string, roots []string) string {
	if len(roots) == 0 {
		return ""
	}
	want := "#" + itoa(indexOfRoots(legend, strings.Join(roots, ","))+1)
	return "roots" + want
}

func indexOfRoots(legend []string, key string) int {
	for i, line := range legend {
		if strings.HasSuffix(line, "="+key) {
			return i
		}
	}
	return 0
}

func sortedKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// slimCatalogue is the tool count above which parameter schemas stop shipping
// twice. The prompt block already lists every parameter; past this size the
// per-tool envelope is the difference between 24k and 30k of context.
const slimCatalogue = 30

// ToolSpecs renders the machine-readable half: the provider's function
// catalogue, trimmed the same way so the two halves agree.
func ToolSpecs(list []aitools.Tool) []client.Tool {
	slim := len(list) > slimCatalogue
	out := make([]client.Tool, 0, len(list))
	for _, t := range list {
		params := compactSchema(t.Schema)
		if slim {
			params = json.RawMessage(`{"type":"object"}`)
		}
		out = append(out, client.Tool{Name: t.Name, Description: t.Desc, Parameters: params})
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
