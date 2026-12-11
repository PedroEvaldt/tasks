//go:build integration

package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/PedroEvaldt/tasks/internal/ai"
	"github.com/PedroEvaldt/tasks/internal/study"
	"github.com/PedroEvaldt/tasks/internal/track"
	"github.com/PedroEvaldt/tasks/internal/web"
)

// fakeAI answers without calling the API and keeps what it was given.
type fakeAI struct {
	mu       sync.Mutex
	material study.Material
	count    int
	err      error
}

func (f *fakeAI) Summarize(_ context.Context, m study.Material) (ai.Summary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.material = m
	if f.err != nil {
		return ai.Summary{}, f.err
	}
	return ai.Summary{Title: "Resumo de AFD", Markdown: "## Ideia\n\nUm **AFD** lê um símbolo por vez."}, nil
}

func (f *fakeAI) Questions(_ context.Context, m study.Material, count int) (ai.QuizDraft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.material, f.count = m, count
	if f.err != nil {
		return ai.QuizDraft{}, f.err
	}
	right := 1
	return ai.QuizDraft{Title: "Questões de AFD", Questions: []track.QuestionInput{
		{Kind: track.QuestionChoice, Prompt: "Um AFD tem quantas transições por símbolo?", Options: []string{"Zero", "Uma", "Várias"}, Correct: &right, Explanation: "É determinístico."},
		{Kind: track.QuestionOpen, Prompt: "Defina linguagem regular.", Answer: "Aceita por algum AFD."},
	}}, nil
}

func TestStudyWithClaude(t *testing.T) {
	fake := &fakeAI{}
	c, svc := newClientWith(t, func(o *web.Options) { o.AI = fake })
	ctx := t.Context()
	created, err := svc.CreateTrack(ctx, track.Input{Title: "Teoria da Computação", Modules: []track.ModuleInput{
		{Title: "Autômatos", Steps: []track.StepInput{{Title: "AFD", Description: "Estados e transições."}}},
	}}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, err := svc.GetDetail(ctx, created.Track.Slug)
	if err != nil {
		t.Fatal(err)
	}
	step := d.Modules[0].Steps[0]
	stepPage := "/t/" + created.Track.Slug + "?step=" + step.ID.String()

	if _, body := c.get(stepPage); !strings.Contains(body, "Gerar resumo") || !strings.Contains(body, "Gerar questões") {
		t.Fatal("the step panel has no AI buttons")
	}

	// Summary: saved as a Claude summary on the step, then opened.
	res := c.post("/steps/"+step.ID.String()+"/resumo", nil)
	loc := res.Header.Get("Location")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, "/anotacoes/") {
		t.Fatalf("summary = %d %q", res.StatusCode, loc)
	}
	if fake.material.Description != "Estados e transições." || fake.material.StepTitle != "AFD" {
		t.Errorf("material = %+v", fake.material)
	}
	if code, body := c.get(loc); code != http.StatusOK || !strings.Contains(body, "Resumo de AFD") || !strings.Contains(body, "Claude") {
		t.Fatalf("summary page = %d", code)
	}
	notes, err := svc.ListNotes(ctx, track.NoteFilter{StepID: &step.ID})
	if err != nil || len(notes) != 1 || notes[0].Kind != track.NoteKindSummary || notes[0].Author != track.AuthorClaude {
		t.Fatalf("notes = %+v, %v", notes, err)
	}

	// Questions: the count is clamped, the quiz opens.
	res = c.post("/steps/"+step.ID.String()+"/questoes", url.Values{"count": {"99"}})
	loc = res.Header.Get("Location")
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, "/questoes/") {
		t.Fatalf("questions = %d %q", res.StatusCode, loc)
	}
	if fake.count != 20 {
		t.Errorf("count = %d, want 20", fake.count)
	}
	code, body := c.get(loc)
	if code != http.StatusOK || !strings.Contains(body, "Questões de AFD") || !strings.Contains(body, "Mostrar resposta") {
		t.Fatalf("quiz page = %d", code)
	}
	quizzes, err := svc.ListQuizzes(ctx, created.Track.ID, &step.ID)
	if err != nil || len(quizzes) != 1 {
		t.Fatalf("quizzes = %+v, %v", quizzes, err)
	}
	quiz, err := svc.GetQuiz(ctx, quizzes[0].ID)
	if err != nil {
		t.Fatal(err)
	}

	// Answer both: a wrong choice and a self-graded open question.
	choice, open := quiz.Questions[0], quiz.Questions[1]
	res = c.post("/perguntas/"+choice.ID.String()+"/responder", url.Values{"choice": {"0"}})
	if res.StatusCode != http.StatusSeeOther || !strings.HasPrefix(res.Header.Get("Location"), loc+"#q-") {
		t.Fatalf("answer = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	c.post("/perguntas/"+open.ID.String()+"/responder", url.Values{"right": {"1"}})
	_, body = c.get(loc)
	if !strings.Contains(body, "1 de 2") || !strings.Contains(body, "A certa é a B") || !strings.Contains(body, "Você marcou que acertou") {
		t.Error("quiz page does not show the answers")
	}
	if _, body := c.get(stepPage); !strings.Contains(body, "1/2 certas") {
		t.Error("step panel does not show the score")
	}

	// Reset, then delete.
	c.post(loc+"/reset", nil)
	if _, body := c.get(loc); !strings.Contains(body, "Nenhuma respondida") {
		t.Error("reset kept the answers")
	}
	if res := c.post(loc+"/delete", nil); res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), step.ID.String()) {
		t.Fatalf("delete = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if code, _ := c.get(loc); code != http.StatusNotFound {
		t.Errorf("deleted quiz = %d", code)
	}

	// A refusal comes back to the step with a message, and saves nothing.
	fake.mu.Lock()
	fake.err = ai.ErrRefused
	fake.mu.Unlock()
	res = c.post("/steps/"+step.ID.String()+"/resumo", nil)
	if res.StatusCode != http.StatusSeeOther || !strings.Contains(res.Header.Get("Location"), step.ID.String()) {
		t.Fatalf("refused = %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	if _, body := c.get(res.Header.Get("Location")); !strings.Contains(body, "recusou") {
		t.Error("no message after a refusal")
	}
	if notes, _ := svc.ListNotes(ctx, track.NoteFilter{StepID: &step.ID}); len(notes) != 1 {
		t.Errorf("notes after refusal = %d", len(notes))
	}
}

func TestStudyWithoutAI(t *testing.T) {
	c, svc := newClient(t)
	created, err := svc.CreateTrack(t.Context(), track.Input{Title: "SO", Modules: []track.ModuleInput{
		{Title: "Processos", Steps: []track.StepInput{{Title: "Escalonamento"}}},
	}}, track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := svc.GetDetail(t.Context(), created.Track.Slug)
	step := d.Modules[0].Steps[0]
	if _, body := c.get("/t/" + created.Track.Slug + "?step=" + step.ID.String()); strings.Contains(body, "Gerar resumo") || !strings.Contains(body, "ANTHROPIC_API_KEY") {
		t.Error("without a key the buttons must be hidden and the hint shown")
	}
	if res := c.post("/steps/"+step.ID.String()+"/resumo", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("summary without AI = %d", res.StatusCode)
	}
}
