-- name: InsertModule :one
INSERT INTO modules (track_id, position, title) VALUES ($1, $2, $3) RETURNING *;

-- name: NextModulePosition :one
-- Positions keep gaps after deletes, so limits are checked against count.
SELECT (COALESCE(MAX(position), -1) + 1)::integer AS next_position, COUNT(*)::integer AS count
FROM modules WHERE track_id = $1;

-- name: GetModule :one
SELECT * FROM modules WHERE id = $1;

-- name: ListModulesByTrack :many
SELECT * FROM modules WHERE track_id = $1 ORDER BY position;

-- name: FindModuleByTitle :one
SELECT * FROM modules
WHERE track_id = $1 AND lower(title) = lower(sqlc.arg('title')::text)
ORDER BY position
LIMIT 1;

-- name: RenameModule :execrows
UPDATE modules SET title = $2 WHERE id = $1;

-- name: DeleteModule :execrows
DELETE FROM modules WHERE id = $1;

-- name: SetModulePosition :exec
UPDATE modules SET position = $2 WHERE id = $1;

-- name: PrevModule :one
SELECT * FROM modules WHERE track_id = $1 AND position < $2 ORDER BY position DESC LIMIT 1;

-- name: NextModule :one
SELECT * FROM modules WHERE track_id = $1 AND position > $2 ORDER BY position ASC LIMIT 1;
