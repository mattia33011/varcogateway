-- +goose Up
-- What a test request was sent with and answered: the method and the status, and
-- nothing else of it. NULL for every other action, and the status also when
-- nothing answered.
ALTER TABLE history ADD COLUMN method TEXT;
ALTER TABLE history ADD COLUMN status INTEGER;

-- +goose Down
ALTER TABLE history DROP COLUMN status;
ALTER TABLE history DROP COLUMN method;
