package main

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/2116657276/DevicePilot/internal/platform/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil || cfg.DatabaseURL == "" {
		logger.Error("load migration config", "error", err)
		os.Exit(1)
	}
	database, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		logger.Error("open migration database", "error", err)
		os.Exit(1)
	}
	defer database.Close()
	if err := database.Ping(); err != nil {
		logger.Error("ping migration database", "error", err)
		os.Exit(1)
	}
	if err := goose.SetDialect("postgres"); err != nil {
		logger.Error("configure goose", "error", err)
		os.Exit(1)
	}
	migrationsPath := os.Getenv("MIGRATIONS_PATH")
	if migrationsPath == "" {
		migrationsPath = "db/migrations"
	}
	ctx := context.Background()
	riverPool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("open river migration pool", "error", err)
		os.Exit(1)
	}
	defer riverPool.Close()
	if err := riverPool.Ping(ctx); err != nil {
		logger.Error("ping river migration pool", "error", err)
		os.Exit(1)
	}
	riverMigrator, err := rivermigrate.New(riverpgxv5.New(riverPool), nil)
	if err != nil {
		logger.Error("configure river migrations", "error", err)
		os.Exit(1)
	}
	if _, err := riverMigrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		logger.Error("apply river migrations", "error", err)
		os.Exit(1)
	}
	// Application migrations may move existing River job rows.
	if err := goose.Up(database, migrationsPath); err != nil {
		logger.Error("apply migrations", "path", migrationsPath, "error", err)
		os.Exit(1)
	}

	fmt.Fprintln(os.Stdout, "application and River migrations applied")
}
