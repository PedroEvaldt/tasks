//go:build integration

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PedroEvaldt/tasks/internal/files"
	"github.com/PedroEvaldt/tasks/internal/testutil"
	"github.com/PedroEvaldt/tasks/internal/track"
)

func TestSweepKeepsDeletedFilesForADay(t *testing.T) {
	ctx := context.Background()
	svc := track.NewService(testutil.NewPool(t), track.Options{})
	dir := t.TempDir()
	store, _ := files.NewStore(dir)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	created, err := svc.CreateTrack(ctx, track.Input{
		Title: "Sweep", Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{Title: "S"}}}},
	}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	stepID := d.Modules[0].Steps[0].ID

	attach := func(name string) files.Saved {
		saved, err := store.Save(name, strings.NewReader("conteúdo"), 1024)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.AddFileResource(ctx, stepID, "", track.FileInput{Key: saved.Key, Name: name, Type: saved.Type.MIME, Size: saved.Size}); err != nil {
			t.Fatal(err)
		}
		return saved
	}
	kept := attach("fica.txt")
	gone := attach("sai.txt")
	orphan, _ := store.Save("perdido.txt", strings.NewReader("x"), 1024) // never attached
	old := time.Now().Add(-2 * time.Hour)
	for _, k := range []string{kept.Key, gone.Key, orphan.Key} {
		_ = os.Chtimes(filepath.Join(dir, k), old, old)
	}
	exists := func(key string) bool { _, err := os.Stat(filepath.Join(dir, key)); return err == nil }

	sd, _ := svc.GetStep(ctx, stepID)
	if _, err := svc.DeleteResource(ctx, sd.Resources[1].ID); err != nil {
		t.Fatal(err)
	}

	// Right after the delete: the deleted file stays, the orphan goes.
	if err := sweepOnce(ctx, svc, store, logger, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !exists(kept.Key) || !exists(gone.Key) || exists(orphan.Key) {
		t.Fatalf("after first sweep: kept=%v gone=%v orphan=%v", exists(kept.Key), exists(gone.Key), exists(orphan.Key))
	}
	// A day later the deleted file goes too; the one in use never does.
	if err := sweepOnce(ctx, svc, store, logger, time.Now().Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if !exists(kept.Key) || exists(gone.Key) {
		t.Fatalf("after a day: kept=%v gone=%v", exists(kept.Key), exists(gone.Key))
	}
	if deleted, _ := svc.DeletedFiles(ctx); len(deleted) != 0 {
		t.Errorf("deleted-file records should be forgotten: %v", deleted)
	}
}
