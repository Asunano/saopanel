package database

import (
	"context"
	"database/sql"
	"strings"
)

func (m *Module) remoteSchema(ctx context.Context, src Source) (SchemaResult, error) {
	s, err := m.openRemoteSource(ctx, src)
	if err != nil {
		m.markProbe(ctx, src.ID, false, codeOf(err))
		m.audit(ctx, "database.schema", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return SchemaResult{}, err
	}
	defer s.Close()
	runCtx, cancel := context.WithTimeout(ctx, schemaTimeout)
	defer cancel()
	var tables []Table
	var truncated bool
	switch src.Engine {
	case engineMySQL:
		tables, truncated, err = mysqlSchema(runCtx, s.conn)
	case enginePostgres:
		tables, truncated, err = postgresSchema(runCtx, s.conn)
	default:
		err = coded(CodeEngine, "database engine is not supported")
	}
	if err != nil {
		m.markProbe(ctx, src.ID, false, codeOf(err))
		m.audit(ctx, "database.schema", src.ID, src.Engine, map[string]any{"error": codeOf(err)})
		return SchemaResult{}, err
	}
	m.markProbe(ctx, src.ID, true, "")
	m.audit(ctx, "database.schema", src.ID, src.Engine, map[string]any{
		"tables": len(tables), "truncated": truncated,
	})
	return SchemaResult{Source: src, Tables: tables, Truncated: truncated}, nil
}

func mysqlSchema(ctx context.Context, db *sql.Conn) ([]Table, bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT table_name, table_type
		FROM information_schema.tables
		WHERE table_schema = DATABASE()
		  AND table_type IN ('BASE TABLE','VIEW')
		ORDER BY table_name LIMIT ?`, maxSchemaTables+1)
	if err != nil {
		return nil, false, remoteError(engineMySQL, err)
	}
	defer rows.Close()
	var names []struct {
		name string
		kind string
	}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return nil, false, remoteError(engineMySQL, err)
		}
		names = append(names, struct {
			name string
			kind string
		}{name: name, kind: normalizeKind(kind)})
	}
	if err := rows.Err(); err != nil {
		return nil, false, remoteError(engineMySQL, err)
	}
	truncated := len(names) > maxSchemaTables
	if truncated {
		names = names[:maxSchemaTables]
	}
	stats, err := mysqlTableStats(ctx, db)
	if err != nil {
		return nil, false, err
	}
	tables := make([]Table, 0, len(names))
	for _, n := range names {
		cols, err := mysqlColumns(ctx, db, n.name)
		if err != nil {
			return nil, false, err
		}
		var idx []Index
		if n.kind == "table" {
			idx, err = mysqlIndexes(ctx, db, n.name)
			if err != nil {
				return nil, false, err
			}
		}
		estimate := int64(-1)
		if v, ok := stats[n.name]; ok {
			estimate = v
		}
		tables = append(tables, Table{
			Name: n.name, Kind: n.kind, Columns: cols, Indexes: idx, RowsEstimate: estimate,
		})
	}
	return tables, truncated, nil
}

func mysqlTableStats(ctx context.Context, db *sql.Conn) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT table_name, table_rows
		FROM information_schema.tables
		WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'`)
	if err != nil {
		return nil, remoteError(engineMySQL, err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var estimate sql.NullInt64
		if err := rows.Scan(&name, &estimate); err != nil {
			return nil, remoteError(engineMySQL, err)
		}
		if estimate.Valid {
			out[name] = estimate.Int64
		}
	}
	return out, remoteError(engineMySQL, rows.Err())
}

func mysqlColumns(ctx context.Context, db *sql.Conn, table string) ([]Column, error) {
	rows, err := db.QueryContext(ctx, `SELECT column_name, column_type, is_nullable, column_key
		FROM information_schema.columns
		WHERE table_schema = DATABASE() AND table_name = ?
		ORDER BY ordinal_position LIMIT ?`, table, maxColumns)
	if err != nil {
		return nil, remoteError(engineMySQL, err)
	}
	defer rows.Close()
	out := make([]Column, 0, 8)
	for rows.Next() {
		var name, typ, nullable, key string
		if err := rows.Scan(&name, &typ, &nullable, &key); err != nil {
			return nil, remoteError(engineMySQL, err)
		}
		out = append(out, Column{
			Name: name, Type: typ, NotNull: !strings.EqualFold(nullable, "YES"),
			PK: strings.EqualFold(key, "PRI"),
		})
	}
	return out, remoteError(engineMySQL, rows.Err())
}

func mysqlIndexes(ctx context.Context, db *sql.Conn, table string) ([]Index, error) {
	rows, err := db.QueryContext(ctx, `SELECT index_name, non_unique, column_name
		FROM information_schema.statistics
		WHERE table_schema = DATABASE() AND table_name = ?
		ORDER BY index_name, seq_in_index LIMIT ?`, table, maxIndexes*8)
	if err != nil {
		return nil, remoteError(engineMySQL, err)
	}
	defer rows.Close()
	out := make([]Index, 0, 4)
	pos := map[string]int{}
	for rows.Next() {
		var name, column string
		var nonUnique int
		if err := rows.Scan(&name, &nonUnique, &column); err != nil {
			return nil, remoteError(engineMySQL, err)
		}
		i, ok := pos[name]
		if !ok {
			if len(out) >= maxIndexes {
				break
			}
			pos[name] = len(out)
			out = append(out, Index{Name: name, Unique: nonUnique == 0})
			i = len(out) - 1
		}
		out[i].Columns = append(out[i].Columns, column)
	}
	return out, remoteError(engineMySQL, rows.Err())
}

func postgresSchema(ctx context.Context, db *sql.Conn) ([]Table, bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT table_name, table_type
		FROM information_schema.tables
		WHERE table_schema = COALESCE(current_schema(), 'public')
		  AND table_type IN ('BASE TABLE','VIEW')
		ORDER BY table_name LIMIT $1`, maxSchemaTables+1)
	if err != nil {
		return nil, false, remoteError(enginePostgres, err)
	}
	defer rows.Close()
	var names []struct {
		name string
		kind string
	}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return nil, false, remoteError(enginePostgres, err)
		}
		names = append(names, struct {
			name string
			kind string
		}{name: name, kind: normalizeKind(kind)})
	}
	if err := rows.Err(); err != nil {
		return nil, false, remoteError(enginePostgres, err)
	}
	truncated := len(names) > maxSchemaTables
	if truncated {
		names = names[:maxSchemaTables]
	}
	stats, err := postgresTableStats(ctx, db)
	if err != nil {
		return nil, false, err
	}
	tables := make([]Table, 0, len(names))
	for _, n := range names {
		cols, err := postgresColumns(ctx, db, n.name)
		if err != nil {
			return nil, false, err
		}
		var idx []Index
		if n.kind == "table" {
			idx, err = postgresIndexes(ctx, db, n.name)
			if err != nil {
				return nil, false, err
			}
		}
		estimate := int64(-1)
		if v, ok := stats[n.name]; ok {
			estimate = v
		}
		tables = append(tables, Table{
			Name: n.name, Kind: n.kind, Columns: cols, Indexes: idx, RowsEstimate: estimate,
		})
	}
	return tables, truncated, nil
}

func postgresTableStats(ctx context.Context, db *sql.Conn) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT c.relname, c.reltuples::bigint
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = COALESCE(current_schema(), 'public')
		  AND c.relkind IN ('r','p','v','m')`)
	if err != nil {
		return nil, remoteError(enginePostgres, err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var estimate int64
		if err := rows.Scan(&name, &estimate); err != nil {
			return nil, remoteError(enginePostgres, err)
		}
		out[name] = estimate
	}
	return out, remoteError(enginePostgres, rows.Err())
}

func postgresColumns(ctx context.Context, db *sql.Conn, table string) ([]Column, error) {
	pkCols, err := postgresPrimaryKeyColumns(ctx, db, table)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT c.column_name, c.data_type, c.is_nullable
		FROM information_schema.columns c
		WHERE c.table_schema = COALESCE(current_schema(), 'public') AND c.table_name = $1
		ORDER BY c.ordinal_position LIMIT $2`, table, maxColumns)
	if err != nil {
		return nil, remoteError(enginePostgres, err)
	}
	defer rows.Close()
	out := make([]Column, 0, 8)
	for rows.Next() {
		var name, typ, nullable string
		if err := rows.Scan(&name, &typ, &nullable); err != nil {
			return nil, remoteError(enginePostgres, err)
		}
		out = append(out, Column{
			Name: name, Type: typ, NotNull: !strings.EqualFold(nullable, "YES"), PK: pkCols[name],
		})
	}
	return out, remoteError(enginePostgres, rows.Err())
}

func postgresPrimaryKeyColumns(ctx context.Context, db *sql.Conn, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.attname
		FROM pg_class t
		JOIN pg_namespace n ON n.oid = t.relnamespace
		JOIN pg_index i ON i.indrelid = t.oid AND i.indisprimary
		JOIN LATERAL unnest(i.indkey) WITH ORDINALITY AS k(attnum, ord) ON true
		JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
		WHERE n.nspname = COALESCE(current_schema(), 'public') AND t.relname = $1
		ORDER BY k.ord LIMIT $2`, table, maxColumns)
	if err != nil {
		return nil, remoteError(enginePostgres, err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, remoteError(enginePostgres, err)
		}
		out[name] = true
	}
	return out, remoteError(enginePostgres, rows.Err())
}

func postgresIndexes(ctx context.Context, db *sql.Conn, table string) ([]Index, error) {
	rows, err := db.QueryContext(ctx, `SELECT i.relname, ix.indisunique, a.attname
		FROM pg_class t
		JOIN pg_namespace n ON n.oid = t.relnamespace
		JOIN pg_index ix ON ix.indrelid = t.oid
		JOIN pg_class i ON i.oid = ix.indexrelid
		JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY AS k(attnum, ord) ON true
		JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = k.attnum
		WHERE n.nspname = COALESCE(current_schema(), 'public') AND t.relname = $1
		ORDER BY i.relname, k.ord LIMIT $2`, table, maxIndexes*8)
	if err != nil {
		return nil, remoteError(enginePostgres, err)
	}
	defer rows.Close()
	out := make([]Index, 0, 4)
	pos := map[string]int{}
	for rows.Next() {
		var name, column string
		var unique bool
		if err := rows.Scan(&name, &unique, &column); err != nil {
			return nil, remoteError(enginePostgres, err)
		}
		i, ok := pos[name]
		if !ok {
			if len(out) >= maxIndexes {
				break
			}
			pos[name] = len(out)
			out = append(out, Index{Name: name, Unique: unique})
			i = len(out) - 1
		}
		out[i].Columns = append(out[i].Columns, column)
	}
	return out, remoteError(enginePostgres, rows.Err())
}

func normalizeKind(kind string) string {
	if strings.EqualFold(kind, "VIEW") {
		return "view"
	}
	return "table"
}

func tableExistsRemote(ctx context.Context, s *remoteSession, name string) (bool, error) {
	var n int
	var err error
	if s.engine == engineMySQL {
		err = s.conn.QueryRowContext(ctx, `SELECT COUNT(1) FROM information_schema.tables
			WHERE table_schema = DATABASE() AND table_name = ?
			  AND table_type IN ('BASE TABLE','VIEW')`, name).Scan(&n)
	} else {
		err = s.conn.QueryRowContext(ctx, `SELECT COUNT(1) FROM information_schema.tables
			WHERE table_schema = COALESCE(current_schema(), 'public') AND table_name = $1
			  AND table_type IN ('BASE TABLE','VIEW')`, name).Scan(&n)
	}
	if err != nil {
		return false, remoteError(s.engine, err)
	}
	return n > 0, nil
}
