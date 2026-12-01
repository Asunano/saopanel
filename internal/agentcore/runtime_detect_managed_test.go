package agentcore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"saopanel/internal/paths"
)

// A managed database package: the manifest's executable (sbin/<entry>, a
// wrapper that exports the package's LD_LIBRARY_PATH) is the binary, the
// manifest's version is the version, and nothing is executed. The raw
// rootfs binary exists too and would fail on the host linker; it must lose.
func TestRuntimeDetectManagedDatabaseUsesEntryWrapperAndManifest(t *testing.T) {
	cases := []struct {
		appID, entry, raw, version string
		spec                       func(paths.Layout) runtimeSpec
	}{
		{"postgresql", "postgres", "rootfs/usr/libexec/postgresql16/postgres", "16.14", postgresRuntimeSpec},
		{"mariadb", "mariadb", "rootfs/usr/libexec-mariadb/mariadbd", "10.11.18", mariadbRuntimeSpec},
	}
	for _, tc := range cases {
		t.Run(tc.appID, func(t *testing.T) {
			root := t.TempDir()
			current := paths.Under(root).AppCurrent(tc.appID)
			entry := filepath.Join(current, "sbin", tc.entry)
			raw := filepath.Join(current, filepath.FromSlash(tc.raw))
			for _, bin := range []string{entry, raw} {
				if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			writePackageManifest(t, current, tc.appID, tc.version)
			runner := &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
				t.Errorf("a managed package was executed: %s %v", name, args)
				return nil, nil, os.ErrNotExist
			}}
			detector := &runtimeDetector{
				root: root, runner: runner, systemdDir: filepath.Join(t.TempDir(), "missing"),
				specs: []runtimeSpec{tc.spec(paths.Under(root))},
			}
			out, err := detector.Detect(context.Background())
			if err != nil || len(out.Runtimes) != 1 {
				t.Fatalf("detect = %+v err=%v", out, err)
			}
			got := out.Runtimes[0]
			if !got.Available || !got.ManagedByPanel || got.Binary != entry ||
				got.Version != tc.version || got.VersionCode != "managed" {
				t.Fatalf("status = %+v", got)
			}
			if len(runner.calls) != 0 {
				t.Fatalf("calls = %+v", runner.calls)
			}
		})
	}
}

// A host binary listed ahead of the package path must not win once the
// panel manages the runtime: the serving binary is the package's.
func TestRuntimeDetectManagedIgnoresHostBinary(t *testing.T) {
	root := t.TempDir()
	hostBin := filepath.Join(root, "host", "postgres")
	if err := os.MkdirAll(filepath.Dir(hostBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	current := paths.Under(root).AppCurrent("postgresql")
	entry := filepath.Join(current, "sbin", "postgres")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePackageManifest(t, current, "postgresql", "16.14")
	runner := &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
		t.Errorf("a managed package or host binary was executed: %s %v", name, args)
		return nil, nil, os.ErrNotExist
	}}
	detector := &runtimeDetector{
		root: root, runner: runner, systemdDir: filepath.Join(t.TempDir(), "missing"),
		specs: []runtimeSpec{{
			Name: "postgresql", AppID: "postgresql",
			Binaries: runtimeBinarySet{Paths: []string{hostBin, entry}, Args: []string{"--version"}},
		}},
	}
	out, err := detector.Detect(context.Background())
	if err != nil || len(out.Runtimes) != 1 {
		t.Fatalf("detect = %+v err=%v", out, err)
	}
	if got := out.Runtimes[0]; !got.Available || got.Binary != entry || got.Version != "16.14" {
		t.Fatalf("status = %+v", got)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("calls = %+v", runner.calls)
	}
}

// A managed package whose manifest is missing or unreadable is still
// available and managed; only the version is unknown.
func TestRuntimeDetectManagedWithoutManifest(t *testing.T) {
	root := t.TempDir()
	current := paths.Under(root).AppCurrent("redis")
	entry := filepath.Join(current, "sbin", "redis")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
		t.Errorf("a managed package was executed: %s %v", name, args)
		return nil, nil, os.ErrNotExist
	}}
	detector := &runtimeDetector{
		root: root, runner: runner, systemdDir: filepath.Join(t.TempDir(), "missing"),
		specs: []runtimeSpec{redisRuntimeSpec(paths.Under(root))},
	}
	out, err := detector.Detect(context.Background())
	if err != nil || len(out.Runtimes) != 1 {
		t.Fatalf("detect = %+v err=%v", out, err)
	}
	if got := out.Runtimes[0]; !got.Available || !got.ManagedByPanel || got.Binary != entry ||
		got.Version != "" || got.VersionCode != "managed" {
		t.Fatalf("status = %+v", got)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("calls = %+v", runner.calls)
	}
}

// A runtime the panel did not install is still probed the old way.
func TestRuntimeDetectUnmanagedStillProbes(t *testing.T) {
	root := t.TempDir()
	hostBin := filepath.Join(root, "host", "postgres")
	if err := os.MkdirAll(filepath.Dir(hostBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRuntimeRunner{fn: func(name string, args []string) ([]byte, []byte, error) {
		if name == hostBin && strings.Join(args, " ") == "--version" {
			return []byte("postgres (PostgreSQL) 16.14\n"), nil, nil
		}
		t.Errorf("unexpected probe %s %v", name, args)
		return nil, nil, os.ErrNotExist
	}}
	detector := &runtimeDetector{
		root: root, runner: runner, systemdDir: filepath.Join(t.TempDir(), "missing"),
		specs: []runtimeSpec{{
			Name: "postgresql", AppID: "postgresql",
			Binaries: runtimeBinarySet{Paths: []string{hostBin}, Args: []string{"--version"}},
		}},
	}
	out, err := detector.Detect(context.Background())
	if err != nil || len(out.Runtimes) != 1 {
		t.Fatalf("detect = %+v err=%v", out, err)
	}
	if got := out.Runtimes[0]; !got.Available || got.ManagedByPanel || got.Binary != hostBin ||
		got.Version != "postgres (PostgreSQL) 16.14" || got.VersionCode != "" {
		t.Fatalf("status = %+v", got)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("calls = %+v", runner.calls)
	}
}

// Every spec's first package path is the manifest's executable, so a
// managed package reports the wrapper that really runs, not a raw binary
// the agent's environment cannot load.
func TestRuntimeSpecsListTheManifestEntryPoints(t *testing.T) {
	root := t.TempDir()
	want := map[string]string{
		"nginx": "sbin/nginx", "php-fpm": "sbin/php-fpm", "mariadb": "sbin/mariadb",
		"postgresql": "sbin/postgres", "redis": "sbin/redis",
	}
	seen := map[string]bool{}
	for _, spec := range runtimeSpecs(root) {
		current := paths.Under(root).AppCurrent(spec.AppID)
		entry, wantEntry := "", want[spec.AppID]
		if wantEntry == "" {
			t.Fatalf("spec %q has no manifest entry in this test", spec.AppID)
		}
		for _, path := range spec.Binaries.Paths {
			if underPath(path, current) {
				entry = filepath.ToSlash(strings.TrimPrefix(path, current+"/"))
				break
			}
		}
		if entry != wantEntry {
			t.Errorf("%s: first package path = %q, want %q", spec.AppID, entry, wantEntry)
		}
		seen[spec.AppID] = true
	}
	if len(seen) != len(want) {
		t.Fatalf("specs = %v, want %v", seen, want)
	}
}

func TestPackageVersionRejectsForeignOrMalformedManifest(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.json")
	if got := packageVersion(path, "postgresql"); got != "" {
		t.Fatalf("missing manifest = %q", got)
	}
	cases := map[string]string{
		`{"id":"mariadb","version":"16.14"}`:               "",
		`{"id":"postgresql"}`:                              "",
		`{"id":"postgresql","version":""}`:                 "",
		`{"id":"postgresql","version":"16.14\nrm -rf /"}`:  "",
		`{"id":"postgresql","version":"16.14"}`:            "16.14",
		`{"id":"postgresql","version":"10.11.18-MariaDB"}`: "10.11.18-MariaDB",
	}
	for raw, want := range cases {
		if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := packageVersion(path, "postgresql"); got != want {
			t.Errorf("packageVersion(%s) = %q, want %q", raw, got, want)
		}
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, []byte(`{"id":"postgresql","version":"16.14"}`+strings.Repeat(" ", 17<<10)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := packageVersion(big, "postgresql"); got != "" {
		t.Fatalf("oversized manifest = %q", got)
	}
}

func TestUnderPath(t *testing.T) {
	dir := filepath.Join(string(filepath.Separator), "opt", "saopanel")
	for path, want := range map[string]bool{
		filepath.Join(dir, "apps", "x", "current", "sbin", "x"): true,
		filepath.Join(dir, "etc", "nginx", "saopanel.conf"):     true,
		dir:                 false,
		dir + "-other/file": false,
		filepath.Join(string(filepath.Separator), "opt", "saopanel2", "x"): false,
	} {
		if got := underPath(path, dir); got != want {
			t.Errorf("underPath(%q, %q) = %v, want %v", path, dir, got, want)
		}
	}
}
