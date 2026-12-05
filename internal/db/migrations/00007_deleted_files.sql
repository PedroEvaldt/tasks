-- +goose Up
-- When a file resource is deleted (directly or by cascade from its step,
-- module or track), remember when. The file sweep keeps such files on disk
-- for a day, so a backup whose database dump still references a file
-- always finds it when archiving the files right after.
CREATE TABLE deleted_files (
    file_key   text PRIMARY KEY,
    deleted_at timestamptz NOT NULL DEFAULT now()
);

-- +goose StatementBegin
CREATE FUNCTION remember_deleted_file() RETURNS trigger AS $$
BEGIN
    INSERT INTO deleted_files (file_key) VALUES (OLD.file_key)
    ON CONFLICT (file_key) DO UPDATE SET deleted_at = now();
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER resources_remember_deleted_file
    AFTER DELETE ON resources
    FOR EACH ROW WHEN (OLD.file_key IS NOT NULL)
    EXECUTE FUNCTION remember_deleted_file();

-- +goose Down
DROP TRIGGER resources_remember_deleted_file ON resources;
DROP FUNCTION remember_deleted_file();
DROP TABLE deleted_files;
