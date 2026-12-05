package web

import (
	"context"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/track"
)

// Every form posts and then redirects back to the page it came from
// (post/redirect/get), except the autosave endpoints used by htmx, which
// answer with a small status fragment.

func formPtr(r *http.Request, key string) *string {
	if _, ok := r.PostForm[key]; !ok {
		return nil
	}
	v := r.PostForm.Get(key)
	return &v
}

func trackURL(slug string, stepID uuid.UUID) string {
	u := "/t/" + url.PathEscape(slug)
	if stepID != uuid.Nil {
		u += "?step=" + stepID.String() + "#panel"
	}
	return u
}

// backToTrack redirects to the track page, opening stepID when it is set.
func (s *Server) backToTrack(ctx context.Context, w http.ResponseWriter, r *http.Request, trackID, stepID uuid.UUID) {
	t, err := s.svc.GetTrack(ctx, trackID.String())
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	http.Redirect(w, r, trackURL(t.Slug, stepID), http.StatusSeeOther)
}

// backToStep redirects to the track page with the step open.
func (s *Server) backToStep(w http.ResponseWriter, r *http.Request, stepID uuid.UUID) {
	sd, err := s.svc.GetStep(r.Context(), stepID)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	http.Redirect(w, r, trackURL(sd.TrackSlug, stepID), http.StatusSeeOther) //nolint:gosec // local path built from a stored slug
}

// stepBack is where to send the user when an action on a step fails.
func (s *Server) stepBack(r *http.Request, stepID uuid.UUID) string {
	sd, err := s.svc.GetStep(r.Context(), stepID)
	if err != nil {
		return "/"
	}
	return trackURL(sd.TrackSlug, stepID)
}

func (s *Server) trackBack(r *http.Request, trackID uuid.UUID) string {
	t, err := s.svc.GetTrack(r.Context(), trackID.String())
	if err != nil {
		return "/"
	}
	return trackURL(t.Slug, uuid.Nil)
}

func (s *Server) createTrack(w http.ResponseWriter, r *http.Request) {
	in := track.Input{
		Title:       r.FormValue("title"),
		Description: r.FormValue("description"),
		Goal:        r.FormValue("goal"),
	}
	if mod := r.FormValue("module"); mod != "" {
		in.Modules = []track.ModuleInput{{Title: mod}}
	}
	created, err := s.svc.CreateTrack(r.Context(), in, track.SourceManual)
	if err != nil {
		s.fail(w, r, err, "/tracks/new")
		return
	}
	http.Redirect(w, r, trackURL(created.Track.Slug, uuid.Nil), http.StatusSeeOther)
}

func (s *Server) editTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || r.ParseForm() != nil {
		s.notFound(w, r)
		return
	}
	t, err := s.svc.UpdateTrack(r.Context(), id.String(), track.Patch{
		Title: formPtr(r, "title"), Description: formPtr(r, "description"), Goal: formPtr(r, "goal"),
	})
	if err != nil {
		s.fail(w, r, err, s.trackBack(r, id))
		return
	}
	http.Redirect(w, r, trackURL(t.Slug, uuid.Nil), http.StatusSeeOther)
}

func (s *Server) trackStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	status := r.FormValue("status")
	t, err := s.svc.UpdateTrack(r.Context(), id.String(), track.Patch{Status: &status})
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	if r.FormValue("back") == "dashboard" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, trackURL(t.Slug, uuid.Nil), http.StatusSeeOther)
}

func (s *Server) deleteTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	t, err := s.svc.GetTrack(r.Context(), id.String())
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	if err := s.svc.DeleteTrack(r.Context(), id); err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.setFlash(w, fmt.Sprintf("Trilha %q excluída.", t.Title))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) addModule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if _, err := s.svc.AddModule(r.Context(), id, r.FormValue("title")); err != nil {
		s.fail(w, r, err, s.trackBack(r, id))
		return
	}
	s.backToTrack(r.Context(), w, r, id, uuid.Nil)
}

func (s *Server) renameModule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	trackID, err := s.svc.RenameModule(r.Context(), id, r.FormValue("title"))
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToTrack(r.Context(), w, r, trackID, uuid.Nil)
}

func (s *Server) moveModule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	dir, okDir := track.ParseDirection(r.FormValue("dir"))
	if !ok || !okDir {
		s.notFound(w, r)
		return
	}
	trackID, err := s.svc.MoveModule(r.Context(), id, dir)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToTrack(r.Context(), w, r, trackID, uuid.Nil)
}

func (s *Server) deleteModule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	trackID, err := s.svc.DeleteModule(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToTrack(r.Context(), w, r, trackID, uuid.Nil)
}

func (s *Server) addStep(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	in := track.StepInput{Title: r.FormValue("title"), Description: r.FormValue("description")}
	if u := r.FormValue("url"); u != "" {
		in.Resources = []track.ResourceInput{{URL: u}}
	}
	step, warnings, err := s.svc.AddStep(r.Context(), id, in)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.flashWarnings(w, warnings)
	s.backToStep(w, r, step.ID)
}

func (s *Server) stepStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	status := r.FormValue("status")
	if _, err := s.svc.UpdateStep(r.Context(), id, track.StepPatch{Status: &status}); err != nil {
		s.fail(w, r, err, s.stepBack(r, id))
		return
	}
	s.backToStep(w, r, id)
}

func (s *Server) editStep(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || r.ParseForm() != nil {
		s.notFound(w, r)
		return
	}
	patch := track.StepPatch{Title: formPtr(r, "title"), Description: formPtr(r, "description")}
	if _, err := s.svc.UpdateStep(r.Context(), id, patch); err != nil {
		s.fail(w, r, err, s.stepBack(r, id))
		return
	}
	s.backToStep(w, r, id)
}

// writeOrder reads the session and sequence number autosave.js sends.
func writeOrder(r *http.Request) (*track.WriteOrder, bool) {
	session := r.FormValue("session")
	if session == "" {
		return nil, true
	}
	seq, err := strconv.ParseInt(r.FormValue("seq"), 10, 64)
	if err != nil {
		return nil, false
	}
	return &track.WriteOrder{Session: session, Seq: seq}, true
}

// stepNotesView returns the notes both rendered and as text, so the page can
// show the reading view and resync its editor with what the server holds
// (Claude may have appended a note meanwhile).
func (s *Server) stepNotesView(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	sd, err := s.svc.GetStep(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"html": string(notesMarkdown(sd.Notes)), "notes": sd.Notes})
}

// deleteStepNote removes one of Claude's notes.
func (s *Server) deleteStepNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	stepID, err := s.svc.DeleteStepNote(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToStep(w, r, stepID)
}

// stepNotes is the htmx autosave of the notes box.
func (s *Server) stepNotes(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	order, okOrder := writeOrder(r)
	if !ok || !okOrder {
		s.notFound(w, r)
		return
	}
	notes := r.FormValue("notes")
	if _, err := s.svc.UpdateStep(r.Context(), id, track.StepPatch{Notes: &notes, NotesOrder: order}); err != nil {
		s.fail(w, r, err, s.stepBack(r, id))
		return
	}
	s.saved(w)
}

func (s *Server) moveStep(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	dir, okDir := track.ParseDirection(r.FormValue("dir"))
	if !ok || !okDir {
		s.notFound(w, r)
		return
	}
	if _, err := s.svc.MoveStep(r.Context(), id, dir); err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToStep(w, r, id)
}

func (s *Server) deleteStep(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	trackID, err := s.svc.DeleteStep(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToTrack(r.Context(), w, r, trackID, uuid.Nil)
}

func (s *Server) addResource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	_, warnings, err := s.svc.AddResource(r.Context(), id, track.ResourceInput{
		Kind: r.FormValue("kind"), URL: r.FormValue("url"), Title: r.FormValue("title"),
	})
	if err != nil {
		s.fail(w, r, err, s.stepBack(r, id))
		return
	}
	s.flashWarnings(w, warnings)
	s.backToStep(w, r, id)
}

func (s *Server) completeResource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	done := r.FormValue("completed") == "true"
	res, err := s.svc.UpdateResource(r.Context(), id, track.ResourcePatch{Completed: &done})
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToStep(w, r, res.StepID)
}

// resourceNote is the htmx autosave of a course's free-form progress.
func (s *Server) resourceNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	order, okOrder := writeOrder(r)
	if !ok || !okOrder {
		s.notFound(w, r)
		return
	}
	note := r.FormValue("progress_note")
	if _, err := s.svc.UpdateResource(r.Context(), id, track.ResourcePatch{ProgressNote: &note, NoteOrder: order}); err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.saved(w)
}

// videoProgress receives the player's position (fetch or sendBeacon).
func (s *Server) videoProgress(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	pos, err1 := strconv.Atoi(r.FormValue("position"))
	dur, err2 := strconv.Atoi(r.FormValue("duration"))
	var seq int64
	var err3 error
	if v := r.FormValue("seq"); v != "" {
		seq, err3 = strconv.ParseInt(v, 10, 64)
	}
	if err1 != nil || err2 != nil || err3 != nil {
		http.Error(w, "posição inválida", http.StatusBadRequest)
		return
	}
	res, err := s.svc.UpdateVideoProgress(r.Context(), id, track.VideoProgress{
		Position: pos, Duration: dur, Session: r.FormValue("session"), Seq: seq,
	})
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"position":  res.PositionSeconds,
		"completed": res.CompletedAt != nil,
	})
}

func (s *Server) moveResource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	dir, okDir := track.ParseDirection(r.FormValue("dir"))
	if !ok || !okDir {
		s.notFound(w, r)
		return
	}
	stepID, err := s.svc.MoveResource(r.Context(), id, dir)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	s.backToStep(w, r, stepID)
}

func (s *Server) deleteResource(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	res, err := s.svc.DeleteResource(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	// A stored file is not removed here: the periodic sweep reclaims it. That
	// keeps a backup consistent when a material is deleted between the
	// database dump and the archive of the files (deploy/backup.sh).
	s.backToStep(w, r, res.StepID)
}

func (s *Server) saved(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, "Salvo às %s", template.HTMLEscapeString(s.now().In(s.loc).Format("15:04")))
}

// maxFlashWarnings is how many warnings are listed; the rest are counted.
// Broken links are also marked on the track page itself.
const maxFlashWarnings = 5

func warningsMessage(warnings []string) string {
	msg := "Atenção:"
	for i, warn := range warnings {
		if i == maxFlashWarnings {
			msg += fmt.Sprintf("\n… e mais %d avisos. Os links com problema estão marcados na trilha.", len(warnings)-maxFlashWarnings)
			break
		}
		msg += "\n" + clip(warn, 250)
	}
	return msg
}

func (s *Server) flashWarnings(w http.ResponseWriter, warnings []string) {
	if len(warnings) > 0 {
		s.setFlash(w, warningsMessage(warnings))
	}
}
