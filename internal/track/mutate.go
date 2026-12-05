package track

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PedroEvaldt/tasks/internal/db/dbq"
)

// lockTrack takes the track's row lock. Every transaction that changes a
// track's tree, progress or status takes it before reading what it decides
// on, so writes to one track run one after another and the status is always
// recomputed from committed data (READ COMMITTED reads after the lock see
// what the previous holder committed).
func lockTrack(ctx context.Context, q *dbq.Queries, trackID uuid.UUID) error {
	if _, err := q.LockTrack(ctx, trackID); err != nil {
		return notFound(err)
	}
	return nil
}

// lockedTrack resolves a track reference, locks it and reads it again.
func lockedTrack(ctx context.Context, q *dbq.Queries, ref string) (dbq.Track, error) {
	t, err := resolveTrack(ctx, q, ref)
	if err != nil {
		return t, err
	}
	if err := lockTrack(ctx, q, t.ID); err != nil {
		return t, err
	}
	t, err = q.GetTrackByID(ctx, t.ID)
	return t, notFound(err)
}

// lockedModule locks the module's track and reads the module again.
func lockedModule(ctx context.Context, q *dbq.Queries, moduleID uuid.UUID) (dbq.Module, error) {
	mod, err := q.GetModule(ctx, moduleID)
	if err != nil {
		return mod, notFound(err)
	}
	if err := lockTrack(ctx, q, mod.TrackID); err != nil {
		return mod, err
	}
	mod, err = q.GetModule(ctx, moduleID)
	return mod, notFound(err)
}

// lockedStep locks the step's track and reads the step again.
func lockedStep(ctx context.Context, q *dbq.Queries, stepID uuid.UUID) (dbq.GetStepRow, error) {
	row, err := q.GetStep(ctx, stepID)
	if err != nil {
		return row, notFound(err)
	}
	if err := lockTrack(ctx, q, row.TrackID); err != nil {
		return row, err
	}
	row, err = q.GetStep(ctx, stepID)
	return row, notFound(err)
}

// lockedResource locks the resource's track and reads the resource again.
func lockedResource(ctx context.Context, q *dbq.Queries, resourceID uuid.UUID) (dbq.GetResourceRow, error) {
	row, err := q.GetResource(ctx, resourceID)
	if err != nil {
		return row, notFound(err)
	}
	if err := lockTrack(ctx, q, row.TrackID); err != nil {
		return row, err
	}
	row, err = q.GetResource(ctx, resourceID)
	return row, notFound(err)
}

func tooMany(format string, limit int) error {
	return &ValidationError{Problems: []string{fmt.Sprintf(format, limit)}}
}

// AddSteps appends steps to the module titled moduleTitle (case-insensitive),
// creating the module at the end of the track when it does not exist.
func (s *Service) AddSteps(ctx context.Context, trackRef, moduleTitle string, steps []StepInput) (AddedSteps, error) {
	var p problems
	title := checkText(&p, "", "título do módulo", moduleTitle, true, maxTitleLen)
	if len(steps) == 0 {
		p.add("", "informe ao menos um passo")
	}
	pm, warnings := planFromModule(&p, "", ModuleInput{Title: title, Steps: steps})
	if err := p.err(); err != nil {
		return AddedSteps{}, err
	}
	var all []*planResource
	for j := range pm.steps {
		for k := range pm.steps[j].resources {
			all = append(all, &pm.steps[j].resources[k])
		}
	}
	warnings = append(warnings, s.checkVideos(ctx, all)...)

	var mod dbq.Module
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		t, err := lockedTrack(ctx, q, trackRef)
		if err != nil {
			return err
		}
		mod, err = q.FindModuleByTitle(ctx, dbq.FindModuleByTitleParams{TrackID: t.ID, Title: title})
		if errors.Is(err, pgx.ErrNoRows) {
			slot, err := q.NextModulePosition(ctx, t.ID)
			if err != nil {
				return fmt.Errorf("next module position: %w", err)
			}
			if slot.Count >= maxModules {
				return tooMany("no máximo %d módulos por trilha", maxModules)
			}
			mod, err = q.InsertModule(ctx, dbq.InsertModuleParams{TrackID: t.ID, Position: slot.NextPosition, Title: title})
			if err != nil {
				return fmt.Errorf("insert module: %w", err)
			}
		} else if err != nil {
			return fmt.Errorf("find module: %w", err)
		}
		slot, err := q.NextStepPosition(ctx, mod.ID)
		if err != nil {
			return fmt.Errorf("next step position: %w", err)
		}
		if int(slot.Count)+len(pm.steps) > maxStepsPerMod {
			return tooMany("no máximo %d passos por módulo", maxStepsPerMod)
		}
		if err := insertSteps(ctx, q, mod.ID, int(slot.NextPosition), pm.steps); err != nil {
			return err
		}
		if err := s.recomputeStatus(ctx, q, t.ID); err != nil {
			return err
		}
		return s.activity(ctx, q, t.ID, nil, nil, "steps_added", map[string]any{"module": title, "count": len(pm.steps)})
	})
	if err != nil {
		return AddedSteps{}, err
	}
	return AddedSteps{Module: toModule(mod), Warnings: warnings}, nil
}

// AddModule appends an empty module to a track.
func (s *Service) AddModule(ctx context.Context, trackID uuid.UUID, title string) (Module, error) {
	var p problems
	title = checkText(&p, "", "título do módulo", title, true, maxTitleLen)
	if err := p.err(); err != nil {
		return Module{}, err
	}
	var mod dbq.Module
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		if err := lockTrack(ctx, q, trackID); err != nil {
			return err
		}
		slot, err := q.NextModulePosition(ctx, trackID)
		if err != nil {
			return fmt.Errorf("next module position: %w", err)
		}
		if slot.Count >= maxModules {
			return tooMany("no máximo %d módulos por trilha", maxModules)
		}
		mod, err = q.InsertModule(ctx, dbq.InsertModuleParams{TrackID: trackID, Position: slot.NextPosition, Title: title})
		if err != nil {
			return fmt.Errorf("insert module: %w", err)
		}
		return s.activity(ctx, q, trackID, nil, nil, "module_added", map[string]any{"module": title})
	})
	return toModule(mod), err
}

// RenameModule changes a module's title and returns its track ID.
func (s *Service) RenameModule(ctx context.Context, moduleID uuid.UUID, title string) (uuid.UUID, error) {
	var p problems
	title = checkText(&p, "", "título do módulo", title, true, maxTitleLen)
	if err := p.err(); err != nil {
		return uuid.Nil, err
	}
	mod, err := s.q.GetModule(ctx, moduleID)
	if err != nil {
		return uuid.Nil, notFound(err)
	}
	if _, err := s.q.RenameModule(ctx, dbq.RenameModuleParams{ID: moduleID, Title: title}); err != nil {
		return uuid.Nil, fmt.Errorf("rename module: %w", err)
	}
	return mod.TrackID, nil
}

// AddStep appends a step (with its resources) to a module.
func (s *Service) AddStep(ctx context.Context, moduleID uuid.UUID, in StepInput) (Step, []string, error) {
	var p problems
	ps, warnings := planFromStep(&p, "", in)
	if err := p.err(); err != nil {
		return Step{}, nil, err
	}
	all := make([]*planResource, 0, len(ps.resources))
	for k := range ps.resources {
		all = append(all, &ps.resources[k])
	}
	warnings = append(warnings, s.checkVideos(ctx, all)...)

	var step dbq.Step
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		mod, err := lockedModule(ctx, q, moduleID)
		if err != nil {
			return err
		}
		slot, err := q.NextStepPosition(ctx, moduleID)
		if err != nil {
			return fmt.Errorf("next step position: %w", err)
		}
		if slot.Count >= maxStepsPerMod {
			return tooMany("no máximo %d passos por módulo", maxStepsPerMod)
		}
		step, err = q.InsertStep(ctx, dbq.InsertStepParams{ModuleID: moduleID, Position: slot.NextPosition, Title: ps.title, Description: ps.description})
		if err != nil {
			return fmt.Errorf("insert step: %w", err)
		}
		for k, r := range ps.resources {
			if _, err := insertResource(ctx, q, step.ID, k, r); err != nil {
				return err
			}
		}
		if err := s.recomputeStatus(ctx, q, mod.TrackID); err != nil {
			return err
		}
		return s.activity(ctx, q, mod.TrackID, &step.ID, nil, "step_added", map[string]any{"step": ps.title})
	})
	if err != nil {
		return Step{}, nil, err
	}
	return toStep(step), warnings, nil
}

// AddResource appends a link to a step.
func (s *Service) AddResource(ctx context.Context, stepID uuid.UUID, in ResourceInput) (Resource, []string, error) {
	var p problems
	pr, warnings := planFromResource(&p, "", in)
	if err := p.err(); err != nil {
		return Resource{}, nil, err
	}
	warnings = append(warnings, s.checkVideos(ctx, []*planResource{&pr})...)

	var res dbq.Resource
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedStep(ctx, q, stepID)
		if err != nil {
			return err
		}
		slot, err := q.NextResourcePosition(ctx, stepID)
		if err != nil {
			return fmt.Errorf("next resource position: %w", err)
		}
		if slot.Count >= maxResPerStep {
			return tooMany("no máximo %d recursos por passo", maxResPerStep)
		}
		res, err = insertResource(ctx, q, stepID, int(slot.NextPosition), pr)
		if err != nil {
			return err
		}
		return s.activity(ctx, q, row.TrackID, &stepID, &res.ID, "resource_added", map[string]any{"url": pr.url})
	})
	if err != nil {
		return Resource{}, nil, err
	}
	return toResource(res), warnings, nil
}

// UpdateTrack edits a track. Changing the status also counts as activity, so
// resuming a stale track takes it off the stale list.
func (s *Service) UpdateTrack(ctx context.Context, trackRef string, patch Patch) (Track, error) {
	var p problems
	patch.Title, patch.Description, patch.Goal, patch.Status = trimmed(patch.Title), trimmed(patch.Description), trimmed(patch.Goal), trimmed(patch.Status)
	if patch.Title != nil {
		checkText(&p, "", "título da trilha", *patch.Title, true, maxTitleLen)
	}
	if patch.Description != nil {
		checkText(&p, "", "descrição", *patch.Description, false, maxTextLen)
	}
	if patch.Goal != nil {
		checkText(&p, "", "objetivo", *patch.Goal, false, maxTextLen)
	}
	if patch.Status != nil && !validStatus(*patch.Status) {
		p.add("", "status %q inválido (use active, paused, done ou archived)", *patch.Status)
	}
	if err := p.err(); err != nil {
		return Track{}, err
	}

	var updated dbq.Track
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		t, err := lockedTrack(ctx, q, trackRef)
		if err != nil {
			return err
		}
		updated, err = q.UpdateTrack(ctx, dbq.UpdateTrackParams{
			ID: t.ID, Title: patch.Title, Description: patch.Description, Goal: patch.Goal, Status: patch.Status, At: s.now(),
		})
		if err != nil {
			return fmt.Errorf("update track: %w", err)
		}
		if patch.Status != nil {
			if err := s.activity(ctx, q, t.ID, nil, nil, "track_status", map[string]any{"from": t.Status, "to": *patch.Status}); err != nil {
				return err
			}
			updated, err = q.GetTrackByID(ctx, t.ID)
			return err
		}
		return nil
	})
	return toTrack(updated), err
}

// UpdateStep edits a step. Starting or finishing a step of a paused track
// makes it active again, and finishing the last step finishes the track.
func (s *Service) UpdateStep(ctx context.Context, stepID uuid.UUID, patch StepPatch) (Step, error) {
	var p problems
	patch.Title, patch.Description, patch.Status = trimmed(patch.Title), trimmed(patch.Description), trimmed(patch.Status)
	if patch.Title != nil {
		checkText(&p, "", "título do passo", *patch.Title, true, maxTitleLen)
	}
	if patch.Description != nil {
		checkText(&p, "", "descrição", *patch.Description, false, maxTextLen)
	}
	if patch.ClaudeNote != nil {
		note := strings.TrimSpace(*patch.ClaudeNote)
		patch.ClaudeNote = &note
		checkNote(&p, note)
	}
	if patch.Notes != nil && utf8.RuneCountInString(*patch.Notes) > maxNotesLen {
		p.add("", "notas passam de %d caracteres", maxNotesLen)
	}
	if o := patch.NotesOrder; o != nil && (o.Seq < 0 || o.Session == "" || !validSession(o.Session)) {
		p.add("", "ordem de gravação inválida")
	}
	if patch.Status != nil && !validStepStatus(*patch.Status) {
		p.add("", "status %q inválido (use todo, doing, done ou skipped)", *patch.Status)
	}
	if err := p.err(); err != nil {
		return Step{}, err
	}

	var step dbq.Step
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedStep(ctx, q, stepID)
		if err != nil {
			return err
		}
		params := dbq.UpdateStepParams{
			ID: stepID, Title: patch.Title, Description: patch.Description, Status: patch.Status, At: s.now(),
		}
		if patch.NotesOrder.stale(row.Step.NotesSession, row.Step.NotesSeq) {
			patch.Notes = nil // a newer save from the same page already landed
		} else if o := patch.NotesOrder; o != nil && patch.Notes != nil {
			params.NotesSession, params.NotesSeq = &o.Session, &o.Seq
		}
		params.Notes = patch.Notes
		step, err = q.UpdateStep(ctx, params)
		if err != nil {
			return fmt.Errorf("update step: %w", err)
		}
		if patch.ClaudeNote != nil {
			if _, err := s.insertStepNote(ctx, q, row, *patch.ClaudeNote); err != nil {
				return err
			}
		}
		if patch.Status == nil || *patch.Status == row.Step.Status {
			// Editing notes counts as studying, but is too frequent to log.
			return q.TouchTrack(ctx, dbq.TouchTrackParams{ID: row.TrackID, At: s.now()})
		}
		if *patch.Status == StepDoing || *patch.Status == StepDone {
			if err := s.reactivate(ctx, q, row.TrackID); err != nil {
				return err
			}
		}
		if err := s.recomputeStatus(ctx, q, row.TrackID); err != nil {
			return err
		}
		return s.activity(ctx, q, row.TrackID, &stepID, nil, "step_status",
			map[string]any{"step": step.Title, "from": row.Step.Status, "to": *patch.Status})
	})
	return toStep(step), err
}

// VideoProgress is a position report from the player. Session and Seq are
// optional: when set, a report older than one already stored from the same
// session is ignored, so requests that arrive out of order cannot move the
// position backwards.
type VideoProgress struct {
	Position int
	Duration int
	Session  string
	Seq      int64
}

const maxSessionLen = 64

func validSession(s string) bool {
	if len(s) > maxSessionLen {
		return false
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

// UpdateVideoProgress stores where the player is. Reaching 90% of the video
// marks it as watched; playing a video of a step not started yet starts it.
func (s *Service) UpdateVideoProgress(ctx context.Context, resourceID uuid.UUID, p VideoProgress) (Resource, error) {
	if p.Position < 0 || p.Position > maxVideoSeconds || p.Duration < 0 || p.Duration > maxVideoSeconds ||
		p.Seq < 0 || !validSession(p.Session) {
		return Resource{}, &ValidationError{Problems: []string{"posição ou duração do vídeo fora do intervalo"}}
	}
	if p.Duration > 0 && p.Position > p.Duration {
		p.Position = p.Duration
	}
	var session *string
	var seq *int64
	if p.Session != "" {
		session, seq = &p.Session, &p.Seq
	}
	var res dbq.Resource
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedResource(ctx, q, resourceID)
		if err != nil {
			return err
		}
		if row.Resource.Kind != KindYouTube {
			return &ValidationError{Problems: []string{"progresso de vídeo só vale para recursos do YouTube"}}
		}
		var duration *int32
		if p.Duration > 0 {
			d := int32(p.Duration) //nolint:gosec // bounded by maxVideoSeconds
			duration = &d
		}
		completed := p.Duration > 0 && p.Position*10 >= p.Duration*9
		res, err = q.UpdateResourceProgress(ctx, dbq.UpdateResourceProgressParams{
			ID: resourceID, PositionSeconds: int32(p.Position), DurationSeconds: duration, //nolint:gosec // bounded by maxVideoSeconds
			Completed: completed, At: s.now(), Session: session, Seq: seq,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			// An older report from the same page: keep what is stored.
			res = row.Resource
			return nil
		}
		if err != nil {
			return fmt.Errorf("update progress: %w", err)
		}
		if err := s.startStep(ctx, q, row.Resource.StepID, row.TrackID); err != nil {
			return err
		}
		if completed && row.Resource.CompletedAt == nil {
			return s.activity(ctx, q, row.TrackID, &row.Resource.StepID, &resourceID, "resource_completed", map[string]any{"title": res.Title})
		}
		return q.TouchTrack(ctx, dbq.TouchTrackParams{ID: row.TrackID, At: s.now()})
	})
	return toResource(res), err
}

// UpdateResource edits a resource: the title, the free-form course progress
// or the completed flag.
func (s *Service) UpdateResource(ctx context.Context, resourceID uuid.UUID, patch ResourcePatch) (Resource, error) {
	var p problems
	patch.Title, patch.ProgressNote = trimmed(patch.Title), trimmed(patch.ProgressNote)
	if patch.Title != nil {
		checkText(&p, "", "título", *patch.Title, false, maxTitleLen)
	}
	if patch.ProgressNote != nil {
		checkText(&p, "", "progresso", *patch.ProgressNote, false, maxTitleLen)
	}
	if o := patch.NoteOrder; o != nil && (o.Seq < 0 || o.Session == "" || !validSession(o.Session)) {
		p.add("", "ordem de gravação inválida")
	}
	if err := p.err(); err != nil {
		return Resource{}, err
	}
	var res dbq.Resource
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedResource(ctx, q, resourceID)
		if err != nil {
			return err
		}
		params := dbq.UpdateResourceParams{
			ID: resourceID, Title: patch.Title, Completed: patch.Completed, At: s.now(),
		}
		if patch.NoteOrder.stale(row.Resource.NoteSession, row.Resource.NoteSeq) {
			patch.ProgressNote = nil // a newer save from the same page already landed
		} else if o := patch.NoteOrder; o != nil && patch.ProgressNote != nil {
			params.NoteSession, params.NoteSeq = &o.Session, &o.Seq
		}
		params.ProgressNote = patch.ProgressNote
		res, err = q.UpdateResource(ctx, params)
		if err != nil {
			return fmt.Errorf("update resource: %w", err)
		}
		progressed := (patch.Completed != nil && *patch.Completed) || (patch.ProgressNote != nil && *patch.ProgressNote != "")
		if progressed {
			if err := s.startStep(ctx, q, row.Resource.StepID, row.TrackID); err != nil {
				return err
			}
		}
		if patch.Completed != nil && *patch.Completed && row.Resource.CompletedAt == nil {
			return s.activity(ctx, q, row.TrackID, &row.Resource.StepID, &resourceID, "resource_completed", map[string]any{"title": res.Title})
		}
		return s.activity(ctx, q, row.TrackID, &row.Resource.StepID, &resourceID, "resource_updated", nil)
	})
	return toResource(res), err
}

// startStep records that the learner is working on a step: a step not
// started yet moves to doing, and a paused track becomes active again (also
// when the step was already in progress before the pause).
func (s *Service) startStep(ctx context.Context, q *dbq.Queries, stepID, trackID uuid.UUID) error {
	row, err := q.GetStep(ctx, stepID)
	if err != nil {
		return notFound(err)
	}
	if row.Step.Status == StepTodo {
		doing := StepDoing
		if _, err := q.UpdateStep(ctx, dbq.UpdateStepParams{ID: stepID, Status: &doing, At: s.now()}); err != nil {
			return fmt.Errorf("start step: %w", err)
		}
	}
	if err := s.reactivate(ctx, q, trackID); err != nil {
		return err
	}
	return s.recomputeStatus(ctx, q, trackID)
}

// reactivate turns a paused track back to active.
func (s *Service) reactivate(ctx context.Context, q *dbq.Queries, trackID uuid.UUID) error {
	t, err := q.GetTrackByID(ctx, trackID)
	if err != nil {
		return notFound(err)
	}
	if t.Status != StatusPaused {
		return nil
	}
	return q.SetTrackStatus(ctx, dbq.SetTrackStatusParams{ID: trackID, Status: StatusActive, At: s.now()})
}

// recomputeStatus finishes a track whose steps are all done or skipped, and
// reopens a finished track that gained or reopened a step. Archived tracks
// are left alone.
func (s *Service) recomputeStatus(ctx context.Context, q *dbq.Queries, trackID uuid.UUID) error {
	t, err := q.GetTrackByID(ctx, trackID)
	if err != nil {
		return notFound(err)
	}
	counts, err := q.CountTrackSteps(ctx, trackID)
	if err != nil {
		return fmt.Errorf("count steps: %w", err)
	}
	allDone := counts.Total > 0 && counts.Finished == counts.Total
	next := t.Status
	switch {
	case allDone && (t.Status == StatusActive || t.Status == StatusPaused):
		next = StatusDone
	case !allDone && t.Status == StatusDone:
		next = StatusActive
	}
	if next == t.Status {
		return nil
	}
	return q.SetTrackStatus(ctx, dbq.SetTrackStatusParams{ID: trackID, Status: next, At: s.now()})
}

// DeleteTrack removes a track and everything under it.
func (s *Service) DeleteTrack(ctx context.Context, trackID uuid.UUID) error {
	n, err := s.q.DeleteTrack(ctx, trackID)
	if err != nil {
		return fmt.Errorf("delete track: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteModule removes a module and returns its track ID.
func (s *Service) DeleteModule(ctx context.Context, moduleID uuid.UUID) (uuid.UUID, error) {
	var trackID uuid.UUID
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		mod, err := lockedModule(ctx, q, moduleID)
		if err != nil {
			return err
		}
		trackID = mod.TrackID
		if _, err := q.DeleteModule(ctx, moduleID); err != nil {
			return fmt.Errorf("delete module: %w", err)
		}
		return s.recomputeStatus(ctx, q, trackID)
	})
	return trackID, err
}

// DeleteStep removes a step and returns its track ID.
func (s *Service) DeleteStep(ctx context.Context, stepID uuid.UUID) (uuid.UUID, error) {
	var trackID uuid.UUID
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedStep(ctx, q, stepID)
		if err != nil {
			return err
		}
		trackID = row.TrackID
		if _, err := q.DeleteStep(ctx, stepID); err != nil {
			return fmt.Errorf("delete step: %w", err)
		}
		return s.recomputeStatus(ctx, q, trackID)
	})
	return trackID, err
}

// DeleteResource removes a resource and returns its step ID.
// DeleteResource removes a resource and returns it, so the caller can also
// remove its stored file (FileKey) once the row is gone.
func (s *Service) DeleteResource(ctx context.Context, resourceID uuid.UUID) (Resource, error) {
	row, err := s.q.GetResource(ctx, resourceID)
	if err != nil {
		return Resource{}, notFound(err)
	}
	if _, err := s.q.DeleteResource(ctx, resourceID); err != nil {
		return Resource{}, fmt.Errorf("delete resource: %w", err)
	}
	return toResource(row.Resource), nil
}

// AddFileResource attaches a stored file to a step. The caller wrote the file
// first and removes it again if this fails.
func (s *Service) AddFileResource(ctx context.Context, stepID uuid.UUID, title string, f FileInput) (Resource, error) {
	var p problems
	title = checkText(&p, "", "título", title, false, maxTitleLen)
	if f.Key == "" || f.Name == "" || f.Type == "" || f.Size < 0 {
		p.add("", "arquivo inválido")
	}
	if err := p.err(); err != nil {
		return Resource{}, err
	}
	if title == "" {
		title = strings.TrimSuffix(f.Name, filepath.Ext(f.Name))
	}
	var res dbq.Resource
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedStep(ctx, q, stepID)
		if err != nil {
			return err
		}
		slot, err := q.NextResourcePosition(ctx, stepID)
		if err != nil {
			return fmt.Errorf("next resource position: %w", err)
		}
		if slot.Count >= maxResPerStep {
			return tooMany("no máximo %d recursos por passo", maxResPerStep)
		}
		res, err = q.InsertFileResource(ctx, dbq.InsertFileResourceParams{
			StepID: stepID, Position: slot.NextPosition, Title: truncate(title, maxTitleLen),
			FileKey: &f.Key, FileName: &f.Name, FileType: &f.Type, FileSize: &f.Size,
		})
		if err != nil {
			return fmt.Errorf("insert file resource: %w", err)
		}
		return s.activity(ctx, q, row.TrackID, &stepID, &res.ID, "resource_added", map[string]any{"file": f.Name})
	})
	if err != nil {
		return Resource{}, err
	}
	return toResource(res), nil
}

// MoveModule swaps a module with its neighbour and returns its track ID.
func (s *Service) MoveModule(ctx context.Context, moduleID uuid.UUID, dir Direction) (uuid.UUID, error) {
	var trackID uuid.UUID
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		mod, err := lockedModule(ctx, q, moduleID)
		if err != nil {
			return err
		}
		trackID = mod.TrackID
		args := dbq.PrevModuleParams{TrackID: mod.TrackID, Position: mod.Position}
		var other dbq.Module
		if dir == Up {
			other, err = q.PrevModule(ctx, args)
		} else {
			other, err = q.NextModule(ctx, dbq.NextModuleParams(args))
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // already at the edge
		}
		if err != nil {
			return fmt.Errorf("find neighbour: %w", err)
		}
		if err := q.SetModulePosition(ctx, dbq.SetModulePositionParams{ID: mod.ID, Position: other.Position}); err != nil {
			return err
		}
		return q.SetModulePosition(ctx, dbq.SetModulePositionParams{ID: other.ID, Position: mod.Position})
	})
	return trackID, err
}

// MoveStep swaps a step with its neighbour in the same module and returns its track ID.
func (s *Service) MoveStep(ctx context.Context, stepID uuid.UUID, dir Direction) (uuid.UUID, error) {
	var trackID uuid.UUID
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedStep(ctx, q, stepID)
		if err != nil {
			return err
		}
		trackID = row.TrackID
		args := dbq.PrevStepParams{ModuleID: row.Step.ModuleID, Position: row.Step.Position}
		var other dbq.Step
		if dir == Up {
			other, err = q.PrevStep(ctx, args)
		} else {
			other, err = q.NextStep(ctx, dbq.NextStepParams(args))
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find neighbour: %w", err)
		}
		if err := q.SetStepPosition(ctx, dbq.SetStepPositionParams{ID: stepID, Position: other.Position}); err != nil {
			return err
		}
		return q.SetStepPosition(ctx, dbq.SetStepPositionParams{ID: other.ID, Position: row.Step.Position})
	})
	return trackID, err
}

// MoveResource swaps a resource with its neighbour and returns its step ID.
func (s *Service) MoveResource(ctx context.Context, resourceID uuid.UUID, dir Direction) (uuid.UUID, error) {
	var stepID uuid.UUID
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedResource(ctx, q, resourceID)
		if err != nil {
			return err
		}
		stepID = row.Resource.StepID
		args := dbq.PrevResourceParams{StepID: stepID, Position: row.Resource.Position}
		var other dbq.Resource
		if dir == Up {
			other, err = q.PrevResource(ctx, args)
		} else {
			other, err = q.NextResource(ctx, dbq.NextResourceParams(args))
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("find neighbour: %w", err)
		}
		if err := q.SetResourcePosition(ctx, dbq.SetResourcePositionParams{ID: resourceID, Position: other.Position}); err != nil {
			return err
		}
		return q.SetResourcePosition(ctx, dbq.SetResourcePositionParams{ID: other.ID, Position: row.Resource.Position})
	})
	return stepID, err
}

// ParseDirection reads "up" or "down".
func ParseDirection(s string) (Direction, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "up":
		return Up, true
	case "down":
		return Down, true
	}
	return Up, false
}

// Limits for Claude's notes.
const (
	maxStepNoteLen = 4000
	maxStepNotes   = 200
)

func checkNote(p *problems, body string) {
	switch {
	case body == "":
		p.add("", "a nota está vazia")
	case utf8.RuneCountInString(body) > maxStepNoteLen:
		p.add("", "a nota passa de %d caracteres", maxStepNoteLen)
	}
}

// insertStepNote adds a note from Claude inside the caller's transaction,
// which already holds the track lock.
func (s *Service) insertStepNote(ctx context.Context, q *dbq.Queries, row dbq.GetStepRow, body string) (dbq.StepNote, error) {
	n, err := q.CountStepNotes(ctx, row.Step.ID)
	if err != nil {
		return dbq.StepNote{}, fmt.Errorf("count notes: %w", err)
	}
	if n >= maxStepNotes {
		return dbq.StepNote{}, tooMany("no máximo %d notas do Claude por passo", maxStepNotes)
	}
	note, err := q.InsertStepNote(ctx, dbq.InsertStepNoteParams{StepID: row.Step.ID, Body: body, CreatedAt: s.now()})
	if err != nil {
		return dbq.StepNote{}, fmt.Errorf("insert note: %w", err)
	}
	return note, s.activity(ctx, q, row.TrackID, &row.Step.ID, nil, "note_added", map[string]any{"step": row.Step.Title})
}

// AddStepNote records a note from Claude on a step. It never touches the
// user's own notes.
func (s *Service) AddStepNote(ctx context.Context, stepID uuid.UUID, body string) (StepNote, error) {
	body = strings.TrimSpace(body)
	var p problems
	checkNote(&p, body)
	if err := p.err(); err != nil {
		return StepNote{}, err
	}
	var note dbq.StepNote
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedStep(ctx, q, stepID)
		if err != nil {
			return err
		}
		note, err = s.insertStepNote(ctx, q, row, body)
		return err
	})
	return toStepNote(note), err
}

// DeleteStepNote removes a note from Claude and returns its step ID.
func (s *Service) DeleteStepNote(ctx context.Context, noteID uuid.UUID) (uuid.UUID, error) {
	row, err := s.q.GetStepNote(ctx, noteID)
	if err != nil {
		return uuid.Nil, notFound(err)
	}
	if err := s.q.DeleteStepNote(ctx, noteID); err != nil {
		return uuid.Nil, fmt.Errorf("delete note: %w", err)
	}
	return row.StepID, nil
}
