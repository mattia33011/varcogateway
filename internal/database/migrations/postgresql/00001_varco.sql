-- Two versions of Varco use the same schema while an update goes on, and going
-- back is a version before on the schema of now. So a migration only adds: a
-- table, a column that may be NULL or has a default, an index. What is no longer
-- used is taken away a release later. TestMigrationsOnlyAdd checks it.

-- +goose Up
CREATE TABLE sessions (
    -- SHA-256 of the cookie value: reading the database does not give a session.
    token_hash  BYTEA  NOT NULL PRIMARY KEY,
    username    TEXT   NOT NULL,
    -- JSON array of strings.
    user_groups TEXT   NOT NULL,
    -- Unix seconds.
    created_at  BIGINT NOT NULL,
    expires_at  BIGINT NOT NULL
);

CREATE INDEX sessions_expires_at ON sessions (expires_at);

-- As in SQLite: see 00002_history.sql and 00003_history_test_requests.sql there.
CREATE TABLE history (
    -- Never reused. Of two entries written at once, the lower number can show later.
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at    BIGINT NOT NULL,
    actor         TEXT   NOT NULL,
    action        TEXT   NOT NULL,
    resource_type TEXT   NOT NULL,
    resource_name TEXT,
    related_name  TEXT,
    outcome       TEXT   NOT NULL DEFAULT 'failure' CHECK (outcome IN ('success', 'failure')),
    completed_at  BIGINT,
    method        TEXT,
    status        BIGINT
);

CREATE INDEX history_created_at ON history (created_at);
CREATE INDEX history_resource ON history (resource_type, resource_name, id);

-- When the replica that leads last found the status of an API to be true. The
-- clock is that of the database, for every replica.
CREATE TABLE confirmations (
    namespace    TEXT        NOT NULL,
    name         TEXT        NOT NULL,
    confirmed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (namespace, name)
);

-- Who has a test request in flight, until when at the most.
CREATE TABLE test_requests (
    username   TEXT        NOT NULL PRIMARY KEY,
    holder     TEXT        NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);

-- What every replica must know and nobody else: the key of the cookie of a login
-- in progress. It opens no session.
CREATE TABLE shared_keys (
    name  TEXT  NOT NULL PRIMARY KEY,
    value BYTEA NOT NULL
);

-- +goose Down
DROP TABLE shared_keys;
DROP TABLE test_requests;
DROP TABLE confirmations;
DROP TABLE history;
DROP TABLE sessions;
