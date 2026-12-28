package utils

import (
	"context"
	"database/sql"

	"github.com/amarnathdbg101-coder/gox/dbx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WithTx executes fn inside a PostgreSQL transaction, automatically rolling back on
// error or panic and committing only when fn returns nil.
func WithTx(ctx context.Context, db *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	tx, err := db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// WithSQLTx executes fn inside a *sql.Tx using gox/dbx (with panic-safe rollback and optional retries).
func WithSQLTx(ctx context.Context, db *sql.DB, fn func(tx *sql.Tx) error, opts ...dbx.TxOption) error {
	return dbx.WithTx(ctx, db, fn, opts...)
}

// WithAdvisoryLock runs fn under a PostgreSQL transaction-scoped advisory lock via gox/dbx.
func WithAdvisoryLock(ctx context.Context, db *sql.DB, key string, fn func(tx *sql.Tx) error, opts ...dbx.TxOption) error {
	return dbx.WithAdvisoryLock(ctx, db, key, fn, opts...)
}

// IsUniqueViolation reports whether err is a PostgreSQL unique constraint violation (23505).
func IsUniqueViolation(err error) bool {
	return dbx.IsUniqueViolation(err)
}

// IsForeignKeyViolation reports whether err is a PostgreSQL foreign key violation (23503).
func IsForeignKeyViolation(err error) bool {
	return dbx.IsForeignKeyViolation(err)
}

// IsNotFound reports whether err represents a missing database row.
func IsNotFound(err error) bool {
	return dbx.IsNotFound(err)
}
