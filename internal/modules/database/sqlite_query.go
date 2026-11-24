package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	maxQueryRows    = 200
	maxQueryBytes   = 256 << 10
	maxSQLBytes     = 8 << 10
	maxPreviewRows  = 20
	maxPreviewBytes = 16 << 10
	queryTimeout    = 5 * time.Second
)

var (
	secretColumn = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|apikey|private[_-]?key|credential|session|cookie|authorization)`)
	secretValue  = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|AKIA[0-9A-Z]{16}|sk-[A-Za-z0-9]{16,})`)
	sqlString    = regexp.MustCompile(`'(?:''|[^'])*'`)
	sqlIdent     = regexp.MustCompile(`"(?:""|[^"])*"`)
	sqlNumber    = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
)

// Preview returns at most 20 redacted rows from one table.
func (m *Module) Preview(ctx context.Context, id string, in PreviewInput) (Result, error) {
	src, err := m.source(ctx, id)
	if err != nil {
		m.audit(ctx, "database.preview", id, "sqlite", map[string]any{"error": codeOf(err)})
		return Result{}, err
	}
	if !src.QueryEnabled {
		m.audit(ctx, "database.preview", id, src.Engine, map[string]any{"error": CodeQueryDisabled})
		return Result{}, coded(CodeQueryDisabled, "query is disabled for this database")
	}
	table := strings.TrimSpace(in.Table)
	if table == "" {
		return Result{}, coded(CodeTableNotFound, "table is required")
	}
	limit := in.Limit
	if limit <= 0 || limit > maxPreviewRows {
		limit = maxPreviewRows
	}
	db, err := m.openSource(ctx, src)
	if err != nil {
		m.markProbe(ctx, id, false, codeOf(err))
		m.audit(ctx, "database.preview", id, src.Engine, map[string]any{"table": table, "error": codeOf(err)})
		return Result{}, err
	}
	defer db.Close()
	metaCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	ok, err := tableExists(metaCtx, db, table)
	cancel()
	if err != nil {
		code := codeOf(err)
		m.audit(ctx, "database.preview", id, src.Engine, map[string]any{"table": table, "error": code})
		return Result{}, sqliteError(err)
	}
	if !ok {
		m.audit(ctx, "database.preview", id, src.Engine, map[string]any{"table": table, "error": CodeTableNotFound})
		return Result{}, coded(CodeTableNotFound, "table not found: "+table)
	}
	mu := m.lock(id)
	if !mu.TryLock() {
		return Result{}, coded(CodeBusy, "another query is running for this database")
	}
	defer mu.Unlock()
	res, err := runBounded(ctx, db, `SELECT * FROM `+quoteIdent(table)+` LIMIT 21`, limit, maxPreviewBytes)
	if err != nil {
		m.markProbe(ctx, id, false, codeOf(err))
		m.audit(ctx, "database.preview", id, src.Engine, map[string]any{"table": table, "error": codeOf(err)})
		return Result{}, err
	}
	m.markProbe(ctx, id, true, "")
	m.audit(ctx, "database.preview", id, src.Engine, map[string]any{
		"table": table, "rows": res.ReturnedRows, "bytes": res.ReturnedBytes, "truncated": res.Truncated,
	})
	return res, nil
}

// Query runs one bounded, read-only SELECT/WITH statement.
func (m *Module) Query(ctx context.Context, id, sqlText string) (Result, error) {
	src, err := m.source(ctx, id)
	if err != nil {
		m.audit(ctx, "database.query", id, "sqlite", map[string]any{"error": codeOf(err)})
		return Result{}, err
	}
	if !src.QueryEnabled {
		m.audit(ctx, "database.query", id, src.Engine, map[string]any{"error": CodeQueryDisabled})
		return Result{}, coded(CodeQueryDisabled, "query is disabled for this database")
	}
	if len(sqlText) > maxSQLBytes {
		m.audit(ctx, "database.query", id, src.Engine, map[string]any{"error": CodeSQLTooLong})
		return Result{}, coded(CodeSQLTooLong, "sql exceeds 8 KiB")
	}
	if err := checkReadStatement(sqlText); err != nil {
		m.audit(ctx, "database.query", id, src.Engine, map[string]any{"error": codeOf(err)})
		return Result{}, err
	}
	db, err := m.openSource(ctx, src)
	if err != nil {
		m.markProbe(ctx, id, false, codeOf(err))
		m.audit(ctx, "database.query", id, src.Engine, map[string]any{"error": codeOf(err)})
		return Result{}, err
	}
	defer db.Close()
	mu := m.lock(id)
	if !mu.TryLock() {
		return Result{}, coded(CodeBusy, "another query is running for this database")
	}
	defer mu.Unlock()
	start := time.Now()
	res, err := runBounded(ctx, db, sqlText, maxQueryRows, maxQueryBytes)
	if err != nil {
		m.markProbe(ctx, id, false, codeOf(err))
		m.audit(ctx, "database.query", id, src.Engine, map[string]any{
			"sql_sha256": sqlHash(sqlText), "sql_preview": redactSQLLiterals(sqlText),
			"error": codeOf(err), "duration_ms": time.Since(start).Milliseconds(),
		})
		return Result{}, err
	}
	m.markProbe(ctx, id, true, "")
	m.audit(ctx, "database.query", id, src.Engine, map[string]any{
		"sql_sha256": sqlHash(sqlText), "sql_preview": redactSQLLiterals(sqlText),
		"rows": res.ReturnedRows, "bytes": res.ReturnedBytes, "truncated": res.Truncated,
		"duration_ms": res.DurationMS,
	})
	return res, nil
}

func runBounded(ctx context.Context, db *sql.DB, sqlText string, maxRows, maxBytes int) (Result, error) {
	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	rows, err := db.QueryContext(runCtx, sqlText)
	if err != nil {
		return Result{}, sqliteError(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return Result{}, sqliteError(err)
	}
	redacted, redactedList := redactColumns(cols)
	out := make([]map[string]any, 0, min(maxRows, 32))
	bytes := 0
	truncated := false
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return Result{}, sqliteError(err)
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			v := normalizeValue(vals[i])
			if redacted[i] || redactValue(v) {
				v = "[redacted]"
				redactedList = appendUnique(redactedList, col)
			}
			row[col] = v
		}
		encoded, _ := json.Marshal(row)
		if len(out) >= maxRows || bytes+len(encoded) > maxBytes {
			truncated = true
			break
		}
		out = append(out, row)
		bytes += len(encoded)
	}
	if err := rows.Err(); err != nil {
		return Result{}, sqliteError(err)
	}
	sort.Strings(redactedList)
	return Result{
		Columns: cols, Rows: out, ReturnedRows: len(out), ReturnedBytes: bytes,
		Truncated: truncated, RedactedColumns: redactedList,
		DurationMS: time.Since(start).Milliseconds(),
	}, nil
}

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

func sqliteError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return coded(CodeTimeout, "query timed out")
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "readonly") || strings.Contains(lower, "read-only") {
		return coded(CodeReadOnly, "the database is read-only")
	}
	return coded(CodeInternal, "database query failed")
}

func codeOf(err error) string {
	var codedErr interface{ Code() string }
	if errors.As(err, &codedErr) {
		return codedErr.Code()
	}
	return CodeInternal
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

// checkReadStatement is defense in depth, not the read-only proof. The proof is
// the mode=ro connection and PRAGMA query_only; this check rejects obvious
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

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
