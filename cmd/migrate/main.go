package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"shopMe/internal/migration"
	"shopMe/internal/utils"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("use: migrate up | version")
		return
	}

	cfg, err := utils.MustLoad()
	if err != nil {
		log.Fatalf("failed to load configuration: %v", err)
	}
	db, err := utils.ConnectDB(cfg.DBURL)
	if err != nil {
		log.Fatalf("database connection failed: %v", err)
	}
	defer db.Close()

	switch os.Args[1] {
	case "up":
		if err := migration.RunAutoMigrations(db); err != nil {
			log.Fatalf("failed to run migrations: %v", err)
		}
		log.Println("All migrations applied successfully!")
	case "version":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var version string
		err := db.QueryRow(ctx, "SELECT version::text FROM schema_migrations ORDER BY version DESC LIMIT 1;").Scan(&version)
		if err != nil {
			log.Fatalf("failed to query version: %v", err)
		}
		fmt.Printf("Latest applied migration: %s\n", version)
	default:
		log.Fatalf("unknown migration command: %s (supported: up, version)", os.Args[1])
	}
}
