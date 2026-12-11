package track

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/PedroEvaldt/tasks/internal/db/dbq"
)

// Kinds of practice questions.
const (
	// QuestionChoice has options and one right option; the app corrects it.
	QuestionChoice = "choice"
	// QuestionOpen has an expected answer; the user compares and says
	// whether they got it right.
	QuestionOpen = "open"
)

// Limits for quizzes.
const (
	MaxQuizQuestions   = 30
	maxQuizzesPerStep  = 50
	maxQuestionLen     = 2000
	maxOptionLen       = 500
	maxOptions         = 6
	maxAnswerLen       = 4000
	maxExplanationLen  = 4000
	maxQuizTitleLength = 200
)

// QuestionInput is one question of a new quiz.
type QuestionInput struct {
	Kind    string   `json:"kind" jsonschema:"choice (multiple choice, corrected by the app) or open (the user writes and compares with answer)"`
	Prompt  string   `json:"prompt" jsonschema:"the question, Markdown"`
	Options []string `json:"options,omitempty" jsonschema:"for choice: 2 to 6 options, without letters (the app adds A, B, C...)"`
	// Correct is the index of the right option, from 0.
	Correct     *int   `json:"correct,omitempty" jsonschema:"for choice: index of the right option, starting at 0"`
	Answer      string `json:"answer,omitempty" jsonschema:"for open: the expected answer, Markdown; for choice: optional"`
	Explanation string `json:"explanation,omitempty" jsonschema:"why the answer is right, shown after answering, Markdown"`
}

// QuizInput is a new quiz on a step.
type QuizInput struct {
	StepID    uuid.UUID
	Title     string
	Questions []QuestionInput
}

// Question is a stored question with the user's last answer.
type Question struct {
	ID          uuid.UUID  `json:"id"`
	Position    int        `json:"position"`
	Kind        string     `json:"kind"`
	Prompt      string     `json:"prompt"`
	Options     []string   `json:"options"`
	Correct     *int       `json:"correct,omitempty"`
	Answer      string     `json:"answer,omitempty"`
	Explanation string     `json:"explanation,omitempty"`
	LastChoice  *int       `json:"last_choice,omitempty"`
	LastCorrect *bool      `json:"last_correct,omitempty"`
	AnsweredAt  *time.Time `json:"answered_at,omitempty"`
	Attempts    int        `json:"attempts"`
	TimesRight  int        `json:"times_right"`
}

// Quiz is a set of practice questions on a step.
type Quiz struct {
	ID         uuid.UUID  `json:"id"`
	TrackID    uuid.UUID  `json:"track_id"`
	StepID     *uuid.UUID `json:"step_id,omitempty"`
	Title      string     `json:"title"`
	CreatedAt  time.Time  `json:"created_at"`
	TrackSlug  string     `json:"track_slug"`
	TrackTitle string     `json:"track_title"`
	StepTitle  string     `json:"step_title,omitempty"`
	Questions  []Question `json:"questions"`
	// Score of the last round.
	Answered int `json:"answered"`
	Right    int `json:"right"`
}

// QuizSummary is a quiz in a list, with its score.
type QuizSummary struct {
	ID        uuid.UUID  `json:"id"`
	StepID    *uuid.UUID `json:"step_id,omitempty"`
	StepTitle string     `json:"step_title,omitempty"`
	Title     string     `json:"title"`
	CreatedAt time.Time  `json:"created_at"`
	Questions int        `json:"questions"`
	Answered  int        `json:"answered"`
	Right     int        `json:"right"`
}

func checkQuiz(in *QuizInput) error {
	var p problems
	in.Title = strings.TrimSpace(in.Title)
	if utf8.RuneCountInString(in.Title) > maxQuizTitleLength {
		p.add("", "o título passa de %d caracteres", maxQuizTitleLength)
	}
	if len(in.Questions) == 0 {
		p.add("", "o questionário precisa de pelo menos uma questão")
	}
	if len(in.Questions) > MaxQuizQuestions {
		p.add("", "no máximo %d questões por questionário", MaxQuizQuestions)
	}
	for i := range in.Questions {
		q := &in.Questions[i]
		label := fmt.Sprintf("questão %d", i+1)
		q.Prompt = strings.TrimSpace(q.Prompt)
		q.Answer = strings.TrimSpace(q.Answer)
		q.Explanation = strings.TrimSpace(q.Explanation)
		if q.Prompt == "" {
			p.add(label, "o enunciado está vazio")
		}
		if utf8.RuneCountInString(q.Prompt) > maxQuestionLen {
			p.add(label, "o enunciado passa de %d caracteres", maxQuestionLen)
		}
		if utf8.RuneCountInString(q.Answer) > maxAnswerLen {
			p.add(label, "a resposta passa de %d caracteres", maxAnswerLen)
		}
		if utf8.RuneCountInString(q.Explanation) > maxExplanationLen {
			p.add(label, "a explicação passa de %d caracteres", maxExplanationLen)
		}
		switch q.Kind {
		case QuestionChoice:
			if len(q.Options) < 2 || len(q.Options) > maxOptions {
				p.add(label, "use de 2 a %d alternativas", maxOptions)
			}
			for j := range q.Options {
				q.Options[j] = strings.TrimSpace(q.Options[j])
				if q.Options[j] == "" || utf8.RuneCountInString(q.Options[j]) > maxOptionLen {
					p.add(label, "alternativa %d vazia ou com mais de %d caracteres", j+1, maxOptionLen)
				}
			}
			if q.Correct == nil || *q.Correct < 0 || *q.Correct >= len(q.Options) {
				p.add(label, "correct precisa ser o índice (a partir de 0) da alternativa certa")
			}
		case QuestionOpen:
			if q.Answer == "" {
				p.add(label, "a questão aberta precisa de uma resposta esperada")
			}
			q.Options, q.Correct = nil, nil
		default:
			p.add(label, "tipo inválido: use choice ou open")
		}
	}
	return p.err()
}

// CreateQuiz stores a quiz on a step.
func (s *Service) CreateQuiz(ctx context.Context, in QuizInput) (Quiz, error) {
	if err := checkQuiz(&in); err != nil {
		return Quiz{}, err
	}
	var id uuid.UUID
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := lockedStep(ctx, q, in.StepID)
		if err != nil {
			return err
		}
		n, err := q.CountQuizzesByStep(ctx, &in.StepID)
		if err != nil {
			return fmt.Errorf("count quizzes: %w", err)
		}
		if n >= maxQuizzesPerStep {
			return tooMany("no máximo %d questionários por passo", maxQuizzesPerStep)
		}
		if in.Title == "" {
			in.Title = "Questões: " + row.Step.Title
		}
		quiz, err := q.InsertQuiz(ctx, dbq.InsertQuizParams{TrackID: row.TrackID, StepID: &in.StepID, Title: in.Title, CreatedAt: s.now()})
		if err != nil {
			return fmt.Errorf("insert quiz: %w", err)
		}
		id = quiz.ID
		for i, qi := range in.Questions {
			var correct *int32
			if qi.Correct != nil {
				c := int32(*qi.Correct) //nolint:gosec // checked against the options
				correct = &c
			}
			options := qi.Options
			if options == nil {
				options = []string{}
			}
			if err := q.InsertQuizQuestion(ctx, dbq.InsertQuizQuestionParams{
				QuizID: quiz.ID, Position: int32(i), Kind: qi.Kind, Prompt: qi.Prompt, //nolint:gosec // at most MaxQuizQuestions
				Options: options, CorrectOption: correct, Answer: qi.Answer, Explanation: qi.Explanation,
			}); err != nil {
				return fmt.Errorf("insert question: %w", err)
			}
		}
		return s.activity(ctx, q, row.TrackID, &in.StepID, nil, "quiz_added", map[string]any{"step": row.Step.Title, "count": len(in.Questions)})
	})
	if err != nil {
		return Quiz{}, err
	}
	return s.GetQuiz(ctx, id)
}

// GetQuiz returns a quiz with its questions.
func (s *Service) GetQuiz(ctx context.Context, id uuid.UUID) (Quiz, error) {
	var out Quiz
	err := s.readTx(ctx, func(q *dbq.Queries) error {
		row, err := q.GetQuiz(ctx, id)
		if err != nil {
			return notFound(err)
		}
		out = Quiz{
			ID: row.ID, TrackID: row.TrackID, StepID: row.StepID, Title: row.Title, CreatedAt: row.CreatedAt,
			TrackSlug: row.TrackSlug, TrackTitle: row.TrackTitle, StepTitle: deref(row.StepTitle),
		}
		qs, err := q.ListQuizQuestions(ctx, id)
		if err != nil {
			return fmt.Errorf("list questions: %w", err)
		}
		out.Questions = make([]Question, 0, len(qs))
		for _, qq := range qs {
			question := toQuestion(qq)
			if question.AnsweredAt != nil {
				out.Answered++
				if question.LastCorrect != nil && *question.LastCorrect {
					out.Right++
				}
			}
			out.Questions = append(out.Questions, question)
		}
		return nil
	})
	return out, err
}

// ListQuizzes returns a track's quizzes, or one step's, newest first.
func (s *Service) ListQuizzes(ctx context.Context, trackID uuid.UUID, stepID *uuid.UUID) ([]QuizSummary, error) {
	rows, err := s.q.ListQuizzes(ctx, dbq.ListQuizzesParams{TrackID: trackID, StepID: stepID})
	if err != nil {
		return nil, fmt.Errorf("list quizzes: %w", err)
	}
	out := make([]QuizSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, QuizSummary{
			ID: r.ID, StepID: r.StepID, StepTitle: deref(r.StepTitle), Title: r.Title, CreatedAt: r.CreatedAt,
			Questions: int(r.Questions), Answered: int(r.Answered), Right: int(r.Correct),
		})
	}
	return out, nil
}

// Answer is the user's answer to a question: an option for a multiple
// choice question, or their own verdict for an open one.
type Answer struct {
	Choice *int
	Right  *bool
}

// AnswerQuestion records an answer and returns the question with the
// correction.
func (s *Service) AnswerQuestion(ctx context.Context, questionID uuid.UUID, a Answer) (Question, uuid.UUID, error) {
	var out Question
	var quizID uuid.UUID
	err := s.inTx(ctx, func(q *dbq.Queries) error {
		row, err := q.GetQuizQuestion(ctx, questionID)
		if err != nil {
			return notFound(err)
		}
		qq := row.QuizQuestion
		quizID = qq.QuizID
		params := dbq.AnswerQuizQuestionParams{ID: questionID, At: s.now()}
		switch qq.Kind {
		case QuestionChoice:
			if a.Choice == nil || *a.Choice < 0 || *a.Choice >= len(qq.Options) {
				return &ValidationError{Problems: []string{"escolha uma das alternativas"}}
			}
			c := int32(*a.Choice) //nolint:gosec // checked against the options
			params.Choice = &c
			params.Correct = qq.CorrectOption != nil && *qq.CorrectOption == c
		default:
			if a.Right == nil {
				return &ValidationError{Problems: []string{"diga se acertou ou errou"}}
			}
			params.Correct = *a.Right
		}
		updated, err := q.AnswerQuizQuestion(ctx, params)
		if err != nil {
			return fmt.Errorf("answer question: %w", err)
		}
		out = toQuestion(updated)
		return nil
	})
	return out, quizID, err
}

// ResetQuiz clears the last answers to start a new round; the totals of
// attempts stay.
func (s *Service) ResetQuiz(ctx context.Context, id uuid.UUID) error {
	if _, err := s.q.GetQuiz(ctx, id); err != nil {
		return notFound(err)
	}
	if err := s.q.ResetQuiz(ctx, id); err != nil {
		return fmt.Errorf("reset quiz: %w", err)
	}
	return nil
}

// DeleteQuiz removes a quiz and returns it as it was.
func (s *Service) DeleteQuiz(ctx context.Context, id uuid.UUID) (Quiz, error) {
	quiz, err := s.GetQuiz(ctx, id)
	if err != nil {
		return Quiz{}, err
	}
	if err := s.q.DeleteQuiz(ctx, id); err != nil {
		return Quiz{}, fmt.Errorf("delete quiz: %w", err)
	}
	return quiz, nil
}

func toQuestion(q dbq.QuizQuestion) Question {
	out := Question{
		ID: q.ID, Position: int(q.Position), Kind: q.Kind, Prompt: q.Prompt, Options: q.Options,
		Answer: q.Answer, Explanation: q.Explanation, LastCorrect: q.LastCorrect, AnsweredAt: q.AnsweredAt,
		Attempts: int(q.Attempts), TimesRight: int(q.CorrectCount),
	}
	if out.Options == nil {
		out.Options = []string{}
	}
	if q.CorrectOption != nil {
		c := int(*q.CorrectOption)
		out.Correct = &c
	}
	if q.LastChoice != nil {
		c := int(*q.LastChoice)
		out.LastChoice = &c
	}
	return out
}
