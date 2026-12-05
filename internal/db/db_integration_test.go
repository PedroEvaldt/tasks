//go:build integration

package db_test

import (
	"context"
	"testing"

	"github.com/PedroEvaldt/tasks/internal/testutil"
)

func TestMigrationsCreateSchema(t *testing.T) {
	pool := testutil.NewPool(t)
	ctx := context.Background()

	for _, table := range []string{"tracks", "modules", "steps", "resources", "activity_events", "digest_log"} {
		var exists bool
		err := pool.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = $1)`, table,
		).Scan(&exists)
		if err != nil || !exists {
			t.Errorf("table %s missing (err=%v)", table, err)
		}
	}
}

func TestYouTubeIDMatchesKind(t *testing.T) {
	pool := testutil.NewPool(t)
	ctx := context.Background()

	var stepID string
	err := pool.QueryRow(ctx, `
		WITH t AS (INSERT INTO tracks (slug, title, source) VALUES ('x', 'X', 'manual') RETURNING id),
		     m AS (INSERT INTO modules (track_id, position, title) SELECT id, 0, 'M' FROM t RETURNING id)
		INSERT INTO steps (module_id, position, title) SELECT id, 0, 'S' FROM m RETURNING id`,
	).Scan(&stepID)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	_, err = pool.Exec(ctx,
		`INSERT INTO resources (step_id, position, kind, url) VALUES ($1, 0, 'youtube', 'https://youtu.be/x')`, stepID)
	if err == nil {
		t.Error("a youtube resource without youtube_id must be rejected")
	}
	_, err = pool.Exec(ctx,
		`INSERT INTO resources (step_id, position, kind, url, youtube_id) VALUES ($1, 0, 'course', 'https://c.com', 'abc')`, stepID)
	if err == nil {
		t.Error("a course resource with youtube_id must be rejected")
	}
}
