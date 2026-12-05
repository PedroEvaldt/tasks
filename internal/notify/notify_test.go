package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/track"
)

type fakeSource struct {
	mu       sync.Mutex
	tracks   []track.Overview
	claimed  map[time.Time]bool
	released int
}

func (f *fakeSource) ListOverviews(context.Context) ([]track.Overview, error) { return f.tracks, nil }

func (f *fakeSource) ClaimDigest(_ context.Context, day time.Time) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.claimed[day] {
		return false, nil
	}
	f.claimed[day] = true
	return true, nil
}

func (f *fakeSource) MarkDigestSent(context.Context, time.Time) error { return nil }

func (f *fakeSource) ReleaseDigest(_ context.Context, day time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.claimed, day)
	f.released++
	return nil
}

func overview(title, slug string, stale bool, days int) track.Overview {
	return track.Overview{
		Track: track.Track{ID: uuid.New(), Slug: slug, Title: title, Status: track.StatusActive},
		Progress: track.Progress{
			Stale: stale, DaysIdle: days, Percent: 40,
			CurrentStep: &track.StepRef{Title: "TCP", ModuleTitle: "Transporte"},
		},
	}
}

func TestMessage(t *testing.T) {
	d := New(Options{PublicUIURL: "http://proxmox:8080/", StaleDays: 7})
	if msg := d.Message([]track.Overview{overview("Redes", "redes", false, 1)}); msg != "" {
		t.Errorf("no stale track should mean no message, got %q", msg)
	}
	msg := d.Message([]track.Overview{
		overview("Redes", "redes", true, 12),
		overview("Fresca", "fresca", false, 0),
		overview("**@everyone** _SO_\nlinha", "so", true, 9),
	})
	for _, want := range []string{
		"sem atividade há 7 dias",
		"• **Redes**: parada há 12 dias · 40% · próximo: Transporte › TCP",
		"<http://proxmox:8080/t/redes>",
		"• **@everyone SO linha**",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message misses %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "Fresca") {
		t.Error("only stale tracks are listed")
	}
}

func TestMessageFitsDiscordLimit(t *testing.T) {
	d := New(Options{PublicUIURL: "http://x", StaleDays: 7})
	var many []track.Overview
	for i := range 30 {
		many = append(many, overview(strings.Repeat("Título longo ", 20), "t"+string(rune('a'+i%26)), true, 30))
	}
	msg := d.Message(many)
	if n := len([]rune(msg)); n > discordLimit {
		t.Errorf("message has %d characters", n)
	}
	listed := strings.Count(msg, "• ")
	var rest int
	_, tail, found := strings.Cut(msg, "… e mais ")
	if !found {
		t.Fatalf("tracks past the limit should be counted:\n%s", msg)
	}
	if _, err := fmt.Sscanf(tail, "%d.", &rest); err != nil {
		t.Fatalf("bad count line: %v", err)
	}
	if listed == 0 || listed > maxListed || listed+rest != 30 {
		t.Errorf("listed %d + rest %d, want 30", listed, rest)
	}
}

func TestTickSendsOncePerDayAfterTheHour(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	status := http.StatusNoContent
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		bodies = append(bodies, m)
		code := status
		mu.Unlock()
		w.WriteHeader(code)
	}))
	defer hook.Close()

	loc, _ := time.LoadLocation("America/Sao_Paulo")
	now := time.Date(2026, 12, 4, 8, 30, 0, 0, loc)
	src := &fakeSource{tracks: []track.Overview{overview("Redes", "redes", true, 10)}, claimed: map[time.Time]bool{}}
	d := New(Options{
		Source: src, WebhookURL: hook.URL, Hour: 9, Location: loc, StaleDays: 7,
		Client: hook.Client(), Now: func() time.Time { return now },
	})
	ctx := context.Background()

	d.Tick(ctx)
	if len(bodies) != 0 {
		t.Fatal("nothing before the hour")
	}
	now = now.Add(time.Hour)
	d.Tick(ctx)
	d.Tick(ctx)
	if len(bodies) != 1 {
		t.Fatalf("want exactly one message today, got %d", len(bodies))
	}
	mentions, _ := bodies[0]["allowed_mentions"].(map[string]any)
	if parse, ok := mentions["parse"].([]any); !ok || len(parse) != 0 {
		t.Errorf("mentions must be disabled: %v", bodies[0]["allowed_mentions"])
	}

	// Next day the webhook fails: the day is released and retried after a pause.
	now = now.Add(24 * time.Hour)
	mu.Lock()
	status = http.StatusInternalServerError
	mu.Unlock()
	d.Tick(ctx)
	if src.released != 1 {
		t.Fatalf("failed send should release the day, released=%d", src.released)
	}
	mu.Lock()
	status = http.StatusNoContent
	mu.Unlock()
	now = now.Add(time.Minute)
	d.Tick(ctx)
	if len(bodies) != 2 {
		t.Errorf("retry must wait %v, got %d calls", retryAfterFail, len(bodies))
	}
	now = now.Add(retryAfterFail)
	d.Tick(ctx)
	if len(bodies) != 3 {
		t.Errorf("retry after the pause should send, got %d calls", len(bodies))
	}
}

func TestWebhookErrorHidesTheURL(t *testing.T) {
	d := New(Options{WebhookURL: "https://127.0.0.1:1/api/webhooks/123/SECRET", Client: &http.Client{Timeout: time.Second}})
	err := d.post(context.Background(), "x")
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error = %v", err)
	}
	var target interface{ Timeout() bool }
	_ = errors.As(err, &target)
}
