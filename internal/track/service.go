package track

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/PedroEvaldt/tasks/internal/db/dbq"
	"github.com/PedroEvaldt/tasks/internal/youtube"
)

// VideoLookup checks a YouTube video. *youtube.Checker implements it.
type VideoLookup interface {
	Lookup(ctx context.Context, videoID string) (youtube.Video, error)
}

// Options configure a Service.
type Options struct {
	// StaleAfter is how long an active track may go without activity
	// before it shows up as stale.
	StaleAfter time.Duration
	// Videos checks YouTube links. Nil leaves them unchecked.
	Videos VideoLookup
	// Now defaults to time.Now; tests replace it.
	Now    func() time.Time
	Logger *slog.Logger
}

// Service implements every use case on top of PostgreSQL.
type Service struct {
	pool       *pgxpool.Pool
	q          *dbq.Queries
	videos     VideoLookup
	staleAfter time.Duration
	now        func() time.Time
	logger     *slog.Logger
}

// NewService builds a Service.
func NewService(pool *pgxpool.Pool, opts Options) *Service {
	s := &Service{
		pool:       pool,
		q:          dbq.New(pool),
		videos:     opts.Videos,
		staleAfter: opts.StaleAfter,
		now:        opts.Now,
		logger:     opts.Logger,
	}
	if s.staleAfter <= 0 {
		s.staleAfter = 7 * 24 * time.Hour
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.logger == nil {
		s.logger = slog.New(slog.DiscardHandler)
	}
	return s
}

// StaleAfter reports the configured idle threshold.
func (s *Service) StaleAfter() time.Duration { return s.staleAfter }

func (s *Service) inTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(s.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// readTx runs fn on one consistent snapshot, so reads made in several
// queries (tracks, then steps, then resources) cannot see a half-applied write.
func (s *Service) readTx(ctx context.Context, fn func(q *dbq.Queries) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fmt.Errorf("begin read: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return fn(s.q.WithTx(tx))
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// activity records an event and refreshes the track's last activity.
func (s *Service) activity(ctx context.Context, q *dbq.Queries, trackID uuid.UUID, stepID, resourceID *uuid.UUID, kind string, detail map[string]any) error {
	at := s.now()
	if detail == nil {
		detail = map[string]any{}
	}
	raw, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("encode activity: %w", err)
	}
	if err := q.InsertActivity(ctx, dbq.InsertActivityParams{
		TrackID: trackID, StepID: stepID, ResourceID: resourceID, Kind: kind, Detail: raw, CreatedAt: at,
	}); err != nil {
		return fmt.Errorf("insert activity: %w", err)
	}
	if err := q.TouchTrack(ctx, dbq.TouchTrackParams{ID: trackID, At: at}); err != nil {
		return fmt.Errorf("touch track: %w", err)
	}
	return nil
}

// resolveTrack finds a track by UUID or slug. Slugs never parse as UUIDs
// (see slugify); the slug fallback only covers rows created before that rule.
func resolveTrack(ctx context.Context, q *dbq.Queries, ref string) (dbq.Track, error) {
	if id, err := uuid.Parse(ref); err == nil {
		t, err := q.GetTrackByID(ctx, id)
		if !errors.Is(err, pgx.ErrNoRows) {
			return t, err
		}
	}
	t, err := q.GetTrackBySlug(ctx, ref)
	return t, notFound(err)
}

// CreateTrack validates the input, checks its YouTube links and stores the
// whole tree in one transaction.
func (s *Service) CreateTrack(ctx context.Context, in Input, source string) (Created, error) {
	switch source {
	case SourceManual, SourceImport, SourceMCP:
	default:
		return Created{}, fmt.Errorf("unknown source %q", source)
	}
	plan, warnings, err := planFromTrack(in)
	if err != nil {
		return Created{}, err
	}
	var all []*planResource
	for i := range plan.modules {
		for j := range plan.modules[i].steps {
			for k := range plan.modules[i].steps[j].resources {
				all = append(all, &plan.modules[i].steps[j].resources[k])
			}
		}
	}
	warnings = append(warnings, s.checkVideos(ctx, all)...)

	var created dbq.Track
	err = s.inTx(ctx, func(q *dbq.Queries) error {
		created, err = s.insertTrack(ctx, q, plan, source)
		if err != nil {
			return err
		}
		for i, m := range plan.modules {
			mod, err := q.InsertModule(ctx, dbq.InsertModuleParams{TrackID: created.ID, Position: int32(i), Title: m.title}) //nolint:gosec // bounded by maxModules
			if err != nil {
				return fmt.Errorf("insert module: %w", err)
			}
			if err := insertSteps(ctx, q, mod.ID, 0, m.steps); err != nil {
				return err
			}
		}
		return s.activity(ctx, q, created.ID, nil, nil, "track_created", map[string]any{"source": source})
	})
	if err != nil {
		return Created{}, err
	}
	return Created{Track: toTrack(created), Warnings: warnings}, nil
}

// insertTrack stores the track under the first free slug.
func (s *Service) insertTrack(ctx context.Context, q *dbq.Queries, plan planTrack, source string) (dbq.Track, error) {
	base := slugify(plan.title)
	for attempt := 1; attempt <= 51; attempt++ {
		slug := base
		switch {
		case attempt == 51:
			var b [3]byte
			_, _ = rand.Read(b[:])
			slug = base + "-" + hex.EncodeToString(b[:])
		case attempt > 1:
			slug = base + "-" + strconv.Itoa(attempt)
		}
		t, err := q.InsertTrack(ctx, dbq.InsertTrackParams{
			Slug: slug, Title: plan.title, Description: plan.description, Goal: plan.goal,
			Source: source, At: s.now(),
		})
		if err == nil {
			return t, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return dbq.Track{}, fmt.Errorf("insert track: %w", err)
		}
	}
	return dbq.Track{}, errors.New("could not find a free slug")
}

func insertSteps(ctx context.Context, q *dbq.Queries, moduleID uuid.UUID, firstPos int, steps []planStep) error {
	for j, st := range steps {
		step, err := q.InsertStep(ctx, dbq.InsertStepParams{
			ModuleID: moduleID, Position: int32(firstPos + j), Title: st.title, Description: st.description, //nolint:gosec // bounded by maxStepsPerMod
		})
		if err != nil {
			return fmt.Errorf("insert step: %w", err)
		}
		for k, r := range st.resources {
			if _, err := insertResource(ctx, q, step.ID, k, r); err != nil {
				return err
			}
		}
	}
	return nil
}

func insertResource(ctx context.Context, q *dbq.Queries, stepID uuid.UUID, pos int, r planResource) (dbq.Resource, error) {
	var ytID *string
	if r.youtubeID != "" {
		ytID = &r.youtubeID
	}
	res, err := q.InsertResource(ctx, dbq.InsertResourceParams{
		StepID: stepID, Position: int32(pos), Kind: r.kind, Url: r.url, Title: r.title, //nolint:gosec // bounded by maxResPerStep
		YoutubeID: ytID, LinkStatus: r.linkStatus,
	})
	if err != nil {
		return dbq.Resource{}, fmt.Errorf("insert resource: %w", err)
	}
	return res, nil
}

// checkVideos looks every YouTube resource up (each video once, a few at a
// time), fills empty titles and returns a warning per unavailable video.
func (s *Service) checkVideos(ctx context.Context, resources []*planResource) []string {
	byID := map[string][]*planResource{}
	var ids []string
	for _, r := range resources {
		if r.youtubeID == "" {
			continue
		}
		if _, seen := byID[r.youtubeID]; !seen {
			ids = append(ids, r.youtubeID)
		}
		byID[r.youtubeID] = append(byID[r.youtubeID], r)
	}

	type result struct {
		video youtube.Video
		err   error
	}
	results := make([]result, len(ids))
	if s.videos != nil && len(ids) > 0 {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		for i, id := range ids {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				v, err := s.videos.Lookup(ctx, id)
				results[i] = result{video: v, err: err}
			}()
		}
		wg.Wait()
	}

	var warnings []string
	for i, id := range ids {
		res := results[i]
		for _, r := range byID[id] {
			switch {
			case s.videos == nil:
				// Checking is turned off: keep the link unchecked.
			case res.err == nil:
				r.linkStatus = LinkOK
				if r.title == "" {
					r.title = truncate(res.video.Title, maxTitleLen)
				}
			case errors.Is(res.err, youtube.ErrUnavailable):
				r.linkStatus = LinkBroken
				warnings = append(warnings, labeled(r.label, "vídeo do YouTube não existe ou não pode ser incorporado ("+r.url+")"))
			default:
				// YouTube did not answer (timeout, network, 5xx): the link is
				// kept as unchecked and the caller is told, so it is not taken
				// as verified.
				s.logger.Warn("youtube check failed", slog.String("video", id), slog.Any("error", res.err))
				warnings = append(warnings, labeled(r.label, "não deu para conferir este vídeo no YouTube agora; confira o link ("+r.url+")"))
			}
			if r.title == "" {
				r.title = "Vídeo do YouTube"
			}
		}
	}
	return warnings
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
