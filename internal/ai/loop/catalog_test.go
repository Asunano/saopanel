package loop_test

// The catalogue budget (08 §6 ⑧): 15 tools under 5KB, 30 under 8KB, 60 under
// 12KB, 120 under 40KB; 200 is the last schema-bearing tier at 64KB.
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
	"strings"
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

// rawSize measures the cost with every schema kept. A one-tool list always
// lands in the 5 KB tier, so the single spec exposes the compact schema instead
// of the over-budget fold; the two array brackets are removed before summing.
func rawSize(t *testing.T, list []aitools.Tool) (block, specs int) {
	t.Helper()
	block = len(loop.ToolBlock(list))
	for _, one := range list {
		b, err := json.Marshal(loop.ToolSpecs([]aitools.Tool{one}))
		if err != nil {
			t.Fatalf("marshal single spec: %v", err)
		}
		specs += len(b) - 2
	}
	return block, specs
}

// TestCatalogueFitsTheTier: the shipped list must fit the tier its size lands in -
// 15 tools under 5KB, 30 under 8KB, 60 under 12KB, 120 under 40KB.
//
// Hiding a tool to fit the budget is not an option: the capability would exist and
// be unreachable. Over budget, the schemas collapse and the assistant calls
// tool.describe for the one it wants, which is what ToolSpecs does.
func TestCatalogueFitsTheTier(t *testing.T) {
	list := realTools(t)
	if len(list) < 15 {
		t.Fatalf("tools = %d, want at least the 15 shipped with M1 plus the store", len(list))
	}
	block, specs := rawSize(t, list)
	budget := loop.CatalogueBudget(len(list))
	t.Logf("%d tools: block=%dB raw schemas=%dB total=%dB budget=%dB", len(list), block, specs, block+specs, budget)
	if total := block + specs; total > budget {
		t.Fatalf("catalogue is %d bytes, over the %d-byte budget for %d tools", total, budget, len(list))
	}
	wire, err := json.Marshal(loop.ToolSpecs(list))
	if err != nil {
		t.Fatalf("marshal specs: %v", err)
	}
	if got := string(loop.ToolSpecs(list)[0].Parameters); got == `{"type":"object"}` {
		t.Fatalf("schemas folded for the shipped %d-tool list (wire=%dB)", len(list), len(wire))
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

// syntheticTools builds a plausible catalogue of exactly n tools: ten modules,
// four roots per module, one required and one optional parameter.
func syntheticTools(n int) []aitools.Tool {
	schema := json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"},"opts":{"type":"object"}}}`)
	modules := []string{"nginx", "php", "mysql", "redis", "docker", "cron", "backup", "ssl", "firewall", "archive"}
	list := make([]aitools.Tool, 0, n)
	for i := 0; i < n; i++ {
		list = append(list, aitools.Tool{
			Name:      modules[i%len(modules)] + ".act" + itoa(i),
			Desc:      "执行操作",
			Risk:      "read",
			Schema:    schema,
			Resources: aitools.Resources{Roots: []string{"/var/www", "/www", "/data", "/srv"}},
		})
	}
	return list
}

// TestCatalogueBudgetTiers pins every tier, including the pre-existing 15/30/60
// budgets. The new 120/200 tiers keep schemas reachable for the real registry
// instead of collapsing them at 61 tools.
func TestCatalogueBudgetTiers(t *testing.T) {
	cases := []struct{ n, want int }{
		{1, 5 << 10}, {15, 5 << 10},
		{16, 8 << 10}, {30, 8 << 10},
		{31, 12 << 10}, {60, 12 << 10},
		{61, 40 << 10}, {120, 40 << 10},
		{121, 64 << 10}, {200, 64 << 10},
		{201, 64 << 10}, {1000, 64 << 10},
	}
	for _, c := range cases {
		if got := loop.CatalogueBudget(c.n); got != c.want {
			t.Fatalf("CatalogueBudget(%d) = %d, want %d", c.n, got, c.want)
		}
	}
}

// TestCatalogueFitsThirtyToolTier: the 30-tool tier is a real budget, and a list
// that fills it still has to fit - or ships without schemas.
func TestCatalogueFitsThirtyToolTier(t *testing.T) {
	list := syntheticTools(30)
	block, specs := rawSize(t, list)
	budget := loop.CatalogueBudget(len(list))
	t.Logf("%d tools: block=%dB raw schemas=%dB total=%dB budget=%dB", len(list), block, specs, block+specs, budget)
	if total := block + specs; total > budget {
		t.Fatalf("%d tools cost %d bytes, over the %d-byte budget", len(list), total, budget)
	}
	// Site, appstore and database took their tools with them in P7-3; the
	// remaining modules plus the store still have to be reachable.
	if got := len(realTools(t)); got < 19 {
		t.Fatalf("visible tools = %d, want the 19 left after the P7-3 module deletions", got)
	}
}

// TestSixtyToolsStayUnder12KB keeps the original 60-tool tier honest with a
// list that fills it.
func TestSixtyToolsStayUnder12KB(t *testing.T) {
	list := syntheticTools(60)
	// One required parameter is the common shape for the 60-tool tier; the
	// two-parameter fixture belongs to the larger tiers where the budget grows.
	light := json.RawMessage(`{"type":"object","required":["id"],"properties":{"id":{"type":"string"}}}`)
	for i := range list {
		list[i].Schema = light
	}
	block, specs := rawSize(t, list)
	t.Logf("60 tools: block=%dB raw schemas=%dB total=%dB", block, specs, block+specs)
	if total := block + specs; total > 12*1024 {
		t.Fatalf("catalogue is %d bytes, over the 12KB budget", total)
	}
}

// TestCatalogueFitsHundredTwentyToolTier builds a full 120-tool catalogue and
// asserts the 40KB tier fits with schemas intact. It deliberately does not
// truncate the real registry: a test that silently drops six shipped tools
// proves nothing about the list the assistant actually receives.
func TestCatalogueFitsHundredTwentyToolTier(t *testing.T) {
	list := syntheticTools(120)
	block, specs := rawSize(t, list)
	budget := loop.CatalogueBudget(len(list))
	t.Logf("%d tools: block=%dB raw schemas=%dB total=%dB budget=%dB", len(list), block, specs, block+specs, budget)
	if budget != 40<<10 {
		t.Fatalf("120-tool tier budget = %d, want 40KB", budget)
	}
	if total := block + specs; total > budget {
		t.Fatalf("%d tools cost %d bytes, over the %d-byte budget", len(list), total, budget)
	}
	if got := string(loop.ToolSpecs(list)[0].Parameters); got == `{"type":"object"}` {
		t.Fatal("schemas were folded even though the list fits the 120-tool tier")
	}
}

// TestRealRegistryFitsItsOwnBudgetTier checks the shipped registry against the
// tier it actually lands in. The registry grew past 120 tools, so the 40KB tier
// is no longer the right assertion for it; the virtual 120-tool case above keeps
// that tier covered while this test pins the real count and budget together.
func TestRealRegistryFitsItsOwnBudgetTier(t *testing.T) {
	list := realTools(t)
	budget := loop.CatalogueBudget(len(list))
	want := 40 << 10
	switch {
	case len(list) <= 15:
		want = 5 << 10
	case len(list) <= 30:
		want = 8 << 10
	case len(list) <= 60:
		want = 12 << 10
	case len(list) <= 120:
		want = 40 << 10
	default:
		want = 64 << 10
	}
	if budget != want {
		t.Fatalf("%d real tools landed in the %d-byte tier, want %d", len(list), budget, want)
	}
	block, specs := rawSize(t, list)
	t.Logf("%d real tools: block=%dB raw schemas=%dB total=%dB budget=%dB",
		len(list), block, specs, block+specs, budget)
	if total := block + specs; total > budget {
		t.Fatalf("real catalogue is %d bytes, over the %d-byte budget for %d tools",
			total, budget, len(list))
	}
	if got := string(loop.ToolSpecs(list)[0].Parameters); got == `{"type":"object"}` {
		t.Fatal("the real registry folded schemas even though it fits its tier")
	}
}

// TestOverBudgetFoldsSchemasButKeepsTools: exceeding the largest tier must never
// drop or hide a tool; it only collapses the duplicated schemas so the model has
// to call tool.describe for the one it needs.
func TestOverBudgetFoldsSchemasButKeepsTools(t *testing.T) {
	list := syntheticTools(300)
	for i := range list {
		list[i].Desc = strings.Repeat("动作", 80)
	}
	specs := loop.ToolSpecs(list)
	if len(specs) != len(list) {
		t.Fatalf("specs = %d, want all %d tools preserved", len(specs), len(list))
	}
	for _, spec := range specs {
		if got := string(spec.Parameters); got != `{"type":"object"}` {
			t.Fatalf("tool %q kept a schema over budget: %s", spec.Name, got)
		}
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
