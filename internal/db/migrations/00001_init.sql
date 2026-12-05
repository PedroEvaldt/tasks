-- +goose Up

-- A learning track: the top of the tree that holds modules, steps and resources.
CREATE TABLE tracks (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug             text        NOT NULL UNIQUE,
    title            text        NOT NULL,
    description      text        NOT NULL DEFAULT '',
    goal             text        NOT NULL DEFAULT '',
    status           text        NOT NULL DEFAULT 'active'
                     CHECK (status IN ('active', 'paused', 'done', 'archived')),
    source           text        NOT NULL CHECK (source IN ('manual', 'import', 'mcp')),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    -- Drives "where did I stop" and the stale-track reminder.
    last_activity_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX tracks_last_activity_idx ON tracks (last_activity_at DESC);

-- Positions are unique per parent. The constraints are deferred so that two
-- siblings can swap positions inside one transaction.
CREATE TABLE modules (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    track_id uuid    NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    position integer NOT NULL,
    title    text    NOT NULL,
    CONSTRAINT modules_track_position_key UNIQUE (track_id, position) DEFERRABLE INITIALLY DEFERRED
);

CREATE TABLE steps (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    module_id    uuid    NOT NULL REFERENCES modules (id) ON DELETE CASCADE,
    position     integer NOT NULL,
    title        text    NOT NULL,
    description  text    NOT NULL DEFAULT '',
    status       text    NOT NULL DEFAULT 'todo'
                 CHECK (status IN ('todo', 'doing', 'done', 'skipped')),
    notes        text    NOT NULL DEFAULT '',
    completed_at timestamptz,
    CONSTRAINT steps_module_position_key UNIQUE (module_id, position) DEFERRABLE INITIALLY DEFERRED
);

CREATE TABLE resources (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    step_id          uuid    NOT NULL REFERENCES steps (id) ON DELETE CASCADE,
    position         integer NOT NULL,
    kind             text    NOT NULL CHECK (kind IN ('youtube', 'course', 'article', 'other')),
    url              text    NOT NULL,
    title            text    NOT NULL DEFAULT '',
    -- Set only for kind = 'youtube'.
    youtube_id       text,
    duration_seconds integer CHECK (duration_seconds IS NULL OR duration_seconds >= 0),
    position_seconds integer NOT NULL DEFAULT 0 CHECK (position_seconds >= 0),
    -- Free-form progress for courses, e.g. "module 3/12".
    progress_note    text    NOT NULL DEFAULT '',
    link_status      text    NOT NULL DEFAULT 'unchecked'
                     CHECK (link_status IN ('ok', 'broken', 'unchecked')),
    completed_at     timestamptz,
    CONSTRAINT resources_step_position_key UNIQUE (step_id, position) DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT resources_youtube_id_check CHECK ((kind = 'youtube') = (youtube_id IS NOT NULL))
);

-- Append-only log of meaningful progress (not every player heartbeat).
CREATE TABLE activity_events (
    id          bigserial PRIMARY KEY,
    track_id    uuid  NOT NULL REFERENCES tracks (id) ON DELETE CASCADE,
    step_id     uuid  REFERENCES steps (id) ON DELETE SET NULL,
    resource_id uuid  REFERENCES resources (id) ON DELETE SET NULL,
    kind        text  NOT NULL,
    detail      jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX activity_events_created_idx ON activity_events (created_at DESC);
CREATE INDEX activity_events_track_idx ON activity_events (track_id, created_at DESC);

-- One row per day on which the Discord digest was claimed, so that it is sent once.
CREATE TABLE digest_log (
    day     date PRIMARY KEY,
    sent_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE digest_log;
DROP TABLE activity_events;
DROP TABLE resources;
DROP TABLE steps;
DROP TABLE modules;
DROP TABLE tracks;
