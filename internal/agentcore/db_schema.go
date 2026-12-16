package agentcore

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5/stdlib"

	"saopanel/internal/core/databaserepo"
	"saopanel/pkg/agentapi"
)

func (b *sqlDatabaseUserBackend) CreateSchema(ctx context.Context, name string) error {
	name, err := normalizeDatabaseSchema(b.engine, name)
	if err != nil {
		return err
	}
	return b.exec(ctx, createSchemaSQL(b.engine, name), "create schema", true)
}

func (b *sqlDatabaseUserBackend) DropSchema(ctx context.Context, name string) error {
	name, err := normalizeDatabaseSchema(b.engine, name)
	if err != nil {
		return err
	}
	return b.exec(ctx, dropSchemaSQL(b.engine, name), "drop schema", false)
}

// Schema reads catalogue metadata, never user SQL. MySQL filters by the
// database name; PostgreSQL introspection is scoped to the public schema.
func (b *sqlDatabaseUserBackend) Schema(ctx context.Context, name string) ([]agentapi.DatabaseTable, error) {
	if b.engine == databaserepo.EnginePostgreSQL {
		cfg := b.pg.Copy()
		cfg.Database = name
		db := stdlib.OpenDB(*cfg)
		defer db.Close()
		return b.pgSchema(ctx, db)
	}
	return b.mysqlSchema(ctx, name)
}

func (b *sqlDatabaseUserBackend) mysqlSchema(ctx context.Context, name string) ([]agentapi.DatabaseTable, error) {
	rows, err := b.db.QueryContext(ctx, `SELECT table_name, table_type FROM information_schema.tables WHERE table_schema = ? ORDER BY table_name`, name)
	if err != nil {
		return nil, b.wrap("schema tables", err)
	}
	defer rows.Close()
	var tables []agentapi.DatabaseTable
	for rows.Next() {
		var t agentapi.DatabaseTable
		if err := rows.Scan(&t.Name, &t.Type); err != nil {
			return nil, b.wrap("schema tables", err)
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return nil, b.wrap("schema tables", err)
	}
	for i := range tables {
		cols, err := b.mysqlColumns(ctx, name, tables[i].Name)
		if err != nil {
			return nil, err
		}
		tables[i].Columns = cols
	}
	return tables, nil
}

func (b *sqlDatabaseUserBackend) mysqlColumns(ctx context.Context, schema, table string) ([]agentapi.DatabaseColumn, error) {
	rows, err := b.db.QueryContext(ctx, `SELECT column_name, column_type, is_nullable, column_default, column_key, extra FROM information_schema.columns WHERE table_schema = ? AND table_name = ? ORDER BY ordinal_position`, schema, table)
	if err != nil {
		return nil, b.wrap("schema columns", err)
	}
	defer rows.Close()
	var out []agentapi.DatabaseColumn
	for rows.Next() {
		var c agentapi.DatabaseColumn
		var nullable string
		var def *string
		if err := rows.Scan(&c.Name, &c.Type, &nullable, &def, &c.Key, &c.Extra); err != nil {
			return nil, b.wrap("schema columns", err)
		}
		c.Nullable = nullable == "YES"
		c.Default = def
		out = append(out, c)
	}
	return out, b.wrap("schema columns", rows.Err())
}

func (b *sqlDatabaseUserBackend) pgSchema(ctx context.Context, db *sql.DB) ([]agentapi.DatabaseTable, error) {
	rows, err := db.QueryContext(ctx, `SELECT table_name, table_type FROM information_schema.tables WHERE table_schema = 'public' ORDER BY table_name`)
	if err != nil {
		return nil, b.wrap("schema tables", err)
	}
	defer rows.Close()
	var tables []agentapi.DatabaseTable
	for rows.Next() {
		var t agentapi.DatabaseTable
		if err := rows.Scan(&t.Name, &t.Type); err != nil {
			return nil, b.wrap("schema tables", err)
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return nil, b.wrap("schema tables", err)
	}
	for i := range tables {
		cols, err := b.pgColumns(ctx, db, tables[i].Name)
		if err != nil {
			return nil, err
		}
		tables[i].Columns = cols
	}
	return tables, nil
}

func (b *sqlDatabaseUserBackend) pgColumns(ctx context.Context, db *sql.DB, table string) ([]agentapi.DatabaseColumn, error) {
	rows, err := db.QueryContext(ctx, `SELECT column_name, data_type, is_nullable, column_default FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 ORDER BY ordinal_position`, table)
	if err != nil {
		return nil, b.wrap("schema columns", err)
	}
	defer rows.Close()
	var out []agentapi.DatabaseColumn
	for rows.Next() {
		var c agentapi.DatabaseColumn
		var nullable string
		var def *string
		if err := rows.Scan(&c.Name, &c.Type, &nullable, &def); err != nil {
			return nil, b.wrap("schema columns", err)
		}
		c.Nullable = nullable == "YES"
		c.Default = def
		out = append(out, c)
	}
	return out, b.wrap("schema columns", rows.Err())
}
