-- +goose Up
-- Same idea as resources.progress_session/progress_seq, for the autosaved
-- step notes and course progress notes: a save that arrives after a newer
-- one from the same page is dropped.
ALTER TABLE steps
    ADD COLUMN notes_session text,
    ADD COLUMN notes_seq     bigint;
ALTER TABLE resources
    ADD COLUMN note_session text,
    ADD COLUMN note_seq     bigint;

-- +goose Down
ALTER TABLE steps
    DROP COLUMN notes_session,
    DROP COLUMN notes_seq;
ALTER TABLE resources
    DROP COLUMN note_session,
    DROP COLUMN note_seq;
