-- +goose Up
CREATE TABLE history (
    -- AUTOINCREMENT: identifiers grow and are never reused after pruning, so
    -- they order the entries and can serve as a cursor.
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    -- Unix milliseconds of when the entry was recorded.
    created_at    INTEGER NOT NULL,
    -- The person, as presented to the cluster.
    actor         TEXT    NOT NULL,
    -- Action and resource type of the API contract.
    action        TEXT    NOT NULL,
    resource_type TEXT    NOT NULL,
    resource_name TEXT,
    -- The other resource involved: the consumer of an access or of a key.
    related_name  TEXT,
    -- An entry is written before the change, as a failure, and only a confirmed
    -- change turns it into a success.
    outcome       TEXT    NOT NULL DEFAULT 'failure' CHECK (outcome IN ('success', 'failure')),
    -- Unix milliseconds of when the outcome was known. NULL while the change is
    -- under way, and for good if the process died before knowing.
    completed_at  INTEGER
);

CREATE INDEX history_created_at ON history (created_at);
CREATE INDEX history_resource ON history (resource_type, resource_name, id);

-- +goose Down
DROP TABLE history;
