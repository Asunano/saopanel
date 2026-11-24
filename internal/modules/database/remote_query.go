package database

import (
	"context"
	"strings"
	"time"
)

func (m *Module) remotePreview(ctx context.Context, src Source, table string, limit int) (Result, error) {
	mu := m.lock(src.ID)
	if !mu.TryLock() {
		return Result{}, coded(CodeBusy, "another query is running for this database")
	}
	defer mu.Unlock()
	s, err := m.openRemoteSource(ctx, src)
	if err != nil {
		m.markProbe(ctx, src.ID, false, codeOf(err))
		m.audit(ctx, "database.preview", src.ID, src.Engine, map[string]any{"table": table, "error": codeOf(err)})
		return Result{}, err
	}
	defer s.Close()
	metaCtx, cancel := context.WithTimeout(ctx, queryTimeout)
	ok, err := tableExistsRemote(metaCtx, s, table)
	cancel()
	if err != nil {
		m.markProbe(ctx, src.ID, false, codeOf(err))
		m.audit(ctx, "database.preview", src.ID, src.Engine, map[string]any{"table": table, "error": codeOf(err)})
		return Result{}, err
	}
	if !ok {
		m.audit(ctx, "database.preview", src.ID, src.Engine, map[string]any{"table": table, "error": CodeTableNotFound})
		return Result{}, coded(CodeTableNotFound, "table not found")
	}
	res, err := runBoundedWith(ctx, s.conn,
		`SELECT * FROM `+quoteIdentFor(src.Engine, table)+` LIMIT 21`,
		limit, maxPreviewBytes, func(err error) error { return remoteError(src.Engine, err) })
	if err != nil {
		m.markProbe(ctx, src.ID, false, codeOf(err))
		m.audit(ctx, "database.preview", src.ID, src.Engine, map[string]any{"table": table, "error": codeOf(err)})
		return Result{}, err
	}
	m.markProbe(ctx, src.ID, true, "")
	m.audit(ctx, "database.preview", src.ID, src.Engine, map[string]any{
		"table": table, "rows": res.ReturnedRows, "bytes": res.ReturnedBytes, "truncated": res.Truncated,
	})
	return res, nil
}

func (m *Module) remoteQuery(ctx context.Context, src Source, sqlText string) (Result, error) {
	mu := m.lock(src.ID)
	if !mu.TryLock() {
		return Result{}, coded(CodeBusy, "another query is running for this database")
	}
	defer mu.Unlock()
	start := time.Now()
	s, err := m.openRemoteSource(ctx, src)
	if err != nil {
		m.markProbe(ctx, src.ID, false, codeOf(err))
		m.audit(ctx, "database.query", src.ID, src.Engine, map[string]any{
			"sql_sha256": sqlHash(sqlText), "sql_preview": redactSQLLiterals(sqlText),
			"error": codeOf(err), "duration_ms": time.Since(start).Milliseconds(),
		})
		return Result{}, err
	}
	defer s.Close()
	res, err := runBoundedWith(ctx, s.conn, sqlText, maxQueryRows, maxQueryBytes,
		func(err error) error { return remoteError(src.Engine, err) })
	if err != nil {
		m.markProbe(ctx, src.ID, false, codeOf(err))
		m.audit(ctx, "database.query", src.ID, src.Engine, map[string]any{
			"sql_sha256": sqlHash(sqlText), "sql_preview": redactSQLLiterals(sqlText),
			"error": codeOf(err), "duration_ms": time.Since(start).Milliseconds(),
		})
		return Result{}, err
	}
	m.markProbe(ctx, src.ID, true, "")
	m.audit(ctx, "database.query", src.ID, src.Engine, map[string]any{
		"sql_sha256": sqlHash(sqlText), "sql_preview": redactSQLLiterals(sqlText),
		"rows": res.ReturnedRows, "bytes": res.ReturnedBytes, "truncated": res.Truncated,
		"duration_ms": res.DurationMS,
	})
	return res, nil
}

func quoteIdentFor(engine, ident string) string {
	if engine == engineMySQL {
		return "`" + strings.ReplaceAll(ident, "`", "``") + "`"
	}
	return quoteIdent(ident)
}
