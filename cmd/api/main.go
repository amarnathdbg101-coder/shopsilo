package main

import (
	"context"
	"fmt"
	"log"
	"shopMe/internal/app"
	"shopMe/internal/handler/routes"
	"shopMe/internal/middleware"
	"shopMe/internal/migration"
	"shopMe/internal/utils"
	"sync"
	"time"

	"github.com/amarnathdbg101-coder/gox/httpx"
	"github.com/amarnathdbg101-coder/gox/mwx"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	logger := middleware.New()
	defer logger.Sync()

	cfg, err := utils.MustLoad()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	db, err := utils.ConnectDB(cfg.DBURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer db.Close()

	if err := migration.RunAutoMigrations(db); err != nil {
		return fmt.Errorf("run database migrations: %w", err)
	}
	logger.Info("Database migrations applied successfully")

	appContainer := app.NewContainer(db, logger)
	apiRouter := routes.RouteSetup(appContainer)

	handlerChain := mwx.Chain(
		apiRouter,
		mwx.Logger(),
		mwx.SecurityHeaders(),
	)

	srv := httpx.NewServer(":"+cfg.Port, handlerChain)
	workerCtx, stopWorkers := context.WithCancel(context.Background())
	var workerWG sync.WaitGroup
	appContainer.StartWorkers(workerCtx, &workerWG)
	defer func() {
		stopWorkers()
		workerWG.Wait()
	}()

	if err := httpx.ListenAndServeGraceful(context.Background(), srv, 10*time.Second); err != nil {
		return fmt.Errorf("serve HTTP: %w", err)
	}

	logger.Info("Server stopped cleanly")
	return nil
}
