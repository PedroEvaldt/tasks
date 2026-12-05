-- name: InsertResource :one
INSERT INTO resources (step_id, position, kind, url, title, youtube_id, link_status)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: NextResourcePosition :one
SELECT (COALESCE(MAX(position), -1) + 1)::integer AS next_position, COUNT(*)::integer AS count
FROM resources WHERE step_id = $1;

-- name: GetResource :one
SELECT sqlc.embed(resources), modules.track_id
FROM resources
JOIN steps ON steps.id = resources.step_id
JOIN modules ON modules.id = steps.module_id
WHERE resources.id = $1;

-- name: ListResourcesByTrack :many
SELECT resources.*
FROM resources
JOIN steps ON steps.id = resources.step_id
JOIN modules ON modules.id = steps.module_id
WHERE modules.track_id = $1
ORDER BY resources.step_id, resources.position;

-- name: ListResourcesBySteps :many
SELECT * FROM resources WHERE step_id = ANY(sqlc.arg('step_ids')::uuid[]) ORDER BY step_id, position;

-- name: UpdateResourceProgress :one
-- Returns no row when the report is older than one already stored from the
-- same page session. Across sessions (another tab or device) the last report
-- to arrive wins: ordering them would mean trusting each device's clock, and
-- switching devices takes far longer than a request can be delayed.
UPDATE resources SET
    position_seconds = sqlc.arg('position_seconds'),
    duration_seconds = COALESCE(sqlc.narg('duration_seconds'), duration_seconds),
    completed_at     = CASE WHEN sqlc.arg('completed')::boolean
                            THEN COALESCE(completed_at, sqlc.arg('at')::timestamptz)
                            ELSE completed_at END,
    progress_session = sqlc.narg('session')::text,
    progress_seq     = sqlc.narg('seq')::bigint
WHERE id = sqlc.arg('id')
  AND (sqlc.narg('session')::text IS NULL
       OR progress_session IS DISTINCT FROM sqlc.narg('session')::text
       OR progress_seq IS NULL
       OR progress_seq < sqlc.narg('seq')::bigint)
RETURNING *;

-- name: UpdateResource :one
UPDATE resources SET
    title         = COALESCE(sqlc.narg('title'), title),
    progress_note = COALESCE(sqlc.narg('progress_note'), progress_note),
    note_session  = COALESCE(sqlc.narg('note_session'), note_session),
    note_seq      = COALESCE(sqlc.narg('note_seq'), note_seq),
    completed_at  = CASE
        WHEN sqlc.narg('completed')::boolean IS NULL THEN completed_at
        WHEN sqlc.narg('completed')::boolean THEN COALESCE(completed_at, sqlc.arg('at')::timestamptz)
        ELSE NULL
    END
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: DeleteResource :execrows
DELETE FROM resources WHERE id = $1;

-- name: SetResourcePosition :exec
UPDATE resources SET position = $2 WHERE id = $1;

-- name: PrevResource :one
SELECT * FROM resources WHERE step_id = $1 AND position < $2 ORDER BY position DESC LIMIT 1;

-- name: NextResource :one
SELECT * FROM resources WHERE step_id = $1 AND position > $2 ORDER BY position ASC LIMIT 1;

-- name: InsertFileResource :one
INSERT INTO resources (step_id, position, kind, url, title, link_status, file_key, file_name, file_type, file_size)
VALUES (sqlc.arg('step_id'), sqlc.arg('position'), 'file', '', sqlc.arg('title'), 'ok',
        sqlc.arg('file_key'), sqlc.arg('file_name'), sqlc.arg('file_type'), sqlc.arg('file_size'))
RETURNING *;

-- name: ListFileKeys :many
-- Every file a resource points at, for sweeping orphans off the disk.
SELECT file_key::text FROM resources WHERE file_key IS NOT NULL;

-- name: ListDeletedFiles :many
SELECT file_key, deleted_at FROM deleted_files;

-- name: ForgetDeletedFiles :exec
-- Rows older than the retention: their files are gone (or will be on this sweep).
DELETE FROM deleted_files WHERE deleted_at < sqlc.arg('before');
