-- +goose Up
-- Practice questions about a step, written by Claude (through MCP or the
-- in-app button). Each question keeps its last answer and running totals,
-- so the page can show what to review.
CREATE TABLE quizzes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    track_id   uuid NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    step_id    uuid REFERENCES steps (id) ON DELETE SET NULL,
    title      text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX quizzes_track_idx ON quizzes (track_id, created_at DESC);
CREATE INDEX quizzes_step_idx ON quizzes (step_id);

CREATE TABLE quiz_questions (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    quiz_id        uuid    NOT NULL REFERENCES quizzes (id) ON DELETE CASCADE,
    position       integer NOT NULL,
    kind           text    NOT NULL CHECK (kind IN ('choice', 'open')),
    prompt         text    NOT NULL,
    options        text[]  NOT NULL DEFAULT '{}',
    -- Index into options; set only for kind 'choice'.
    correct_option integer,
    -- Expected answer of an open question (optional for 'choice').
    answer         text    NOT NULL DEFAULT '',
    explanation    text    NOT NULL DEFAULT '',
    -- The latest attempt: the option picked (choice) and whether it was
    -- right (for open questions the learner judges it).
    last_choice    integer,
    last_correct   boolean,
    answered_at    timestamptz,
    attempts       integer NOT NULL DEFAULT 0,
    correct_count  integer NOT NULL DEFAULT 0,
    CONSTRAINT quiz_questions_position_key UNIQUE (quiz_id, position),
    CONSTRAINT quiz_questions_choice_check CHECK ((kind = 'choice') = (correct_option IS NOT NULL)),
    CONSTRAINT quiz_questions_option_range CHECK (
        correct_option IS NULL OR (correct_option >= 0 AND correct_option < cardinality(options))
    )
);

-- +goose Down
DROP TABLE quiz_questions;
DROP TABLE quizzes;
