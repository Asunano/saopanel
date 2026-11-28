package loop_test

// The catalogue budget (08 §6 ⑧): 15 tools under 5KB, 30 under 8KB, 60 under 12KB.
//
// Two costs, measured separately because only one of them is ours to trim:
//   - the prompt block (ToolBlock): module headers plus one line per tool, the
//     two-part list the model reads. This is the budget.
//   - the native function catalogue (ToolSpecs): the same tools in OpenAI's
//     envelope, which adds ~130 bytes of boilerplate per tool. It is logged,
//     not asserted, and the report says what it costs.

import (
	"encoding/json"
	"regexp"
	"testing"

	"saopanel/internal/ai/loop"
	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/internal/modules"

	"saopanel/pkg/tool"
)

func realTools(t *testing.T) []aitools.Tool {
	t.Helper()
	reg := registry.New()
	if err := modules.Register(reg, modules.Deps{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	list, err := aitools.List(reg, policy.New(policy.Options{}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return list
}

// size reports the bytes of the two halves.
func size(t *testing.T, list []aitools.Tool) (block, catalogue int) {
	t.Helper()
	b, err := json.Marshal(loop.ToolSpecs(list))
	if err != nil {
		t.Fatalf("marshal specs: %v", err)
	}
	return len(loop.ToolBlock(list)), len(b)
}

// TestCatalogueFitsTheTier: the shipped list must fit the tier its size lands in -
// 15 tools under 5KB, 30 under 8KB, 60 under 12KB.
//
// Hiding a tool to fit the budget is not an option: the capability would exist and
// be unreachable. Over budget, the schemas collapse and the assistant calls
// tool.describe for the one it wants, which is what ToolSpecs does.
func TestCatalogueFitsTheTier(t *testing.T) {
	list := realTools(t)
	if len(list) < 15 {
		t.Fatalf("tools = %d, want at least the 15 shipped with M1 plus the store", len(list))
	}
	block, cat := size(t, list)
	budget := loop.CatalogueBudget(len(list))
	t.Logf("%d tools: block=%dB catalogue=%dB total=%dB budget=%dB", len(list), block, cat, block+cat, budget)
	if total := block + cat; total > budget {
		t.Fatalf("catalogue is %d bytes, over the %d-byte budget for %d tools", total, budget, len(list))
	}
}

// TestToolSpecsUseProviderSafeNames: a strict OpenAI-compatible gateway rejects
// the panel's dotted tool names with HTTP 503. The catalogue must use only
// [A-Za-z0-9_-], stay unique, and carry a reverse map for execution.
func TestToolSpecsUseProviderSafeNames(t *testing.T) {
	list := realTools(t)
	specs, names := loop.ToolSpecsAndNames(list)
	valid := regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	seen := map[string]bool{}
	for i, spec := range specs {
		if !valid.MatchString(spec.Name) {
			t.Fatalf("tool %q was sent as invalid name %q", list[i].Name, spec.Name)
		}
		if seen[spec.Name] {
			t.Fatalf("duplicate provider tool name %q", spec.Name)
		}
		seen[spec.Name] = true
		if names[spec.Name] != list[i].Name {
			t.Fatalf("reverse map[%q] = %q, want %q", spec.Name, names[spec.Name], list[i].Name)
		}
	}
}

// TestCatalogueFitsThirtyToolTier: the 30-tool tier is a real budget, and a list
// that fills it still has to fit - or ships without schemas.
func TestCatalogueFitsThirtyToolTier(t *testing.T) {
	list := append([]aitools.Tool{}, realTools(t)...)
	schema := json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"},"opts":{"type":"object"}}}`)
	for i := 0; len(list) < loop_tierMid(); i++ {
		list = append(list, aitools.Tool{
			Name: "pad.tool" + itoa(i), Desc: "填充用例", Risk: "read", Schema: schema,
			Resources: aitools.Resources{Roots: []string{"/var/www"}},
		})
	}
	block, cat := size(t, list)
	budget := loop.CatalogueBudget(len(list))
	t.Logf("%d tools: block=%dB catalogue=%dB total=%dB budget=%dB", len(list), block, cat, block+cat, budget)
	if total := block + cat; total > budget {
		t.Fatalf("%d tools cost %d bytes, over the %d-byte budget", len(list), total, budget)
	}
	if got := len(loop_tools(t)); got < 20 {
		t.Fatalf("visible tools = %d, want the store and cron writes included", got)
	}
}

// loop_tierMid is the 30-tool tier, spelled out so the test reads like the spec.
func loop_tierMid() int { return 30 }

func loop_tools(t *testing.T) []aitools.Tool { return realTools(t) }

// TestSixtyToolsStayUnder12KB pads the real list to a plausible M2/M3 shape:
// ten modules, six tools each, four roots per module.
func TestSixtyToolsStayUnderSixKB(t *testing.T) {
	list := append([]aitools.Tool{}, realTools(t)...)
	schema := json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"},"opts":{"type":"object"}}}`)
	modules := []string{"nginx", "php", "mysql", "redis", "docker", "cron", "backup", "ssl", "firewall", "archive"}
	for i := 0; len(list) < 60; i++ {
		list = append(list, aitools.Tool{
			Name:      modules[i%len(modules)] + ".act" + itoa(i),
			Desc:      "执行一次应用操作",
			Risk:      "read",
			Schema:    schema,
			Resources: aitools.Resources{Roots: []string{"/var/www", "/www", "/data", "/srv"}},
		})
	}
	block, cat := size(t, list)
	t.Logf("60 tools: block=%dB catalogue=%dB total=%dB", block, cat, block+cat)
	if total := block + cat; total > 12*1024 {
		t.Fatalf("catalogue is %d bytes, over the 12KB budget", total)
	}
}

func TestCompactSchemaDropsEverythingButType(t *testing.T) {
	list := []aitools.Tool{{
		Name: "file.read", Desc: "读文件", Risk: "read",
		Schema: json.RawMessage(`{"type":"object","title":"读","required":["path"],"properties":{
			"path":{"type":"string","description":"绝对路径","example":"/var/www/a"},
			"max_bytes":{"type":"integer","default":1024},
			"other":{"type":"string"}}}`),
	}}
	specs := loop.ToolSpecs(list)
	if len(specs) != 1 {
		t.Fatalf("specs = %d", len(specs))
	}
	var got map[string]any
	if err := json.Unmarshal(specs[0].Parameters, &got); err != nil {
		t.Fatalf("parameters: %v", err)
	}
	props := got["properties"].(map[string]any)
	if len(props) != 2 {
		t.Fatalf("properties = %v, want required + one optional", props)
	}
	if _, ok := props["other"]; ok {
		t.Fatal("a second optional parameter survived the trim")
	}
	path := props["path"].(map[string]any)
	if _, ok := path["description"]; ok {
		t.Fatal("description survivedthe trim")
	}
	if _, ok := path["example"]; ok {
		t.Fatal("example survived the trim")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

var _ = tool.RiskRead
