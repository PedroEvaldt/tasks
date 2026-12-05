package track

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/db/dbq"
)

// stepState is the part of a step that progress depends on.
type stepState struct {
	id          uuid.UUID
	title       string
	moduleTitle string
	status      string
}

// computeProgress works out how far along a track is. The current step is
// the first one in progress or, when none is, the first one not started.
func computeProgress(steps []stepState, status string, lastActivity, now time.Time, staleAfter time.Duration) Progress {
	p := Progress{TotalSteps: len(steps)}
	var firstTodo, firstDoing *stepState
	for i := range steps {
		st := &steps[i]
		switch st.status {
		case StepDone, StepSkipped:
			p.FinishedSteps++
		case StepDoing:
			if firstDoing == nil {
				firstDoing = st
			}
		case StepTodo:
			if firstTodo == nil {
				firstTodo = st
			}
		}
	}
	if p.TotalSteps > 0 {
		p.Percent = p.FinishedSteps * 100 / p.TotalSteps
	}
	current := firstDoing
	if current == nil {
		current = firstTodo
	}
	if current != nil {
		p.CurrentStep = &StepRef{ID: current.id, Title: current.title, ModuleTitle: current.moduleTitle}
	}
	idle := now.Sub(lastActivity)
	if idle > 0 {
		p.DaysIdle = int(idle.Hours() / 24)
	}
	p.Stale = status == StatusActive && idle >= staleAfter
	return p
}

// nextResource picks what to open in the current step: the first resource
// not completed, preferring links that are not known to be broken.
func nextResource(resources []Resource) *Resource {
	var fallback *Resource
	for i := range resources {
		r := &resources[i]
		if r.CompletedAt != nil {
			continue
		}
		if r.LinkStatus != LinkBroken {
			return r
		}
		if fallback == nil {
			fallback = r
		}
	}
	return fallback
}

// ListOverviews returns every track with its progress, most recently
// active first.
func (s *Service) ListOverviews(ctx context.Context) ([]Overview, error) {
	var out []Overview
	err := s.readTx(ctx, func(q *dbq.Queries) error {
		var err error
		out, err = s.listOverviews(ctx, q)
		return err
	})
	return out, err
}

func (s *Service) listOverviews(ctx context.Context, q *dbq.Queries) ([]Overview, error) {
	tracks, err := q.ListTracks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tracks: %w", err)
	}
	rows, err := q.ListStepsForOverview(ctx)
	if err != nil {
		return nil, fmt.Errorf("list steps: %w", err)
	}
	byTrack := map[uuid.UUID][]stepState{}
	for _, r := range rows {
		byTrack[r.TrackID] = append(byTrack[r.TrackID], stepState{id: r.ID, title: r.Title, moduleTitle: r.ModuleTitle, status: r.Status})
	}

	now := s.now()
	out := make([]Overview, 0, len(tracks))
	var currentIDs []uuid.UUID
	for _, t := range tracks {
		o := Overview{Track: toTrack(t), Progress: computeProgress(byTrack[t.ID], t.Status, t.LastActivityAt, now, s.staleAfter)}
		if o.CurrentStep != nil {
			currentIDs = append(currentIDs, o.CurrentStep.ID)
		}
		out = append(out, o)
	}

	if len(currentIDs) > 0 {
		res, err := q.ListResourcesBySteps(ctx, currentIDs)
		if err != nil {
			return nil, fmt.Errorf("list resources: %w", err)
		}
		byStep := map[uuid.UUID][]Resource{}
		for _, r := range res {
			byStep[r.StepID] = append(byStep[r.StepID], toResource(r))
		}
		for i := range out {
			if out[i].CurrentStep != nil {
				out[i].NextResource = nextResource(byStep[out[i].CurrentStep.ID])
			}
		}
	}
	return out, nil
}

// GetDetail returns a track, by UUID or slug, with its whole tree.
func (s *Service) GetDetail(ctx context.Context, ref string) (Detail, error) {
	var d Detail
	err := s.readTx(ctx, func(q *dbq.Queries) error {
		var err error
		d, err = s.getDetail(ctx, q, ref)
		return err
	})
	return d, err
}

func (s *Service) getDetail(ctx context.Context, q *dbq.Queries, ref string) (Detail, error) {
	t, err := resolveTrack(ctx, q, ref)
	if err != nil {
		return Detail{}, err
	}
	mods, err := q.ListModulesByTrack(ctx, t.ID)
	if err != nil {
		return Detail{}, fmt.Errorf("list modules: %w", err)
	}
	steps, err := q.ListStepsByTrack(ctx, t.ID)
	if err != nil {
		return Detail{}, fmt.Errorf("list steps: %w", err)
	}
	res, err := q.ListResourcesByTrack(ctx, t.ID)
	if err != nil {
		return Detail{}, fmt.Errorf("list resources: %w", err)
	}

	resByStep := map[uuid.UUID][]Resource{}
	for _, r := range res {
		resByStep[r.StepID] = append(resByStep[r.StepID], toResource(r))
	}
	notes, err := q.ListStepNotesByTrack(ctx, t.ID)
	if err != nil {
		return Detail{}, fmt.Errorf("list notes: %w", err)
	}
	notesByStep := map[uuid.UUID][]StepNote{}
	for _, n := range notes {
		notesByStep[n.StepID] = append(notesByStep[n.StepID], toStepNote(n))
	}
	modIndex := map[uuid.UUID]int{}
	d := Detail{Track: toTrack(t), Modules: make([]Module, 0, len(mods))}
	for i, m := range mods {
		modIndex[m.ID] = i
		d.Modules = append(d.Modules, toModule(m))
	}
	states := make([]stepState, 0, len(steps))
	for _, st := range steps {
		i, ok := modIndex[st.ModuleID]
		if !ok {
			continue // cannot happen inside one snapshot; never attach a step to the wrong module
		}
		step := toStep(st)
		step.Resources = resByStep[st.ID]
		if step.Resources == nil {
			step.Resources = []Resource{}
		}
		if n := notesByStep[st.ID]; n != nil {
			step.ClaudeNotes = n
		}
		d.Modules[i].Steps = append(d.Modules[i].Steps, step)
		states = append(states, stepState{id: st.ID, title: st.Title, moduleTitle: d.Modules[i].Title, status: st.Status})
	}
	d.Progress = computeProgress(states, t.Status, t.LastActivityAt, s.now(), s.staleAfter)
	if d.CurrentStep != nil {
		for i := range d.Modules {
			for j := range d.Modules[i].Steps {
				if d.Modules[i].Steps[j].ID == d.CurrentStep.ID {
					d.Modules[i].Steps[j].Current = true
				}
			}
		}
	}
	return d, nil
}

// GetStep returns a step with its resources and the names of its track and module.
func (s *Service) GetStep(ctx context.Context, stepID uuid.UUID) (StepDetail, error) {
	var sd StepDetail
	err := s.readTx(ctx, func(q *dbq.Queries) error {
		var err error
		sd, err = getStep(ctx, q, stepID)
		return err
	})
	return sd, err
}

func getStep(ctx context.Context, q *dbq.Queries, stepID uuid.UUID) (StepDetail, error) {
	row, err := q.GetStep(ctx, stepID)
	if err != nil {
		return StepDetail{}, notFound(err)
	}
	t, err := q.GetTrackByID(ctx, row.TrackID)
	if err != nil {
		return StepDetail{}, notFound(err)
	}
	res, err := q.ListResourcesBySteps(ctx, []uuid.UUID{stepID})
	if err != nil {
		return StepDetail{}, fmt.Errorf("list resources: %w", err)
	}
	sd := StepDetail{
		Step:        toStep(row.Step),
		TrackID:     t.ID,
		TrackSlug:   t.Slug,
		TrackTitle:  t.Title,
		ModuleTitle: row.ModuleTitle,
	}
	sd.Resources = make([]Resource, 0, len(res))
	for _, r := range res {
		sd.Resources = append(sd.Resources, toResource(r))
	}
	notes, err := q.ListStepNotesBySteps(ctx, []uuid.UUID{stepID})
	if err != nil {
		return StepDetail{}, fmt.Errorf("list notes: %w", err)
	}
	for _, n := range notes {
		sd.ClaudeNotes = append(sd.ClaudeNotes, toStepNote(n))
	}
	return sd, nil
}

// GetTrack returns a track without its tree.
func (s *Service) GetTrack(ctx context.Context, ref string) (Track, error) {
	t, err := resolveTrack(ctx, s.q, ref)
	return toTrack(t), err
}

// RecentActivity returns the latest events across all tracks.
func (s *Service) RecentActivity(ctx context.Context, limit int) ([]Activity, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.q.ListRecentActivity(ctx, int32(limit)) //nolint:gosec // bounded above
	if err != nil {
		return nil, fmt.Errorf("list activity: %w", err)
	}
	out := make([]Activity, 0, len(rows))
	for _, r := range rows {
		a := Activity{Kind: r.Kind, CreatedAt: r.CreatedAt, TrackSlug: r.TrackSlug, TrackTitle: r.TrackTitle}
		if err := json.Unmarshal(r.Detail, &a.Detail); err != nil {
			a.Detail = map[string]any{}
		}
		out = append(out, a)
	}
	return out, nil
}

func toTrack(t dbq.Track) Track {
	return Track{
		ID: t.ID, Slug: t.Slug, Title: t.Title, Description: t.Description, Goal: t.Goal,
		Status: t.Status, Source: t.Source, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		LastActivityAt: t.LastActivityAt,
	}
}

func toModule(m dbq.Module) Module {
	return Module{ID: m.ID, Position: int(m.Position), Title: m.Title, Steps: []Step{}}
}

func toStep(st dbq.Step) Step {
	return Step{
		ID: st.ID, ModuleID: st.ModuleID, Position: int(st.Position), Title: st.Title,
		Description: st.Description, Status: st.Status, Notes: st.Notes, CompletedAt: st.CompletedAt,
		Resources: []Resource{}, ClaudeNotes: []StepNote{},
	}
}

func toStepNote(n dbq.StepNote) StepNote {
	return StepNote{ID: n.ID, Body: n.Body, CreatedAt: n.CreatedAt}
}

func toResource(r dbq.Resource) Resource {
	out := Resource{
		ID: r.ID, StepID: r.StepID, Position: int(r.Position), Kind: r.Kind, URL: r.Url, Title: r.Title,
		PositionSeconds: int(r.PositionSeconds), ProgressNote: r.ProgressNote, LinkStatus: r.LinkStatus,
		CompletedAt: r.CompletedAt,
	}
	if r.YoutubeID != nil {
		out.YouTubeID = *r.YoutubeID
	}
	if r.DurationSeconds != nil {
		d := int(*r.DurationSeconds)
		out.DurationSeconds = &d
	}
	if r.FileKey != nil {
		out.FileKey = *r.FileKey
	}
	if r.FileName != nil {
		out.FileName = *r.FileName
	}
	if r.FileType != nil {
		out.FileType = *r.FileType
	}
	if r.FileSize != nil {
		out.FileSize = *r.FileSize
	}
	return out
}

// GetResource returns one resource.
func (s *Service) GetResource(ctx context.Context, id uuid.UUID) (Resource, error) {
	row, err := s.q.GetResource(ctx, id)
	if err != nil {
		return Resource{}, notFound(err)
	}
	return toResource(row.Resource), nil
}

// FileKeysInUse lists the stored files that some resource points at.
func (s *Service) FileKeysInUse(ctx context.Context) (map[string]bool, error) {
	keys, err := s.q.ListFileKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("list file keys: %w", err)
	}
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k] = true
	}
	return out, nil
}

// DeletedFiles returns when each recently deleted file resource was deleted
// (recorded by a database trigger, cascades included).
func (s *Service) DeletedFiles(ctx context.Context) (map[string]time.Time, error) {
	rows, err := s.q.ListDeletedFiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list deleted files: %w", err)
	}
	out := make(map[string]time.Time, len(rows))
	for _, r := range rows {
		out[r.FileKey] = r.DeletedAt
	}
	return out, nil
}

// ForgetDeletedFiles drops the records of files deleted before the given time.
func (s *Service) ForgetDeletedFiles(ctx context.Context, before time.Time) error {
	if err := s.q.ForgetDeletedFiles(ctx, before); err != nil {
		return fmt.Errorf("forget deleted files: %w", err)
	}
	return nil
}

// digestLease is how long a claim stays valid without being marked sent.
const digestLease = 10 * time.Minute

// ClaimDigest takes the digest of day. It returns false when the day was
// already sent or another run holds a recent claim; a claim older than the
// lease (its holder died before sending) can be taken over.
func (s *Service) ClaimDigest(ctx context.Context, day time.Time) (bool, error) {
	now := s.now()
	n, err := s.q.ClaimDigestDay(ctx, dbq.ClaimDigestDayParams{Day: day, Now: now, StaleBefore: now.Add(-digestLease)})
	if err != nil {
		return false, fmt.Errorf("claim digest: %w", err)
	}
	return n == 1, nil
}

// MarkDigestSent closes the day after the message went out.
func (s *Service) MarkDigestSent(ctx context.Context, day time.Time) error {
	now := s.now()
	if err := s.q.MarkDigestSent(ctx, dbq.MarkDigestSentParams{Day: day, Now: &now}); err != nil {
		return fmt.Errorf("mark digest sent: %w", err)
	}
	return nil
}

// ReleaseDigest undoes an unsent claim after a failed send, so it is retried.
func (s *Service) ReleaseDigest(ctx context.Context, day time.Time) error {
	if err := s.q.ReleaseDigestDay(ctx, day); err != nil {
		return fmt.Errorf("release digest: %w", err)
	}
	return nil
}
