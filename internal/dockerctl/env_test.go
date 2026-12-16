package dockerctl

// The environment projection is the only place a container's ENV may leave the
// agent. These tests pin the two masks (name-based and shape-based), the bounds,
// and the promise that a raw secret never appears in the projection.

import (
	"strings"
	"testing"

	"saopanel/pkg/protocol"
)

func envMap(items []protocol.DockerEnvVar) map[string]protocol.DockerEnvVar {
	out := map[string]protocol.DockerEnvVar{}
	for _, item := range items {
		out[item.Name] = item
	}
	return out
}

func TestProjectEnvMasksSensitiveNames(t *testing.T) {
	env := projectEnv([]string{
		"MYSQL_ROOT_PASSWORD=hunter2",
		"GITHUB_TOKEN=abc123",
		"SSH_KEY=base64blob",
		"OAUTH_CLIENT_SECRET=s3",
		"REDIS_PASSWORD=redispass",
	})
	for name, item := range envMap(env) {
		if item.Value != envMask || !item.Redacted {
			t.Fatalf("%s = %+v", name, item)
		}
	}
}

func TestProjectEnvShowsOrdinaryValues(t *testing.T) {
	env := envMap(projectEnv([]string{"PATH=/usr/bin:/bin", "LANG=en_US.UTF-8", "TZ=UTC"}))
	for _, name := range []string{"PATH", "LANG", "TZ"} {
		item, ok := env[name]
		if !ok || item.Redacted || item.Value == envMask || item.Value == "" {
			t.Fatalf("%s = %+v", name, item)
		}
	}
	if env["PATH"].Value != "/usr/bin:/bin" {
		t.Fatalf("PATH = %+v", env["PATH"])
	}
}

func TestProjectEnvMasksSecretShapedValues(t *testing.T) {
	cases := map[string]string{
		"PRIVATE_PEM":  "-----BEGIN RSA PRIVATE KEY-----\nMIIE...",
		"DB_URL":       "postgres://app:pw@db:5432/app",
		"SIGNED_BLOB":  "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0." + strings.Repeat("a", 40),
		"AWS_ID":       "AKIAIOSFODNN7EXAMPLE",
		"OPENAI_VALUE": "sk-proj-abcdefghijklmnop",
	}
	env := envMap(projectEnv([]string{
		"PRIVATE_PEM=" + cases["PRIVATE_PEM"],
		"DB_URL=" + cases["DB_URL"],
		"SIGNED_BLOB=" + cases["SIGNED_BLOB"],
		"AWS_ID=" + cases["AWS_ID"],
		"OPENAI_VALUE=" + cases["OPENAI_VALUE"],
	}))
	for name := range cases {
		if item := env[name]; !item.Redacted || item.Value != envMask {
			t.Fatalf("%s = %+v", name, item)
		}
	}
}

func TestProjectEnvMasksShortJWT(t *testing.T) {
	// A short signed token is still a token; the mask cannot depend on length.
	env := envMap(projectEnv([]string{"SHORT_BLOB=eyJhIjoxfQ.eyJiIjoyfQ.c2ln"}))
	if item := env["SHORT_BLOB"]; !item.Redacted {
		t.Fatalf("SHORT_BLOB = %+v", item)
	}
}

func TestProjectEnvKeepsHostOnlyURLs(t *testing.T) {
	// No userinfo: a plain endpoint is not a credential.
	env := envMap(projectEnv([]string{"API_URL=https://api.example.com/v1"}))
	if item := env["API_URL"]; item.Redacted {
		t.Fatalf("API_URL = %+v", item)
	}
}

func TestProjectEnvEmptyValueStaysEmpty(t *testing.T) {
	env := envMap(projectEnv([]string{"EMPTY=", "NOEQUALS"}))
	for _, name := range []string{"EMPTY", "NOEQUALS"} {
		item, ok := env[name]
		if !ok || item.Value != "" || item.Redacted {
			t.Fatalf("%s = %+v", name, item)
		}
	}
}

func TestProjectEnvTruncatesLongValues(t *testing.T) {
	long := strings.Repeat("a", envValueMax+40)
	env := envMap(projectEnv([]string{"CONFIG=" + long}))
	item := env["CONFIG"]
	if !item.Truncated || len(item.Value) != envValueMax {
		t.Fatalf("CONFIG = %d bytes, truncated=%v", len(item.Value), item.Truncated)
	}
}

func TestProjectEnvTruncationDoesNotSplitRunes(t *testing.T) {
	// "é" is two bytes; a cut at envValueMax would land inside one when the
	// prefix has an odd byte count.
	value := "a" + strings.Repeat("é", envValueMax/2+1)
	env := envMap(projectEnv([]string{"LABEL=" + value}))
	item := env["LABEL"]
	if !item.Truncated || strings.ContainsRune(item.Value, '\uFFFD') {
		t.Fatalf("LABEL = %q", item.Value)
	}
}

func TestProjectEnvCapsCount(t *testing.T) {
	var env []string
	for i := 0; i < envCountMax+8; i++ {
		env = append(env, "VAR_"+strings.Repeat("X", 4)+"="+strings.Repeat("v", 4))
	}
	if got := len(projectEnv(env)); got != envCountMax {
		t.Fatalf("len = %d, want %d", got, envCountMax)
	}
}

func TestProjectEnvSkipsEmptyNames(t *testing.T) {
	if got := len(projectEnv([]string{"=value", "   =x", "OK=1"})); got != 1 {
		t.Fatalf("len = %d", got)
	}
}
