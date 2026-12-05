-- +goose Up
-- Notes Claude adds through MCP live apart from the user's own notes
-- (steps.notes), so the user's autosaved textarea can never overwrite them.
CREATE TABLE step_notes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    step_id    uuid NOT NULL REFERENCES steps (id) ON DELETE CASCADE,
    body       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX step_notes_step_idx ON step_notes (step_id, created_at);

-- +goose Down
DROP TABLE step_notes;
