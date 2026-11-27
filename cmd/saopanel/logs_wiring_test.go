package main

import (
	"testing"

	sitemodel "saopanel/internal/site"
)

func TestLogsDepsKeepsTheSiteLogDirectory(t *testing.T) {
	b := &boot{dataDir: t.TempDir()}
	d := logsDepsFor(b)
	if d.SiteLogDir != sitemodel.DefaultLogDir() {
		t.Fatalf("SiteLogDir = %q, want %q", d.SiteLogDir, sitemodel.DefaultLogDir())
	}
}
