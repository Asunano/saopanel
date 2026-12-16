package nodehub

// Home-node tests: explicit selection, validation and the single-node
// auto-select. The hub-level projection of home is in registry_hub_test.go.

import (
	"context"
	"errors"
	"testing"
)

func TestRegistryHomeSetClearAndValidation(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	for _, id := range []string{"node-1", "node-2"} {
		if _, err := reg.AttachHello(ctx, testHello(id, id), "127.0.0.1"); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := reg.HomeID(); ok {
		t.Fatal("fresh registry reported a home node")
	}
	if err := reg.SetHome(ctx, "node-1"); err != nil {
		t.Fatalf("set home: %v", err)
	}
	if id, ok := reg.HomeID(); !ok || id != "node-1" {
		t.Fatalf("home = %q/%v, want node-1", id, ok)
	}
	if err := reg.SetHome(ctx, "ghost"); !errors.Is(err, ErrNodeNotFound) {
		t.Fatalf("set unknown home = %v, want ErrNodeNotFound", err)
	}
	if err := reg.SetHome(ctx, ""); err != nil {
		t.Fatalf("clear home: %v", err)
	}
	if _, ok := reg.HomeID(); ok {
		t.Fatal("home not cleared")
	}
	if err := reg.SetHome(ctx, "node-2"); err != nil {
		t.Fatal(err)
	}
	if err := reg.Retire(ctx, "node-2"); err != nil {
		t.Fatal(err)
	}
	if id, ok := reg.HomeID(); ok {
		t.Fatalf("retired home %q still reported as home", id)
	}
	if err := reg.SetHome(ctx, "node-2"); !errors.Is(err, ErrNodeRetired) {
		t.Fatalf("set retired home = %v, want ErrNodeRetired", err)
	}
}

func TestRegistryAutoHomeOnlyWithOneNode(t *testing.T) {
	reg, _, _ := newTestRegistry(t)
	ctx := context.Background()
	if _, err := reg.AttachHello(ctx, testHello("node-1", "web-1"), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if id, ok := reg.HomeID(); ok {
		t.Fatalf("AttachHello alone set home to %q; the hub decides", id)
	}
	if !reg.MaybeAutoHome(ctx, "node-1") {
		t.Fatal("single node did not become home")
	}
	if id, ok := reg.HomeID(); !ok || id != "node-1" {
		t.Fatalf("home = %q/%v, want node-1", id, ok)
	}

	// Two placeholder rows: never guess, even after one of them says Hello.
	reg2, _, _ := newTestRegistry(t)
	if _, err := reg2.Create(ctx, CreateInput{NodeID: "a", Name: "a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg2.Create(ctx, CreateInput{NodeID: "b", Name: "b"}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg2.AttachHello(ctx, testHello("a", "a"), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if reg2.MaybeAutoHome(ctx, "a") {
		t.Fatal("two nodes must not auto-select a home")
	}
	if _, ok := reg2.HomeID(); ok {
		t.Fatal("home was guessed with two nodes")
	}
}
