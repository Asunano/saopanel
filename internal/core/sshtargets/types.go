// Package sshtargets owns the administrator's external SSH endpoints: the
// encrypted credential, the confirmed host key and the SSH terminal sessions
// the panel opens to them.
//
// A target is deliberately not a node. A node runs the agent and is reachable
// through the tunnel; an ssh target is an ordinary SSH server the panel dials
// itself with golang.org/x/crypto/ssh. Keeping the two models apart means the
// node roster never advertises a machine that has no agent, and the panel never
// sends an SSH password to an agent.
package sshtargets

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// AuthType is the closed set of credential kinds.
type AuthType string

const (
	AuthPassword AuthType = "password"
	AuthKey      AuthType = "key"
)

const (
	// DefaultPort is OpenSSH's port, used when the request omits one.
	DefaultPort = 22
	// MaxSecretBytes bounds a password or private key. A pasted private key is
	// a few KiB; a larger value is a file, not a credential.
	MaxSecretBytes = 64 << 10
	MaxNameBytes   = 128
	MaxHostBytes   = 255
	MaxUserBytes   = 64
	MaxKnownHosts  = 64 << 10
)

var (
	// ErrNotFound is an unknown target id.
	ErrNotFound = errors.New("ssh target not found")
	// ErrNameExists is a duplicate display name (the unique index).
	ErrNameExists = errors.New("ssh target name already exists")
	// ErrHostKeyUnconfirmed means known_hosts is empty: the operator has not
	// accepted the server fingerprint yet.
	ErrHostKeyUnconfirmed = errors.New("ssh target host key is not confirmed")
	// ErrHostKeyMismatch means the presented key is not the confirmed one.
	ErrHostKeyMismatch = errors.New("ssh target host key does not match known_hosts")
	// ErrUnreachable is a failure before authentication (DNS, connect, KEX).
	ErrUnreachable = errors.New("ssh target is not reachable")
	// ErrAuthFailed is the server rejecting the configured credential.
	ErrAuthFailed = errors.New("ssh target rejected the credential")
	// ErrLimit means the target already has the maximum live sessions.
	ErrLimit = errors.New("ssh target already has the maximum number of sessions")
	// ErrTicketInvalid is an unknown, expired or already-spent terminal ticket.
	ErrTicketInvalid = errors.New("ssh terminal ticket is invalid")
	// ErrKeyMissing means targets exist but the encryption key file is gone.
	// The service refuses to generate a replacement, which would silently
	// orphan every stored credential.
	ErrKeyMissing = errors.New("ssh target credential key is missing")
)

// FieldError is a validation failure with the request field that caused it.
type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

func fieldErr(field, msg string) error { return &FieldError{Field: field, Message: msg} }

// Input is the create/update request. Secret is password or private key,
// depending on AuthType. An empty Secret on update keeps the stored credential;
// on create it is required.
type Input struct {
	Name       string
	Host       string
	Port       int
	User       string
	AuthType   AuthType
	Secret     string
	KnownHosts string
	ProxyJump  string
}

// Target is one stored row. SecretCipher is the sealed credential: it is never
// marshalled and never returned to a caller outside this package.
type Target struct {
	ID           string
	Name         string
	Host         string
	Port         int
	User         string
	AuthType     AuthType
	SecretCipher string
	KnownHosts   string
	ProxyJump    string
	CreatedBy    string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	LastUsedAt   time.Time
}

// View is the API/UI shape: no credential, only has_secret plus the public
// host-key fingerprint the operator can compare.
type View struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	User            string `json:"user"`
	AuthType        string `json:"auth_type"`
	HasSecret       bool   `json:"has_secret"`
	KnownHosts      string `json:"known_hosts"`
	HostFingerprint string `json:"host_fingerprint"`
	ProxyJump       string `json:"proxy_jump"`
	CreatedBy       string `json:"created_by"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
	LastUsedAt      string `json:"last_used_at,omitempty"`
}

// ProbeResult is what a host-key probe answers.
type ProbeResult struct {
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Fingerprint      string `json:"fingerprint"`
	KnownHostsLine   string `json:"known_hosts_line"`
	AlreadyConfirmed bool   `json:"already_confirmed"`
}

// View renders the public half of a target.
func (t Target) View() View {
	v := View{
		ID: t.ID, Name: t.Name, Host: t.Host, Port: t.Port, User: t.User,
		AuthType: string(t.AuthType), HasSecret: t.SecretCipher != "",
		KnownHosts: t.KnownHosts, ProxyJump: t.ProxyJump, CreatedBy: t.CreatedBy,
		CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: t.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if !t.LastUsedAt.IsZero() {
		v.LastUsedAt = t.LastUsedAt.UTC().Format(time.RFC3339)
	}
	if fp, err := fingerprintOf(t.KnownHosts); err == nil {
		v.HostFingerprint = fp
	}
	return v
}

// Address is host:port with IPv6 bracketed correctly.
func (t Target) Address() string {
	return netJoinHostPort(t.Host, t.Port)
}

// Validate normalizes one input and returns the exact values to store.
//
// The credential is checked separately (it is only read when connecting or
// sealing), while every routing field is checked here so a bad row can never
// be written and then fail only on first use.
func Validate(in Input, creating bool) (Input, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = normalizeHost(in.Host)
	in.User = strings.TrimSpace(in.User)
	in.KnownHosts = strings.TrimSpace(in.KnownHosts)
	in.ProxyJump = strings.TrimSpace(in.ProxyJump)
	if in.Port == 0 {
		in.Port = DefaultPort
	}
	if err := validateName(in.Name); err != nil {
		return Input{}, err
	}
	if err := validateHost(in.Host); err != nil {
		return Input{}, err
	}
	if in.Port < 1 || in.Port > 65535 {
		return Input{}, fieldErr("port", "must be between 1 and 65535")
	}
	if err := validateUser(in.User); err != nil {
		return Input{}, err
	}
	if in.AuthType != AuthPassword && in.AuthType != AuthKey {
		return Input{}, fieldErr("auth_type", "must be password or key")
	}
	if creating && in.Secret == "" {
		return Input{}, fieldErr("secret", "a password or private key is required")
	}
	if len(in.Secret) > MaxSecretBytes {
		return Input{}, fieldErr("secret", "is larger than 64 KiB")
	}
	if in.KnownHosts != "" {
		if _, err := parseKnownHosts(in.KnownHosts); err != nil {
			return Input{}, fieldErr("known_hosts", "is not a valid known_hosts line")
		}
	}
	return in, nil
}

func validateName(name string) error {
	switch {
	case name == "":
		return fieldErr("name", "is required")
	case len(name) > MaxNameBytes:
		return fieldErr("name", "is longer than 128 bytes")
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fieldErr("name", "contains a control character")
		}
	}
	return nil
}

func validateHost(host string) error {
	switch {
	case host == "":
		return fieldErr("host", "is required")
	case len(host) > MaxHostBytes:
		return fieldErr("host", "is longer than 255 bytes")
	case strings.ContainsAny(host, " \t\r\n/\\@"):
		return fieldErr("host", "must be a hostname or IP, without a port, credentials or path")
	case net.ParseIP(host) == nil && strings.Contains(host, ":"):
		return fieldErr("host", "must be a hostname or IP, not host:port")
	}
	return nil
}

func validateUser(user string) error {
	switch {
	case user == "":
		return fieldErr("user", "is required")
	case len(user) > MaxUserBytes:
		return fieldErr("user", "is longer than 64 bytes")
	case strings.ContainsAny(user, " \t\r\n@:"):
		return fieldErr("user", "must not contain whitespace or @")
	}
	return nil
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	return host
}

func netJoinHostPort(host string, port int) string {
	return net.JoinHostPort(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"), strconv.Itoa(port))
}

// describeAddr is only for error messages; it never includes a credential.
func describeAddr(t Target) string {
	return fmt.Sprintf("%s@%s", t.User, t.Address())
}
