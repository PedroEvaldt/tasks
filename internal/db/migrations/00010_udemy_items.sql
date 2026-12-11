-- +goose Up
-- Udemy lectures and quizzes linked to the steps that cover them. The
-- browser extension sends the course's curriculum and what the learner
-- completed; the sync links each item to a step once (by its title, the
-- first time) and from then on by its id, then marks the steps.
-- A NULL step_id means the step was deleted: the item stays ignored, so a
-- later sync does not bring the step back.
CREATE TABLE udemy_items (
    track_id   uuid        NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    course_id  bigint      NOT NULL,
    item_type  text        NOT NULL CHECK (item_type IN ('lecture', 'quiz')),
    item_id    bigint      NOT NULL,
    step_id    uuid        REFERENCES steps (id) ON DELETE SET NULL,
    title      text        NOT NULL,
    optional   boolean     NOT NULL DEFAULT false,
    completed  boolean     NOT NULL DEFAULT false,
    synced_at  timestamptz NOT NULL,
    PRIMARY KEY (track_id, course_id, item_type, item_id)
);

CREATE INDEX udemy_items_course_idx ON udemy_items (course_id, synced_at DESC);
CREATE INDEX udemy_items_step_idx ON udemy_items (step_id);

-- +goose Down
DROP TABLE udemy_items;
