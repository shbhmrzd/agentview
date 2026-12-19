ALTER TABLE events ADD COLUMN tool TEXT NOT NULL DEFAULT '';
ALTER TABLE events ADD COLUMN project_key TEXT NOT NULL DEFAULT '';
-- Sort all stored UTC timestamps at fixed precision, including v1 fractions.
UPDATE events SET occurred_at = substr(occurred_at, 1, 19) || '.' ||
    substr(CASE WHEN substr(occurred_at,20,1) = '.'
        THEN rtrim(substr(occurred_at,21), 'Z') ELSE '' END || '000000000',1,9) || 'Z'
    WHERE occurred_at IS NOT NULL;
CREATE INDEX chronological ON events(occurred_at DESC, source_id, generation DESC, offset DESC, block DESC);
CREATE INDEX gaps ON events(source_id,generation)
    WHERE kind IN ('record.invalid','record.unsupported','record.oversized','record.ownership_unknown','record.excess_blocks');
PRAGMA user_version = 2;
