package track

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Redes de Computadores: TCP/IP":        "redes-de-computadores-tcp-ip",
		"Introdução à Programação":             "introducao-a-programacao",
		"  --Go!!  ":                           "go",
		"日本語":                                  "trilha",
		"":                                     "trilha",
		strings.Repeat("a", 80):                strings.Repeat("a", 60),
		"12345678-1234-1234-1234-123456789abc": "trilha-12345678-1234-1234-1234-123456789abc",
		"0123456789abcdef0123456789abcdef":     "trilha-0123456789abcdef0123456789abcdef",
	}
	for in, want := range cases {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlanFromResourceKinds(t *testing.T) {
	cases := []struct {
		name, kind, url string
		wantKind        string
		wantID          string
		wantWarn        bool
		wantErr         bool
	}{
		{name: "video inferred", url: "https://youtu.be/dQw4w9WgXcQ", wantKind: KindYouTube, wantID: "dQw4w9WgXcQ"},
		{name: "video declared as course", kind: "course", url: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", wantKind: KindYouTube, wantID: "dQw4w9WgXcQ"},
		{name: "playlist as youtube", kind: "youtube", url: "https://www.youtube.com/playlist?list=PL1", wantKind: KindCourse, wantWarn: true},
		{name: "playlist inferred", url: "https://www.youtube.com/playlist?list=PL1", wantKind: KindCourse},
		{name: "course", kind: "Course", url: "https://www.udemy.com/course/go", wantKind: KindCourse},
		{name: "unknown inferred", url: "https://go.dev/doc", wantKind: KindOther},
		{name: "youtube kind on other site", kind: "youtube", url: "https://vimeo.com/1", wantErr: true},
		{name: "bad kind", kind: "book", url: "https://x.com", wantErr: true},
		{name: "file kind needs an upload", kind: "file", url: "https://x.com/a.pdf", wantErr: true},
		{name: "no scheme", url: "www.udemy.com/course/go", wantErr: true},
		{name: "javascript", url: "javascript:alert(1)", wantErr: true},
		{name: "empty", url: "  ", wantErr: true},
		{name: "too long", url: "https://x.com/" + strings.Repeat("a", maxURLLen), wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var p problems
			pr, warnings := planFromResource(&p, "r", ResourceInput{Kind: c.kind, URL: c.url})
			if gotErr := p.err() != nil; gotErr != c.wantErr {
				t.Fatalf("err = %v, want error %v", p.err(), c.wantErr)
			}
			if c.wantErr {
				return
			}
			if pr.kind != c.wantKind || pr.youtubeID != c.wantID {
				t.Errorf("kind/id = %q/%q, want %q/%q", pr.kind, pr.youtubeID, c.wantKind, c.wantID)
			}
			if (len(warnings) > 0) != c.wantWarn {
				t.Errorf("warnings = %v", warnings)
			}
			if c.wantID != "" && pr.url != "https://www.youtube.com/watch?v="+c.wantID {
				t.Errorf("url not canonical: %q", pr.url)
			}
		})
	}
}

func TestPlanFromTrackReportsEveryProblemWithItsPlace(t *testing.T) {
	_, _, err := planFromTrack(Input{
		Title: " ",
		Modules: []ModuleInput{{
			Title: "M1",
			Steps: []StepInput{
				{Title: "ok"},
				{Title: "", Resources: []ResourceInput{{URL: "ftp://x"}}},
			},
		}},
	})
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want ValidationError, got %v", err)
	}
	joined := strings.Join(ve.Problems, "\n")
	for _, want := range []string{
		"título da trilha é obrigatório",
		"módulo 1 › passo 2: título do passo é obrigatório",
		"módulo 1 › passo 2 › recurso 1: URL precisa começar com http:// ou https://",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
}

func TestPlanFromTrackLimits(t *testing.T) {
	in := Input{Title: "x", Modules: make([]ModuleInput, maxModules+1)}
	if _, _, err := planFromTrack(in); err == nil {
		t.Error("too many modules should fail")
	}
	in = Input{Title: strings.Repeat("é", maxTitleLen+1)}
	if _, _, err := planFromTrack(in); err == nil {
		t.Error("title over the limit should fail")
	}
	in = Input{Title: strings.Repeat("é", maxTitleLen)}
	if _, _, err := planFromTrack(in); err != nil {
		t.Errorf("title at the limit (counted in runes) should pass: %v", err)
	}
}

func TestComputeProgress(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	a, b, c, d := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	steps := []stepState{
		{id: a, title: "A", status: StepDone},
		{id: b, title: "B", status: StepTodo},
		{id: c, title: "C", status: StepDoing, moduleTitle: "M2"},
		{id: d, title: "D", status: StepSkipped},
	}

	p := computeProgress(steps, StatusActive, now.Add(-8*24*time.Hour), now, 7*24*time.Hour)
	if p.TotalSteps != 4 || p.FinishedSteps != 2 || p.Percent != 50 {
		t.Errorf("counts = %+v", p)
	}
	if p.CurrentStep == nil || p.CurrentStep.ID != c || p.CurrentStep.ModuleTitle != "M2" {
		t.Errorf("a step in progress wins over the first todo: %+v", p.CurrentStep)
	}
	if !p.Stale || p.DaysIdle != 8 {
		t.Errorf("stale = %v, days = %d", p.Stale, p.DaysIdle)
	}

	steps[2].status = StepDone
	p = computeProgress(steps, StatusActive, now.Add(-time.Hour), now, 7*24*time.Hour)
	if p.CurrentStep == nil || p.CurrentStep.ID != b {
		t.Errorf("first todo when nothing is in progress: %+v", p.CurrentStep)
	}
	if p.Stale || p.DaysIdle != 0 {
		t.Errorf("recent track should not be stale: %+v", p)
	}

	if p := computeProgress(steps, StatusPaused, now.Add(-30*24*time.Hour), now, 7*24*time.Hour); p.Stale {
		t.Error("a paused track is never stale")
	}
	if p := computeProgress(nil, StatusActive, now, now, time.Hour); p.Percent != 0 || p.CurrentStep != nil {
		t.Errorf("empty track: %+v", p)
	}
}

func TestNextResource(t *testing.T) {
	done := time.Now()
	res := []Resource{
		{Title: "watched", CompletedAt: &done},
		{Title: "broken", LinkStatus: LinkBroken},
		{Title: "good", LinkStatus: LinkOK},
	}
	if r := nextResource(res); r == nil || r.Title != "good" {
		t.Errorf("want the first working resource, got %+v", r)
	}
	if r := nextResource(res[:2]); r == nil || r.Title != "broken" {
		t.Errorf("fall back to a broken link over nothing, got %+v", r)
	}
	if r := nextResource(res[:1]); r != nil {
		t.Errorf("all completed: want nil, got %+v", r)
	}
}
