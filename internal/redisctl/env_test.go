package redisctl

import (
	"strings"
	"testing"
)

func TestCLIEnvIsMinimal(t *testing.T) {
	t.Setenv("SAOPANEL_TOKEN", "node-secret")
	t.Setenv("HTTPS_PROXY", "http://user:pass@proxy")
	t.Setenv("HOME", "/home/test")
	t.Setenv("LANG", "zh_CN.UTF-8")
	env := CLIEnv([]string{
		"REDISCLI_AUTH=redis-secret",
		"LC_ALL=C",
		"AWS_SECRET_ACCESS_KEY=cloud-secret",
	})
	joined := strings.Join(env, "\n")
	for _, forbidden := range []string{"SAOPANEL_TOKEN", "node-secret", "HTTPS_PROXY", "cloud-secret"} {
		if strings.Contains(joined, forbidden) {
			t.Fatalf("environment leaked %q: %v", forbidden, env)
		}
	}
	for _, required := range []string{
		"REDISCLI_AUTH=redis-secret", "HOME=/home/test", "LANG=zh_CN.UTF-8", "LC_ALL=C",
	} {
		if !strings.Contains(joined, required) {
			t.Fatalf("environment missing %q: %v", required, env)
		}
	}
}
