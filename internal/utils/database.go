package utils

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var errEmptyDatabaseDSN = errors.New("database connection string (DSN) must not be empty")

// ConnectDB initializes a production-tuned pgxpool connection pool with UTC timezone,
// Supabase PgBouncer (Port 6543) compatibility, and exponential retry backoff.
func ConnectDB(database string) (*pgxpool.Pool, error) {
	dsn := strings.TrimSpace(database)
	if dsn == "" {
		return nil, errEmptyDatabaseDSN
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("unable to parse database config: %w", err)
	}

	log.Printf("attempting database connection: host=%s port=%d user=%s dbname=%s",
		config.ConnConfig.Host,
		config.ConnConfig.Port,
		config.ConnConfig.User,
		config.ConnConfig.Database,
	)

	// Supabase Pooler (Port 6543 / PgBouncer) Compatibility:
	// PgBouncer in transaction mode does not support session-level prepared statements.
	// Using QueryExecModeExec prevents "prepared statement already exists" errors under high load.
	if strings.Contains(dsn, "6543") || strings.Contains(dsn, "pooler") {
		config.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}

	// Force every DB session to UTC so TIMESTAMP/TIMESTAMPTZ values and NOW() never drift by local OS timezone.
	if config.ConnConfig.RuntimeParams == nil {
		config.ConnConfig.RuntimeParams = make(map[string]string)
	}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"

	// Production pool tuning for low latency & parallel errgroup concurrency (Tuned for 2GB RAM, 2-core VPS)
	config.MaxConns = 25
	config.MinConns = 4
	config.MaxConnLifetime = 1 * time.Hour
	config.MaxConnIdleTime = 15 * time.Minute
	config.HealthCheckPeriod = 1 * time.Minute

	var lastErr error
	const maxAttempts = 3
	backoffDelays := []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second}

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		p, err := pgxpool.NewWithConfig(ctx, config)
		if err == nil {
			if pingErr := p.Ping(ctx); pingErr == nil {
				log.Println("database connection pool initialized successfully!")
				return p, nil
			} else {
				lastErr = pingErr
				p.Close()
			}
		} else {
			lastErr = err
		}

		if attempt < maxAttempts {
			delay := backoffDelays[attempt-1]
			log.Printf("database connection attempt %d/%d failed (%v), retrying in %v...", attempt, maxAttempts, lastErr, delay)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
	}

	return nil, fmt.Errorf("unable to connect to database at host=%s after %d attempts: %w", config.ConnConfig.Host, maxAttempts, lastErr)
}
