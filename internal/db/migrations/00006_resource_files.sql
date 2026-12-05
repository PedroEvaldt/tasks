-- +goose Up
-- A resource can be an uploaded file (PDF, Markdown, image, document). The
-- bytes live on disk under file_key; url stays empty for files.
ALTER TABLE resources DROP CONSTRAINT resources_kind_check;
ALTER TABLE resources ADD CONSTRAINT resources_kind_check
    CHECK (kind IN ('youtube', 'course', 'article', 'other', 'file'));
ALTER TABLE resources
    ADD COLUMN file_key  text UNIQUE,
    ADD COLUMN file_name text,
    ADD COLUMN file_type text,
    ADD COLUMN file_size bigint CHECK (file_size IS NULL OR file_size >= 0),
    ADD CONSTRAINT resources_file_check CHECK (
        (kind = 'file') = (file_key IS NOT NULL AND file_name IS NOT NULL AND file_type IS NOT NULL AND file_size IS NOT NULL)
    );

-- +goose Down
DELETE FROM resources WHERE kind = 'file';
ALTER TABLE resources
    DROP CONSTRAINT resources_file_check,
    DROP COLUMN file_size,
    DROP COLUMN file_type,
    DROP COLUMN file_name,
    DROP COLUMN file_key;
ALTER TABLE resources DROP CONSTRAINT resources_kind_check;
ALTER TABLE resources ADD CONSTRAINT resources_kind_check
    CHECK (kind IN ('youtube', 'course', 'article', 'other'));
