PRAGMA application_id = 0x4156434b;
PRAGMA user_version = 1;

CREATE TABLE attempts (
    id INTEGER PRIMARY KEY,
    checkout BLOB NOT NULL CHECK (length(checkout) = 32),
    scope TEXT NOT NULL CHECK (scope IN ('make ci', 'npm run test:e2e')),
    started INTEGER NOT NULL,
    before_key TEXT NOT NULL CHECK (length(before_key) = 67),
    finished INTEGER,
    after_key TEXT CHECK (length(after_key) = 67),
    state TEXT CHECK (state IN ('not_started', 'exited', 'interrupted', 'timed_out', 'output_limit', 'incomplete')),
    exit_code INTEGER CHECK (exit_code BETWEEN 0 AND 255),
    ci_marker INTEGER NOT NULL DEFAULT 0 CHECK (ci_marker IN (0, 1)),
    passed INTEGER NOT NULL DEFAULT 0 CHECK (passed BETWEEN 0 AND 999999999),
    CHECK ((finished IS NULL) = (state IS NULL)),
    CHECK (finished IS NOT NULL OR after_key IS NULL),
    CHECK ((state IS 'exited') = (exit_code IS NOT NULL)),
    CHECK (ci_marker = 0 OR (scope = 'make ci' AND exit_code IS NOT NULL)),
    CHECK (passed = 0 OR (scope = 'npm run test:e2e' AND exit_code IS NOT NULL))
) STRICT;

CREATE INDEX recent_attempts ON attempts(checkout, scope, id DESC);
