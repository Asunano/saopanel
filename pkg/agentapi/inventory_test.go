package agentapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// The inventory tests pin the wire format, not behaviour: the panel's BFF
// decodes these exact keys, and §8.2's schema is additive-only.

func fullInventory() Inventory {
	return Inventory{
		NodeID:          "n_7f3a",
		AgentVersion:    "0.2.0",
		ProtocolVersion: 1,
		GeneratedAt:     fixedTime(),
		ETag:            `"inv:n_7f3a:88"`,
		Host: Host{
			Hostname:  "web-1",
			OS:        "linux",
			Arch:      "amd64",
			UptimeSec: 86400,
			CPU:       HostCPU{Model: "Example CPU", Cores: 4, UsagePct: 12.5},
			Mem:       HostMem{TotalKB: 2097152, UsedKB: 1048576, UsedPct: 50},
			Load:      HostLoad{One: 0.4, Five: 0.5, Fifteen: 0.6},
			Disk:      HostDisk{TotalKB: 41943040, UsedKB: 20971520, UsedPct: 50},
		},
		Counts: Counts{Sites: 3, Apps: 5, Databases: 2, CronTasks: 4, Services: 42, Containers: 7},
		Sites:  []SiteSummary{{ID: "blog"}},
		Apps:   []AppSummary{{ID: "nginx", State: "running"}},
		Services: &ServiceCounts{
			Systemd: true,
			Total:   42,
			Failed:  1,
		},
		Containers: &ContainerCounts{Total: 7, Running: 5, Stopped: 2},
		Warnings:   []Warning{{Code: WarningDatabaseNotMigrated, Message: "database inventory is not migrated yet"}},
	}
}

func TestInventoryGolden(t *testing.T) {
	raw := mustMarshal(t, fullInventory())
	want := `{"node_id":"n_7f3a","agent_version":"0.2.0","protocol_version":1,` +
		`"generated_at":"2026-12-04T02:54:44Z","etag":"\"inv:n_7f3a:88\"",` +
		`"host":{"hostname":"web-1","os":"linux","arch":"amd64","uptime_sec":86400,` +
		`"cpu":{"model":"Example CPU","cores":4,"usage_pct":12.5},` +
		`"mem":{"total_kb":2097152,"used_kb":1048576,"used_pct":50},` +
		`"load":{"one":0.4,"five":0.5,"fifteen":0.6},` +
		`"disk":{"total_kb":41943040,"used_kb":20971520,"used_pct":50}},` +
		`"counts":{"sites":3,"apps":5,"databases":2,"cron_tasks":4,"services":42,"containers":7},` +
		`"sites":[{"id":"blog"}],` +
		`"apps":[{"id":"nginx","state":"running"}],` +
		`"services":{"systemd":true,"total":42,"failed":1},` +
		`"containers":{"total":7,"running":5,"stopped":2},` +
		`"warnings":[{"code":"database_not_migrated","message":"database inventory is not migrated yet"}]}`
	if string(raw) != want {
		t.Fatalf("inventory drifted:\n got %s\nwant %s", raw, want)
	}
}

func TestInventoryMinimalOmitsOptionalSections(t *testing.T) {
	inv := Inventory{
		NodeID:          "n_7f3a",
		AgentVersion:    "0.2.0",
		ProtocolVersion: 1,
		GeneratedAt:     fixedTime(),
		ETag:            `"inv:n_7f3a:1"`,
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(mustMarshal(t, inv), &top); err != nil {
		t.Fatal(err)
	}
	want := []string{"node_id", "agent_version", "protocol_version", "generated_at", "etag", "host", "counts"}
	for _, key := range want {
		if _, ok := top[key]; !ok {
			t.Fatalf("inventory is missing %q", key)
		}
	}
	if len(top) != len(want) {
		t.Fatalf("inventory has unexpected keys: got %d, want %d", len(top), len(want))
	}
	for _, key := range []string{"sites", "apps", "services", "containers", "warnings"} {
		if _, ok := top[key]; ok {
			t.Fatalf("%q must be omitted when the section was not requested", key)
		}
	}

	// counts is always fully present, zeros included: a client must be able to
	// render every card without checking for keys.
	var counts map[string]json.RawMessage
	if err := json.Unmarshal(top["counts"], &counts); err != nil {
		t.Fatal(err)
	}
	wantCounts := []string{"sites", "apps", "databases", "cron_tasks", "services", "containers"}
	if len(counts) != len(wantCounts) {
		t.Fatalf("counts = %v", counts)
	}
	for _, key := range wantCounts {
		if string(counts[key]) != "0" {
			t.Fatalf("counts.%s = %s, want 0", key, counts[key])
		}
	}

	// host is a value, not a pointer: its dimensions are always published.
	var host map[string]json.RawMessage
	if err := json.Unmarshal(top["host"], &host); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"hostname", "os", "arch", "uptime_sec", "cpu", "mem", "load", "disk"} {
		if _, ok := host[key]; !ok {
			t.Fatalf("host is missing %q", key)
		}
	}
}

func TestWarningGolden(t *testing.T) {
	raw := mustMarshal(t, Warning{Code: "docker_unavailable", Message: "docker socket is not readable"})
	want := `{"code":"docker_unavailable","message":"docker socket is not readable"}`
	if string(raw) != want {
		t.Fatalf("warning drifted: got %s, want %s", raw, want)
	}
	withDetails := Warning{Code: "x", Message: "y", Details: map[string]any{"section": "containers"}}
	raw = mustMarshal(t, withDetails)
	if !strings.Contains(string(raw), `"details":{"section":"containers"}`) {
		t.Fatalf("details not serialised: %s", raw)
	}
}

func TestSiteAndAppSummaryOmitUnknownFields(t *testing.T) {
	// P1 derives only the id from the filesystem; the rest must stay absent
	// rather than be fabricated as "" / 0.
	raw := mustMarshal(t, SiteSummary{ID: "blog"})
	if string(raw) != `{"id":"blog"}` {
		t.Fatalf("site summary drifted: %s", raw)
	}
	raw = mustMarshal(t, AppSummary{ID: "nginx"})
	if string(raw) != `{"id":"nginx"}` {
		t.Fatalf("app summary drifted: %s", raw)
	}
}

func TestInventoryServiceAndContainerCountsGolden(t *testing.T) {
	raw := mustMarshal(t, &ServiceCounts{})
	if string(raw) != `{"systemd":false,"total":0,"failed":0}` {
		t.Fatalf("service counts drifted: %s", raw)
	}
	raw = mustMarshal(t, &ContainerCounts{})
	if string(raw) != `{"total":0,"running":0,"stopped":0}` {
		t.Fatalf("container counts drifted: %s", raw)
	}
}

// TestHostCPUStateFlags pins the additive fields that let a view distinguish
// "no sample yet" from "a short-window or carried-over value". Both are
// omitempty so the golden response above stays byte-identical.
func TestHostCPUStateFlags(t *testing.T) {
	cases := []struct {
		name string
		cpu  HostCPU
		want string
	}{
		{
			name: "warming up",
			cpu:  HostCPU{Model: "Example CPU", Cores: 2, WarmingUp: true},
			want: `{"model":"Example CPU","cores":2,"usage_pct":0,"warming_up":true}`,
		},
		{
			name: "estimated",
			cpu:  HostCPU{Model: "Example CPU", Cores: 2, UsagePct: 37.5, Estimated: true},
			want: `{"model":"Example CPU","cores":2,"usage_pct":37.5,"estimated":true}`,
		},
	}
	for _, tc := range cases {
		if got := string(mustMarshal(t, tc.cpu)); got != tc.want {
			t.Fatalf("%s: json = %s, want %s", tc.name, got, tc.want)
		}
	}
}
