package loop

// The tool catalogue handed to the model (08 §6 ⑧).
//
// Two parts, because repeating 16 roots on 15 tools is how a 24k budget
// disappears: the roots are written once per module, then only the tools are
// listed. Schemas are trimmed to the required parameters plus at most one
// optional one; title, default and example never reach the model.

import (
	"crypto/sha256"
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

// Catalogue budget tiers (08 §6 ⑧).
//
//	A tool list up to 15 tools must fit 5 KB, up to 30 must fit 8 KB, up to 60
//	must fit 12 KB, up to 120 must fit 40 KB and up to 200 must fit 64 KB.
//
// The larger tiers exist because every module now ships AI tools and the real
// registry is above 100: 112 tools cost ~34.7 KB with every schema kept, so the
// 12 KB tier can no longer hold them without folding. 40 KB at 120 and 64 KB at
// 200 are measured from that shape (about 220 B per tool after the block) and are
// still far below the 200 KB context budget (ContextChars is 512 KB). Beyond 200
// tools the schemas collapse anyway.
//
// The budget is a context cost, not a feature switch: when a tier is exceeded the
// catalogue drops the duplicated schemas and the assistant calls tool.describe to
// get the one it needs. Dropping *tools* to fit the budget would mean a capability
// that exists and cannot be reached, which is the thing this whole projection is
// supposed to prevent.
const (
	tierSmall = 15
	tierMid   = 30
	tierLarge = 60
	tierXL    = 120
	tierMax   = 200

	budgetSmall = 5 << 10
	budgetMid   = 8 << 10
	budgetLarge = 12 << 10
	budgetXL    = 40 << 10
	budgetMax   = 64 << 10
)

// CatalogueBudget is the byte budget for a tool list of this size.
func CatalogueBudget(n int) int {
	switch {
	case n <= tierSmall:
		return budgetSmall
	case n <= tierMid:
		return budgetMid
	case n <= tierLarge:
		return budgetLarge
	case n <= tierXL:
		return budgetXL
	case n <= tierMax:
		return budgetMax
	default:
		return budgetMax
	}
}

// ToolSpecs renders the machine-readable half: the provider's function
// catalogue, trimmed the same way so the two halves agree.
//
// slim is decided by the budget, not by a fixed count: the block and the specs are
// measured, and if they do not fit the tier the schemas collapse to
// {"type":"object"} so the model must ask for the one it needs.
func ToolSpecs(list []aitools.Tool) []client.Tool {
	specs, _ := ToolSpecsAndNames(list)
	return specs
}

// ToolSpecsAndNames also returns the wire-name lookup the loop uses to turn a
// model call back into the panel's dotted tool identity. OpenAI-compatible
// function names may only contain letters, digits, underscores and hyphens;
// dots are accepted by some gateways but rejected by stricter ones.
func ToolSpecsAndNames(list []aitools.Tool) ([]client.Tool, map[string]string) {
	slim := !fitsTier(list)
	out := make([]client.Tool, 0, len(list))
	names := make(map[string]string, len(list))
	used := make(map[string]bool, len(list))
	for _, t := range list {
		params := compactSchema(t.Schema)
		if slim {
			params = json.RawMessage(`{"type":"object"}`)
		}
		name := providerToolName(t.Name, used)
		names[name] = t.Name
		out = append(out, client.Tool{Name: name, Description: t.Desc, Parameters: params})
	}
	return out, names
}

// providerToolName is the provider-facing spelling of a tool. The transformation
// is deterministic so the same registry produces the same catalogue every turn.
func providerToolName(original string, used map[string]bool) string {
	var b strings.Builder
	for _, r := range original {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	base := b.String()
	if base == "" {
		base = "tool"
	}
	if len(base) > 64 {
		base = base[:64]
	}
	name := base
	if used[name] {
		suffix := "_" + fmt.Sprintf("%x", sha256.Sum256([]byte(original)))[:8]
		trimmed := base
		if len(trimmed)+len(suffix) > 64 {
			trimmed = trimmed[:64-len(suffix)]
		}
		name = trimmed + suffix
		for n := 2; used[name]; n++ {
			suffix = fmt.Sprintf("_%d", n)
			trimmed = base
			if len(trimmed)+len(suffix) > 64 {
				trimmed = trimmed[:64-len(suffix)]
			}
			name = trimmed + suffix
		}
	}
	used[name] = true
	return name
}

// fitsTier reports whether this list's two halves fit their budget as-is.
func fitsTier(list []aitools.Tool) bool {
	block := len(ToolBlock(list))
	specs := 0
	for _, t := range list {
		b, err := json.Marshal(client.Tool{Name: t.Name, Description: t.Desc, Parameters: compactSchema(t.Schema)})
		if err != nil {
			return false
		}
		specs += len(b)
	}
	return block+specs <= CatalogueBudget(len(list))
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
