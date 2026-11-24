package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Preview returns at most 20 redacted rows from one table.
func (m *Module) Preview(ctx context.Context, id string, in PreviewInput) (Result, error) {
	src, err := m.source(ctx, id)
	if err != nil {
		m.audit(ctx, "database.preview", id, "", map[string]any{"error": codeOf(err)})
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
	if src.Engine != engineSQLite {
		return m.remotePreview(ctx, src, table, limit)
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
		m.audit(ctx, "database.query", id, "", map[string]any{"error": codeOf(err)})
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
	if src.Engine != engineSQLite {
		return m.remoteQuery(ctx, src, sqlText)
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
	return runBoundedWith(ctx, db, sqlText, maxRows, maxBytes, sqliteError)
}

func runBoundedWith(ctx context.Context, q queryer, sqlText string, maxRows, maxBytes int, mapErr func(error) error) (Result, error) {
	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	rows, err := q.QueryContext(runCtx, sqlText)
	if err != nil {
		return Result{}, mapErr(preferContextError(runCtx, start, err))
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return Result{}, mapErr(preferContextError(runCtx, start, err))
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
			return Result{}, mapErr(preferContextError(runCtx, start, err))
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
		return Result{}, mapErr(preferContextError(runCtx, start, err))
	}
	sort.Strings(redactedList)
	return Result{
		Columns: cols, Rows: out, ReturnedRows: len(out), ReturnedBytes: bytes,
		Truncated: truncated, RedactedColumns: redactedList,
		DurationMS: time.Since(start).Milliseconds(),
	}, nil
}

func preferContextError(ctx context.Context, start time.Time, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if time.Since(start) >= queryTimeout {
		return context.DeadlineExceeded
	}
	return err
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
