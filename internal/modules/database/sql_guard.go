package database

import "strings"

// checkReadStatement is defense in depth, not the read-only proof. The proof is
// the driver/session read-only mode; this check rejects obvious dangerous or
// multi-statement input before the driver sees it.
func checkReadStatement(text string) error {
	if strings.TrimSpace(text) == "" {
		return coded(CodeQueryDenied, "sql is required")
	}
	stripped := stripSQL(text)
	parts := strings.Split(stripped, ";")
	var statement string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			if statement != "" {
				return coded(CodeQueryDenied, "multiple statements are not allowed")
			}
			statement = p
		}
	}
	if statement == "" {
		return coded(CodeQueryDenied, "sql is required")
	}
	fields := strings.Fields(statement)
	if len(fields) == 0 {
		return coded(CodeQueryDenied, "sql is required")
	}
	lowerStatement := strings.ToLower(statement)
	for _, marker := range []string{" into outfile", " into dumpfile", " for update", " for share", " lock in share mode"} {
		if strings.Contains(lowerStatement, marker) {
			return coded(CodeQueryDenied, "this statement is not allowed")
		}
	}
	first := strings.ToLower(fields[0])
	if first == "select" || first == "with" {
		return nil
	}
	switch first {
	case "insert", "update", "delete", "replace", "create", "drop", "alter", "truncate":
		return coded(CodeReadOnly, "write statements are not allowed")
	case "attach", "detach", "pragma", "vacuum", "begin", "commit", "rollback",
		"savepoint", "release", "copy", "load", "call", "grant", "revoke":
		return coded(CodeQueryDenied, "this statement is not allowed")
	default:
		return coded(CodeQueryDenied, "only SELECT and WITH are allowed")
	}
}

// stripSQL removes comments and quoted literals so semicolon/keyword checks
// cannot be fooled by text inside a string.
func stripSQL(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch s[i] {
		case '\'':
			b.WriteByte(' ')
			i = skipQuoted(s, i, '\'')
		case '"':
			b.WriteByte(' ')
			i = skipQuoted(s, i, '"')
		case '-':
			if i+1 < len(s) && s[i+1] == '-' {
				i = skipLine(s, i)
				b.WriteByte(' ')
			} else {
				b.WriteByte(s[i])
				i++
			}
		case '/':
			if i+1 < len(s) && s[i+1] == '*' {
				i = skipBlock(s, i)
				b.WriteByte(' ')
			} else {
				b.WriteByte(s[i])
				i++
			}
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

func skipQuoted(s string, i int, quote byte) int {
	for i++; i < len(s); i++ {
		if s[i] != quote {
			continue
		}
		if i+1 < len(s) && s[i+1] == quote {
			i++
			continue
		}
		return i + 1
	}
	return i
}

func skipLine(s string, i int) int {
	for i < len(s) && s[i] != '\n' {
		i++
	}
	return i
}

func skipBlock(s string, i int) int {
	for i += 2; i+1 < len(s); i++ {
		if s[i] == '*' && s[i+1] == '/' {
			return i + 2
		}
	}
	return len(s)
}
