//go:build integration

package track_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/PedroEvaldt/tasks/internal/track"
)

func TestNotebook(t *testing.T) {
	svc, clk, _ := newService(t)
	ctx := context.Background()
	created, err := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.CreateTrack(ctx, track.Input{Title: "Sistemas Operacionais"}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, err := svc.GetDetail(ctx, created.Track.Slug)
	if err != nil {
		t.Fatal(err)
	}
	step := d.Modules[0].Steps[0]

	general, err := svc.CreateNote(ctx, track.NoteInput{Title: "Ideias soltas", Body: "100% de foco_total"})
	if err != nil {
		t.Fatalf("general note: %v", err)
	}
	if general.TrackID != nil || general.Kind != track.NoteKindNote || general.Author != track.AuthorUser {
		t.Errorf("general = %+v", general)
	}
	// A step note takes its track from the step.
	onStep, err := svc.CreateNote(ctx, track.NoteInput{StepID: &step.ID, Kind: track.NoteKindDraft, Title: "Rascunho OSI", Body: "camadas"})
	if err != nil {
		t.Fatalf("step note: %v", err)
	}
	if onStep.TrackID == nil || *onStep.TrackID != created.Track.ID || onStep.StepTitle != step.Title || onStep.TrackSlug != created.Track.Slug {
		t.Errorf("step note = %+v", onStep)
	}
	// A step from another track is refused.
	var ve *track.ValidationError
	if _, err := svc.CreateNote(ctx, track.NoteInput{Track: other.Track.Slug, StepID: &step.ID}); !errors.As(err, &ve) {
		t.Errorf("step of another track: err = %v", err)
	}
	if _, err := svc.CreateNote(ctx, track.NoteInput{Kind: "poema"}); !errors.As(err, &ve) {
		t.Errorf("bad kind: err = %v", err)
	}
	clk.t = clk.t.Add(time.Second)
	summary, err := svc.CreateNote(ctx, track.NoteInput{Track: created.Track.Slug, Kind: track.NoteKindSummary, Author: track.AuthorClaude, Title: "Resumo", Body: "TCP e UDP"})
	if err != nil {
		t.Fatal(err)
	}

	list := func(f track.NoteFilter) []string {
		t.Helper()
		notes, err := svc.ListNotes(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var titles []string
		for _, n := range notes {
			titles = append(titles, n.Title)
		}
		return titles
	}
	if got := list(track.NoteFilter{}); len(got) != 3 || got[0] != "Resumo" {
		t.Errorf("all = %v", got)
	}
	if got := list(track.NoteFilter{TrackID: &created.Track.ID}); len(got) != 2 {
		t.Errorf("track = %v", got)
	}
	if got := list(track.NoteFilter{General: true}); len(got) != 1 || got[0] != "Ideias soltas" {
		t.Errorf("general = %v", got)
	}
	if got := list(track.NoteFilter{StepID: &step.ID}); len(got) != 1 || got[0] != "Rascunho OSI" {
		t.Errorf("step = %v", got)
	}
	if got := list(track.NoteFilter{Kind: track.NoteKindSummary}); len(got) != 1 {
		t.Errorf("kind = %v", got)
	}
	// Search is case-insensitive and treats % and _ literally.
	if got := list(track.NoteFilter{Search: "CAMADAS"}); len(got) != 1 {
		t.Errorf("search = %v", got)
	}
	if got := list(track.NoteFilter{Search: "100%"}); len(got) != 1 {
		t.Errorf("search %% = %v", got)
	}
	if got := list(track.NoteFilter{Search: "s_s"}); len(got) != 0 {
		t.Errorf("search _ = %v", got)
	}

	// Pinned notes come first.
	pinned := true
	if _, err := svc.UpdateNote(ctx, general.ID, track.NotePatch{Pinned: &pinned}); err != nil {
		t.Fatal(err)
	}
	if got := list(track.NoteFilter{}); got[0] != "Ideias soltas" {
		t.Errorf("pinned first = %v", got)
	}

	// Autosave keeps the newest write of a page session.
	newer, older := "versão 2", "versão 1"
	if _, err := svc.UpdateNote(ctx, onStep.ID, track.NotePatch{Body: &newer, BodyOrder: &track.WriteOrder{Session: "abc", Seq: 2}}); err != nil {
		t.Fatal(err)
	}
	n, err := svc.UpdateNote(ctx, onStep.ID, track.NotePatch{Body: &older, BodyOrder: &track.WriteOrder{Session: "abc", Seq: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if n.Body != newer {
		t.Errorf("body = %q, want the newer save", n.Body)
	}

	// Moving to another track drops the step; to nowhere makes it general.
	n, err = svc.UpdateNote(ctx, onStep.ID, track.NotePatch{Place: &track.NotePlace{TrackID: &other.Track.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if n.TrackID == nil || *n.TrackID != other.Track.ID || n.StepID != nil {
		t.Errorf("moved = %+v", n)
	}
	n, err = svc.UpdateNote(ctx, onStep.ID, track.NotePatch{Place: &track.NotePlace{}})
	if err != nil {
		t.Fatal(err)
	}
	if n.TrackID != nil {
		t.Errorf("general again = %+v", n)
	}

	if c, err := svc.CountTrackNotes(ctx, created.Track.ID); err != nil || c != 1 {
		t.Errorf("count = %d, %v", c, err)
	}

	// The steps' own notes are listed too.
	text := "anotei sobre o modelo OSI"
	if _, err := svc.UpdateStep(ctx, step.ID, track.StepPatch{Notes: &text}); err != nil {
		t.Fatal(err)
	}
	sn, err := svc.ListStepNotesText(ctx, &created.Track.ID, "osi", 10)
	if err != nil || len(sn) != 1 || sn[0].StepID != step.ID || sn[0].TrackSlug != created.Track.Slug {
		t.Errorf("step notes = %+v, %v", sn, err)
	}

	// Deleting a track keeps nothing of its notes.
	if err := svc.DeleteTrack(ctx, created.Track.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetNote(ctx, summary.ID); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("summary after track delete: %v", err)
	}
	if _, err := svc.DeleteNote(ctx, general.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetNote(ctx, general.ID); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("deleted note: %v", err)
	}
}
