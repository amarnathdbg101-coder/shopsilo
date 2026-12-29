package migration

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/amarnathdbg101-coder/gox/dbx"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

//go:embed *.up.sql
var migrationFiles embed.FS

func RunAutoMigrations(pool *pgxpool.Pool) error {
	if pool == nil {
		return errors.New("migration: database pool cannot be nil")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()

	if err := migrateLegacyVersionTable(ctx, db); err != nil {
		return err
	}
	if err := dbx.Migrate(ctx, db, migrationFiles, "."); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

func EnsureSchemaColumns(pool *pgxpool.Pool) error {
	return RunAutoMigrations(pool)
}

func migrateLegacyVersionTable(ctx context.Context, db *sql.DB) error {
	return dbx.WithAdvisoryLock(ctx, db, "dbx:schema_migrations", func(tx *sql.Tx) error {
		var versionType string
		err := tx.QueryRowContext(ctx, `
			SELECT data_type
			FROM information_schema.columns
			WHERE table_schema = current_schema()
			  AND table_name = 'schema_migrations'
			  AND column_name = 'version'
		`).Scan(&versionType)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspect migration table: %w", err)
		}
		if versionType != "bigint" && versionType != "integer" {
			return nil
		}

		rows, err := tx.QueryContext(ctx, "SELECT version, dirty FROM schema_migrations")
		if err != nil {
			return fmt.Errorf("read legacy migration versions: %w", err)
		}
		type appliedMigration struct {
			version int64
			dirty   bool
		}
		var applied []appliedMigration
		for rows.Next() {
			var migration appliedMigration
			if err := rows.Scan(&migration.version, &migration.dirty); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan legacy migration version: %w", err)
			}
			applied = append(applied, migration)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("iterate legacy migration versions: %w", err)
		}
		if err := rows.Close(); err != nil {
			return fmt.Errorf("close legacy migration rows: %w", err)
		}

		names, err := migrationNames()
		if err != nil {
			return err
		}
		for _, migration := range applied {
			if migration.dirty {
				return fmt.Errorf("legacy migration %d is marked dirty", migration.version)
			}
			if _, ok := names[migration.version]; !ok {
				return fmt.Errorf("legacy migration %d has no matching SQL file", migration.version)
			}
		}

		if _, err := tx.ExecContext(ctx, "ALTER TABLE schema_migrations RENAME TO schema_migrations_legacy"); err != nil {
			return fmt.Errorf("rename legacy migration table: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE schema_migrations (
				version TEXT NOT NULL,
				applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				CONSTRAINT schema_migrations_text_pkey PRIMARY KEY (version)
			)
		`); err != nil {
			return fmt.Errorf("create current migration table: %w", err)
		}
		for _, migration := range applied {
			if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", names[migration.version]); err != nil {
				return fmt.Errorf("copy legacy migration %d: %w", migration.version, err)
			}
		}
		return nil
	})
}

func migrationNames() (map[int64]string, error) {
	entries, err := migrationFiles.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}

	names := make(map[int64]string, len(entries))
	for _, entry := range entries {
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("invalid migration filename %q", entry.Name())
		}
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid migration version in %q: %w", entry.Name(), err)
		}
		names[version] = entry.Name()
	}
	return names, nil
}
