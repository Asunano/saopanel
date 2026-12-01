package site

// The tool surface: names, risk, the compatibility alias, and the schemas the
// model has to fit into its context.

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"saopanel/internal/core/approval"
	sitemodel "saopanel/internal/site"
	"saopanel/pkg/tool"
)

func toolByName(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, candidate := range m.Tools() {
		if candidate.Name == name {
			return candidate
		}
	}
	t.Fatalf("tool %q is missing", name)
	return tool.Tool{}
}

func callTool(t *testing.T, m *Module, name string, input any) (any, error) {
	t.Helper()
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal %s input: %v", name, err)
	}
	return toolByName(t, m, name).Call(context.Background(), raw)
}

func TestTheToolListHasTheWriteTools(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	list := m.Tools()
	names := make([]string, 0, len(list))
	for _, one := range list {
		names = append(names, one.Name)
	}
	for _, want := range []string{
		"site.create", "site.update", "site.restore", "site.trash.restore", "site.apply",
		"site.backup_create", "site.backup_list", "site.backup_restore",
		"site.conflicts", "site.nginx_test", "site.logs_top", "site.reload",
	} {
		if !slices.Contains(names, want) {
			t.Fatalf("tool %q is missing from %v", want, names)
		}
	}
	if len(list) != 22 {
		t.Fatalf("tools = %d, want the site, version, trash, SSL, backup and diagnostics capabilities", len(list))
	}
}

func TestTheToolRisksAreRight(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	want := map[string]tool.Risk{
		"site.list":           tool.RiskRead,
		"site.get":            tool.RiskRead,
		"site.preview":        tool.RiskRead,
		"site.versions":       tool.RiskRead,
		"site.trash.list":     tool.RiskRead,
		"site.apply":          tool.RiskWrite,
		"site.create":         tool.RiskWrite,
		"site.update":         tool.RiskWrite,
		"site.restore":        tool.RiskWrite,
		"site.trash.restore":  tool.RiskWrite,
		"site.delete":         tool.RiskDestructive,
		"site.ssl.status":     tool.RiskRead,
		"site.ssl.issue":      tool.RiskWrite,
		"site.ssl.renew":      tool.RiskWrite,
		"site.ssl.settings":   tool.RiskWrite,
		"site.backup_create":  tool.RiskWrite,
		"site.backup_list":    tool.RiskRead,
		"site.backup_restore": tool.RiskDestructive,
		"site.conflicts":      tool.RiskRead,
		"site.nginx_test":     tool.RiskRead,
		"site.logs_top":       tool.RiskRead,
		"site.reload":         tool.RiskWrite,
	}
	for name, risk := range want {
		if got := toolByName(t, m, name).Risk; got != risk {
			t.Fatalf("%s risk = %s, want %s", name, got, risk)
		}
	}
}

func TestTheOldApplyToolStillWorks(t *testing.T) {
	m, st, _, _, _, node := newChangeModule(t)
	input := sitemodel.Site{ID: "blog", Domains: []string{"example.com"}}
	if _, err := callTool(t, m, "site.apply", input); err != nil {
		t.Fatalf("site.apply: %v", err)
	}
	if _, err := st.Get(context.Background(), "blog"); err != nil {
		t.Fatalf("site.apply did not create the site: %v", err)
	}
	if node.count("site.apply") != 1 {
		t.Fatalf("site.apply calls = %d, want 1", node.count("site.apply"))
	}
}

func TestTheApplyAliasAndCreateAgree(t *testing.T) {
	alias, aliasStore, _, _, _, aliasNode := newChangeModule(t)
	create, createStore, _, _, _, createNode := newChangeModule(t)
	input := sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}}

	if _, err := callTool(t, alias, "site.apply", input); err != nil {
		t.Fatalf("site.apply: %v", err)
	}
	if _, err := callTool(t, create, "site.create", input); err != nil {
		t.Fatalf("site.create: %v", err)
	}
	a, err := aliasStore.Get(context.Background(), "blog")
	if err != nil {
		t.Fatalf("read alias site: %v", err)
	}
	b, err := createStore.Get(context.Background(), "blog")
	if err != nil {
		t.Fatalf("read created site: %v", err)
	}
	if a.ID != b.ID || a.Name != b.Name || a.Root != b.Root ||
		a.Runtime != b.Runtime || a.Listen != b.Listen ||
		!slices.Equal(a.Domains, b.Domains) {
		t.Fatalf("the alias and create disagree: %+v vs %+v", a, b)
	}
	if len(aliasNode.confs) != 1 || len(createNode.confs) != 1 ||
		aliasNode.confs[0] != createNode.confs[0] {
		t.Fatal("the alias and create rendered different configurations")
	}

	if _, err := callTool(t, create, "site.create", input); codeOf(err) != CodeSiteExists {
		t.Fatalf("second create code = %q, want %q (err=%v)", codeOf(err), CodeSiteExists, err)
	}
	missing, _, _, _, _, _ := newChangeModule(t)
	if _, err := callTool(t, missing, "site.update", input); codeOf(err) != CodeSiteNotFound {
		t.Fatalf("update of a missing site code = %q, want %q (err=%v)",
			codeOf(err), CodeSiteNotFound, err)
	}
}

func TestTheToolSchemasAreWithinBudget(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	total := 0
	for _, one := range m.Tools() {
		if !json.Valid(one.Schema) {
			t.Fatalf("%s has an invalid schema", one.Name)
		}
		if size := len(one.Schema); size > 1024 {
			t.Fatalf("%s schema is %d bytes, over the 1024-byte budget", one.Name, size)
		} else {
			total += size
		}
	}
	if total > 6144 {
		t.Fatalf("site schemas cost %d bytes, over the 6144-byte budget", total)
	}
}

func TestToolChangesCarryTheApprovalID(t *testing.T) {
	m, _, versions, _, _, _ := newChangeModule(t)
	input := sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}}
	if _, err := callTool(t, m, "site.create", input); err != nil {
		t.Fatalf("site.create: %v", err)
	}

	input.Name = "博客二"
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal site.update input: %v", err)
	}
	ctx := approval.WithID(context.Background(), "ap_t6")
	if _, err := toolByName(t, m, "site.update").Call(ctx, raw); err != nil {
		t.Fatalf("site.update: %v", err)
	}

	rows := versions.rows["blog"]
	var got sitemodel.Version
	for version, row := range rows {
		if version > got.Version {
			got = row
		}
	}
	if got.ApprovalID != "ap_t6" {
		t.Fatalf("approval_id = %q, want ap_t6", got.ApprovalID)
	}
	if got.Actor != "ai" || got.Tool != "site.update" {
		t.Fatalf("actor/tool = %q/%q, want ai/site.update", got.Actor, got.Tool)
	}
}

func TestToolUpdateReturnsTheVersionTheListReportsCurrent(t *testing.T) {
	m, _, _, _, _, _ := newChangeModule(t)
	input := sitemodel.Site{ID: "blog", Name: "博客", Domains: []string{"example.com"}}
	if _, err := callTool(t, m, "site.create", input); err != nil {
		t.Fatalf("site.create: %v", err)
	}

	input.Name = "博客二"
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("marshal site.update input: %v", err)
	}
	out, err := toolByName(t, m, "site.update").Call(context.Background(), raw)
	if err != nil {
		t.Fatalf("site.update: %v", err)
	}
	payload, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("site.update result type = %T, want map[string]any", out)
	}
	updated, ok := payload["site"].(sitemodel.Site)
	if !ok {
		t.Fatalf("site.update payload site type = %T, want site.Site", payload["site"])
	}
	list, err := m.Versions(context.Background(), input.ID)
	if err != nil {
		t.Fatalf("read version list: %v", err)
	}
	if updated.Version != list.Current {
		t.Fatalf("tool returned version %d, version list current is %d", updated.Version, list.Current)
	}
}
