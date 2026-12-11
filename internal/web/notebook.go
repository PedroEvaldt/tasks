package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/track"
)

// The notebook ("Anotações") holds free notes, drafts and summaries. A note
// can belong to a track and one of its steps, or to no track at all. The
// general page lists every note; each track has its own tab with its notes.

// noteFilter is what the notebook lists show, read from the query string.
type noteFilter struct {
	Q     string
	Kind  string
	Track string // a track id, "geral" for notes outside every track, or ""
}

type notebookData struct {
	base
	Filter    noteFilter
	Notes     []track.Note
	StepNotes []track.StepNotesText
	Tracks    []track.Overview
	// Filtered is true when any filter is set (the empty state differs).
	Filtered bool
}

type noteData struct {
	base
	Note   track.Note
	Tracks []track.Overview
	// Back is where the "back" link and a delete go.
	Back      string
	BackLabel string
}

func readNoteFilter(r *http.Request) noteFilter {
	q := r.URL.Query()
	f := noteFilter{Q: strings.TrimSpace(q.Get("q")), Kind: q.Get("kind"), Track: q.Get("trilha")}
	switch f.Kind {
	case track.NoteKindNote, track.NoteKindDraft, track.NoteKindSummary:
	default:
		f.Kind = ""
	}
	if utf8.RuneCountInString(f.Q) > 200 {
		f.Q = string([]rune(f.Q)[:200])
	}
	return f
}

// listNotes runs the filter. trackID, when set, overrides the filter's track.
func (s *Server) listNotes(r *http.Request, f noteFilter, trackID *uuid.UUID) ([]track.Note, []track.StepNotesText, error) {
	nf := track.NoteFilter{Kind: f.Kind, Search: f.Q, TrackID: trackID}
	if trackID == nil {
		if f.Track == "geral" {
			nf.General = true
		} else if id, err := uuid.Parse(f.Track); err == nil {
			nf.TrackID = &id
		}
	}
	notes, err := s.svc.ListNotes(r.Context(), nf)
	if err != nil {
		return nil, nil, err
	}
	// The steps' own notes boxes are notes too; they have no kind and no
	// general place, so those filters leave them out.
	var stepNotes []track.StepNotesText
	if f.Kind == "" && !nf.General {
		stepNotes, err = s.svc.ListStepNotesText(r.Context(), nf.TrackID, f.Q, 100)
		if err != nil {
			return nil, nil, err
		}
	}
	return notes, stepNotes, nil
}

func (s *Server) notebookPage(w http.ResponseWriter, r *http.Request) {
	f := readNoteFilter(r)
	notes, stepNotes, err := s.listNotes(r, f, nil)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	tracks, err := s.svc.ListOverviews(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, "notebook.html", notebookData{
		base: s.page(w, r, "Anotações", "notes"), Filter: f, Notes: notes, StepNotes: stepNotes,
		Tracks: tracks, Filtered: f.Q != "" || f.Kind != "" || f.Track != "",
	})
}

// noteURL is a note's own page.
func noteURL(id uuid.UUID) string { return "/anotacoes/" + id.String() }

// trackNotesURL is a track's notes tab.
func trackNotesURL(slug string) string { return "/t/" + url.PathEscape(slug) + "?tab=anotacoes" }

func (s *Server) createNote(w http.ResponseWriter, r *http.Request) {
	in := track.NoteInput{
		Track: r.FormValue("track"), Kind: r.FormValue("kind"),
		Title: r.FormValue("title"), Body: r.FormValue("body"), Author: track.AuthorUser,
	}
	if in.Track == "geral" {
		in.Track = ""
	}
	back := "/anotacoes"
	if id, err := uuid.Parse(r.FormValue("step")); err == nil {
		in.StepID = &id
		back = s.stepBack(r, id)
	}
	n, err := s.svc.CreateNote(r.Context(), in)
	if err != nil {
		s.fail(w, r, err, back)
		return
	}
	http.Redirect(w, r, noteURL(n.ID), http.StatusSeeOther)
}

func (s *Server) notePage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	n, err := s.svc.GetNote(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/anotacoes")
		return
	}
	tracks, err := s.svc.ListOverviews(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	data := noteData{base: s.page(w, r, noteTitle(n), "notes"), Note: n, Tracks: tracks, Back: "/anotacoes", BackLabel: "Anotações"}
	switch {
	case n.StepID != nil:
		data.Back, data.BackLabel = trackURL(n.TrackSlug, *n.StepID), n.StepTitle
	case n.TrackID != nil:
		data.Back, data.BackLabel = trackNotesURL(n.TrackSlug), n.TrackTitle
	}
	s.render(w, r, http.StatusOK, "note.html", data)
}

// noteTitle is a note's title, or a stand-in when it has none.
func noteTitle(n track.Note) string {
	if n.Title != "" {
		return n.Title
	}
	return kindLabel(n.Kind) + " sem título"
}

// noteBodyView answers the notes-box component (app.js) with the body as
// text and rendered.
func (s *Server) noteBodyView(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	n, err := s.svc.GetNote(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/anotacoes")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"html": string(markdown(n.Body)), "notes": n.Body})
}

// noteBody is the autosave of a note's text.
func (s *Server) noteBody(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	order, okOrder := writeOrder(r)
	if !ok || !okOrder {
		s.notFound(w, r)
		return
	}
	body := r.FormValue("body")
	if _, err := s.svc.UpdateNote(r.Context(), id, track.NotePatch{Body: &body, BodyOrder: order}); err != nil {
		s.fail(w, r, err, noteURL(id))
		return
	}
	s.saved(w)
}

// editNote changes a note's title, kind and place.
func (s *Server) editNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || r.ParseForm() != nil {
		s.notFound(w, r)
		return
	}
	cur, err := s.svc.GetNote(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/anotacoes")
		return
	}
	patch := track.NotePatch{Title: formPtr(r, "title"), Kind: formPtr(r, "kind")}
	if t := formPtr(r, "track"); t != nil {
		current := ""
		if cur.TrackID != nil {
			current = cur.TrackID.String()
		}
		// Moving to another track drops the step; keeping the track keeps it.
		if *t != current {
			place := &track.NotePlace{}
			if tid, err := uuid.Parse(*t); err == nil {
				place.TrackID = &tid
			}
			patch.Place = place
		}
	}
	if _, err := s.svc.UpdateNote(r.Context(), id, patch); err != nil {
		s.fail(w, r, err, noteURL(id))
		return
	}
	http.Redirect(w, r, noteURL(id), http.StatusSeeOther) //nolint:gosec // id is a parsed uuid
}

// pinNote pins or unpins a note and goes back to where the button was.
func (s *Server) pinNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	pinned := r.FormValue("pinned") == "true"
	if _, err := s.svc.UpdateNote(r.Context(), id, track.NotePatch{Pinned: &pinned}); err != nil {
		s.fail(w, r, err, noteURL(id))
		return
	}
	http.Redirect(w, r, localBack(r.FormValue("back"), noteURL(id)), http.StatusSeeOther) //nolint:gosec // localBack keeps only local paths
}

func (s *Server) deleteNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	n, err := s.svc.GetNote(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/anotacoes")
		return
	}
	if _, err := s.svc.DeleteNote(r.Context(), id); err != nil {
		s.fail(w, r, err, noteURL(id))
		return
	}
	s.setFlash(w, "Anotação excluída.")
	back := "/anotacoes"
	if n.TrackID != nil {
		back = trackNotesURL(n.TrackSlug)
	}
	http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // built from a stored slug
}

// localBack accepts only a path on this site that is a notebook or track
// page; anything else falls back to def.
func localBack(back, def string) string {
	if back == "" || !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") || strings.Contains(back, `\`) {
		return def
	}
	if back == "/anotacoes" || strings.HasPrefix(back, "/anotacoes?") || strings.HasPrefix(back, "/anotacoes/") || strings.HasPrefix(back, "/t/") {
		return back
	}
	return def
}

// kindLabel names a note kind in Portuguese.
func kindLabel(kind string) string {
	switch kind {
	case track.NoteKindDraft:
		return "Rascunho"
	case track.NoteKindSummary:
		return "Resumo"
	default:
		return "Anotação"
	}
}

// excerpt is the start of a Markdown text as plain text, for note cards.
func excerpt(s string, n int) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "#>-*+ ")
		if line == "" || strings.HasPrefix(line, "```") {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(line)
		if b.Len() > n*4 {
			break
		}
	}
	out := strings.NewReplacer("**", "", "__", "", "`", "").Replace(b.String())
	if utf8.RuneCountInString(out) <= n {
		return out
	}
	return strings.TrimSpace(string([]rune(out)[:n])) + "…"
}
