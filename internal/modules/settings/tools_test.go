package settings

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	backuppkg "saopanel/internal/backup"
	"saopanel/internal/config"
	"saopanel/internal/core/registry"
	"saopanel/internal/storage"
	"saopanel/pkg/tool"
)

func testPanelLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func panelToolByName(t *testing.T, m *Module, name string) tool.Tool {
	t.Helper()
	for _, tl := range m.panelTools() {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("tool %s not found", name)
	return tool.Tool{}
}

func panelCode(err error) string {
	if err == nil {
		return ""
	}
	var coded interface{ Code() string }
	if errors.As(err, &coded) {
		return coded.Code()
	}
	return ""
}

func writePanelYAML(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "panel.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type fakeRemoteProvider struct {
	name      string
	items     []storage.Object
	stored    map[string][]byte
	putErr    error
	listErr   error
	deleteErr error
	deleted   []string
}

func newFakeRemoteProvider(items ...storage.Object) *fakeRemoteProvider {
	return &fakeRemoteProvider{name: "fake", items: items, stored: map[string][]byte{}}
}

func (f *fakeRemoteProvider) Name() string { return f.name }

func (f *fakeRemoteProvider) Put(_ context.Context, key string, r io.Reader, _ int64) error {
	if f.putErr != nil {
		return f.putErr
	}
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.stored[key] = body
	return nil
}

func (f *fakeRemoteProvider) Get(_ context.Context, key string, w io.Writer) error {
	body, ok := f.stored[key]
	if !ok {
		return storage.ErrNotFound
	}
	_, err := w.Write(body)
	return err
}

func (f *fakeRemoteProvider) Stat(context.Context, string) (storage.Object, error) {
	return storage.Object{}, storage.ErrNotConfigured
}

func (f *fakeRemoteProvider) List(context.Context, string) ([]storage.Object, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]storage.Object(nil), f.items...), nil
}

func (f *fakeRemoteProvider) Delete(_ context.Context, key string) error {
	f.deleted = append(f.deleted, key)
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.stored, key)
	return nil
}

func fakeRemoteModule(t *testing.T, p *fakeRemoteProvider) *Module {
	t.Helper()
	m := New(Deps{
		ConfigPath: filepath.Join(t.TempDir(), "panel.yaml"),
		Logger:     testPanelLogger(),
	})
	m.openRemoteFn = func() (*backuppkg.Remote, error) {
		return &backuppkg.Remote{Provider: p}, nil
	}
	return m
}

func TestPanelToolsRegistered(t *testing.T) {
	reg := registry.New()
	m := New(Deps{Logger: testPanelLogger()})
	if err := reg.Register(m); err != nil {
		t.Fatal(err)
	}
	want := map[string]tool.Risk{
		"panel.backup_remote.status":  tool.RiskRead,
		"panel.backup_remote.objects": tool.RiskRead,
		"panel.backup_remote.test":    tool.RiskWrite,
		"panel.update.status":         tool.RiskRead,
		"panel.update.check":          tool.RiskRead,
	}
	count := 0
	for _, name := range reg.ToolNames() {
		if strings.HasPrefix(name, "panel.") {
			count++
		}
	}
	if count != len(want) {
		t.Fatalf("panel tool count = %d, want %d", count, len(want))
	}
	for name, risk := range want {
		owner, tl, ok := reg.FindTool(name)
		if !ok {
			t.Fatalf("tool %s not registered", name)
		}
		if owner != "panel" || tl.Risk != risk || tl.Call == nil || tl.Timeout <= 0 {
			t.Fatalf("%s = owner %q risk %v timeout %v", name, owner, tl.Risk, tl.Timeout)
		}
	}
}

func TestPanelEmptyArgToolsValidate(t *testing.T) {
	m := New(Deps{Logger: testPanelLogger()})
	for _, name := range []string{
		"panel.backup_remote.status", "panel.backup_remote.test",
		"panel.update.status", "panel.update.check",
	} {
		tl := panelToolByName(t, m, name)
		if err := tl.Validate(json.RawMessage(`{"surprise":1}`)); err == nil {
			t.Fatalf("%s accepted an unknown arg", name)
		}
		if err := tl.Validate(nil); err != nil {
			t.Fatalf("%s rejected empty args: %v", name, err)
		}
	}
}

func TestPanelBackupStatusMasksSecrets(t *testing.T) {
	root := t.TempDir()
	body := `data_dir: ` + filepath.ToSlash(root) + `
backup:
  remote:
    provider: s3
    enabled: true
    s3:
      endpoint: https://s3.example.test
      region: us-east-1
      bucket: b
      access_key: AKIAINITIAL
      secret_key: SECRETINITIAL
      path_style: true
      prefix: panel
`
	m := New(Deps{ConfigPath: writePanelYAML(t, body), Logger: testPanelLogger()})
	tl := panelToolByName(t, m, "panel.backup_remote.status")
	got, err := tl.Call(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"AKIAINITIAL", "SECRETINITIAL"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("status leaked %s: %s", secret, encoded)
		}
	}
	view, ok := got.(config.RemoteBackupView)
	if !ok || view.Provider != "s3" || !view.Configured ||
		!view.S3.AccessKeySet || !view.S3.SecretKeySet {
		t.Fatalf("status = %#v", got)
	}
}

func TestPanelBackupStatusUnavailable(t *testing.T) {
	tl := panelToolByName(t, New(Deps{Logger: testPanelLogger()}), "panel.backup_remote.status")
	if _, err := tl.Call(context.Background(), nil); panelCode(err) != "settings_unavailable" {
		t.Fatalf("missing config path = %v", err)
	}
	m := New(Deps{ConfigPath: writePanelYAML(t, "backup: [\n"), Logger: testPanelLogger()})
	tl = panelToolByName(t, m, "panel.backup_remote.status")
	if _, err := tl.Call(context.Background(), nil); panelCode(err) != "settings_unavailable" {
		t.Fatalf("invalid config file = %v", err)
	}
}

func TestPanelBackupObjectsSortsAndTruncates(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	p := newFakeRemoteProvider(
		storage.Object{Key: "site/old.tar.gz", Modified: now.Add(-2 * time.Hour)},
		storage.Object{Key: "site/new.tar.gz", Modified: now},
		storage.Object{Key: "site/mid.tar.gz", Modified: now.Add(-time.Hour)},
	)
	m := fakeRemoteModule(t, p)
	tl := panelToolByName(t, m, "panel.backup_remote.objects")
	got, err := tl.Call(context.Background(), json.RawMessage(`{"prefix":"/site","limit":2}`))
	if err != nil {
		t.Fatal(err)
	}
	list, ok := got.(remoteObjectList)
	if !ok {
		t.Fatalf("list type = %T", got)
	}
	if list.Prefix != "site/" || list.Limit != 2 || list.Count != 2 ||
		list.Total != 3 || !list.Truncated {
		t.Fatalf("list = %+v", list)
	}
	if list.Objects[0].Key != "site/new.tar.gz" || list.Objects[1].Key != "site/mid.tar.gz" {
		t.Fatalf("order = %+v", list.Objects)
	}
	encoded, _ := json.Marshal(list)
	if strings.Contains(string(encoded), "http") || strings.Contains(string(encoded), "?") {
		t.Fatalf("list leaked a URL: %s", encoded)
	}
}

func TestPanelBackupObjectsValidation(t *testing.T) {
	m := fakeRemoteModule(t, newFakeRemoteProvider())
	tl := panelToolByName(t, m, "panel.backup_remote.objects")
	for _, tc := range []struct{ raw, code string }{
		{`{"prefix":"other/"}`, "invalid_prefix"},
		{`{"prefix":"../"}`, "invalid_prefix"},
		{`{"limit":0}`, "invalid_limit"},
		{`{"limit":201}`, "invalid_limit"},
		{`{"surprise":1}`, "invalid_args"},
	} {
		_, err := tl.Call(context.Background(), json.RawMessage(tc.raw))
		if panelCode(err) != tc.code {
			t.Fatalf("%s = %v, want %s", tc.raw, err, tc.code)
		}
	}
	got, err := tl.Call(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	list := got.(remoteObjectList)
	if list.Prefix != "site/" || list.Limit != 100 {
		t.Fatalf("defaults = %+v", list)
	}
}

func TestPanelBackupObjectsErrors(t *testing.T) {
	p := newFakeRemoteProvider()
	p.listErr = errors.New("list denied")
	tl := panelToolByName(t, fakeRemoteModule(t, p), "panel.backup_remote.objects")
	_, err := tl.Call(context.Background(), nil)
	if panelCode(err) != "remote_list_failed" || !strings.Contains(err.Error(), "list denied") {
		t.Fatalf("list error = %v", err)
	}

	tl = panelToolByName(t, New(Deps{Logger: testPanelLogger()}), "panel.backup_remote.objects")
	if _, err := tl.Call(context.Background(), nil); panelCode(err) != "settings_unavailable" {
		t.Fatalf("missing path = %v", err)
	}

	body := `data_dir: ` + filepath.ToSlash(t.TempDir()) + `
backup:
  remote:
    provider: local
    enabled: false
`
	m := New(Deps{ConfigPath: writePanelYAML(t, body), Logger: testPanelLogger()})
	tl = panelToolByName(t, m, "panel.backup_remote.objects")
	if _, err := tl.Call(context.Background(), nil); panelCode(err) != "remote_backup_disabled" {
		t.Fatalf("disabled remote = %v", err)
	}
}

func TestPanelBackupTestSuccess(t *testing.T) {
	p := newFakeRemoteProvider()
	m := fakeRemoteModule(t, p)
	tl := panelToolByName(t, m, "panel.backup_remote.test")
	if tl.Risk != tool.RiskWrite || tl.Idempotent {
		t.Fatalf("test tool risk = %v idempotent=%v", tl.Risk, tl.Idempotent)
	}
	got, err := tl.Call(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	res, ok := got.(map[string]any)
	if !ok || res["ok"] != true || res["provider"] != "fake" {
		t.Fatalf("result = %#v", got)
	}
	if len(p.deleted) != 1 || !strings.HasPrefix(p.deleted[0], "test/") ||
		!strings.HasSuffix(p.deleted[0], ".txt") {
		t.Fatalf("deleted = %+v", p.deleted)
	}
	if len(p.stored) != 0 {
		t.Fatalf("probe object was not removed: %+v", p.stored)
	}
}

func TestPanelBackupTestFailureAndSetupErrors(t *testing.T) {
	p := newFakeRemoteProvider()
	p.putErr = errors.New("bucket denied")
	tl := panelToolByName(t, fakeRemoteModule(t, p), "panel.backup_remote.test")
	_, err := tl.Call(context.Background(), nil)
	if panelCode(err) != "remote_backup_test_failed" ||
		!strings.Contains(err.Error(), "bucket denied") {
		t.Fatalf("put failure = %v", err)
	}

	tl = panelToolByName(t, New(Deps{Logger: testPanelLogger()}), "panel.backup_remote.test")
	if _, err := tl.Call(context.Background(), nil); panelCode(err) != "settings_unavailable" {
		t.Fatalf("missing path = %v", err)
	}

	m := New(Deps{ConfigPath: filepath.Join(t.TempDir(), "panel.yaml"), Logger: testPanelLogger()})
	m.openRemoteFn = func() (*backuppkg.Remote, error) { return nil, errRemoteDisabled }
	tl = panelToolByName(t, m, "panel.backup_remote.test")
	if _, err := tl.Call(context.Background(), nil); panelCode(err) != "remote_backup_disabled" {
		t.Fatalf("disabled remote = %v", err)
	}
}
