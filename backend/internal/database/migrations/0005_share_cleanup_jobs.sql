CREATE TABLE share_cleanup_jobs (
    share_id TEXT PRIMARY KEY REFERENCES shares(id) ON DELETE CASCADE,
    reason TEXT NOT NULL,
    requested_at INTEGER NOT NULL,
    not_before INTEGER NOT NULL,
    attempt_count INTEGER NOT NULL DEFAULT 0,
    last_error TEXT
);

CREATE INDEX share_cleanup_jobs_due_idx ON share_cleanup_jobs(not_before);
