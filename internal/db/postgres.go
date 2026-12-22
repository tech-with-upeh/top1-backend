package db

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Connect(dbURL string) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var config *pgxpool.Config
	var err error

	config, err = pgxpool.ParseConfig(dbURL)
	if err != nil {
		slog.Error("Unable to parse DB URL")
		return nil, err
	}

	var pool *pgxpool.Pool
	pool, err = pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		slog.Error("Unable to create connection pool", "error", err)
		return nil, err
	}

	if err := pool.Ping(ctx); err != nil {
		slog.Error("Unable to ping database", "error", err)
		pool.Close()
		return nil, err
	}

	slog.Info("Successfully Connected to postgres DB")
	return pool, nil
}
