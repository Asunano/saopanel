package cron

// P9-2 M-4: the database_backup task type. The rules are the ids and the
// retention count; the target is resolved against the registry at run time.

import (
	"strings"
	"testing"
)

func TestNormalizeDatabaseBackup(t *testing.T) {
	got, err := NormalizeParams(Params{Type: string(TypeDatabaseBackup), DatabaseID: "app"})
	if err != nil {
		t.Fatalf("database id only: %v", err)
	}
	if got.Type != string(TypeDatabaseBackup) || got.DatabaseID != "app" ||
		got.Keep != DefaultKeep {
		t.Fatalf("normalized = %+v", got)
	}
	got, err = NormalizeParams(Params{Type: string(TypeDatabaseBackup), AppID: "mariadb", Keep: 3})
	if err != nil || got.AppID != "mariadb" || got.Keep != 3 {
		t.Fatalf("app id: %+v %v", got, err)
	}

	for name, p := range map[string]Params{
		"no target": {Type: string(TypeDatabaseBackup)},
		"slash id":  {Type: string(TypeDatabaseBackup), ServerID: "../etc"},
		"dotdot":    {Type: string(TypeDatabaseBackup), DatabaseID: ".."},
		"keep low":  {Type: string(TypeDatabaseBackup), DatabaseID: "app", Keep: -1},
		"keep high": {Type: string(TypeDatabaseBackup), DatabaseID: "app", Keep: 31},
	} {
		if _, err := NormalizeParams(p); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
	if _, err := NormalizeParams(Params{Type: string(TypeDatabaseBackup), DatabaseID: "app",
		Keep: 40}); err == nil || !strings.Contains(err.Error(), "keep") {
		t.Fatalf("keep error = %v", err)
	}
}

func TestDatabaseBackupIsAdvertised(t *testing.T) {
	found := false
	for _, typ := range TaskTypes {
		if typ == TypeDatabaseBackup {
			found = true
		}
	}
	if !found {
		t.Fatal("database_backup is not in TaskTypes")
	}
}
