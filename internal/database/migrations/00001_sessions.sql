-- +goose Up
CREATE TABLE sessions (
    -- SHA-256 of the cookie value: reading the database does not give a session.
    token_hash  BLOB    NOT NULL PRIMARY KEY,
    username    TEXT    NOT NULL,
    -- JSON array of strings.
    user_groups TEXT    NOT NULL,
    -- Unix seconds.
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL
);

CREATE INDEX sessions_expires_at ON sessions (expires_at);

-- +goose Down
DROP TABLE sessions;
