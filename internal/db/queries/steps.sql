-- name: InsertStep :one
INSERT INTO steps (module_id, position, title, description) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: NextStepPosition :one
SELECT (COALESCE(MAX(position), -1) + 1)::integer AS next_position, COUNT(*)::integer AS count
FROM steps WHERE module_id = $1;

-- name: GetStep :one
SELECT sqlc.embed(steps), modules.track_id, modules.title AS module_title
FROM steps JOIN modules ON modules.id = steps.module_id
WHERE steps.id = $1;

-- name: ListStepsByTrack :many
SELECT steps.*
FROM steps JOIN modules ON modules.id = steps.module_id
WHERE modules.track_id = $1
ORDER BY modules.position, steps.position;

-- name: ListStepsForOverview :many
-- Every step of every track, in reading order, for the dashboard.
SELECT steps.id, steps.title, steps.status, modules.track_id, modules.title AS module_title
FROM steps JOIN modules ON modules.id = steps.module_id
ORDER BY modules.track_id, modules.position, steps.position;

-- name: UpdateStep :one
UPDATE steps SET
    title        = COALESCE(sqlc.narg('title'), title),
    description  = COALESCE(sqlc.narg('description'), description),
    notes        = COALESCE(sqlc.narg('notes'), notes),
    notes_session = COALESCE(sqlc.narg('notes_session'), notes_session),
    notes_seq     = COALESCE(sqlc.narg('notes_seq'), notes_seq),
    status       = COALESCE(sqlc.narg('status'), status),
    completed_at = CASE
        WHEN sqlc.narg('status')::text IS NULL THEN completed_at
        WHEN sqlc.narg('status')::text = 'done' THEN COALESCE(completed_at, sqlc.arg('at')::timestamptz)
        ELSE NULL
    END
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: CountTrackSteps :one
SELECT COUNT(*)::integer AS total,
       (COUNT(*) FILTER (WHERE steps.status IN ('done', 'skipped')))::integer AS finished
FROM steps JOIN modules ON modules.id = steps.module_id
WHERE modules.track_id = $1;

-- name: DeleteStep :execrows
DELETE FROM steps WHERE id = $1;

-- name: SetStepPosition :exec
UPDATE steps SET position = $2 WHERE id = $1;

-- name: PrevStep :one
SELECT * FROM steps WHERE module_id = $1 AND position < $2 ORDER BY position DESC LIMIT 1;

-- name: NextStep :one
SELECT * FROM steps WHERE module_id = $1 AND position > $2 ORDER BY position ASC LIMIT 1;
