// Package index implements the signed, hot-updatable application index.
//
// The index is deliberately small and boring: a versioned JSON document, one
// Ed25519 signature over its exact bytes, and one checksum per manifest. The
// manager verifies everything into a fresh generation before changing the
// directory the rest of the panel reads, so a failed refresh never leaves a
// half-updated catalogue behind.
package index

import (
	"crypto/ed25519"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	// EnvURL and EnvPublicKey are the only configuration switch for the signed
	// source. Leaving both unset keeps the packaged local manifests in use.
	EnvURL       = "SAOPANEL_APPSTORE_INDEX_URL"
	EnvPublicKey = "SAOPANEL_APPSTORE_INDEX_PUBKEY"

	// DefaultURL and DefaultPublicKey are the published Asunano/saopanel-apps
	// signed index served by jsDelivr. The installer bakes them into the agent
	// unit and cmd/agent also falls back to them when both env vars are empty,
	// so an upgrade whose running installer predates the unit change still
	// starts with the signed catalog instead of "unconfigured". Set
	// SAOPANEL_APPSTORE_INDEX_URL=local (or off) to stay local-only.
	DefaultURL       = "https://cdn.jsdelivr.net/gh/Asunano/saopanel-apps@master/index.json"
	DefaultPublicKey = "E6oDf+l5FlJpce2MW+RVsZ2qY5/dtjJUzJTmoeQe8+o="

	// Version is the only index format this release understands.
	Version = 1

	FileName      = "index.json"
	SignatureName = "index.json.sig"

	MaxIndexBytes     = 1 << 20
	MaxManifestBytes  = 512 << 10
	MaxSignatureBytes = 4 << 10
	MaxApps           = 200
)

// Error codes are stable: the SPA and tests branch on them, never on prose.
const (
	CodeUnconfigured     = "appstore_index_unconfigured"
	CodeConfigInvalid    = "appstore_index_config_invalid"
	CodeDownloadFailed   = "appstore_index_download_failed"
	CodeSignatureInvalid = "appstore_index_signature_invalid"
	CodeIndexInvalid     = "appstore_index_invalid"
	CodeManifestDownload = "appstore_manifest_download_failed"
	CodeManifestChecksum = "appstore_manifest_checksum_mismatch"
	CodeManifestInvalid  = "appstore_manifest_invalid"
	CodeCacheInvalid     = "appstore_index_cache_invalid"
	CodeCacheWriteFailed = "appstore_index_cache_write_failed"
)

// Index is the signed document. Field names are part of the wire contract.
type Index struct {
	Version     int       `json:"version"`
	GeneratedAt time.Time `json:"generated_at"`
	Apps        []App     `json:"apps"`
}

// App points at one manifest and commits to its exact bytes.
type App struct {
	ID       string `json:"id"`
	Manifest string `json:"manifest"`
	SHA256   string `json:"sha256"`
}

// Status is what the agent's GET /v1/apps/index returns and what the page
// renders through the BFF.
// Mode is "local", "signed" or "unconfigured".
type Status struct {
	Configured    bool   `json:"configured"`
	Mode          string `json:"mode"`
	Source        string `json:"source"`
	GeneratedAt   string `json:"generated_at"`
	LastRefreshAt string `json:"last_refresh_at"`
	LastError     string `json:"last_error"`
	LastErrorCode string `json:"last_error_code,omitempty"`
	ManifestCount int    `json:"manifest_count"`
	Cached        bool   `json:"cached"`
}

// Config wires a Manager. URL and PublicKey are normally read from the two
// environment variables above; CacheDir is injected by the module.
type Config struct {
	URL       string
	PublicKey string
	CacheDir  string
	Client    *http.Client
	Timeout   time.Duration
	Now       func() time.Time
	// MirrorMode reports the current GitHub download mode ("auto", "direct" or
	// "mirror"). Nil means auto; the agent wires this to its Welcome mode.
	MirrorMode func() string
	// Mirrors overrides the mirror prefixes for GitHub fallback. Nil uses the
	// official list; tests inject local httptest mirrors here.
	Mirrors []string
}

type sourceConfig struct {
	url        *url.URL
	key        ed25519.PublicKey
	source     string
	cacheDir   string
	mirrors    []string
	mirrorMode func() string
	err        *Error
}

type cacheMeta struct {
	Generation  string `json:"generation"`
	Source      string `json:"source"`
	GeneratedAt string `json:"generated_at"`
	RefreshedAt string `json:"refreshed_at"`
	Count       int    `json:"count"`
}

// Manager owns one cached index and serialises refreshes.
type Manager struct {
	cfg    sourceConfig
	client *http.Client
	log    *slog.Logger
	now    func() time.Time

	opMu sync.Mutex // load/refresh; active state below is guarded separately
	mu   sync.RWMutex

	loaded    bool
	activeDir string
	active    cacheMeta
	status    Status
}

// Error is a coded index failure.
type Error struct {
	ErrCode string
	Msg     string
	Err     error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.ErrCode + ": " + e.Msg + ": " + e.Err.Error()
	}
	return e.ErrCode + ": " + e.Msg
}

func (e *Error) Unwrap() error { return e.Err }

// Code lets the invoke dispatcher map the failure without importing this
// package's error type.
func (e *Error) Code() string { return e.ErrCode }

func coded(code, msg string, err error) *Error {
	return &Error{ErrCode: code, Msg: msg, Err: err}
}

// CodeOf returns the stable code of a coded error, or "internal".
func CodeOf(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.ErrCode
	}
	return "internal"
}

// Manager methods are split across manager.go, fetch.go, validate.go and
// cache.go. Keep this file to shared types so a reader can see the contract.
