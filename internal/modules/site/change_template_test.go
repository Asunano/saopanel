package site

// A request that omits template_version is an edit, not an upgrade.

import (
	"context"
	"testing"

	sitemodel "saopanel/internal/site"
)

// TestAnEditKeepsTheOldTemplateVersion: a v1 site stays on v1 unless
// something explicitly asks for the new shape.
func TestAnEditKeepsTheOldTemplateVersion(t *testing.T) {
	m, st, _, _, _, _ := newChangeModule(t)
	ctx := context.Background()
	if _, err := m.Change(ctx, ChangeInput{Site: sitemodel.Site{
		ID: "blog", Domains: []string{"example.com"}, TemplateVersion: 1,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Change(ctx, ChangeInput{Site: sitemodel.Site{
		ID: "blog", Name: "renamed", Domains: []string{"example.com"},
	}}); err != nil {
		t.Fatal(err)
	}
	got, err := st.Get(ctx, "blog")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "renamed" || got.TemplateVersion != 1 {
		t.Fatalf("edit changed the template: %+v", got)
	}
}
