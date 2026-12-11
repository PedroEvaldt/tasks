//go:build integration

package track_test

import (
	"context"
	"errors"
	"testing"

	"github.com/PedroEvaldt/tasks/internal/track"
)

func intp(i int) *int    { return &i }
func boolp(b bool) *bool { return &b }

func TestQuiz(t *testing.T) {
	svc, _, _ := newService(t)
	ctx := context.Background()
	created, err := svc.CreateTrack(ctx, sampleInput(), track.SourceManual)
	if err != nil {
		t.Fatal(err)
	}
	d, err := svc.GetDetail(ctx, created.Track.Slug)
	if err != nil {
		t.Fatal(err)
	}
	step := d.Modules[0].Steps[0]

	var ve *track.ValidationError
	bad := []track.QuizInput{
		{StepID: step.ID},
		{StepID: step.ID, Questions: []track.QuestionInput{{Kind: "choice", Prompt: "?", Options: []string{"só uma"}, Correct: intp(0)}}},
		{StepID: step.ID, Questions: []track.QuestionInput{{Kind: "choice", Prompt: "?", Options: []string{"a", "b"}, Correct: intp(2)}}},
		{StepID: step.ID, Questions: []track.QuestionInput{{Kind: "open", Prompt: "?"}}},
		{StepID: step.ID, Questions: []track.QuestionInput{{Kind: "redação", Prompt: "?", Answer: "x"}}},
	}
	for i, in := range bad {
		if _, err := svc.CreateQuiz(ctx, in); !errors.As(err, &ve) {
			t.Errorf("bad quiz %d: err = %v", i, err)
		}
	}

	quiz, err := svc.CreateQuiz(ctx, track.QuizInput{StepID: step.ID, Questions: []track.QuestionInput{
		{Kind: track.QuestionChoice, Prompt: "Qual camada roteia?", Options: []string{"Enlace", "Rede", "Transporte"}, Correct: intp(1), Explanation: "IP fica na camada de rede."},
		{Kind: track.QuestionOpen, Prompt: "Diferença entre TCP e UDP?", Answer: "TCP é confiável e orientado a conexão."},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if quiz.Title != "Questões: "+step.Title || len(quiz.Questions) != 2 || quiz.TrackSlug != created.Track.Slug || quiz.StepID == nil {
		t.Fatalf("quiz = %+v", quiz)
	}
	choice, open := quiz.Questions[0], quiz.Questions[1]

	// The app corrects multiple choice; the user grades open questions.
	if _, _, err := svc.AnswerQuestion(ctx, choice.ID, track.Answer{Choice: intp(5)}); !errors.As(err, &ve) {
		t.Errorf("out of range choice: err = %v", err)
	}
	if _, _, err := svc.AnswerQuestion(ctx, open.ID, track.Answer{}); !errors.As(err, &ve) {
		t.Errorf("open without verdict: err = %v", err)
	}
	got, quizID, err := svc.AnswerQuestion(ctx, choice.ID, track.Answer{Choice: intp(0), Right: boolp(true)})
	if err != nil {
		t.Fatal(err)
	}
	if quizID != quiz.ID || got.LastCorrect == nil || *got.LastCorrect || got.LastChoice == nil || *got.LastChoice != 0 {
		t.Errorf("wrong choice = %+v (a client's Right must not count)", got)
	}
	if got, _, err = svc.AnswerQuestion(ctx, choice.ID, track.Answer{Choice: intp(1)}); err != nil || !*got.LastCorrect || got.Attempts != 2 || got.TimesRight != 1 {
		t.Errorf("right choice = %+v, %v", got, err)
	}
	if got, _, err = svc.AnswerQuestion(ctx, open.ID, track.Answer{Right: boolp(true)}); err != nil || !*got.LastCorrect {
		t.Errorf("open = %+v, %v", got, err)
	}

	sums, err := svc.ListQuizzes(ctx, created.Track.ID, &step.ID)
	if err != nil || len(sums) != 1 || sums[0].Answered != 2 || sums[0].Right != 2 || sums[0].Questions != 2 {
		t.Fatalf("summaries = %+v, %v", sums, err)
	}

	if err := svc.ResetQuiz(ctx, quiz.ID); err != nil {
		t.Fatal(err)
	}
	after, err := svc.GetQuiz(ctx, quiz.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Answered != 0 || after.Questions[0].AnsweredAt != nil || after.Questions[0].Attempts != 2 {
		t.Errorf("after reset = %+v", after)
	}

	if _, err := svc.DeleteQuiz(ctx, quiz.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetQuiz(ctx, quiz.ID); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("deleted quiz: err = %v", err)
	}
	if _, _, err := svc.AnswerQuestion(ctx, choice.ID, track.Answer{Choice: intp(1)}); !errors.Is(err, track.ErrNotFound) {
		t.Errorf("question of a deleted quiz: err = %v", err)
	}
}
