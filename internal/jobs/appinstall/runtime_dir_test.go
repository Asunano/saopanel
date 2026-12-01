//go:build linux

package appinstall

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"saopanel/internal/appstore/manifest"
)

func TestRuntimeDirectoryPathUsesRunDir(t *testing.T) {
	run := filepath.Join(t.TempDir(), "run", "saopanel")
	t.Setenv("SAOPANEL_RUN_DIR", run)

	got, err := runtimeDirectoryPath("saopanel/redis")
	if err != nil {
		t.Fatalf("runtimeDirectoryPath: %v", err)
	}
	if want := filepath.Join(run, "redis"); got != want {
		t.Fatalf("runtime path = %q, want %q", got, want)
	}
}

func TestEnsureAppRuntimeDirectoryOwnsAndModesRedisDir(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("chown/setgid runtime-directory test needs root")
	}
	run := filepath.Join(t.TempDir(), "run", "saopanel")
	t.Setenv("SAOPANEL_RUN_DIR", run)
	inst := &Installer{root: t.TempDir(), serviceUser: "root"}
	app := manifest.Manifest{
		ID: "redis",
		Runtime: manifest.Runtime{
			User: "root", Group: "root", RuntimeDirectory: "saopanel/redis",
		},
	}

	for range 2 {
		if err := inst.ensureAppRuntimeDirectory(app); err != nil {
			t.Fatalf("ensureAppRuntimeDirectory: %v", err)
		}
	}
	dir := filepath.Join(run, "redis")
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSetgid == 0 || fi.Mode().Perm() != 0o770 {
		t.Fatalf("mode = %v, want setgid 0770", fi.Mode())
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("stat type is not syscall.Stat_t")
	}
	u, err := user.Lookup("root")
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if int(st.Uid) != uid || int(st.Gid) != gid {
		t.Fatalf("owner = %d:%d, want %d:%d", st.Uid, st.Gid, uid, gid)
	}
}

func TestAmbientCapabilitiesMapsNetBindService(t *testing.T) {
	got := ambientCapabilities(manifest.Manifest{
		Runtime: manifest.Runtime{Capabilities: []string{"net_bind_service"}},
	})
	if len(got) != 1 || got[0] != 10 {
		t.Fatalf("ambient capabilities = %v, want [10]", got)
	}
}
