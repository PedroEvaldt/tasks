-- name: InsertTrack :one
-- Returns no row when the slug is taken, so the caller can try another one.
INSERT INTO tracks (slug, title, description, goal, source, last_activity_at)
VALUES (sqlc.arg('slug'), sqlc.arg('title'), sqlc.arg('description'), sqlc.arg('goal'), sqlc.arg('source'), sqlc.arg('at'))
ON CONFLICT (slug) DO NOTHING
RETURNING *;

-- name: GetTrackByID :one
SELECT * FROM tracks WHERE id = $1;

-- name: GetTrackBySlug :one
SELECT * FROM tracks WHERE slug = $1;

-- name: LockTrack :one
-- Serialises writes to one track; see lockTrack in internal/track.
SELECT id FROM tracks WHERE id = $1 FOR UPDATE;

-- name: ListTracks :many
SELECT * FROM tracks ORDER BY last_activity_at DESC, created_at DESC;

-- name: UpdateTrack :one
UPDATE tracks SET
    title       = COALESCE(sqlc.narg('title'), title),
    description = COALESCE(sqlc.narg('description'), description),
    goal        = COALESCE(sqlc.narg('goal'), goal),
    status      = COALESCE(sqlc.narg('status'), status),
    updated_at  = sqlc.arg('at')
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: SetTrackStatus :exec
UPDATE tracks SET status = sqlc.arg('status'), updated_at = sqlc.arg('at') WHERE id = sqlc.arg('id');

-- name: TouchTrack :exec
UPDATE tracks SET last_activity_at = GREATEST(last_activity_at, sqlc.arg('at')::timestamptz)
WHERE id = sqlc.arg('id');

-- name: DeleteTrack :execrows
DELETE FROM tracks WHERE id = $1;
