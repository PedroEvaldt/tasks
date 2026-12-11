-- name: InsertNote :one
INSERT INTO notes (track_id, step_id, kind, author, title, body, created_at, updated_at)
VALUES (sqlc.narg('track_id'), sqlc.narg('step_id'), sqlc.arg('kind'), sqlc.arg('author'),
        sqlc.arg('title'), sqlc.arg('body'), sqlc.arg('at'), sqlc.arg('at'))
RETURNING *;

-- name: GetNote :one
SELECT * FROM notes WHERE id = $1;

-- name: GetNoteForUpdate :one
SELECT * FROM notes WHERE id = $1 FOR UPDATE;

-- name: CountNotes :one
SELECT COUNT(*)::integer FROM notes;

-- name: ListNotes :many
-- Pinned first, then the most recently changed. track_filter: 'all', 'none'
-- (general notes only) or 'track' (the notes of track_id). An empty search
-- matches everything; otherwise title or body contain it, ignoring case.
SELECT notes.*, tracks.slug AS track_slug, tracks.title AS track_title, steps.title AS step_title
FROM notes
LEFT JOIN tracks ON tracks.id = notes.track_id
LEFT JOIN steps ON steps.id = notes.step_id
WHERE (sqlc.arg('track_filter')::text = 'all'
       OR (sqlc.arg('track_filter')::text = 'none' AND notes.track_id IS NULL)
       OR (sqlc.arg('track_filter')::text = 'track' AND notes.track_id = sqlc.narg('track_id')))
  AND (sqlc.narg('step_id')::uuid IS NULL OR notes.step_id = sqlc.narg('step_id'))
  AND (sqlc.arg('kind')::text = '' OR notes.kind = sqlc.arg('kind'))
  AND (sqlc.arg('search')::text = ''
       OR notes.title ILIKE '%' || sqlc.arg('search') || '%' ESCAPE '\'
       OR notes.body ILIKE '%' || sqlc.arg('search') || '%' ESCAPE '\')
ORDER BY notes.pinned DESC, notes.updated_at DESC, notes.id
LIMIT sqlc.arg('max_rows');

-- name: UpdateNote :one
UPDATE notes SET
    title        = COALESCE(sqlc.narg('title'), title),
    body         = COALESCE(sqlc.narg('body'), body),
    body_session = COALESCE(sqlc.narg('body_session'), body_session),
    body_seq     = COALESCE(sqlc.narg('body_seq'), body_seq),
    kind         = COALESCE(sqlc.narg('kind'), kind),
    pinned       = COALESCE(sqlc.narg('pinned'), pinned),
    track_id     = CASE WHEN sqlc.arg('set_place')::boolean THEN sqlc.narg('track_id') ELSE track_id END,
    step_id      = CASE WHEN sqlc.arg('set_place')::boolean THEN sqlc.narg('step_id') ELSE step_id END,
    updated_at   = sqlc.arg('at')
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: DeleteNote :exec
DELETE FROM notes WHERE id = $1;

-- name: ListStepNotesText :many
-- The user's own notes box of every step that has text, for the notebook.
SELECT steps.id, steps.title, steps.notes, modules.track_id, tracks.slug AS track_slug, tracks.title AS track_title
FROM steps
JOIN modules ON modules.id = steps.module_id
JOIN tracks ON tracks.id = modules.track_id
WHERE btrim(steps.notes) <> ''
  AND (sqlc.narg('track_id')::uuid IS NULL OR modules.track_id = sqlc.narg('track_id'))
  AND (sqlc.arg('search')::text = '' OR steps.notes ILIKE '%' || sqlc.arg('search') || '%' ESCAPE '\'
       OR steps.title ILIKE '%' || sqlc.arg('search') || '%' ESCAPE '\')
ORDER BY tracks.last_activity_at DESC, modules.position, steps.position
LIMIT sqlc.arg('max_rows');

-- name: CountNotesByTrack :one
SELECT COUNT(*)::integer FROM notes WHERE track_id = $1;
