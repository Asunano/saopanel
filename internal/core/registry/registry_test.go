package registry

import (
	"context"
	"testing"
)

type fakeModule struct{ name string }

func (f fakeModule) Name() string                { return f.name }
func (f fakeModule) Meta() Meta                  { return Meta{Title: f.name} }
func (f fakeModule) Depends() []string           { return nil }
func (f fakeModule) Register(*Registry) error    { return nil }
func (f fakeModule) Start(context.Context) error { return nil }
func (f fakeModule) Stop(context.Context) error  { return nil }

func TestRegisterKeepsOrderAndRejectsDuplicates(t *testing.T) {
	r := New()
	if err := r.Register(fakeModule{name: "dashboard"}); err != nil {
		t.Fatalf("register dashboard: %v", err)
	}
	if err := r.Register(fakeModule{name: "system"}); err != nil {
		t.Fatalf("register system: %v", err)
	}

	got, want := r.Names(), []string{"dashboard", "system"}
	if len(got) != len(want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names = %v, want %v", got, want)
		}
	}

	if err := r.Register(fakeModule{name: "dashboard"}); err == nil {
		t.Fatal("duplicate registration must fail")
	}
	if r.Len() != 2 {
		t.Fatalf("len = %d, want 2", r.Len())
	}
}

func TestRegisterRejectsEmptyName(t *testing.T) {
	if err := New().Register(fakeModule{}); err == nil {
		t.Fatal("empty module name must fail")
	}
}

func TestGet(t *testing.T) {
	r := New()
	if err := r.Register(fakeModule{name: "monitor"}); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.Get("monitor"); !ok || got.Name() != "monitor" {
		t.Fatalf("get monitor = %v, %v", got, ok)
	}
	if _, ok := r.Get("nope"); ok {
		t.Fatal("unknown module must not resolve")
	}
}
