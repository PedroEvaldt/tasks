package track

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/PedroEvaldt/tasks/internal/db/dbq"
)

// Kinds of notebook notes.
const (
	NoteKindNote    = "note"
	NoteKindDraft   = "draft"
	NoteKindSummary = "summary"
)

// Who wrote a notebook note.
const (
	AuthorUser   = "user"
	AuthorClaude = "claude"
)

// Limits for notebook notes.
const (
	maxNoteTitleLen = 200
	maxNoteBodyLen  = 50000
	maxNotes        = 5000
	// DefaultNoteList is how many notes a list returns when no limit is given.
	DefaultNoteList = 200
)

// Note is a free note or draft in the notebook. It may belong to a track
// and one of its steps, or to no track at all (a general note).
type Note struct {
	ID         uuid.UUID  `json:"id"`
	TrackID    *uuid.UUID `json:"track_id,omitempty"`
	StepID     *uuid.UUID `json:"step_id,omitempty"`
	Kind       string     `json:"kind"`
	Author     string     `json:"author"`
	Title      string     `json:"title"`
	Body       string     `json:"body"`
	Pinned     bool       `json:"pinned"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	TrackSlug  string     `json:"track_slug,omitempty"`
	TrackTitle string     `json:"track_title,omitempty"`
	StepTitle  string     `json:"step_title,omitempty"`
}

// NoteInput describes a note to create.
type NoteInput struct {
	// Track is a track id or slug; empty makes a general note.
	Track string
	// StepID ties the note to a step; its track is used when Track is empty.
	StepID *uuid.UUID
	Kind   string
	Author string
	Title  string
	Body   string
}

// NotePlace moves a note: both nil makes it a general note.
type NotePlace struct {
	TrackID *uuid.UUID
	StepID  *uuid.UUID
}

// NotePatch changes the fields that are set.
type NotePatch struct {
	Title  *string
	Body   *string
	Kind   *string
	Pinned *bool
	Place  *NotePlace
	// BodyOrder drops an autosave older than one already stored.
	BodyOrder *WriteOrder
}

// NoteFilter selects notes.
type NoteFilter struct {
	// TrackID limits the list to one track's notes; with General, only the
	// notes outside every track; with neither, every note.
	TrackID *uuid.UUID
	General bool
	StepID  *uuid.UUID
	Kind    string
	Search  string
	Limit   int
}

// StepNotesText is the user's own notes box of a step, shown in the notebook.
type StepNotesText struct {
	StepID     uuid.UUID `json:"step_id"`
	StepTitle  string    `json:"step_title"`
	Notes      string    `json:"notes"`
	TrackID    uuid.UUID `json:"track_id"`
	TrackSlug  string    `json:"track_slug"`
	TrackTitle string    `json:"track_title"`
}

func checkNoteKind(p *problems, kind string) {
	switch kind {
	case NoteKindNote, NoteKindDraft, NoteKindSummary:
	default:
		p.add("", "tipo de nota inválido: use note, draft ou summary")
	}
}

func checkNoteText(p *problems, title, body *string) {
	if title != nil && utf8.RuneCountInString(*title) > maxNoteTitleLen {
		p.add("", "o título passa de %d caracteres", maxNoteTitleLen)
	}
	if body != nil && utf8.RuneCountInString(*body) > maxNoteBodyLen {
		p.add("", "o texto passa de %d caracteres", maxNoteBodyLen)
	}
}

// escapeLike makes s match literally inside an ILIKE pattern (ESCAPE '\').
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// placeNote resolves where a note goes: the track of the reference, or of
// the step, and checks that the step is part of that track.
func placeNote(ctx context.Context, q *dbq.Queries, trackID, stepID *uuid.UUID) (*uuid.UUID, *uuid.UUID, error) {
	if stepID != nil {
		row, err := q.GetStep(ctx, *stepID)
		if err != nil {
			return nil, nil, notFound(err)
		}
		if trackID != nil && *trackID != row.TrackID {
			return nil, nil, &ValidationError{Problems: []string{"o passo não pertence a esta trilha"}}
		}
		t := row.TrackID
		return &t, stepID, nil
	}
	if trackID != nil {
		if _, err := q.GetTrackByID(ctx, *trackID); err != nil {
			return nil, nil, notFound(err)
		}
	}
	return trackID, nil, nil
}

// CreateNote adds a note to the notebook.
func (s *Service) CreateNote(ctx context.Context, in NoteInput) (Note, error) {
	in.Title = strings.TrimSpace(in.Title)
	if in.Kind == "" {
		in.Kind = NoteKindNote
	}
	if in.Author == "" {
		in.Author = AuthorUser
	}
	var p problems
	checkNoteKind(&p, in.Kind)
	if in.Author != AuthorUser && in.Author != AuthorClaude {
		p.add("", "autor inválido")
	}
	checkNoteText(&p, &in.Title, &in.Body)
	if in.Title == "" && strings.TrimSpace(in.Body) == "" && in.Author == AuthorClaude {
		p.add("", "a nota está vazia")
	}
	if err := p.err(); err != nil {
		return Note{}, err
	}

	var created dbq.Note
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		var trackID *uuid.UUID
		if ref := strings.TrimSpace(in.Track); ref != "" {
			t, err := resolveTrack(ctx, q, ref)
			if err != nil {
				return err
			}
			trackID = &t.ID
		}
		trackID, stepID, err := placeNote(ctx, q, trackID, in.StepID)
		if err != nil {
			return err
		}
		n, err := q.CountNotes(ctx)
		if err != nil {
			return fmt.Errorf("count notes: %w", err)
		}
		if n >= maxNotes {
			return tooMany("no máximo %d notas no caderno", maxNotes)
		}
		created, err = q.InsertNote(ctx, dbq.InsertNoteParams{
			TrackID: trackID, StepID: stepID, Kind: in.Kind, Author: in.Author,
			Title: in.Title, Body: in.Body, At: s.now(),
		})
		if err != nil {
			return fmt.Errorf("insert note: %w", err)
		}
		if trackID == nil {
			return nil
		}
		event := "notebook_note"
		if in.Kind == NoteKindSummary {
			event = "summary_added"
		}
		return s.activity(ctx, q, *trackID, stepID, nil, event, map[string]any{"title": in.Title})
	})
	if err != nil {
		return Note{}, err
	}
	return s.GetNote(ctx, created.ID)
}

// GetNote returns a note with the names of its track and step.
func (s *Service) GetNote(ctx context.Context, id uuid.UUID) (Note, error) {
	var out Note
	err := s.readTx(ctx, func(q *dbq.Queries) error {
		n, err := q.GetNote(ctx, id)
		if err != nil {
			return notFound(err)
		}
		out = toNote(n)
		if n.TrackID != nil {
			t, err := q.GetTrackByID(ctx, *n.TrackID)
			if err != nil {
				return notFound(err)
			}
			out.TrackSlug, out.TrackTitle = t.Slug, t.Title
		}
		if n.StepID != nil {
			st, err := q.GetStep(ctx, *n.StepID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("get step: %w", err)
			}
			out.StepTitle = st.Step.Title
		}
		return nil
	})
	return out, err
}

// ListNotes returns the notes that match the filter: pinned first, then the
// most recently changed.
func (s *Service) ListNotes(ctx context.Context, f NoteFilter) ([]Note, error) {
	limit := f.Limit
	if limit <= 0 || limit > maxNotes {
		limit = DefaultNoteList
	}
	params := dbq.ListNotesParams{
		TrackFilter: "all", StepID: f.StepID, Kind: f.Kind,
		Search: escapeLike(strings.TrimSpace(f.Search)), MaxRows: int32(limit), //nolint:gosec // bounded above
	}
	switch {
	case f.TrackID != nil:
		params.TrackFilter, params.TrackID = "track", f.TrackID
	case f.General:
		params.TrackFilter = "none"
	}
	rows, err := s.q.ListNotes(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list notes: %w", err)
	}
	out := make([]Note, 0, len(rows))
	for _, r := range rows {
		n := toNote(dbq.Note{
			ID: r.ID, TrackID: r.TrackID, StepID: r.StepID, Kind: r.Kind, Author: r.Author, Title: r.Title,
			Body: r.Body, Pinned: r.Pinned, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		})
		n.TrackSlug, n.TrackTitle, n.StepTitle = deref(r.TrackSlug), deref(r.TrackTitle), deref(r.StepTitle)
		out = append(out, n)
	}
	return out, nil
}

// UpdateNote changes a note.
func (s *Service) UpdateNote(ctx context.Context, id uuid.UUID, patch NotePatch) (Note, error) {
	if patch.Title != nil {
		t := strings.TrimSpace(*patch.Title)
		patch.Title = &t
	}
	var p problems
	if patch.Kind != nil {
		checkNoteKind(&p, *patch.Kind)
	}
	checkNoteText(&p, patch.Title, patch.Body)
	if patch.BodyOrder != nil && !validSession(patch.BodyOrder.Session) {
		p.add("", "sessão de gravação inválida")
	}
	if err := p.err(); err != nil {
		return Note{}, err
	}
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		cur, err := q.GetNoteForUpdate(ctx, id)
		if err != nil {
			return notFound(err)
		}
		params := dbq.UpdateNoteParams{
			ID: id, Title: patch.Title, Kind: patch.Kind, Pinned: patch.Pinned, At: s.now(),
		}
		if patch.Body != nil && !patch.BodyOrder.stale(cur.BodySession, cur.BodySeq) {
			params.Body = patch.Body
			if patch.BodyOrder != nil {
				params.BodySession, params.BodySeq = &patch.BodyOrder.Session, &patch.BodyOrder.Seq
			}
		}
		if patch.Place != nil {
			trackID, stepID, err := placeNote(ctx, q, patch.Place.TrackID, patch.Place.StepID)
			if err != nil {
				return err
			}
			params.SetPlace, params.TrackID, params.StepID = true, trackID, stepID
		}
		if params.Title == nil && params.Body == nil && params.Kind == nil && params.Pinned == nil && !params.SetPlace {
			return nil // a stale autosave: nothing to change
		}
		_, err = q.UpdateNote(ctx, params)
		if err != nil {
			return fmt.Errorf("update note: %w", err)
		}
		return nil
	})
	if err != nil {
		return Note{}, err
	}
	return s.GetNote(ctx, id)
}

// DeleteNote removes a note and returns the track it was on, if any.
func (s *Service) DeleteNote(ctx context.Context, id uuid.UUID) (*uuid.UUID, error) {
	n, err := s.q.GetNote(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	if err := s.q.DeleteNote(ctx, id); err != nil {
		return nil, fmt.Errorf("delete note: %w", err)
	}
	return n.TrackID, nil
}

// ListStepNotesText returns the steps whose own notes box has text, from
// every track or from one.
func (s *Service) ListStepNotesText(ctx context.Context, trackID *uuid.UUID, search string, limit int) ([]StepNotesText, error) {
	if limit <= 0 || limit > 1000 {
		limit = DefaultNoteList
	}
	rows, err := s.q.ListStepNotesText(ctx, dbq.ListStepNotesTextParams{
		TrackID: trackID, Search: escapeLike(strings.TrimSpace(search)), MaxRows: int32(limit), //nolint:gosec // bounded above
	})
	if err != nil {
		return nil, fmt.Errorf("list step notes: %w", err)
	}
	out := make([]StepNotesText, 0, len(rows))
	for _, r := range rows {
		out = append(out, StepNotesText{
			StepID: r.ID, StepTitle: r.Title, Notes: r.Notes,
			TrackID: r.TrackID, TrackSlug: r.TrackSlug, TrackTitle: r.TrackTitle,
		})
	}
	return out, nil
}

// CountTrackNotes returns how many notebook notes a track has.
func (s *Service) CountTrackNotes(ctx context.Context, trackID uuid.UUID) (int, error) {
	n, err := s.q.CountNotesByTrack(ctx, &trackID)
	if err != nil {
		return 0, fmt.Errorf("count notes: %w", err)
	}
	return int(n), nil
}

func toNote(n dbq.Note) Note {
	return Note{
		ID: n.ID, TrackID: n.TrackID, StepID: n.StepID, Kind: n.Kind, Author: n.Author,
		Title: n.Title, Body: n.Body, Pinned: n.Pinned, CreatedAt: n.CreatedAt, UpdatedAt: n.UpdatedAt,
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
