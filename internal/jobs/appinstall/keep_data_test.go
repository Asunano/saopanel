package appinstall

// P9-2 M-5: an uninstall's keep_data choice. The manifest still owns the
// removal list; keep_data only skips paths inside the app's data tree, and the
// unit and version tree are always removed.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallKeepDataPreservesTheDataTree(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	m := appAt(h, "1.2.3")
	data := h.inst.appDataDir(m.ID)
	tree := h.versionDir(m)
	unit := h.inst.UnitPath(unitName(m))
	m.Uninstall.Remove = []string{tree, unit}
	for _, dir := range []string{filepath.Dir(tree), data} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(data, "users.ibd"), []byte("rows"), 0o600); err != nil {
		t.Fatalf("write data: %v", err)
	}
	if err := os.WriteFile(unit, []byte("[Unit]\n"), 0o644); err != nil {
		t.Fatalf("write unit: %v", err)
	}

	if err := h.inst.UninstallWithOptions(context.Background(), m,
		UninstallOptions{KeepData: true}, nil); err != nil {
		t.Fatalf("uninstall keep_data: %v", err)
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatalf("data tree was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(data, "users.ibd")); err != nil {
		t.Fatalf("data file was removed: %v", err)
	}
	if _, err := os.Stat(tree); !os.IsNotExist(err) {
		t.Fatalf("version tree survived: %v", err)
	}
	if _, err := os.Stat(unit); !os.IsNotExist(err) {
		t.Fatalf("unit survived: %v", err)
	}
}

func TestUninstallWithoutKeepDataDeletesTheDataTree(t *testing.T) {
	h := newHarness(t, &fakeEnv{arch: "amd64"})
	m := appAt(h, "1.2.3")
	data := h.inst.appDataDir(m.ID)
	m.Uninstall.Remove = []string{h.versionDir(m), h.inst.UnitPath(unitName(m))}
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatalf("mkdir data: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(h.versionDir(m)), 0o755); err != nil {
		t.Fatalf("mkdir apps: %v", err)
	}

	if err := h.inst.UninstallWithOptions(context.Background(), m,
		UninstallOptions{KeepData: false, DeleteData: true}, nil); err != nil {
		t.Fatalf("uninstall delete data: %v", err)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("data tree survived an explicit delete: %v", err)
	}
}
