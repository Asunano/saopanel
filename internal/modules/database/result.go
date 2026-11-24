package database

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"time"
)

var (
	secretColumn = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|apikey|private[_-]?key|credential|session|cookie|authorization)`)
	secretValue  = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|AKIA[0-9A-Z]{16}|sk-[A-Za-z0-9]{16,})`)
	sqlString    = regexp.MustCompile(`'(?:''|[^'])*'`)
	sqlIdent     = regexp.MustCompile(`"(?:""|[^"])*"`)
	sqlNumber    = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
)

func normalizeValue(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	default:
		return v
	}
}

func redactColumns(cols []string) ([]bool, []string) {
	out := make([]bool, len(cols))
	var names []string
	for i, c := range cols {
		if secretColumn.MatchString(c) {
			out[i] = true
			names = appendUnique(names, c)
		}
	}
	return out, names
}

func redactValue(v any) bool {
	s, ok := v.(string)
	return ok && secretValue.MatchString(s)
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func sqlHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func redactSQLLiterals(text string) string {
	text = sqlString.ReplaceAllString(text, "?")
	text = sqlIdent.ReplaceAllString(text, "?")
	text = sqlNumber.ReplaceAllString(text, "?")
	if len(text) > 512 {
		text = text[:512]
	}
	return text
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
