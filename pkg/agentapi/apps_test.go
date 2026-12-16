package agentapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// These tests pin the app wire format, not behaviour: a tag or omission rule
// that changes here is a breaking change to the agent API (§2.4).

// TestAppGolden pins the full field set and the §7.6 split: app_version is the
// application version and version is the concurrency version in the etag.
func TestAppGolden(t *testing.T) {
	raw, err := json.Marshal(App{
		ID:           "nginx",
		AppVersion:   "1.27.0",
		Version:      4,
		ETag:         `"app:nginx:4"`,
		Build:        "b20261201",
		VersionDir:   "/opt/saopanel/apps/nginx/1.27.0",
		State:        "running",
		Unit:         "saopanel-nginx.service",
		Capabilities: []string{"config", "reload", "service"},
		Message:      "",
		UpdatedAt:    fixedTime(),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"nginx","app_version":"1.27.0","version":4,"etag":"\"app:nginx:4\"",` +
		`"build":"b20261201","version_dir":"/opt/saopanel/apps/nginx/1.27.0",` +
		`"state":"running","unit":"saopanel-nginx.service",` +
		`"capabilities":["config","reload","service"],"message":"",` +
		`"updated_at":"2026-12-04T02:54:44Z"}`
	if string(raw) != want {
		t.Fatalf("app drifted:\n got %s\nwant %s", raw, want)
	}
}

// A node with no installed apps must encode [] rather than null, and there is
// no cursor yet, so has_more is the only pagination signal.
func TestAppListEmptyItemsAreArray(t *testing.T) {
	raw, err := json.Marshal(AppList{Items: []App{}, HasMore: false})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"items":[],"has_more":false}`; string(raw) != want {
		t.Fatalf("empty app list drifted: got %s, want %s", raw, want)
	}
}

// An app whose manifest declared no capabilities sends an array, not null; the
// handler normalises a nil row list, so the empty slice is what a client sees.
func TestAppEmptyCapabilitiesEncodeAsArray(t *testing.T) {
	raw, err := json.Marshal(App{ID: "redis", Capabilities: []string{}, UpdatedAt: time.Time{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"capabilities":[]`) {
		t.Fatalf("capabilities encoding: got %s", raw)
	}
}

func TestDomainAppstore(t *testing.T) {
	if DomainAppstore != "appstore" {
		t.Fatalf("DomainAppstore = %q, want appstore", DomainAppstore)
	}
}
