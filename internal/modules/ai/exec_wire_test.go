package ai

import (
	"testing"

	aihist "saopanel/internal/ai/history"
	"saopanel/internal/core/registry"
)

func TestExecAllowWiresIntoCmdRunPublishing(t *testing.T) {
	db, w := openHarnessStore(t, t.TempDir())
	hist, err := aihist.New(aihist.Options{DB: db.SQL(), Writer: w})
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New()
	if err := New(Deps{History: hist, ExecAllow: []string{"/usr/bin/stat"}}).Register(reg); err != nil {
		t.Fatal(err)
	}
	_, run, ok := reg.FindTool("cmd.run")
	if !ok {
		t.Fatal("cmd.run is not registered when Deps.ExecAllow is non-empty")
	}
	if !run.NoGrant || run.Risk.String() != "write" {
		t.Fatalf("cmd.run = noGrant=%v risk=%v", run.NoGrant, run.Risk)
	}
	if _, _, ok := reg.FindTool("cmd.diag"); !ok {
		t.Fatal("cmd.diag is not registered")
	}

	reg2 := registry.New()
	if err := New(Deps{History: hist}).Register(reg2); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := reg2.FindTool("cmd.run"); ok {
		t.Fatal("cmd.run is registered with an empty Deps.ExecAllow")
	}
	if _, _, ok := reg2.FindTool("cmd.diag"); !ok {
		t.Fatal("cmd.diag is missing with an empty Deps.ExecAllow")
	}
}
