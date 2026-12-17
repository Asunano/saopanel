package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"saopanel/internal/core/installtasks"
)

type feedServer struct {
	mu      sync.Mutex
	payload []byte
	sig     []byte
	omitSig bool
	ts      *httptest.Server
}

func newFeedServer(t *testing.T, key ed25519.PrivateKey, m *Manifest) *feedServer {
	t.Helper()
	payload, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	fs := &feedServer{payload: payload, sig: ed25519.Sign(key, payload)}
	mux := http.NewServeMux()
	mux.HandleFunc("/versions.json", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		_, _ = w.Write(fs.payload)
	})
	mux.HandleFunc("/versions.json.sig", func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		if fs.omitSig {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(fs.sig)))
	})
	fs.ts = httptest.NewTLSServer(mux)
	t.Cleanup(fs.ts.Close)
	return fs
}

func (f *feedServer) set(payload []byte, sig []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.payload, f.sig = payload, sig
}

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Second)
	return c.t
}

func testService(t *testing.T, fs *feedServer, pub string, current string) (*Service, *testClock) {
	t.Helper()
	clock := &testClock{t: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	return New(Options{
		CurrentVersion: current,
		Arch:           "amd64",
		DataDir:        t.TempDir(),
		Settings: Settings{
			Enabled:       true,
			Channel:       "stable",
			URL:           fs.ts.URL + "/versions.json",
			PubKey:        pub,
			IntervalHours: 24,
		},
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		Client:      fs.ts.Client(),
		Now:         clock.now,
		ManualEvery: time.Millisecond,
	}), clock
}

func TestAutoInstallRequestsTheAvailableVersion(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("0.2.0", "amd64", "arm64")))
	svc, _ := testService(t, fs, pub, "0.1.0")
	st := svc.Settings()
	st.AutoInstall = true
	svc.ApplySettings(st)
	status, err := svc.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !status.Available {
		t.Fatalf("status = %+v", status)
	}
	raw, err := os.ReadFile(filepath.Join(svc.opts.DataDir, "state", "update.request"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) != 2 || lines[0] != "0.2.0" || lines[1] == "" {
		t.Fatalf("request = %q", raw)
	}
}

func TestRequestInstallWritesTheRootRequest(t *testing.T) {
	dir := t.TempDir()
	svc := New(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	taskID, err := svc.RequestInstall("0.2.0")
	if err != nil {
		t.Fatalf("RequestInstall: %v", err)
	}
	if taskID == "" {
		t.Fatal("RequestInstall returned an empty task id")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "state", "update.request"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(raw), "\n"), "\n")
	if len(lines) != 2 || lines[0] != "0.2.0" || lines[1] != taskID || taskID == "" {
		t.Fatalf("request = %q, taskID = %q", raw, taskID)
	}
	task, err := installtasks.New(dir).Get(taskID)
	if err != nil || task.Status != installtasks.StatusQueued || task.Target != "0.2.0" {
		t.Fatalf("queued task = %+v, err=%v", task, err)
	}
	if _, err := svc.RequestInstall("bad;version"); err == nil {
		t.Fatal("unsafe version accepted")
	}
}

func TestReconcileQueuedTaskFromOldUpdater(t *testing.T) {
	dir := t.TempDir()
	store := installtasks.New(dir)
	now := time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)
	id := installtasks.NewID("update", now)
	if err := store.Write(installtasks.Task{
		ID: id, Kind: installtasks.KindPanelUpdate, Target: "0.7.5",
		FromVersion: "0.7.4", NodeID: "panel", Status: installtasks.StatusQueued,
		CreatedAt: now.Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	svc := New(Options{CurrentVersion: "0.7.5", DataDir: dir, Now: func() time.Time { return now.Add(time.Minute) },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	svc.reconcileInstallTasks()
	got, err := store.Get(id)
	if err != nil || got.Status != installtasks.StatusSucceeded || got.Progress != 100 || got.ExitCode == nil || *got.ExitCode != 0 {
		t.Fatalf("reconciled = %+v, err=%v", got, err)
	}
	logs, _ := store.Logs(id, 10)
	if len(logs.Items) != 1 {
		t.Fatalf("reconcile log = %+v", logs.Items)
	}
}

func keyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, base64.StdEncoding.EncodeToString(pub)
}

func TestCheckNowFindsNewerRelease(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("0.2.0", "amd64", "arm64")))
	svc, _ := testService(t, fs, pub, "0.1.0")

	status, err := svc.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if !status.Available || status.Latest != "0.2.0" || status.Error != "" {
		t.Fatalf("status = %+v", status)
	}
	if status.UpgradeCommand != "sudo sp update --version 0.2.0" {
		t.Fatalf("command = %q", status.UpgradeCommand)
	}
	if _, err := os.Stat(filepath.Join(svc.opts.DataDir, "state", "update.json")); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
}

func TestSameVersionIsNotAnUpdate(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("1.0.0", "amd64")))
	svc, _ := testService(t, fs, pub, "1.0.0")
	status, err := svc.CheckNow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Available || status.Error != "" || status.Latest != "1.0.0" {
		t.Fatalf("status = %+v", status)
	}
}

func TestDowngradeIsBlocked(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("1.9.0", "amd64")))
	svc, _ := testService(t, fs, pub, "2.0.0")
	status, err := svc.CheckNow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.DowngradeBlocked || !strings.Contains(status.Error, "downgrade") {
		t.Fatalf("status = %+v", status)
	}
}

func TestChannelMismatchIsRejected(t *testing.T) {
	_, priv, pub := keyPair(t)
	m := feed(release("1.1.0", "amd64"))
	m.Channel = "beta"
	fs := newFeedServer(t, priv, m)
	svc, _ := testService(t, fs, pub, "1.0.0")
	status, err := svc.CheckNow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Error == "" || !strings.Contains(status.Error, "channel") {
		t.Fatalf("status = %+v", status)
	}
}

func TestBetaChannelSelectsBetaFeed(t *testing.T) {
	_, priv, pub := keyPair(t)
	m := feed(release("2.0.0", "amd64"))
	m.Channel = "beta"
	fs := newFeedServer(t, priv, m)
	svc, _ := testService(t, fs, pub, "1.9.0")
	svc.ApplySettings(Settings{
		Enabled: true, Channel: "beta", URL: fs.ts.URL + "/versions.json",
		PubKey: pub, IntervalHours: 24,
	})
	status, err := svc.CheckNow(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.Available || status.Channel != "beta" || status.Latest != "2.0.0" {
		t.Fatalf("beta status = %+v", status)
	}
}

func TestTamperedFeedKeepsLastResult(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("0.2.0", "amd64")))
	svc, _ := testService(t, fs, pub, "0.1.0")
	if _, err := svc.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	fs.mu.Lock()
	sig := fs.sig
	fs.mu.Unlock()
	fs.set([]byte(`{"version":1,"channel":"stable","versions":[]}`), sig)
	status, err := svc.CheckNow(context.Background())
	if err == nil {
		t.Fatal("tampered feed was accepted")
	}
	if status.Latest != "0.2.0" || !status.Available {
		t.Fatalf("last successful result was lost: %+v", status)
	}
	if status.Error == "" {
		t.Fatal("check error was not recorded")
	}
}

func TestMissingSignatureAndWrongKey(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("0.2.0", "amd64")))
	svc, _ := testService(t, fs, pub, "0.1.0")
	fs.omitSig = true
	if _, err := svc.CheckNow(context.Background()); err == nil {
		t.Fatal("missing signature was accepted")
	}
	fs.omitSig = false

	_, _, otherPub := keyPair(t)
	wrong, _ := testService(t, fs, otherPub, "0.1.0")
	if _, err := wrong.CheckNow(context.Background()); err == nil {
		t.Fatal("wrong public key was accepted")
	}
}

func TestDailyThrottleAndCachePersistence(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("0.2.0", "amd64")))
	svc, _ := testService(t, fs, pub, "0.1.0")
	if checked, err := svc.CheckIfDue(context.Background()); err != nil || !checked {
		t.Fatalf("first due check = %v/%v", checked, err)
	}
	if checked, err := svc.CheckIfDue(context.Background()); err != nil || checked {
		t.Fatalf("second due check = %v/%v", checked, err)
	}
	// A new process with the same data dir must still see the cached release.
	reloaded := New(Options{
		CurrentVersion: "0.1.0",
		Arch:           "amd64",
		DataDir:        svc.opts.DataDir,
		Settings:       svc.opts.Settings,
		Logger:         svc.opts.Logger,
		Client:         fs.ts.Client(),
	})
	status := reloaded.Status()
	if status.Latest != "0.2.0" || !status.Available {
		t.Fatalf("cache was not reloaded: %+v", status)
	}
}

func TestManualCheckRunsWhileAutoDisabled(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("0.2.0", "amd64")))
	svc, _ := testService(t, fs, pub, "0.1.0")
	st := svc.Settings()
	st.Enabled = false
	svc.ApplySettings(st)
	if checked, err := svc.CheckIfDue(context.Background()); err != nil || checked {
		t.Fatalf("background check with auto disabled = %v/%v", checked, err)
	}
	status, err := svc.CheckNow(context.Background())
	if err != nil {
		t.Fatalf("manual check with auto disabled: %v", err)
	}
	if !status.Available || status.Latest != "0.2.0" || status.Enabled {
		t.Fatalf("manual status = %+v", status)
	}
}

func TestManualRateLimit(t *testing.T) {
	_, priv, pub := keyPair(t)
	fs := newFeedServer(t, priv, feed(release("0.2.0", "amd64")))
	svc, _ := testService(t, fs, pub, "0.1.0")
	svc.opts.ManualEvery = time.Hour
	if _, err := svc.CheckNow(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckNow(context.Background()); err != ErrRateLimited {
		t.Fatalf("second manual check = %v, want ErrRateLimited", err)
	}
}
