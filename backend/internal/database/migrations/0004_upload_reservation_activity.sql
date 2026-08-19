ALTER TABLE share_expected_files ADD COLUMN reserved_at INTEGER;

UPDATE share_expected_files
SET reserved_at = unixepoch()
WHERE reserved_attempt_id IS NOT NULL;
