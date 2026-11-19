// Package provider stores the BYOK credentials the assistant talks to the model
// with (08 §6 ①). It is the only place that knows a key, and the only place
// that keeps the plaintext: the Provider value handed to callers carries a
// masked key, so a careless log of the struct cannot leak one.
package provider

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"saopanel/internal/core/audit"
)

// Kinds of provider. Everything but anthropic speaks the OpenAI-compatible
// chat API; ollama is keyless.
const (
	KindOpenAI    = "openai"
	KindAnthropic = "anthropic"
	KindOllama    = "ollama"
)

// Provider is what a caller may see. It has no plaintext key field at all: the
// secret is reachable only through Service.Secret, by id, on purpose.
type Provider struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	BaseURL  string `json:"base_url"`
	Model    string `json:"model"`
	KeyLast4 string `json:"key_last4"`
	Masked   string `json:"key"` // "sk-****1234" or "" for a keyless provider
	Enabled  bool   `json:"enabled"`
}

// Save is the write request. Key is plaintext on the wire only; an empty Key
// keeps whatever is stored (so the UI can edit a model name without the key),
// and a keyless kind stores nothing.
type Save struct {
	ID      string
	Kind    string
	BaseURL string
	Model   string
	Key     string
	Enabled *bool
}

// Execer is the single-writer queue (store/writer): provider writes take the
// same door as every other mutation so a busy panel cannot return SQLITE_BUSY.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
}

// Options configures a Service.
type Options struct {
	DB      *sql.DB
	Writer  Execer
	DataDir string
	Logger  *slog.Logger
	Now     func() time.Time
}

// Service reads and writes ai_providers.
type Service struct {
	db  *sql.DB
	w   Execer
	key []byte
	log *slog.Logger
	now func() time.Time
}

// New loads (or creates) the master key and returns the service. It fails
// rather than start with a key it cannot use: a panel that cannot decrypt its
// providers must say so at startup.
func New(o Options) (*Service, error) {
	if o.DB == nil {
		return nil, errors.New("provider: DB is required")
	}
	if o.Writer == nil {
		return nil, errors.New("provider: writer is required")
	}
	if o.DataDir == "" {
		return nil, errors.New("provider: data dir is required")
	}
	hasCiphertext, err := storedCiphertexts(o.DB)
	if err != nil {
		return nil, err
	}
	// A database that holds ciphertexts must bring its own key: minting a new
	// one would silently orphan every stored credential, so the panel reports
	// the assistant as unavailable instead (08 §6 ⑥).
	key, err := loadKey(o.DataDir, !hasCiphertext)
	if err != nil {
		return nil, err
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	log := o.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Service{db: o.DB, w: o.Writer, key: key, log: log, now: now}, nil
}

// Save inserts or replaces the provider that names this kind+base_url+model.
func (s *Service) Save(ctx context.Context, in Save) (Provider, error) {
	in.Kind = strings.TrimSpace(strings.ToLower(in.Kind))
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.Model = strings.TrimSpace(in.Model)
	if err := validate(in); err != nil {
		return Provider{}, err
	}

	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = newID()
	}
	enabled := in.Enabled == nil || *in.Enabled

	cipherText, last, err := s.cipherFor(ctx, in)
	if err != nil {
		return Provider{}, err
	}
	now := s.now().UTC()
	// The upsert goes through the single writer: one mutation door, same as
	// approvals and the pipeline (01 §6 write-path discipline). A conflict on
	// (kind, base_url, model) keeps the row's original id, so the answer is
	// read back from the database rather than assumed from the request.
	err = s.w.Exec(ctx, `INSERT INTO ai_providers
		(id, kind, base_url, model, key_cipher, key_last4, enabled, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(kind, base_url, model) DO UPDATE SET
			key_cipher = excluded.key_cipher, key_last4 = excluded.key_last4,
			enabled = excluded.enabled, updated_at = excluded.updated_at`,
		id, in.Kind, in.BaseURL, in.Model, cipherText, last, boolInt(enabled), now.UnixMilli(), now.UnixMilli())
	if err != nil {
		return Provider{}, fmt.Errorf("provider: save: %w", err)
	}
	p, err := s.byEndpoint(ctx, in.Kind, in.BaseURL, in.Model)
	if err != nil {
		return Provider{}, err
	}
	audit.Emit(ctx, audit.Event{
		Event: "ai.provider_saved", Module: "ai",
		Extra: map[string]any{
			"provider_id": p.ID, "kind": p.Kind, "model": p.Model,
			"key_last4": p.KeyLast4, "key": in.Key, // redacted by the sink
		},
	})
	return p, nil
}

// storedCiphertexts reports whether any provider already has a key. A missing
// ai_providers table (fresh install before migrations) counts as none.
func storedCiphertexts(db *sql.DB) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM ai_providers WHERE key_cipher <> ''`).Scan(&n)
	if err != nil {
		if strings.Contains(err.Error(), "no such table") {
			return false, nil
		}
		return false, fmt.Errorf("provider: inspect stored keys: %w", err)
	}
	return n > 0, nil
}

// cipherFor decides what to store: a new key, the existing one, or nothing.
func (s *Service) cipherFor(ctx context.Context, in Save) (string, string, error) {
	if in.Key != "" {
		blob, err := seal(s.key, []byte(in.Key))
		if err != nil {
			return "", "", err
		}
		return blob, last4(in.Key), nil
	}
	// No new key: keep the stored ciphertext, and keep the row keyless when the
	// provider never had one.
	stored, last, err := s.cipherOf(ctx, in.Kind, in.BaseURL, in.Model)
	if err != nil {
		return "", "", err
	}
	return stored, last, nil
}

func (s *Service) cipherOf(ctx context.Context, kind, baseURL, model string) (string, string, error) {
	var blob, last string
	err := s.db.QueryRowContext(ctx,
		`SELECT key_cipher, key_last4 FROM ai_providers WHERE kind=? AND base_url=? AND model=?`,
		kind, baseURL, model).Scan(&blob, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("provider: read existing: %w", err)
	}
	return blob, last, nil
}

// List returns every provider, masked.
func (s *Service) List(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, base_url, model, key_last4, enabled
		FROM ai_providers ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("provider: list: %w", err)
	}
	defer rows.Close()
	var out []Provider
	for rows.Next() {
		var p Provider
		var on int
		if err := rows.Scan(&p.ID, &p.Kind, &p.BaseURL, &p.Model, &p.KeyLast4, &on); err != nil {
			return nil, fmt.Errorf("provider: scan: %w", err)
		}
		p.Enabled = on != 0
		p.Masked = Mask(p.KeyLast4)
		out = append(out, p)
	}
	return out, rows.Err()
}

// byEndpoint reads the row that names this endpoint, masked.
func (s *Service) byEndpoint(ctx context.Context, kind, baseURL, model string) (Provider, error) {
	var p Provider
	var on int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, kind, base_url, model, key_last4, enabled FROM ai_providers
		 WHERE kind=? AND base_url=? AND model=?`, kind, baseURL, model).
		Scan(&p.ID, &p.Kind, &p.BaseURL, &p.Model, &p.KeyLast4, &on)
	if err != nil {
		return Provider{}, fmt.Errorf("provider: read back: %w", err)
	}
	p.Enabled = on != 0
	p.Masked = Mask(p.KeyLast4)
	return p, nil
}

// Get returns one provider by id, masked.
func (s *Service) Get(ctx context.Context, id string) (Provider, error) {
	var p Provider
	var on int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, kind, base_url, model, key_last4, enabled FROM ai_providers WHERE id=?`, id).
		Scan(&p.ID, &p.Kind, &p.BaseURL, &p.Model, &p.KeyLast4, &on)
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, fmt.Errorf("provider: no provider %q", id)
	}
	if err != nil {
		return Provider{}, fmt.Errorf("provider: get: %w", err)
	}
	p.Enabled = on != 0
	p.Masked = Mask(p.KeyLast4)
	return p, nil
}

// Secret returns the plaintext key for one provider. It is the single call in
// the panel that produces a key, and every caller must keep it out of logs,
// responses and audit events.
func (s *Service) Secret(ctx context.Context, id string) (string, error) {
	var blob string
	err := s.db.QueryRowContext(ctx, `SELECT key_cipher FROM ai_providers WHERE id=?`, id).Scan(&blob)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("provider: no provider %q", id)
	}
	if err != nil {
		return "", fmt.Errorf("provider: secret: %w", err)
	}
	if blob == "" {
		return "", nil // keyless provider
	}
	return open(s.key, blob)
}

// Delete removes a provider. It exists for the settings page, not for the AI.
func (s *Service) Delete(ctx context.Context, id string) error {
	if err := s.w.Exec(ctx, "DELETE FROM ai_providers WHERE id=?", id); err != nil {
		return fmt.Errorf("provider: delete: %w", err)
	}
	audit.Emit(ctx, audit.Event{Event: "ai.provider_deleted", Module: "ai",
		Extra: map[string]any{"provider_id": id}})
	return nil
}

func validate(in Save) error {
	switch in.Kind {
	case KindOpenAI, KindAnthropic, KindOllama:
	case "":
		return errors.New("provider: kind is required (openai|anthropic|ollama)")
	default:
		return fmt.Errorf("provider: unknown kind %q", in.Kind)
	}
	if in.BaseURL == "" {
		return errors.New("provider: base_url is required")
	}
	if !strings.HasPrefix(in.BaseURL, "http://") && !strings.HasPrefix(in.BaseURL, "https://") {
		return fmt.Errorf("provider: base_url %q must be an http(s) URL", in.BaseURL)
	}
	if in.Model == "" {
		return errors.New("provider: model is required")
	}
	return nil
}

func newID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		// A predictable id is not a secret; a duplicate is a bug. Fall back to
		// the clock only if the kernel RNG is unusable.
		return "aip_" + time.Now().UTC().Format("20060102150405.000000000")
	}
	return "aip_" + hex.EncodeToString(b[:])
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
