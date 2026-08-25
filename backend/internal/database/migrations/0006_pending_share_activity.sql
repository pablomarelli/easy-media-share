ALTER TABLE shares ADD COLUMN pending_activity_at INTEGER;

UPDATE shares
SET pending_activity_at = (unixepoch() + 1) * 1000000000
WHERE status = 'pending';

CREATE INDEX shares_pending_activity_idx
ON shares(pending_activity_at)
WHERE status = 'pending' AND deleted_at IS NULL;
