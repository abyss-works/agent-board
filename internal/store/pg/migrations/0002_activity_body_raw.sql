-- Store the original bytes when a comment contains NUL. The body column
-- remains a text projection for indexing and search.
ALTER TABLE activity ADD COLUMN body_raw BYTEA;
