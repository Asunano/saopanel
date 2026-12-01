package database

import (
	"path/filepath"
	"testing"
)

func TestServerBackupDirChainIncludesParents(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	leaf := filepath.Join(root, "state", "backups", "databases", "managed", "appdb")
	chain, err := serverBackupDirChain(root, leaf)
	if err != nil {
		t.Fatalf("chain: %v", err)
	}
	if len(chain) != 6 || chain[0] != root || chain[len(chain)-1] != leaf {
		t.Fatalf("chain = %v", chain)
	}
	if _, err := serverBackupDirChain(root, filepath.Join(root, "..", "escape")); err == nil {
		t.Fatal("chain accepted a path outside its root")
	}
}

func TestServerBackupTraverseModeAddsGroupExecute(t *testing.T) {
	got := serverBackupModeWithGroupExec(0o700)
	if got.Perm() != 0o710 {
		t.Fatalf("traverse mode = %o, want 710", got.Perm())
	}
	if !serverBackupCanTraverse(got, 0, 1002, serverBackupUser{UID: 1001, GID: 1002}) {
		t.Fatal("group execute bit did not make the mode traversable for the target group")
	}
}
