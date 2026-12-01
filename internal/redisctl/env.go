package redisctl

import (
	"os"
	"strings"
)

// CLIEnv returns the only environment the packaged redis-cli receives. The
// agent's SAOPANEL_* token, proxy credentials and cloud credentials are never
// inherited; REDISCLI_AUTH is the sole secret-bearing variable.
func CLIEnv(extra []string) []string {
	values := map[string]string{
		"PATH":   "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LC_ALL": "C",
	}
	for _, key := range []string{"HOME", "LANG"} {
		if value, ok := os.LookupEnv(key); ok && value != "" {
			values[key] = value
		}
	}
	for _, item := range extra {
		key, value, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		switch key {
		case "HOME", "LANG", "LC_ALL", "REDISCLI_AUTH":
			values[key] = value
		}
	}
	out := make([]string, 0, len(values))
	for _, key := range []string{"PATH", "HOME", "LANG", "LC_ALL", "REDISCLI_AUTH"} {
		if value, ok := values[key]; ok {
			out = append(out, key+"="+value)
		}
	}
	return out
}
