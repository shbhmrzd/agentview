CREATE TABLE sources (
    id INTEGER PRIMARY KEY,
    provider TEXT NOT NULL,
    scope TEXT NOT NULL,
    path TEXT NOT NULL,
    UNIQUE (provider, scope, path)
);

CREATE TABLE checkpoints (
    source_id INTEGER NOT NULL REFERENCES sources(id),
    generation INTEGER NOT NULL CHECK (generation > 0),
    reason TEXT NOT NULL,
    through INTEGER NOT NULL CHECK (through >= 0),
    digest BLOB NOT NULL CHECK (length(digest) = 32),
    PRIMARY KEY (source_id, generation)
) WITHOUT ROWID;

CREATE TABLE events (
    source_id INTEGER NOT NULL,
    generation INTEGER NOT NULL,
    offset INTEGER NOT NULL CHECK (offset >= 0),
    block INTEGER NOT NULL CHECK (block >= 0),
    end_offset INTEGER NOT NULL CHECK (end_offset > offset),
    kind TEXT NOT NULL,
    session_key TEXT NOT NULL,
    occurred_at TEXT,
    failed INTEGER NOT NULL,
    inherited INTEGER NOT NULL,
    request_offset INTEGER,
    request_block INTEGER,
    PRIMARY KEY (source_id, generation, offset, block),
    FOREIGN KEY (source_id, generation) REFERENCES checkpoints(source_id, generation),
    FOREIGN KEY (source_id, generation, request_offset, request_block)
        REFERENCES events(source_id, generation, offset, block)
) WITHOUT ROWID;

-- A valid position alone does not make an earlier message a request.
CREATE TRIGGER check_request BEFORE INSERT ON events
WHEN NEW.request_offset IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM events
    WHERE source_id = NEW.source_id AND generation = NEW.generation
        AND offset = NEW.request_offset AND block = NEW.request_block
        AND kind = 'tool.requested' AND session_key = NEW.session_key
)
BEGIN
    SELECT RAISE(ABORT, 'missing request in this session');
END;

PRAGMA application_id = 0x41564958;
PRAGMA user_version = 1;
