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
	"saopanel/internal/store/writer"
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
// BaseURLValid is computed from BaseURL on every read, never stored: an old row
// cannot pretend to be usable because a flag was written once.
type Provider struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	BaseURL      string `json:"base_url"`
	Model        string `json:"model"`
	KeyLast4     string `json:"key_last4"`
	Masked       string `json:"key"` // "sk-****1234" or "" for a keyless provider
	Enabled      bool   `json:"enabled"`
	BaseURLValid bool   `json:"base_url_valid"`
	// Model request controls. Auto/empty means "leave it to the provider".
	Thinking        string `json:"thinking"`
	ReasoningEffort string `json:"reasoning_effort"`
	ContextTokens   int64  `json:"context_tokens"`
	MaxOutputTokens int64  `json:"max_output_tokens"`
}

// SettingsPatch changes only the fields a caller names. A nil patch preserves
// the stored settings, which is how "改 Key" avoids resetting the model knobs.
type SettingsPatch struct {
	Thinking        *string `json:"thinking"`
	ReasoningEffort *string `json:"reasoning_effort"`
	ContextTokens   *int64  `json:"context_tokens"`
	MaxOutputTokens *int64  `json:"max_output_tokens"`
}

// Save is the write request. Key is plaintext on the wire only; an empty Key
// keeps whatever is stored (so the UI can edit a model name without the key),
// and a keyless kind stores nothing.
type Save struct {
	ID       string
	Kind     string
	BaseURL  string
	Model    string
	Key      string
	Enabled  *bool
	Settings *SettingsPatch
}

// ErrKindUnsupported rejects a new anthropic (or unknown) row, and rejects
// enabling an existing one: telling a human to keep it disabled is the only
// repair this panel offers.
var ErrKindUnsupported = errors.New("provider: kind is unsupported; only disable or delete an existing row")

// KindSupported reports whether the loop can talk to this kind.
func KindSupported(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case KindOpenAI, KindOllama:
		return true
	default:
		return false
	}
}

// Execer is the single-writer queue (store/writer): provider writes take the
// same door as every other mutation so a busy panel cannot return SQLITE_BUSY.
// ExecGroup exists so "disable the others + write this one" is atomic.
type Execer interface {
	Exec(ctx context.Context, query string, args ...any) error
	ExecGroup(ctx context.Context, stmts []writer.Stmt) error
}

// Options configures a Service.
type Options struct {
	DB     *sql.DB
	Writer Execer
	// KeyPath is the master key file. The layout decides where it lives
	// (internal/paths), so this package never guesses a directory.
	KeyPath string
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
	if o.KeyPath == "" {
		return nil, errors.New("provider: key path is required")
	}
	hasCiphertext, err := storedCiphertexts(o.DB)
	if err != nil {
		return nil, err
	}
	// A database that holds ciphertexts must bring its own key: minting a new
	// one would silently orphan every stored credential, so the panel reports
	// the assistant as unavailable instead (08 §6 ⑥).
	key, err := loadKey(o.KeyPath, !hasCiphertext)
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

func validate(in Save) error {
	if in.BaseURL == "" {
		return errors.New("provider: base_url is required")
	}
	if !strings.HasPrefix(in.BaseURL, "http://") && !strings.HasPrefix(in.BaseURL, "https://") {
		return fmt.Errorf("provider: base_url %q must be an http(s) URL", in.BaseURL)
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

func emitSaved(ctx context.Context, p Provider, rawKey string) {
	audit.Emit(ctx, audit.Event{
		Event: "ai.provider_saved", Module: "ai",
		Extra: map[string]any{
			"provider_id": p.ID, "kind": p.Kind, "model": p.Model,
			"key_last4": p.KeyLast4, "key": rawKey, // redacted by the sink
		},
	})
}
