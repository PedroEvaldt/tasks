//go:build integration

package track_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/testutil"
	"github.com/PedroEvaldt/tasks/internal/track"
	"github.com/PedroEvaldt/tasks/internal/youtube"
)

// fakeVideos knows a fixed set of videos and counts lookups.
type fakeVideos struct {
	mu     sync.Mutex
	titles map[string]string
	calls  int
}

func (f *fakeVideos) Lookup(_ context.Context, id string) (youtube.Video, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if title, ok := f.titles[id]; ok {
		return youtube.Video{Title: title}, nil
	}
	return youtube.Video{}, youtube.ErrUnavailable
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newService(t *testing.T) (*track.Service, *clock, *fakeVideos) {
	t.Helper()
	pool := testutil.NewPool(t)
	clk := &clock{t: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	videos := &fakeVideos{titles: map[string]string{"aaaaaaaaaaa": "Modelo OSI explicado"}}
	svc := track.NewService(pool, track.Options{StaleAfter: 7 * 24 * time.Hour, Videos: videos, Now: clk.now})
	return svc, clk, videos
}

func sampleInput() track.Input {
	return track.Input{
		Title: "Redes de Computadores",
		Goal:  "Entender TCP/IP",
		Modules: []track.ModuleInput{
			{Title: "Fundamentos", Steps: []track.StepInput{
				{Title: "Modelo OSI", Resources: []track.ResourceInput{
					{URL: "https://youtu.be/aaaaaaaaaaa"},
					{URL: "https://www.youtube.com/watch?v=aaaaaaaaaaa", Title: "Mesmo vídeo"},
				}},
				{Title: "Endereçamento IP", Resources: []track.ResourceInput{
					{Kind: "youtube", URL: "https://youtu.be/zzzzzzzzzzz"},
				}},
			}},
			{Title: "Transporte", Steps: []track.StepInput{
				{Title: "TCP", Resources: []track.ResourceInput{{Kind: "course", URL: "https://www.udemy.com/course/tcp"}}},
			}},
		},
	}
}

func TestCreateTrackStoresTreeAndChecksVideos(t *testing.T) {
	svc, _, videos := newService(t)
	ctx := context.Background()

	created, err := svc.CreateTrack(ctx, sampleInput(), track.SourceMCP)
	if err != nil {
		t.Fatalf("CreateTrack: %v", err)
	}
	if created.Track.Slug != "redes-de-computadores" || created.Track.Status != track.StatusActive {
		t.Errorf("track = %+v", created.Track)
	}
	if videos.calls != 2 {
		t.Errorf("each video should be looked up once, got %d calls", videos.calls)
	}
	if len(created.Warnings) != 1 || !strings.Contains(created.Warnings[0], "módulo 1 › passo 2 › recurso 1") {
		t.Errorf("warnings = %v", created.Warnings)
	}

	d, err := svc.GetDetail(ctx, created.Track.Slug)
	if err != nil {
		t.Fatalf("GetDetail: %v", err)
	}
	if len(d.Modules) != 2 || len(d.Modules[0].Steps) != 2 || d.TotalSteps != 3 {
		t.Fatalf("tree = %+v", d)
	}
	first := d.Modules[0].Steps[0]
	if !first.Current || d.CurrentStep.ID != first.ID {
		t.Error("the first step should be the current one")
	}
	if r := first.Resources[0]; r.Title != "Modelo OSI explicado" || r.LinkStatus != track.LinkOK || r.YouTubeID != "aaaaaaaaaaa" {
		t.Errorf("checked video = %+v", r)
	}
	if r := first.Resources[1]; r.Title != "Mesmo vídeo" {
		t.Errorf("a given title is kept: %+v", r)
	}
	if r := d.Modules[0].Steps[1].Resources[0]; r.LinkStatus != track.LinkBroken {
		t.Errorf("missing video should be broken: %+v", r)
	}
	if r := d.Modules[1].Steps[0].Resources[0]; r.Kind != track.KindCourse || r.LinkStatus != track.LinkUnchecked {
		t.Errorf("course = %+v", r)
	}

	// Same title again gets the next free slug; the UUID works as a reference too.
	again, err := svc.CreateTrack(ctx, sampleInput(), track.SourceImport)
	if err != nil || again.Track.Slug != "redes-de-computadores-2" {
		t.Fatalf("second slug = %q, %v", again.Track.Slug, err)
	}
	if _, err := svc.GetDetail(ctx, again.Track.ID.String()); err != nil {
		t.Errorf("lookup by id: %v", err)
	}
}

func TestCreateTrackRejectsInvalidInput(t *testing.T) {
	svc, _, _ := newService(t)
	_, err := svc.CreateTrack(context.Background(), track.Input{Title: ""}, track.SourceManual)
	var ve *track.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want ValidationError, got %v", err)
	}
	list, _ := svc.ListOverviews(context.Background())
	if len(list) != 0 {
		t.Error("nothing should be stored")
	}
}

func TestProgressFlow(t *testing.T) {
	svc, clk, _ := newService(t)
	ctx := context.Background()
	created, err := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	osi := d.Modules[0].Steps[0]
	video := osi.Resources[0]

	// Playing a video starts its step and remembers the position.
	clk.t = clk.t.Add(time.Hour)
	res, err := svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: 120, Duration: 600})
	if err != nil {
		t.Fatalf("progress: %v", err)
	}
	if res.PositionSeconds != 120 || res.CompletedAt != nil || *res.DurationSeconds != 600 {
		t.Errorf("resource = %+v", res)
	}
	step, _ := svc.GetStep(ctx, osi.ID)
	if step.Status != track.StepDoing {
		t.Errorf("step should be doing, got %s", step.Status)
	}

	// 90% counts as watched.
	res, _ = svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: 540, Duration: 600})
	if res.CompletedAt == nil {
		t.Error("90% should complete the video")
	}

	// The dashboard points at the step in progress and its next resource.
	list, err := svc.ListOverviews(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("overviews = %v, %v", list, err)
	}
	o := list[0]
	if o.CurrentStep == nil || o.CurrentStep.ID != osi.ID || o.NextResource == nil || o.NextResource.ID != osi.Resources[1].ID {
		t.Errorf("overview = %+v next=%+v", o.CurrentStep, o.NextResource)
	}

	// A week without activity makes it stale; resuming clears that.
	clk.t = clk.t.Add(8 * 24 * time.Hour)
	list, _ = svc.ListOverviews(ctx)
	if !list[0].Stale || list[0].DaysIdle != 8 {
		t.Errorf("should be stale: %+v", list[0].Progress)
	}
	active := track.StatusActive
	if _, err := svc.UpdateTrack(ctx, created.Track.Slug, track.Patch{Status: &active}); err != nil {
		t.Fatal(err)
	}
	list, _ = svc.ListOverviews(ctx)
	if list[0].Stale {
		t.Error("resuming should clear stale")
	}

	// Pausing hides it from the stale list; working on a step reactivates it.
	paused := track.StatusPaused
	if _, err := svc.UpdateTrack(ctx, created.Track.Slug, track.Patch{Status: &paused}); err != nil {
		t.Fatal(err)
	}
	clk.t = clk.t.Add(30 * 24 * time.Hour)
	list, _ = svc.ListOverviews(ctx)
	if list[0].Stale || list[0].Status != track.StatusPaused {
		t.Errorf("paused track: %+v", list[0])
	}
	doing := track.StepDoing
	if _, err := svc.UpdateStep(ctx, d.Modules[1].Steps[0].ID, track.StepPatch{Status: &doing}); err != nil {
		t.Fatal(err)
	}
	tr, _ := svc.GetTrack(ctx, created.Track.Slug)
	if tr.Status != track.StatusActive {
		t.Errorf("working on a step should reactivate, got %s", tr.Status)
	}

	// Finishing every step finishes the track; reopening one reopens it.
	done := track.StepDone
	for _, m := range d.Modules {
		for _, st := range m.Steps {
			if _, err := svc.UpdateStep(ctx, st.ID, track.StepPatch{Status: &done}); err != nil {
				t.Fatal(err)
			}
		}
	}
	tr, _ = svc.GetTrack(ctx, created.Track.Slug)
	if tr.Status != track.StatusDone {
		t.Errorf("all steps done: status %s", tr.Status)
	}
	todo := track.StepTodo
	if _, err := svc.UpdateStep(ctx, osi.ID, track.StepPatch{Status: &todo}); err != nil {
		t.Fatal(err)
	}
	tr, _ = svc.GetTrack(ctx, created.Track.Slug)
	if tr.Status != track.StatusActive {
		t.Errorf("reopened step: status %s", tr.Status)
	}
	st, _ := svc.GetStep(ctx, osi.ID)
	if st.CompletedAt != nil {
		t.Error("completed_at should be cleared when a step is reopened")
	}

	activity, err := svc.RecentActivity(ctx, 50)
	if err != nil || len(activity) == 0 || activity[0].TrackSlug != created.Track.Slug {
		t.Errorf("activity = %v, %v", activity, err)
	}
}

func TestVideoProgressValidation(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)

	course := d.Modules[1].Steps[0].Resources[0]
	var ve *track.ValidationError
	if _, err := svc.UpdateVideoProgress(ctx, course.ID, track.VideoProgress{Position: 10, Duration: 100}); !errors.As(err, &ve) {
		t.Errorf("course progress should be rejected, got %v", err)
	}
	video := d.Modules[0].Steps[0].Resources[0]
	if _, err := svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: -1, Duration: 100}); !errors.As(err, &ve) {
		t.Errorf("negative position should be rejected, got %v", err)
	}
	if res, err := svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: 500, Duration: 100}); err != nil || res.PositionSeconds != 100 {
		t.Errorf("position past the end is clamped: %+v %v", res, err)
	}
	if _, err := svc.UpdateVideoProgress(ctx, uuid.New(), track.VideoProgress{Position: 1, Duration: 1}); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("unknown resource: %v", err)
	}
}

func TestAddStepsReusesModuleByTitle(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceMCP)

	added, err := svc.AddSteps(ctx, created.Track.Slug, "transporte", []track.StepInput{{Title: "UDP"}})
	if err != nil {
		t.Fatalf("AddSteps: %v", err)
	}
	if added.Module.Title != "Transporte" {
		t.Errorf("should reuse the existing module, got %q", added.Module.Title)
	}
	if _, err := svc.AddSteps(ctx, created.Track.Slug, "Aplicação", []track.StepInput{{Title: "HTTP"}}); err != nil {
		t.Fatal(err)
	}
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	if len(d.Modules) != 3 || d.Modules[2].Title != "Aplicação" || len(d.Modules[1].Steps) != 2 || d.Modules[1].Steps[1].Title != "UDP" {
		t.Errorf("tree after AddSteps = %+v", d.Modules)
	}
	if _, err := svc.AddSteps(ctx, "does-not-exist", "x", []track.StepInput{{Title: "y"}}); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("unknown track: %v", err)
	}
}

func TestReorderAndDelete(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)

	if _, err := svc.MoveModule(ctx, d.Modules[1].ID, track.Up); err != nil {
		t.Fatalf("MoveModule: %v", err)
	}
	if _, err := svc.MoveStep(ctx, d.Modules[0].Steps[0].ID, track.Down); err != nil {
		t.Fatalf("MoveStep: %v", err)
	}
	if _, err := svc.MoveResource(ctx, d.Modules[0].Steps[0].Resources[1].ID, track.Up); err != nil {
		t.Fatalf("MoveResource: %v", err)
	}
	// Moving past the edge is a no-op.
	if _, err := svc.MoveModule(ctx, d.Modules[1].ID, track.Up); err != nil {
		t.Fatalf("MoveModule at edge: %v", err)
	}

	after, _ := svc.GetDetail(ctx, created.Track.Slug)
	if after.Modules[0].Title != "Transporte" || after.Modules[1].Steps[0].Title != "Endereçamento IP" {
		t.Errorf("order = %q, %q", after.Modules[0].Title, after.Modules[1].Steps[0].Title)
	}
	if after.Modules[1].Steps[1].Resources[0].Title != "Mesmo vídeo" {
		t.Errorf("resource order = %+v", after.Modules[1].Steps[1].Resources)
	}

	if _, err := svc.DeleteModule(ctx, after.Modules[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteTrack(ctx, created.Track.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteTrack(ctx, created.Track.ID); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestCourseProgress(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	course := d.Modules[1].Steps[0].Resources[0]

	note := " módulo 3/12 "
	res, err := svc.UpdateResource(ctx, course.ID, track.ResourcePatch{ProgressNote: &note})
	if err != nil || res.ProgressNote != "módulo 3/12" {
		t.Fatalf("note = %q, %v", res.ProgressNote, err)
	}
	st, _ := svc.GetStep(ctx, d.Modules[1].Steps[0].ID)
	if st.Status != track.StepDoing {
		t.Errorf("course progress should start the step, got %s", st.Status)
	}
	yes, no := true, false
	if res, _ = svc.UpdateResource(ctx, course.ID, track.ResourcePatch{Completed: &yes}); res.CompletedAt == nil {
		t.Error("completed should be set")
	}
	if res, _ = svc.UpdateResource(ctx, course.ID, track.ResourcePatch{Completed: &no}); res.CompletedAt != nil {
		t.Error("completed should be cleared")
	}
}

func TestLimitsCountRowsNotPositions(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	const limit = 20 // resources per step
	resources := make([]track.ResourceInput, limit)
	for i := range resources {
		resources[i] = track.ResourceInput{Kind: "course", URL: "https://example.com/c/" + uuid.NewString()}
	}
	created, err := svc.CreateTrack(ctx, track.Input{
		Title:   "Limites",
		Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{Title: "S", Resources: resources}}}},
	}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	step := d.Modules[0].Steps[0]

	extra := track.ResourceInput{Kind: "course", URL: "https://example.com/extra"}
	var ve *track.ValidationError
	if _, _, err := svc.AddResource(ctx, step.ID, extra); !errors.As(err, &ve) {
		t.Fatalf("step at the limit should refuse, got %v", err)
	}
	if _, err := svc.DeleteResource(ctx, step.Resources[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.AddResource(ctx, step.ID, extra); err != nil {
		t.Fatalf("after a delete there is room again: %v", err)
	}
}

func TestConcurrentStepUpdatesFinishTrack(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	for round := range 10 {
		created, err := svc.CreateTrack(ctx, track.Input{
			Title:   "Concorrência",
			Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{Title: "A"}, {Title: "B"}}}},
		}, track.SourceManual)
		if err != nil {
			t.Fatal(err)
		}
		d, _ := svc.GetDetail(ctx, created.Track.Slug)

		done := track.StepDone
		var wg sync.WaitGroup
		errs := make(chan error, 2)
		for _, st := range d.Modules[0].Steps {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, err := svc.UpdateStep(ctx, st.ID, track.StepPatch{Status: &done})
				errs <- err
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("round %d: %v", round, err)
			}
		}
		tr, _ := svc.GetTrack(ctx, created.Track.Slug)
		if tr.Status != track.StatusDone {
			t.Fatalf("round %d: both steps done but track is %s", round, tr.Status)
		}
	}
}

func TestResumingAPausedTrackFromAStepInProgress(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	video := d.Modules[0].Steps[0].Resources[0]

	if _, err := svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: 10, Duration: 600}); err != nil {
		t.Fatal(err)
	}
	paused := track.StatusPaused
	if _, err := svc.UpdateTrack(ctx, created.Track.Slug, track.Patch{Status: &paused}); err != nil {
		t.Fatal(err)
	}
	// The step is already "doing"; watching more of the video must still reactivate the track.
	if _, err := svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: 60, Duration: 600}); err != nil {
		t.Fatal(err)
	}
	tr, _ := svc.GetTrack(ctx, created.Track.Slug)
	if tr.Status != track.StatusActive {
		t.Errorf("track should be active again, got %s", tr.Status)
	}
}

func TestVideoProgressIgnoresOutOfOrderReports(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	video := d.Modules[0].Steps[0].Resources[0]

	report := func(pos int, session string, seq int64) track.Resource {
		t.Helper()
		res, err := svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: pos, Duration: 600, Session: session, Seq: seq})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	report(120, "page-a", 2)
	if res := report(60, "page-a", 1); res.PositionSeconds != 120 {
		t.Errorf("older report from the same page must be ignored, got %d", res.PositionSeconds)
	}
	if res := report(130, "page-a", 3); res.PositionSeconds != 130 {
		t.Errorf("newer report must win, got %d", res.PositionSeconds)
	}
	// Another device or page starts its own sequence.
	if res := report(30, "page-b", 1); res.PositionSeconds != 30 {
		t.Errorf("a new session must be accepted, got %d", res.PositionSeconds)
	}
	var ve *track.ValidationError
	if _, err := svc.UpdateVideoProgress(ctx, video.ID, track.VideoProgress{Position: 1, Session: "bad session!"}); !errors.As(err, &ve) {
		t.Errorf("malformed session should be rejected, got %v", err)
	}
}

func TestDigestClaimIsOncePerDay(t *testing.T) {
	svc, clk, _ := newService(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	if ok, err := svc.ClaimDigest(ctx, day); !ok || err != nil {
		t.Fatalf("first claim = %v, %v", ok, err)
	}
	if ok, _ := svc.ClaimDigest(ctx, day); ok {
		t.Error("second claim of the same day must fail")
	}
	if err := svc.ReleaseDigest(ctx, day); err != nil {
		t.Fatal(err)
	}
	if ok, _ := svc.ClaimDigest(ctx, day); !ok {
		t.Error("released day can be claimed again")
	}

	// A claim whose holder died expires; a sent day never reopens.
	clk.t = clk.t.Add(11 * time.Minute)
	if ok, _ := svc.ClaimDigest(ctx, day); !ok {
		t.Fatal("an expired claim should be taken over")
	}
	if err := svc.MarkDigestSent(ctx, day); err != nil {
		t.Fatal(err)
	}
	clk.t = clk.t.Add(time.Hour)
	if ok, _ := svc.ClaimDigest(ctx, day); ok {
		t.Error("a sent day must not be claimed again")
	}
	if err := svc.ReleaseDigest(ctx, day); err != nil {
		t.Fatal(err)
	}
	if ok, _ := svc.ClaimDigest(ctx, day); ok {
		t.Error("release must not reopen a sent day")
	}
}

func TestAutosaveIgnoresOutOfOrderNotes(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	step := d.Modules[0].Steps[0]
	course := d.Modules[1].Steps[0].Resources[0]

	save := func(text string, seq int64) string {
		t.Helper()
		st, err := svc.UpdateStep(ctx, step.ID, track.StepPatch{Notes: &text, NotesOrder: &track.WriteOrder{Session: "pg1", Seq: seq}})
		if err != nil {
			t.Fatal(err)
		}
		return st.Notes
	}
	save("novo texto", 2)
	if got := save("texto velho", 1); got != "novo texto" {
		t.Errorf("an older save must not overwrite: %q", got)
	}
	if got := save("mais novo", 3); got != "mais novo" {
		t.Errorf("a newer save wins: %q", got)
	}

	note := func(text string, session string, seq int64) string {
		t.Helper()
		res, err := svc.UpdateResource(ctx, course.ID, track.ResourcePatch{ProgressNote: &text, NoteOrder: &track.WriteOrder{Session: session, Seq: seq}})
		if err != nil {
			t.Fatal(err)
		}
		return res.ProgressNote
	}
	note("aula 5", "pg1", 5)
	if got := note("aula 4", "pg1", 4); got != "aula 5" {
		t.Errorf("course note went back: %q", got)
	}
	if got := note("aula 6", "pg2", 1); got != "aula 6" {
		t.Errorf("another page starts its own sequence: %q", got)
	}
}

// failingVideos simulates YouTube not answering.
type failingVideos struct{}

func (failingVideos) Lookup(context.Context, string) (youtube.Video, error) {
	return youtube.Video{}, errors.New("timeout")
}

func TestUncheckedVideosAreReported(t *testing.T) {
	pool := testutil.NewPool(t)
	svc := track.NewService(pool, track.Options{Videos: failingVideos{}})
	created, err := svc.CreateTrack(context.Background(), track.Input{
		Title: "Sem YouTube",
		Modules: []track.ModuleInput{{Title: "M", Steps: []track.StepInput{{Title: "S", Resources: []track.ResourceInput{
			{URL: "https://youtu.be/aaaaaaaaaaa"},
		}}}}},
	}, track.SourceMCP)
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Warnings) != 1 || !strings.Contains(created.Warnings[0], "não deu para conferir") {
		t.Fatalf("warnings = %v", created.Warnings)
	}
	d, _ := svc.GetDetail(context.Background(), created.Track.Slug)
	if r := d.Modules[0].Steps[0].Resources[0]; r.LinkStatus != track.LinkUnchecked {
		t.Errorf("link status = %s, want unchecked", r.LinkStatus)
	}
}

func TestClaudeNotesAreSeparateFromUserNotes(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceMCP)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	stepID := d.Modules[0].Steps[0].ID

	mine := "minhas anotações"
	if _, err := svc.UpdateStep(ctx, stepID, track.StepPatch{Notes: &mine}); err != nil {
		t.Fatal(err)
	}
	note, err := svc.AddStepNote(ctx, stepID, "  **Resumo** do Claude  ")
	if err != nil || note.Body != "**Resumo** do Claude" {
		t.Fatalf("AddStepNote = %+v, %v", note, err)
	}

	// Saving the notes box (with the text the page had) leaves Claude's note alone.
	stale := "minhas anotações, editadas"
	if _, err := svc.UpdateStep(ctx, stepID, track.StepPatch{Notes: &stale}); err != nil {
		t.Fatal(err)
	}
	sd, _ := svc.GetStep(ctx, stepID)
	if sd.Notes != stale || len(sd.ClaudeNotes) != 1 || sd.ClaudeNotes[0].ID != note.ID {
		t.Fatalf("step = notes %q, claude %+v", sd.Notes, sd.ClaudeNotes)
	}
	d, _ = svc.GetDetail(ctx, created.Track.Slug)
	if got := d.Modules[0].Steps[0].ClaudeNotes; len(got) != 1 || len(d.Modules[0].Steps[1].ClaudeNotes) != 0 {
		t.Errorf("detail notes = %+v", got)
	}

	var ve *track.ValidationError
	if _, err := svc.AddStepNote(ctx, stepID, "   "); !errors.As(err, &ve) {
		t.Errorf("empty note: %v", err)
	}
	if _, err := svc.AddStepNote(ctx, stepID, strings.Repeat("a", 4001)); !errors.As(err, &ve) {
		t.Errorf("long note: %v", err)
	}
	if _, err := svc.AddStepNote(ctx, uuid.New(), "x"); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("unknown step: %v", err)
	}

	gotStep, err := svc.DeleteStepNote(ctx, note.ID)
	if err != nil || gotStep != stepID {
		t.Fatalf("DeleteStepNote = %v, %v", gotStep, err)
	}
	if sd, _ := svc.GetStep(ctx, stepID); len(sd.ClaudeNotes) != 0 || sd.Notes != stale {
		t.Errorf("after delete: %+v", sd)
	}
	if _, err := svc.DeleteStepNote(ctx, note.ID); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestUpdateStepWithNoteIsAtomic(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceMCP)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	stepID := d.Modules[0].Steps[0].ID

	done, note := track.StepDone, "Resumo."
	if _, err := svc.UpdateStep(ctx, stepID, track.StepPatch{Status: &done, ClaudeNote: &note}); err != nil {
		t.Fatal(err)
	}
	sd, _ := svc.GetStep(ctx, stepID)
	if sd.Status != track.StepDone || len(sd.ClaudeNotes) != 1 {
		t.Fatalf("both changes should apply: %+v", sd)
	}

	// A note that cannot be stored must roll back the status change too.
	doing, empty := track.StepDoing, "   "
	var ve *track.ValidationError
	if _, err := svc.UpdateStep(ctx, stepID, track.StepPatch{Status: &doing, ClaudeNote: &empty}); !errors.As(err, &ve) {
		t.Fatalf("empty note should fail: %v", err)
	}
	for range 199 {
		if _, err := svc.AddStepNote(ctx, stepID, "x"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.UpdateStep(ctx, stepID, track.StepPatch{Status: &doing, ClaudeNote: &note}); !errors.As(err, &ve) {
		t.Fatalf("note over the limit should fail: %v", err)
	}
	if sd, _ := svc.GetStep(ctx, stepID); sd.Status != track.StepDone || len(sd.ClaudeNotes) != 200 {
		t.Errorf("failed update must change nothing: status %s, %d notes", sd.Status, len(sd.ClaudeNotes))
	}
}

func TestDeletedFilesAreRecordedOnCascade(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, _ := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	d, _ := svc.GetDetail(ctx, created.Track.Slug)
	step := d.Modules[0].Steps[0]

	res, err := svc.AddFileResource(ctx, step.ID, "", track.FileInput{Key: "0123456789abcdef0123456789abcdef", Name: "aula.pdf", Type: "application/pdf", Size: 10})
	if err != nil || res.Title != "aula" || res.Kind != track.KindFile {
		t.Fatalf("AddFileResource = %+v, %v", res, err)
	}
	if inUse, _ := svc.FileKeysInUse(ctx); !inUse[res.FileKey] {
		t.Fatal("file should be in use")
	}
	// Deleting the whole module (a cascade, not DeleteResource) is recorded too.
	if _, err := svc.DeleteModule(ctx, d.Modules[0].ID); err != nil {
		t.Fatal(err)
	}
	deleted, err := svc.DeletedFiles(ctx)
	if err != nil || deleted[res.FileKey].IsZero() {
		t.Fatalf("deleted files = %v, %v", deleted, err)
	}
	if inUse, _ := svc.FileKeysInUse(ctx); inUse[res.FileKey] {
		t.Error("deleted file still in use")
	}
	if err := svc.ForgetDeletedFiles(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if deleted, _ := svc.DeletedFiles(ctx); len(deleted) != 0 {
		t.Errorf("records not forgotten: %v", deleted)
	}
}
