-- +goose Up
-- A claimed day is only a lease until the message is confirmed: if the
-- process dies between claiming and sending, the lease expires and the
-- digest is sent on a later tick of the same day.
ALTER TABLE digest_log
    ADD COLUMN claimed_at timestamptz NOT NULL DEFAULT now(),
    ALTER COLUMN sent_at DROP NOT NULL,
    ALTER COLUMN sent_at DROP DEFAULT;

-- +goose Down
UPDATE digest_log SET sent_at = claimed_at WHERE sent_at IS NULL;
ALTER TABLE digest_log
    ALTER COLUMN sent_at SET DEFAULT now(),
    ALTER COLUMN sent_at SET NOT NULL,
    DROP COLUMN claimed_at;
