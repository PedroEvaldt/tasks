-- name: TrackForUdemyCourse :one
-- The track that already holds this course's items, most recently synced first.
SELECT udemy_items.track_id
FROM udemy_items JOIN tracks ON tracks.id = udemy_items.track_id
WHERE udemy_items.course_id = $1 AND tracks.status <> 'archived'
ORDER BY udemy_items.synced_at DESC
LIMIT 1;

-- name: TrackForUdemyURL :one
-- A track with a resource that links to the course page. The pattern is
-- built from a validated slug, so it holds no LIKE wildcards of its own.
SELECT modules.track_id
FROM resources
JOIN steps ON steps.id = resources.step_id
JOIN modules ON modules.id = steps.module_id
JOIN tracks ON tracks.id = modules.track_id
WHERE tracks.status <> 'archived'
  AND (lower(resources.url) LIKE sqlc.arg('pattern')::text || '/%' OR lower(resources.url) = sqlc.arg('pattern')::text)
ORDER BY tracks.last_activity_at DESC
LIMIT 1;

-- name: ListUdemyItems :many
SELECT * FROM udemy_items WHERE track_id = $1 AND course_id = $2;

-- name: UpsertUdemyItem :exec
INSERT INTO udemy_items (track_id, course_id, item_type, item_id, step_id, title, optional, completed, synced_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (track_id, course_id, item_type, item_id) DO UPDATE SET
    title     = EXCLUDED.title,
    optional  = EXCLUDED.optional,
    completed = EXCLUDED.completed,
    synced_at = EXCLUDED.synced_at;
