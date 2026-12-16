// Package dockerregistry stores the private registries this panel uses.
//
// The password is write-only: it is sealed with AES-256-GCM before it touches
// SQLite, the API returns only has_password, and the agent never persists a
// credential. The key lives outside the database (state/secrets), so a copy of
// saopanel.db alone cannot decrypt it.
package dockerregistry

import (
	"errors"
	"time"
)

var (
	// ErrNotFound is a missing registry row.
	ErrNotFound = errors.New("registry not found")
	// ErrBuiltin refuses deleting or re-addressing the Docker Hub row.
	ErrBuiltin = errors.New("built-in registry cannot be removed or renamed")
	// ErrDuplicate is a URL that another row already owns.
	ErrDuplicate = errors.New("registry URL already exists")
	// ErrCiphertext is a stored password that cannot be opened with this key.
	ErrCiphertext = errors.New("registry password cannot be decrypted")
	// ErrInvalidURL is a URL outside host[:port].
	ErrInvalidURL = errors.New("registry URL must be host[:port]")
)

// View is the API/storage projection. It never carries a password; HasPassword
// says whether one is stored, and CredentialError explains an unusable key.
type View struct {
	ID              string     `json:"id"`
	URL             string     `json:"url"`
	Name            string     `json:"name"`
	Username        string     `json:"username"`
	HasPassword     bool       `json:"has_password"`
	Builtin         bool       `json:"builtin"`
	Insecure        bool       `json:"insecure"`
	CreatedAt       *time.Time `json:"created_at,omitempty"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
	LastUsedAt      *time.Time `json:"last_used_at,omitempty"`
	CredentialError string     `json:"credential_error,omitempty"`
}

// Entry is the storage record. SecretCipher is base64 ciphertext and never
// crosses the HTTP boundary.
type Entry struct {
	View
	SecretCipher string
	CreatedBy    string
}

// Input is one create or update. An empty Password means "keep the existing
// one"; the API page leaves it blank when the operator does not want to change
// it. Insecure is only set by an explicit http:// URL.
type Input struct {
	URL      string
	Name     string
	Username string
	Password string
	Insecure bool
	Actor    string
}

// Credential is a decrypted pair for one pull or push. It exists only in the
// panel process for the length of one request.
type Credential struct {
	Username string
	Password string
	Server   string
}
