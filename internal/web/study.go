package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/ai"
	"github.com/PedroEvaldt/tasks/internal/study"
	"github.com/PedroEvaldt/tasks/internal/track"
)

// AITimeout bounds one generation. The UI server's WriteTimeout must be
// longer than this when AI is on.
const AITimeout = 4 * time.Minute

// Question counts offered on the step panel.
const (
	defaultQuestions = 8
	minQuestions     = 3
	maxQuestions     = 20
)

type quizData struct {
	base
	Quiz track.Quiz
	// Score is the share of answered questions that were right, 0–100.
	Score int
	// Left is how many questions are still unanswered.
	Left int
}

// generating limits how many generations run at once, so a double click
// does not pay twice.
func (s *Server) startGeneration() bool {
	select {
	case s.aiSlots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Server) endGeneration() { <-s.aiSlots }

// material reads what the generator gets for a step.
func (s *Server) material(ctx context.Context, stepID uuid.UUID) (study.Material, error) {
	return study.Gather(ctx, s.svc, s.files, stepID, study.Options{PDFs: true})
}

// aiProblem turns a generation error into a message for the flash, or ""
// when it is an internal error.
func aiProblem(err error) string {
	switch {
	case errors.Is(err, ai.ErrRefused):
		return "O Claude recusou gerar isso para este passo. Tente de novo ou mude o material."
	case errors.Is(err, ai.ErrTruncated):
		return "A resposta do Claude ficou longa demais e foi cortada. Tente de novo."
	case errors.Is(err, ai.ErrBadAnswer):
		return "A resposta do Claude veio num formato inesperado. Tente de novo."
	case errors.Is(err, context.DeadlineExceeded):
		return "O Claude demorou demais para responder. Tente de novo em instantes."
	}
	return "Não consegui falar com o Claude agora. Tente de novo em instantes."
}

func (s *Server) generateSummary(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	back := s.stepBack(r, id)
	if s.ai == nil {
		s.notFound(w, r)
		return
	}
	if !s.startGeneration() {
		s.setFlash(w, "Já estou gerando algo. Espere terminar e tente de novo.")
		http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // built by stepBack
		return
	}
	defer s.endGeneration()

	m, err := s.material(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, back)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), AITimeout)
	defer cancel()
	sum, err := s.ai.Summarize(ctx, m)
	if err != nil {
		s.logger.Warn("summary failed", slog.String("step", id.String()), slog.Any("error", err))
		s.setFlash(w, aiProblem(err))
		http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // built by stepBack
		return
	}
	title := sum.Title
	if title == "" {
		title = "Resumo: " + m.StepTitle
	}
	n, err := s.svc.CreateNote(r.Context(), track.NoteInput{
		Track:  m.TrackID.String(),
		StepID: &id,
		Kind:   track.NoteKindSummary,
		Author: track.AuthorClaude,
		Title:  truncateRunes(title, 200),
		Body:   sum.Markdown,
	})
	if err != nil {
		s.fail(w, r, err, back)
		return
	}
	s.setFlash(w, "Resumo pronto. Ele fica salvo nas anotações deste passo.")
	http.Redirect(w, r, noteURL(n.ID), http.StatusSeeOther)
}

func (s *Server) generateQuiz(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	back := s.stepBack(r, id)
	if s.ai == nil {
		s.notFound(w, r)
		return
	}
	count, err := strconv.Atoi(r.FormValue("count"))
	if err != nil {
		count = defaultQuestions
	}
	count = min(max(count, minQuestions), maxQuestions)
	if !s.startGeneration() {
		s.setFlash(w, "Já estou gerando algo. Espere terminar e tente de novo.")
		http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // built by stepBack
		return
	}
	defer s.endGeneration()

	m, err := s.material(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, back)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), AITimeout)
	defer cancel()
	draft, err := s.ai.Questions(ctx, m, count)
	if err != nil {
		s.logger.Warn("questions failed", slog.String("step", id.String()), slog.Any("error", err))
		s.setFlash(w, aiProblem(err))
		http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // built by stepBack
		return
	}
	if len(draft.Questions) > track.MaxQuizQuestions {
		draft.Questions = draft.Questions[:track.MaxQuizQuestions]
	}
	q, err := s.svc.CreateQuiz(r.Context(), track.QuizInput{
		StepID:    id,
		Title:     truncateRunes(draft.Title, 200),
		Questions: draft.Questions,
	})
	if err != nil {
		var ve *track.ValidationError
		if errors.As(err, &ve) {
			s.logger.Warn("generated quiz rejected", slog.Any("problems", ve.Problems))
			s.setFlash(w, "As questões geradas vieram com problemas. Tente de novo.")
			http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // built by stepBack
			return
		}
		s.fail(w, r, err, back)
		return
	}
	http.Redirect(w, r, quizURL(q.ID), http.StatusSeeOther)
}

func (s *Server) quizPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	q, err := s.svc.GetQuiz(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	data := quizData{base: s.page(w, r, q.Title, ""), Quiz: q, Left: len(q.Questions) - q.Answered}
	if q.Answered > 0 {
		data.Score = q.Right * 100 / q.Answered
	}
	s.render(w, r, http.StatusOK, "quiz.html", data)
}

// answerQuestion records an answer: "choice" for a multiple choice
// question, "right" (1 or 0) for an open one the user graded.
func (s *Server) answerQuestion(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	var a track.Answer
	if v := r.FormValue("choice"); v != "" {
		c, err := strconv.Atoi(v)
		if err != nil {
			http.Error(w, "alternativa inválida", http.StatusBadRequest)
			return
		}
		a.Choice = &c
	}
	if v := r.FormValue("right"); v != "" {
		right := v == "1"
		a.Right = &right
	}
	q, quizID, err := s.svc.AnswerQuestion(r.Context(), id, a)
	if err != nil {
		s.fail(w, r, err, "/")
		return
	}
	http.Redirect(w, r, quizURL(quizID)+"#q-"+q.ID.String(), http.StatusSeeOther) //nolint:gosec // built from uuids
}

func (s *Server) resetQuiz(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	if err := s.svc.ResetQuiz(r.Context(), id); err != nil {
		s.fail(w, r, err, quizURL(id))
		return
	}
	http.Redirect(w, r, quizURL(id), http.StatusSeeOther) //nolint:gosec // id is a parsed uuid
}

func (s *Server) deleteQuiz(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	q, err := s.svc.DeleteQuiz(r.Context(), id)
	if err != nil {
		s.fail(w, r, err, quizURL(id))
		return
	}
	s.setFlash(w, "Questões excluídas.")
	back := trackURL(q.TrackSlug, uuid.Nil)
	if q.StepID != nil {
		back = trackURL(q.TrackSlug, *q.StepID)
	}
	http.Redirect(w, r, back, http.StatusSeeOther) //nolint:gosec // built from stored slug and id
}

func quizURL(id uuid.UUID) string { return "/questoes/" + id.String() }

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
