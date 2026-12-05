//go:build integration

// Package testutil starts a throwaway PostgreSQL for integration tests.
package testutil

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/PedroEvaldt/tasks/internal/db"
	"github.com/PedroEvaldt/tasks/internal/db/migrations"
)

var (
	once      sync.Once
	container *postgres.PostgresContainer
	startErr  error
)

// NewPool returns a pool on a freshly restored, fully migrated database.
// One container is shared by the whole test binary; each call restores the
// migrated snapshot, so tests in a package must not run in parallel.
func NewPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	once.Do(func() {
		container, startErr = postgres.Run(ctx, "postgres:16-alpine",
			postgres.WithDatabase("trilhas"),
			postgres.WithUsername("trilhas"),
			postgres.WithPassword("trilhas"),
			postgres.WithSQLDriver("pgx"),
			postgres.BasicWaitStrategies(),
		)
		if startErr != nil {
			return
		}
		url, err := container.ConnectionString(ctx, "sslmode=disable")
		if err != nil {
			startErr = err
			return
		}
		// Snapshot refuses to run while connections are open, so migrate
		// through a pool that is closed before taking it.
		pool, err := db.NewPool(ctx, url)
		if err != nil {
			startErr = err
			return
		}
		startErr = db.Migrate(ctx, pool, migrations.FS, slog.New(slog.NewTextHandler(io.Discard, nil)))
		pool.Close()
		if startErr != nil {
			return
		}
		startErr = container.Snapshot(ctx)
	})
	if startErr != nil {
		t.Fatalf("start postgres: %v", startErr)
	}

	if err := container.Restore(ctx); err != nil {
		t.Fatalf("restore snapshot: %v", err)
	}
	url, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("connection string: %v", err)
	}
	pool, err := db.NewPool(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
