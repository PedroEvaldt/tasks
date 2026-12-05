-- name: InsertStepNote :one
INSERT INTO step_notes (step_id, body, created_at) VALUES ($1, $2, $3) RETURNING *;

-- name: CountStepNotes :one
SELECT COUNT(*)::integer FROM step_notes WHERE step_id = $1;

-- name: ListStepNotesBySteps :many
SELECT * FROM step_notes WHERE step_id = ANY(sqlc.arg('step_ids')::uuid[]) ORDER BY step_id, created_at, id;

-- name: ListStepNotesByTrack :many
SELECT step_notes.*
FROM step_notes
JOIN steps ON steps.id = step_notes.step_id
JOIN modules ON modules.id = steps.module_id
WHERE modules.track_id = $1
ORDER BY step_notes.created_at, step_notes.id;

-- name: GetStepNote :one
SELECT step_notes.*, modules.track_id
FROM step_notes
JOIN steps ON steps.id = step_notes.step_id
JOIN modules ON modules.id = steps.module_id
WHERE step_notes.id = $1;

-- name: DeleteStepNote :exec
DELETE FROM step_notes WHERE id = $1;
