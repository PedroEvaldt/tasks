// Package notify sends a daily Discord message listing the learning tracks
// that went stale, so a forgotten track gets picked up again (or paused on
// purpose).
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/PedroEvaldt/tasks/internal/track"
)

// Source is what the digest needs from the track service.
type Source interface {
	ListOverviews(ctx context.Context) ([]track.Overview, error)
	ClaimDigest(ctx context.Context, day time.Time) (bool, error)
	MarkDigestSent(ctx context.Context, day time.Time) error
	ReleaseDigest(ctx context.Context, day time.Time) error
}

// Options configure a Digest.
type Options struct {
	Source     Source
	WebhookURL string
	// Hour of the day (in Location) from which the digest is sent.
	Hour        int
	Location    *time.Location
	PublicUIURL string
	StaleDays   int
	Client      *http.Client
	Logger      *slog.Logger
	Now         func() time.Time
}

// Digest builds and sends the daily message.
type Digest struct {
	opts        Options
	lastFailure time.Time
}

// New builds a Digest.
func New(opts Options) *Digest {
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: 10 * time.Second}
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Location == nil {
		opts.Location = time.UTC
	}
	opts.PublicUIURL = strings.TrimRight(opts.PublicUIURL, "/")
	return &Digest{opts: opts}
}

const (
	discordLimit   = 2000
	maxListed      = 10
	retryAfterFail = 15 * time.Minute
)

// Message renders the digest for the stale tracks, or "" when none is stale.
func (d *Digest) Message(tracks []track.Overview) string {
	var stale []track.Overview
	for _, o := range tracks {
		if o.Stale {
			stale = append(stale, o)
		}
	}
	if len(stale) == 0 {
		return ""
	}

	header := fmt.Sprintf("📚 **Trilhas paradas** (sem atividade há %d dias ou mais)\n", d.opts.StaleDays)
	const footer = "Pausar uma trilha no painel tira ela deste lembrete."
	// Room kept for the "e mais N" line and the footer.
	const reserve = 60 + len(footer)

	var b strings.Builder
	b.WriteString(header)
	listed := 0
	for _, o := range stale {
		line := fmt.Sprintf("• **%s**: parada há %d dias · %d%%", clip(clean(o.Title), 120), o.DaysIdle, o.Percent)
		if o.CurrentStep != nil {
			line += fmt.Sprintf(" · próximo: %s › %s", clip(clean(o.CurrentStep.ModuleTitle), 80), clip(clean(o.CurrentStep.Title), 80))
		}
		line += fmt.Sprintf("\n  <%s/t/%s>\n", d.opts.PublicUIURL, url.PathEscape(o.Slug))
		if listed == maxListed || utf8.RuneCountInString(b.String())+utf8.RuneCountInString(line)+reserve > discordLimit {
			break
		}
		b.WriteString(line)
		listed++
	}
	if rest := len(stale) - listed; rest > 0 {
		fmt.Fprintf(&b, "… e mais %d.\n", rest)
	}
	b.WriteString(footer)
	return clip(b.String(), discordLimit)
}

// clean keeps a title on one line and stops it from breaking the Markdown.
func clean(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.NewReplacer("*", "", "_", "", "`", "", "~", "", "|", "").Replace(s)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// SendNow sends the digest right away and returns how many stale tracks it
// listed (0 sends nothing).
func (d *Digest) SendNow(ctx context.Context) (int, error) {
	list, err := d.opts.Source.ListOverviews(ctx)
	if err != nil {
		return 0, err
	}
	msg := d.Message(list)
	if msg == "" {
		return 0, nil
	}
	if err := d.post(ctx, msg); err != nil {
		return 0, err
	}
	n := 0
	for _, o := range list {
		if o.Stale {
			n++
		}
	}
	return n, nil
}

func (d *Digest) post(ctx context.Context, content string) error {
	payload, err := json.Marshal(map[string]any{
		"username": "trilhas",
		"content":  content,
		// Titles come from users and Claude: never let them ping anyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.opts.WebhookURL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build webhook request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.opts.Client.Do(req)
	if err != nil {
		// The URL holds the webhook secret; keep it out of logs.
		var uerr *url.Error
		if errors.As(err, &uerr) {
			return fmt.Errorf("discord webhook: %w", uerr.Err)
		}
		return fmt.Errorf("discord webhook: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("discord webhook: status %d", resp.StatusCode)
	}
	return nil
}

// Tick sends today's digest once the configured hour has passed. A failed
// send releases the day and is retried after a pause.
func (d *Digest) Tick(ctx context.Context) {
	now := d.opts.Now().In(d.opts.Location)
	if now.Hour() < d.opts.Hour || now.Sub(d.lastFailure) < retryAfterFail {
		return
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	claimed, err := d.opts.Source.ClaimDigest(ctx, day)
	if err != nil {
		d.opts.Logger.Error("digest claim", slog.Any("error", err))
		return
	}
	if !claimed {
		return
	}
	n, err := d.SendNow(ctx)
	// Closing or releasing the day must happen even when ctx was cancelled
	// by a shutdown in the middle of the send.
	bookkeeping, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err != nil {
		d.lastFailure = now
		d.opts.Logger.Error("digest send", slog.Any("error", err))
		if err := d.opts.Source.ReleaseDigest(bookkeeping, day); err != nil {
			d.opts.Logger.Error("digest release", slog.Any("error", err))
		}
		return
	}
	if err := d.opts.Source.MarkDigestSent(bookkeeping, day); err != nil {
		// The claim expires and the digest may be sent again later today.
		d.opts.Logger.Error("digest mark sent", slog.Any("error", err))
	}
	d.opts.Logger.Info("digest sent", slog.Int("stale_tracks", n))
}

// Run calls Tick every minute until ctx ends.
func (d *Digest) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	d.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.Tick(ctx)
		}
	}
}
