ALTER TABLE shares ADD COLUMN status TEXT NOT NULL DEFAULT 'active';
ALTER TABLE shares ADD COLUMN message TEXT NOT NULL DEFAULT '';
ALTER TABLE shares ADD COLUMN activated_at INTEGER;

UPDATE shares
SET activated_at = created_at
WHERE status = 'active';

CREATE INDEX shares_status_idx ON shares(status);

CREATE TABLE share_expected_files (
    id TEXT PRIMARY KEY,
    share_id TEXT NOT NULL REFERENCES shares(id) ON DELETE CASCADE,
    position INTEGER NOT NULL CHECK (position >= 0),
    original_name TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
    reserved_attempt_id TEXT UNIQUE,
    completed_file_id TEXT REFERENCES files(id) ON DELETE SET NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (share_id, position),
    UNIQUE (completed_file_id)
);

CREATE INDEX share_expected_files_share_id_idx ON share_expected_files(share_id);
