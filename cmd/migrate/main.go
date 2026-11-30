package main

import (
	"context"
	"database/sql"
	"log/slog"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/anmol/stationery-commerce/internal/platform/config"
	"github.com/anmol/stationery-commerce/internal/platform/database"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.LoadForMigration()
	if err != nil {
		logger.Error("load configuration", "error", err)
		os.Exit(1)
	}

	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		logger.Error("open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	if err := db.PingContext(context.Background()); err != nil {
		logger.Error("ping database", "error", err)
		os.Exit(1)
	}

	command := "up"
	var arguments []string
	if len(os.Args) > 1 {
		command = os.Args[1]
		arguments = os.Args[2:]
	}
	if err := goose.RunContext(context.Background(), command, db, "migrations", arguments...); err != nil {
		logger.Error("run migrations", "command", command, "error", err)
		os.Exit(1)
	}
	if command == "up" && !cfg.SeedDemoData {
		if err := database.RemoveDevelopmentFixtures(context.Background(), db); err != nil {
			logger.Error("remove development fixtures", "error", err)
			os.Exit(1)
		}
	}
	logger.Info("migrations complete", "command", command)
}
