package dockerctl

// The inspect environment projection. A shell inside a container sees the same
// environment, but the page is cached, logged and rendered in a browser tab, so
// the raw values never cross that boundary: the name is shown, the value only
// when neither the name nor its shape looks like a credential.

import (
	"strings"

	"saopanel/pkg/protocol"
)

const (
	// envValueMax bounds one projected value. A container may hold a multi-KiB
	// configuration blob; the page only needs the leading characters.
	envValueMax = 512
	// envCountMax bounds the projection. Docker has no environment limit, so
	// one container must not be able to inflate every inspect reply.
	envCountMax = 256
	// envMask replaces a secret and carries no length information.
	envMask = "******"
)

// envSecretWords are matched case-insensitively inside the variable name. They
// cover the credential vocabulary of the images the panel ships (databases,
// object stores, mail, payment, AI providers).
var envSecretWords = []string{
	"PASSWORD", "PASSWD", "PASSPHRASE", "SECRET", "TOKEN", "CREDENTIAL",
	"APIKEY", "API_KEY", "ACCESS_KEY", "ACCESSKEY", "PRIVATE_KEY", "PRIVATEKEY",
	"ENCRYPTION_KEY", "MASTER_KEY", "SIGNING_KEY", "SIGNATURE", "AUTH",
	"SESSION", "COOKIE", "DSN", "PWD",
}

// envSecretPrefixes are credential-shaped values under a harmless name: cloud
// access keys, provider API keys, chat-app bot tokens.
var envSecretPrefixes = []string{
	"AKIA", "ASIA", "AIza", "sk-", "ghp_", "gho_", "github_pat_", "xoxb-", "xoxp-",
}

// projectEnv turns Docker's KEY=VALUE list into the page's projection. Order is
// the image's declaration order, which keeps the page deterministic; duplicate
// names are kept because Docker keeps them.
func projectEnv(env []string) []protocol.DockerEnvVar {
	out := make([]protocol.DockerEnvVar, 0, len(env))
	for _, entry := range env {
		if len(out) >= envCountMax {
			break
		}
		name, value, _ := strings.Cut(entry, "=")
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		out = append(out, projectEnvVar(name, value))
	}
	return out
}

func projectEnvVar(name, value string) protocol.DockerEnvVar {
	item := protocol.DockerEnvVar{Name: name}
	switch {
	case value == "":
		// An empty value reveals nothing and must not look like a secret.
	case sensitiveEnvName(name) || sensitiveEnvValue(value):
		item.Value, item.Redacted = envMask, true
	default:
		item.Value = clipEnvValue(value)
		item.Truncated = len(value) > envValueMax
	}
	return item
}

// sensitiveEnvName reports whether a variable name names a credential. A name
// ending in KEY is one (SSH_KEY, GPG_KEY); the word list covers the rest.
func sensitiveEnvName(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	if strings.HasSuffix(upper, "KEY") {
		return true
	}
	for _, word := range envSecretWords {
		if strings.Contains(upper, word) {
			return true
		}
	}
	return false
}

// sensitiveEnvValue reports whether a value looks like a secret regardless of
// its name: a private key, a URL with userinfo, a JWT, or a provider key prefix.
func sensitiveEnvValue(value string) bool {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return false
	}
	if strings.HasPrefix(trimmed, "-----BEGIN") {
		return true
	}
	for _, prefix := range envSecretPrefixes {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	if looksLikeJWT(trimmed) {
		return true
	}
	return urlHasUserinfo(trimmed)
}

// urlHasUserinfo matches scheme://user:pass@host without parsing: a malformed
// URL must be masked too, and net/url would happily "accept" nonsense.
func urlHasUserinfo(value string) bool {
	scheme := strings.Index(value, "://")
	if scheme <= 0 {
		return false
	}
	rest := value[scheme+3:]
	at := strings.IndexByte(rest, '@')
	if at <= 0 {
		return false
	}
	return strings.IndexByte(rest[:at], ':') > 0
}

// looksLikeJWT matches the three base64url segments of a signed token: "eyJ"
// is base64 for `{"`, and a second and third segment make it a JWT whatever its
// length. A short token must be masked too, so there is no length floor.
func looksLikeJWT(value string) bool {
	return strings.HasPrefix(value, "eyJ") && strings.Count(value, ".") == 2
}

// clipEnvValue cuts a value at the bound without splitting a UTF-8 rune.
func clipEnvValue(value string) string {
	if len(value) <= envValueMax {
		return value
	}
	return strings.ToValidUTF8(value[:envValueMax], "")
}
