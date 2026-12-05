-- +goose Up
-- The player tags each position report with a per-page session and an
-- increasing sequence number, so a late request cannot overwrite a newer
-- position sent from the same page.
ALTER TABLE resources
    ADD COLUMN progress_session text,
    ADD COLUMN progress_seq     bigint;

-- +goose Down
ALTER TABLE resources
    DROP COLUMN progress_session,
    DROP COLUMN progress_seq;
