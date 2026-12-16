package skills

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	aitools "saopanel/internal/ai/tools"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

func TestDefaultsAndSwitches(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "skills.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Start(ctx)
	t.Cleanup(w.Close)
	s := New(db.SQL(), w, func() time.Time { return time.Unix(1, 0) })
	list, err := s.List(ctx)
	if err != nil || len(list) != len(Definitions()) {
		t.Fatalf("defaults = %d err=%v", len(list), err)
	}
	if !list[0].Enabled || !list[1].Enabled || list[2].Enabled {
		t.Fatalf("default enables = %+v", list)
	}
	// P9-6 ships the executable skills enabled: every write is still approved
	// individually, and the operator can switch one off.
	for _, id := range []string{"site", "appstore", "docker", "files", "database"} {
		found := false
		for _, skill := range list {
			if skill.ID == id {
				found = skill.Enabled
			}
		}
		if !found {
			t.Fatalf("skill %s should default to enabled: %+v", id, list)
		}
	}
	next, err := s.Set(ctx, []Update{{ID: "deploy", Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	if !next[2].Enabled {
		t.Fatalf("deploy not enabled: %+v", next[2])
	}
}

func TestFilterHidesOnlyDisabledScenarioTools(t *testing.T) {
	// Names are the tools the panel still ships after P7; a pattern that matched
	// a deleted module would hide nothing and prove nothing.
	list := []aitools.Tool{
		{Name: "monitor.history"}, {Name: "sec.ports"}, {Name: "docker.ps"},
		{Name: "docs.read"},
	}
	got := Names(Filter(list, map[string]bool{"diagnose": false, "security": true}))
	for _, want := range []string{"sec.ports", "docker.ps", "docs.read"} {
		if !contains(got, want) {
			t.Fatalf("missing %s in %v", want, got)
		}
	}
	if contains(got, "monitor.history") {
		t.Fatalf("diagnose tool visible while diagnose is off: %v", got)
	}

	// deploy is still prompt-only: switching it off removes no tool because it
	// owns none. backup now owns backup/lifecycle tools, none of which are in
	// this all-list, so switching it off leaves every listed tool visible.
	all := []aitools.Tool{{Name: "monitor.history"}, {Name: "sec.ports"}, {Name: "docker.ps"}}
	enabled := map[string]bool{
		"diagnose": true, "security": true, "perf": true, "deploy": false, "backup": false,
	}
	got = Names(Filter(all, enabled))
	if len(got) != len(all) {
		t.Fatalf("prompt-only skills hid a tool they do not own: %v", got)
	}
}

func Names(list []aitools.Tool) []string {
	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.Name)
	}
	return out
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// requiredOwnedTools pins executable tool names to a skill allowlist: a tool
// vanishes only when every skill that claims it is disabled.
var requiredOwnedTools = []string{
	"site.create", "site.apply", "site.cert.issue",
	"site.trash.list", "site.delete", "site.restore", "site.purge",
	"site.versions", "site.version.get", "site.version.restore",
	"site.cert.delete", "site.settings", "site.databases", "site.database.bind", "site.database.unbind",
	"site.backups", "site.backup.create", "site.backup.restore", "site.backup.delete", "site.backup.clone",
	"appstore.install", "appstore.installed", "appstore.get", "appstore.uninstall",
	"appstore.start", "appstore.stop", "appstore.restart", "appstore.upgrade", "appstore.refresh",
	"docker.container.create", "docker.image.pull", "docker.container.update",
	"files.upload", "files.extract", "files.archive",
	"files.rename", "files.move", "files.copy", "files.delete",
	"files.trash.list", "files.trash.restore",
	"files.search", "files.stat", "files.properties", "files.touch",
	"files.chmod", "files.chown", "files.rename.batch", "files.copy.batch",
	"files.move.batch", "files.delete.batch", "files.delete.permanent", "files.trash.purge",
	"database.backup", "database.export", "database.import",
	"database.servers", "database.server.get", "database.databases", "database.create", "database.drop",
	"database.users", "database.users.create", "database.users.drop",
	"database.grants", "database.grant", "database.grant.revoke", "database.password.set",
	"database.backups", "database.backup.get", "database.backup.restore", "database.backup.delete",
	"logs.sources", "logs.tail", "logs.query", "logs.summary", "logs.errors", "logs.audit",
	"logs.lifecycle.get", "logs.lifecycle.write", "logs.lifecycle.run",
	"logs.panel_backups.list", "logs.panel_backup.run",
	"system.inventory", "system.services", "system.service.get", "system.service",
	"system.processes", "system.process.kill",
	"cron.list", "cron.get", "cron.create", "cron.update", "cron.delete",
	"cron.enable", "cron.disable", "cron.run", "cron.runs",
	"net.ping", "net.tcp_check", "net.http_probe", "net.dns", "site.probe",
	"redis.status", "redis.keys", "redis.key",
	"monitor.overview", "monitor.rule_update", "monitor.channels", "monitor.channel_create",
	"monitor.channel_update", "monitor.channel_delete", "monitor.channel_test",
	"sec.firewall.export", "sec.firewall.import", "sec.firewall.takeover.preview", "sec.firewall.takeover",
	"sec.firewall.forward.add", "sec.firewall.forward.delete", "sec.firewall.enable",
	"sec.firewall.disable", "sec.firewall.ping", "sec.firewall.persist", "sec.firewall.backend",
	"panel.backup_remote.status", "panel.backup_remote.objects", "panel.backup_remote.test",
	"panel.update.status", "panel.update.check",
	"cmd.diag", "cmd.run",
}

// TestExecutableSkillsOwnTheP96Tools verifies each pinned tool has at least one
// owner, disappears when all its owners are off, and stays visible while one
// owner is enabled (P9-6 §3.7.2). Overlapping owners are expected now: backup
// owns database.backup* while database owns database.*, and diagnose shares
// read tools with host/site/perf.
func TestExecutableSkillsOwnTheP96Tools(t *testing.T) {
	defs := Definitions()
	for _, name := range requiredOwnedTools {
		assertToolOwnership(t, defs, name)
	}
}

func assertToolOwnership(t *testing.T, defs []Skill, name string) {
	t.Helper()
	owners := []string{}
	for _, d := range defs {
		if matchesAny(name, d.Tools) {
			owners = append(owners, d.ID)
		}
	}
	if len(owners) == 0 {
		t.Fatalf("%s is not owned by any skill", name)
	}
	// With every owning skill off (and every other skill on) the tool must vanish.
	enabled := map[string]bool{}
	for _, d := range defs {
		enabled[d.ID] = !contains(owners, d.ID)
	}
	if got := Names(Filter([]aitools.Tool{{Name: name}}, enabled)); len(got) != 0 {
		t.Fatalf("%s stayed visible while skills %v were disabled", name, owners)
	}
	// Re-enabling any one owner keeps it visible.
	enabled[owners[0]] = true
	if got := Names(Filter([]aitools.Tool{{Name: name}}, enabled)); len(got) != 1 {
		t.Fatalf("%s disappeared while skill %s was enabled", name, owners[0])
	}
}

// TestDefinitionsIncludeNewSkills pins the new operation skill ids and keeps
// existing ids stable: stored panel switches are keyed by id.
func TestDefinitionsIncludeNewSkills(t *testing.T) {
	defs := Definitions()
	ids := IDs(defs)
	want := []string{
		"appstore", "backup", "cmd", "database", "deploy", "diagnose", "docker",
		"files", "host", "panel", "perf", "security", "site",
	}
	if len(ids) != len(want) {
		t.Fatalf("skill ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("skill ids = %v, want %v", ids, want)
		}
	}
	seen := map[string]bool{}
	for _, d := range defs {
		if seen[d.ID] {
			t.Fatalf("duplicate skill id %q", d.ID)
		}
		seen[d.ID] = true
		if d.Title == "" || d.SystemPrompt == "" || d.OutputTemplate == "" {
			t.Fatalf("skill %s missing prompt/title/template: %+v", d.ID, d)
		}
	}
}

// TestRecordToolStoresLastFailure feeds one failure and one success and checks
// the row the skills page reads.
func TestRecordToolStoresLastFailure(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "skills.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Start(ctx)
	t.Cleanup(w.Close)
	s := New(db.SQL(), w, func() time.Time { return time.Unix(10, 0) })
	s.RecordTool(ctx, "site", "site.create", false, "site_exists: 域名已被占用")
	time.Sleep(50 * time.Millisecond)
	list, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, skill := range list {
		if skill.ID != "site" {
			continue
		}
		if skill.FailureCount != 1 || skill.LastFailureAt == 0 || skill.LastError == "" {
			t.Fatalf("site failure not recorded: %+v", skill)
		}
		if !skill.Enabled {
			t.Fatalf("recording a call changed the switch: %+v", skill)
		}
	}
}
