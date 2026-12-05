-- name: ClaimDigestDay :execrows
-- Returns 1 when this caller got the day: no row yet, or an unsent claim
-- older than stale_before (its holder died before sending).
INSERT INTO digest_log (day, claimed_at, sent_at) VALUES (sqlc.arg('day'), sqlc.arg('now'), NULL)
ON CONFLICT (day) DO UPDATE SET claimed_at = EXCLUDED.claimed_at
WHERE digest_log.sent_at IS NULL AND digest_log.claimed_at < sqlc.arg('stale_before');

-- name: MarkDigestSent :exec
UPDATE digest_log SET sent_at = sqlc.arg('now') WHERE day = sqlc.arg('day');

-- name: ReleaseDigestDay :exec
DELETE FROM digest_log WHERE day = $1 AND sent_at IS NULL;
