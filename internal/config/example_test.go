package config

import "testing"

// TestDeployExampleParses pins the shipped example against the loader. A new
// key added to only one side is a startup failure for every fresh install, so
// the example is part of the configuration contract.
func TestDeployExampleParses(t *testing.T) {
	cfg, err := Load("../../deploy/config.example.yaml")
	if err != nil {
		t.Fatalf("deploy/config.example.yaml does not parse: %v", err)
	}
	if !cfg.LogLifecycleSettings("/tmp/log", "").Enabled {
		t.Fatal("example should enable the log lifecycle by default")
	}
	if cfg.SelfBackupSettings("/tmp/panel").At != "03:10" {
		t.Fatalf("example self_backup.at = %q", cfg.SelfBackupSettings("/tmp/panel").At)
	}
}
