-- Backfill rag_chunk.archived from record_document.archived for records
-- archived through the classic document endpoint prior to rag_chunk sync.
UPDATE rag_chunk c
SET archived = r.archived
FROM record_document r
WHERE c.source_type = 'record'
  AND c.source_id = r.id
  AND c.archived IS DISTINCT FROM r.archived;
