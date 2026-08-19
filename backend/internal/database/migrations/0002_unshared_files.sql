CREATE TABLE files_new (
    id TEXT PRIMARY KEY,
    owner_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    share_id TEXT REFERENCES shares(id) ON DELETE CASCADE,
    storage_key TEXT NOT NULL UNIQUE,
    original_name TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
);

INSERT INTO files_new (id, owner_id, share_id, storage_key, original_name, content_type, size_bytes, created_at)
SELECT files.id, shares.owner_id, files.share_id, files.storage_key, files.original_name,
       files.content_type, files.size_bytes, files.created_at
FROM files
JOIN shares ON shares.id = files.share_id;

DROP TABLE files;
ALTER TABLE files_new RENAME TO files;

CREATE INDEX files_owner_id_idx ON files(owner_id);
CREATE INDEX files_share_id_idx ON files(share_id);
