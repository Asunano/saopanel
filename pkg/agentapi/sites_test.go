package agentapi

import (
	"encoding/json"
	"testing"
	"time"
)

// The site DTO tags are the contract: a rename is a breaking change even though
// the type carries no behaviour. The golden strings pin the field names, their
// order and the two version spellings.

func TestSiteGolden(t *testing.T) {
	site := Site{
		ID: "blog", Name: "Blog", Domains: []string{"blog.example.com"},
		Root: "/opt/saopanel/www/blog", Runtime: "static", Listen: 80,
		Version: 4, ConfigVersion: 2,
		ETag:     `"site:blog:4"`,
		Template: "static", TemplateVersion: 1,
		TLS: true, ForceHTTPS: true, HSTS: false,
		PHPVersion: "", Upstream: "", Category: "默认分类",
		CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2026, 12, 4, 2, 54, 44, 0, time.UTC),
	}
	raw, err := json.Marshal(site)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"blog","name":"Blog","domains":["blog.example.com"],` +
		`"root":"/opt/saopanel/www/blog","runtime":"static","listen":80,` +
		`"version":4,"config_version":2,"etag":"\"site:blog:4\"",` +
		`"template":"static","template_version":1,"tls":true,"force_https":true,` +
		`"hsts":false,"php_version":"","upstream":"","category":"默认分类",` +
		`"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-04T02:54:44Z"}`
	if string(raw) != want {
		t.Fatalf("site drifted:\n got %s\nwant %s", raw, want)
	}
}

// A node with no sites must encode [] rather than null, P3a sends no
// next_cursor because there is no pagination yet, and the two layout
// directories are part of the list payload, not of an item.
func TestSiteListEmptyItemsAreArray(t *testing.T) {
	raw, err := json.Marshal(SiteList{
		Items:   []Site{},
		WebRoot: "/opt/saopanel/www",
		ConfDir: "/opt/saopanel/etc/nginx/sites",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"items":[],"has_more":false,` +
		`"web_root":"/opt/saopanel/www","conf_dir":"/opt/saopanel/etc/nginx/sites"}`
	if string(raw) != want {
		t.Fatalf("site list drifted: got %s, want %s", raw, want)
	}
}

// The version list carries the site's current configuration version next to the
// page, because the current row may be absent from a limited page. `current` is
// the same number Site.ConfigVersion carries, never the concurrency version.
func TestSiteVersionListGolden(t *testing.T) {
	raw, err := json.Marshal(SiteVersionList{Items: []SiteVersion{}, Current: 7})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"items":[],"has_more":false,"current":7}`; string(raw) != want {
		t.Fatalf("site version list drifted: got %s, want %s", raw, want)
	}
}
