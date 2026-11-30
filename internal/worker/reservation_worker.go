package worker

import (
	"context"
	"shopMe/internal/handler/repository"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"
)

// StartReservationCleaner automatically expires uncollected counter pickup reservations
// every 2 minutes and restores reserved stock back to active inventory.
func StartReservationCleaner(ctx context.Context, db *pgxpool.Pool, logger *zap.Logger) {
	if db == nil {
		return
	}
	if logger == nil {
		logger = zap.NewNop()
	}

	defer func() {
		if r := recover(); r != nil {
			logger.Error("reservation cleaner recovered from panic", zap.Any("panic", r))
		}
	}()

	resRepo := repository.NewReservationRepo(db, logger)

	// Helper for clean execution sweep
	runSweep := func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("reservation cleaner caught panic during execution", zap.Any("panic", r))
			}
		}()
		cleanCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := resRepo.ExpireStaleReservations(cleanCtx); err != nil {
			logger.Warn("reservation cleaner encountered an issue", zap.Error(err))
		}
	}

	// Immediate initial sweep on server boot
	runSweep()

	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			logger.Info("reservation cleaner stopped cleanly")
			return
		case <-ticker.C:
			runSweep()
		}
	}
}
