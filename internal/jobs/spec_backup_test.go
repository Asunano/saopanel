package jobs

import (
	"testing"

	"saopanel/pkg/protocol"
)

func TestBackupSpecValidation(t *testing.T) {
	create := Spec{Kind: KindSiteBackup, Backup: &protocol.BackupRun{
		ID: "b1", SiteID: "blog", SiteJSON: `{"id":"blog"}`,
		Root: "/www/blog", Archive: "/var/lib/saopanel/backups/blog/b1.tar.gz",
	}}
	if err := create.Validate(); err != nil {
		t.Fatalf("valid create rejected: %v", err)
	}
	restore := Spec{Kind: KindSiteRestore, Backup: &protocol.BackupRun{
		ID: "b1", SiteID: "blog", Archive: "/backups/b1.tar.gz", Staging: "/www/.stage",
	}}
	if err := restore.Validate(); err != nil {
		t.Fatalf("valid restore rejected: %v", err)
	}
	cases := map[string]Spec{
		"no payload": {Kind: KindSiteBackup},
		"no site":    {Kind: KindSiteBackup, Backup: &protocol.BackupRun{ID: "b1", SiteJSON: "{}"}},
		"no archive": {Kind: KindSiteRestore, Backup: &protocol.BackupRun{ID: "b1", SiteID: "blog", Staging: "/www/.stage"}},
		"relative":   {Kind: KindSiteRestore, Backup: &protocol.BackupRun{ID: "b1", SiteID: "blog", Archive: "b1.tar.gz", Staging: "/www/.stage"}},
		"escape":     {Kind: KindSiteRestore, Backup: &protocol.BackupRun{ID: "b1", SiteID: "blog", Archive: "/backups/../x", Staging: "/www/.stage"}},
	}
	for name, spec := range cases {
		if err := spec.Validate(); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
