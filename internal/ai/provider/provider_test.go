package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/store"
	"saopanel/internal/store/writer"
)

const (
	testKey    = "sk-live-ABCDEFGHIJKLMNOP1234"
	testLast4  = "1234"
	testDBName = "saopanel.db"
)

type harness struct {
	svc     *Service
	dbPath  string
	dataDir string
	cleanup func()
}

// newHarness builds a real SQLite database, a real single-writer queue and a
// temporary data dir: the encryption and the schema are what is under test, so
// faking either would test nothing.
func newHarness(t *testing.T) *harness {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, testDBName)
	db, err := store.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{Logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))})
	if err != nil {
		t.Fatalf("writer.Open: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	svc, err := New(Options{DB: db.SQL(), Writer: w, DataDir: dir,
		Logger: slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))})
	if err != nil {
		t.Fatalf("provider.New: %v", err)
	}
	ResetKeyCache()
	t.Cleanup(ResetKeyCache)
	h := &harness{svc: svc, dbPath: dbPath, dataDir: dir}
	h.cleanup = func() {
		cancel()
		w.Close()
		db.Close()
	}
	t.Cleanup(h.cleanup)
	return h
}

func (h *harness) reopen(t *testing.T) *Service {
	t.Helper()
	ResetKeyCache()
	db, err := store.Open(context.Background(), h.dbPath)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	w, err := writer.Open(db.SQL(), writer.Options{})
	if err != nil {
		t.Fatalf("writer.Open: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.Start(ctx)
	t.Cleanup(func() { cancel(); w.Close(); db.Close() })
	svc, err := New(Options{DB: db.SQL(), Writer: w, DataDir: h.dataDir})
	if err != nil {
		t.Fatalf("provider.New: %v", err)
	}
	return svc
}

func sample() Save {
	return Save{Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Model: "gpt-4o-mini", Key: testKey}
}

// TestSaveStoresCiphertext is the core claim: the database holds a ciphertext,
// the API holds a mask, and the plaintext appears nowhere.
func TestSaveStoresCiphertext(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.Masked != "sk-****"+testLast4 {
		t.Fatalf("masked = %q", saved.Masked)
	}
	if saved.KeyLast4 != testLast4 {
		t.Fatalf("last4 = %q", saved.KeyLast4)
	}

	var blob string
	if err := h.svc.db.QueryRow(`SELECT key_cipher FROM ai_providers WHERE id=?`, saved.ID).Scan(&blob); err != nil {
		t.Fatalf("read cipher: %v", err)
	}
	if blob == "" || strings.Contains(blob, testKey) || blob == testKey {
		t.Fatalf("key_cipher is not ciphertext: %q", blob)
	}
	if strings.Contains(blob, "sk-live") {
		t.Fatalf("ciphertext carries the key prefix: %q", blob)
	}
}

// TestPlaintextIsNowhereInTheDatabase is the acceptance grep, done on the files:
// the database and its WAL must not contain the key in the clear.
func TestPlaintextIsNowhereInTheDatabase(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.Save(context.Background(), sample()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	h.cleanup() // flush the WAL and close handles before reading the files
	for _, name := range []string{testDBName, testDBName + "-wal", testDBName + "-shm"} {
		raw, err := os.ReadFile(filepath.Join(h.dataDir, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			t.Fatalf("read %s: %v", name, err)
		}
		if bytes.Contains(raw, []byte(testKey)) {
			t.Fatalf("%s contains the plaintext key", name)
		}
	}
}

// TestRestartDecrypts: the key survives a restart because the master key is on
// disk, next to the database.
func TestRestartDecrypts(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	svc2 := h.reopen(t)
	got, err := svc2.Secret(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("Secret after restart: %v", err)
	}
	if got != testKey {
		t.Fatalf("secret = %q, want the stored key", got)
	}
}

// TestWrongMasterKeyFailsLoudly: a replaced key file must produce a clear
// error, not an empty secret.
func TestWrongMasterKeyFailsLoudly(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	path := filepath.Join(h.dataDir, "ai", "master.key")
	fresh := bytes.Repeat([]byte{0x42}, masterKeyBytes)
	if err := os.WriteFile(path, fresh, 0o600); err != nil {
		t.Fatalf("replace master key: %v", err)
	}
	svc2 := h.reopen(t)
	_, err = svc2.Secret(context.Background(), saved.ID)
	if err == nil {
		t.Fatal("a different master key must not decrypt the stored ciphertext")
	}
	if !strings.Contains(err.Error(), "master key") {
		t.Fatalf("error must name the master key: %v", err)
	}
}

// TestMasterKeyPermissions: 0600 file inside a 0700 directory, from creation.
func TestMasterKeyPermissions(t *testing.T) {
	dir := t.TempDir()
	if _, err := MasterKey(dir); err != nil {
		t.Fatalf("MasterKey: %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, "ai", "master.key"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("master.key mode = %v, want 0600", fi.Mode().Perm())
	}
	di, err := os.Stat(filepath.Join(dir, "ai"))
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if di.Mode().Perm() != 0o700 {
		t.Fatalf("ai dir mode = %v, want 0700", di.Mode().Perm())
	}
}

// TestSaveWithoutKeyKeepsTheStoredOne: editing the model name must not wipe the
// credential.
func TestSaveWithoutKeyKeepsTheStoredOne(t *testing.T) {
	h := newHarness(t)
	first, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	off := false
	second, err := h.svc.Save(context.Background(), Save{
		Kind: KindOpenAI, BaseURL: "https://api.example.com/v1", Model: "gpt-4o-mini",
		Enabled: &off,
	})
	if err != nil {
		t.Fatalf("Save without key: %v", err)
	}
	if second.ID != first.ID || second.KeyLast4 != testLast4 {
		t.Fatalf("upsert lost the credential: %+v", second)
	}
	if second.Enabled {
		t.Fatal("enabled=false was not stored")
	}
	secret, err := h.svc.Secret(context.Background(), second.ID)
	if err != nil || secret != testKey {
		t.Fatalf("secret = %q, %v", secret, err)
	}
}

// TestAuditNeverCarriesTheKey: the save event may name the provider, never the
// secret — the sink redacts, and the test proves the redaction covers this path.
func TestAuditNeverCarriesTheKey(t *testing.T) {
	h := newHarness(t)
	rec := &recorder{}
	audit.SetSink(rec)
	t.Cleanup(func() { audit.SetSink(nil) })

	if _, err := h.svc.Save(context.Background(), sample()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	payload := rec.String()
	if payload == "" {
		t.Fatal("no audit event was emitted")
	}
	if strings.Contains(payload, testKey) {
		t.Fatalf("audit line leaks the key: %s", payload)
	}
	if !strings.Contains(payload, "ai.provider_saved") || !strings.Contains(payload, testLast4) {
		t.Fatalf("audit line lost the useful fields: %s", payload)
	}
}

// recorder is a thread-safe Sink that keeps the events as JSON.
type recorder struct {
	mu   sync.Mutex
	data []byte
}

func (r *recorder) Emit(ctx context.Context, ev audit.Event) {
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.data = append(r.data, b...)
	r.data = append(r.data, '\n')
}

func (r *recorder) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.data)
}

// TestListAndGetAreMasked: no read path returns the secret.
func TestListAndGetAreMasked(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), sample())
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	list, err := h.svc.List(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
	one, err := h.svc.Get(context.Background(), saved.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	for _, p := range []Provider{list[0], one} {
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(b), testKey) || strings.Contains(string(b), "sk-live") {
			t.Fatalf("provider JSON leaks the key: %s", b)
		}
		if p.Masked != "sk-****"+testLast4 {
			t.Fatalf("masked = %q", p.Masked)
		}
	}
}

// TestKeylessProviderStoresNothing: ollama has no key, and Secret says so.
func TestKeylessProviderStoresNothing(t *testing.T) {
	h := newHarness(t)
	saved, err := h.svc.Save(context.Background(), Save{
		Kind: KindOllama, BaseURL: "http://127.0.0.1:11434", Model: "llama3",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.KeyLast4 != "" || saved.Masked != "" {
		t.Fatalf("keyless provider has a mask: %+v", saved)
	}
	secret, err := h.svc.Secret(context.Background(), saved.ID)
	if err != nil || secret != "" {
		t.Fatalf("Secret = %q, %v", secret, err)
	}
}

// TestValidationRejectsNonsense: a typo must fail here, not at the first call.
func TestValidationRejectsNonsense(t *testing.T) {
	h := newHarness(t)
	cases := []Save{
		{Kind: "openai"}, // no base_url
		{Kind: "openai", BaseURL: "api.example.com", Model: "m"}, // not a URL
		{Kind: "openai", BaseURL: "https://x", Model: ""},        // no model
		{Kind: "wat", BaseURL: "https://x", Model: "m"},          // unknown kind
	}
	for _, in := range cases {
		if _, err := h.svc.Save(context.Background(), in); err == nil {
			t.Fatalf("Save(%+v) accepted nonsense", in)
		}
	}
}
