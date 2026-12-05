-- name: InsertActivity :exec
INSERT INTO activity_events (track_id, step_id, resource_id, kind, detail, created_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListRecentActivity :many
SELECT activity_events.id, activity_events.kind, activity_events.detail, activity_events.created_at,
       tracks.slug AS track_slug, tracks.title AS track_title
FROM activity_events JOIN tracks ON tracks.id = activity_events.track_id
ORDER BY activity_events.created_at DESC, activity_events.id DESC
LIMIT $1;
