-- name: InsertQuiz :one
INSERT INTO quizzes (track_id, step_id, title, created_at) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: InsertQuizQuestion :exec
INSERT INTO quiz_questions (quiz_id, position, kind, prompt, options, correct_option, answer, explanation)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: CountQuizzesByStep :one
SELECT COUNT(*)::integer FROM quizzes WHERE step_id = $1;

-- name: GetQuiz :one
SELECT quizzes.*, tracks.slug AS track_slug, tracks.title AS track_title, steps.title AS step_title
FROM quizzes
JOIN tracks ON tracks.id = quizzes.track_id
LEFT JOIN steps ON steps.id = quizzes.step_id
WHERE quizzes.id = $1;

-- name: ListQuizQuestions :many
SELECT * FROM quiz_questions WHERE quiz_id = $1 ORDER BY position;

-- name: ListQuizzes :many
-- Quizzes of a track (optionally of one step) with their scores, newest first.
SELECT quizzes.id, quizzes.track_id, quizzes.step_id, quizzes.title, quizzes.created_at,
       steps.title AS step_title,
       COUNT(quiz_questions.id)::integer AS questions,
       COUNT(quiz_questions.answered_at)::integer AS answered,
       COUNT(*) FILTER (WHERE quiz_questions.last_correct)::integer AS correct
FROM quizzes
LEFT JOIN steps ON steps.id = quizzes.step_id
LEFT JOIN quiz_questions ON quiz_questions.quiz_id = quizzes.id
WHERE quizzes.track_id = sqlc.arg('track_id')
  AND (sqlc.narg('step_id')::uuid IS NULL OR quizzes.step_id = sqlc.narg('step_id'))
GROUP BY quizzes.id, steps.title
ORDER BY quizzes.created_at DESC, quizzes.id;

-- name: GetQuizQuestion :one
SELECT sqlc.embed(quiz_questions), quizzes.track_id
FROM quiz_questions JOIN quizzes ON quizzes.id = quiz_questions.quiz_id
WHERE quiz_questions.id = $1;

-- name: AnswerQuizQuestion :one
UPDATE quiz_questions SET
    last_choice   = sqlc.narg('choice'),
    last_correct  = sqlc.arg('correct')::boolean,
    answered_at   = sqlc.arg('at')::timestamptz,
    attempts      = attempts + 1,
    correct_count = correct_count + CASE WHEN sqlc.arg('correct')::boolean THEN 1 ELSE 0 END
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: ResetQuiz :exec
UPDATE quiz_questions SET last_choice = NULL, last_correct = NULL, answered_at = NULL
WHERE quiz_id = $1;

-- name: DeleteQuiz :exec
DELETE FROM quizzes WHERE id = $1;
