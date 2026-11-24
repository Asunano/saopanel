package database

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
)

const (
	maxSchemaTables = 500
	maxColumns      = 100
	maxIndexes      = 100
	schemaTimeout   = 5 * time.Second
)

// Schema reads the schema tree of one registered source. It is allowed even
// when query_enabled=false: column and index names are metadata, not row data.
func (m *Module) Schema(ctx context.Context, id string) (SchemaResult, error) {
	src, err := m.source(ctx, id)
	if err != nil {
		m.audit(ctx, "database.schema", id, "", map[string]any{"error": codeOf(err)})
		return SchemaResult{}, err
	}
	if src.Engine != engineSQLite {
		return m.remoteSchema(ctx, src)
	}
	db, err := m.openSource(ctx, src)
	if err != nil {
		m.markProbe(ctx, id, false, codeOf(err))
		m.audit(ctx, "database.schema", id, src.Engine, map[string]any{"error": codeOf(err)})
		return SchemaResult{}, err
	}
	defer db.Close()
	runCtx, cancel := context.WithTimeout(ctx, schemaTimeout)
	defer cancel()
	tables, truncated, err := readSchema(runCtx, db)
	if err != nil {
		code := codeOf(err)
		m.markProbe(ctx, id, false, code)
		m.audit(ctx, "database.schema", id, src.Engine, map[string]any{"error": code})
		return SchemaResult{}, err
	}
	m.markProbe(ctx, id, true, "")
	m.audit(ctx, "database.schema", id, src.Engine, map[string]any{
		"tables": len(tables), "truncated": truncated,
	})
	return SchemaResult{Source: src, Tables: tables, Truncated: truncated}, nil
}

func readSchema(ctx context.Context, db *sql.DB) ([]Table, bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, type FROM sqlite_master
		WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%'
		ORDER BY name LIMIT ?`, maxSchemaTables+1)
	if err != nil {
		return nil, false, sqliteError(err)
	}
	defer rows.Close()
	var names []struct{ name, kind string }
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return nil, false, sqliteError(err)
		}
		names = append(names, struct{ name, kind string }{name, kind})
	}
	if err := rows.Err(); err != nil {
		return nil, false, sqliteError(err)
	}
	truncated := len(names) > maxSchemaTables
	if truncated {
		names = names[:maxSchemaTables]
	}
	stats := readStats(ctx, db)
	tables := make([]Table, 0, len(names))
	for _, n := range names {
		cols, err := readColumns(ctx, db, n.name)
		if err != nil {
			return nil, false, err
		}
		var idx []Index
		if n.kind == "table" {
			idx, err = readIndexes(ctx, db, n.name)
			if err != nil {
				return nil, false, err
			}
		}
		estimate := int64(-1)
		if v, ok := stats[n.name]; ok {
			estimate = v
		}
		tables = append(tables, Table{
			Name: n.name, Kind: n.kind, Columns: cols, Indexes: idx,
			RowsEstimate: estimate,
		})
	}
	return tables, truncated, nil
}

func readColumns(ctx context.Context, db *sql.DB, table string) ([]Column, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+quoteIdent(table)+`)`)
	if err != nil {
		return nil, sqliteError(err)
	}
	defer rows.Close()
	out := make([]Column, 0, 8)
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, sqliteError(err)
		}
		if len(out) >= maxColumns {
			break
		}
		out = append(out, Column{Name: name, Type: typ, NotNull: notNull != 0, PK: pk != 0})
	}
	return out, sqliteError(rows.Err())
}

func readIndexes(ctx context.Context, db *sql.DB, table string) ([]Index, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA index_list(`+quoteIdent(table)+`)`)
	if err != nil {
		return nil, sqliteError(err)
	}
	defer rows.Close()
	type raw struct {
		name   string
		unique bool
	}
	var list []raw
	for rows.Next() {
		var seq, unique, partial int
		var name, origin string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			return nil, sqliteError(err)
		}
		if len(list) < maxIndexes {
			list = append(list, raw{name: name, unique: unique != 0})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, sqliteError(err)
	}
	out := make([]Index, 0, len(list))
	for _, r := range list {
		cols, err := indexColumns(ctx, db, r.name)
		if err != nil {
			return nil, err
		}
		out = append(out, Index{Name: r.name, Unique: r.unique, Columns: cols})
	}
	return out, nil
}

func indexColumns(ctx context.Context, db *sql.DB, name string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA index_info(`+quoteIdent(name)+`)`)
	if err != nil {
		return nil, sqliteError(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var seqno, cid int
		var col string
		if err := rows.Scan(&seqno, &cid, &col); err != nil {
			return nil, sqliteError(err)
		}
		out = append(out, col)
	}
	return out, sqliteError(rows.Err())
}

// readStats reads sqlite_stat1 when it exists. It is an estimate, not a
// COUNT(*): a schema page must not scan every table in a large database.
func readStats(ctx context.Context, db *sql.DB) map[string]int64 {
	out := map[string]int64{}
	rows, err := db.QueryContext(ctx, `SELECT tbl, stat FROM sqlite_stat1`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var tbl, stat string
		if err := rows.Scan(&tbl, &stat); err != nil {
			return out
		}
		first := stat
		if i := strings.IndexByte(first, ' '); i >= 0 {
			first = first[:i]
		}
		if n, err := strconv.ParseInt(first, 10, 64); err == nil {
			out[tbl] = n
		}
	}
	return out
}
