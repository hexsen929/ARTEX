-- Task/global document references, independent of taxonomy and RSI lessons.
CREATE TABLE IF NOT EXISTS reference_config (
 id INTEGER PRIMARY KEY DEFAULT 1 CHECK(id=1),
 singleton BOOLEAN NOT NULL UNIQUE DEFAULT true CHECK(singleton),
 enabled BOOLEAN NOT NULL DEFAULT false,
 base_url TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
 dimension INTEGER NOT NULL DEFAULT 1024 CHECK(dimension BETWEEN 1 AND 2048),
 api_key TEXT NOT NULL DEFAULT '', epoch BIGINT NOT NULL DEFAULT 1
);
INSERT INTO reference_config(id) VALUES(1) ON CONFLICT(id) DO NOTHING;
CREATE TABLE IF NOT EXISTS reference_docs (
 id BIGSERIAL PRIMARY KEY, task_id BIGINT REFERENCES tasks(id) ON DELETE CASCADE,
 title TEXT NOT NULL, category TEXT NOT NULL DEFAULT '', content TEXT NOT NULL,
 file_name TEXT NOT NULL DEFAULT '', version BIGINT NOT NULL DEFAULT 1,
 chunks INTEGER NOT NULL, indexed_epoch BIGINT NOT NULL DEFAULT 0,
 retrievals BIGINT NOT NULL DEFAULT 0, updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CHECK(octet_length(content)<=262144), CHECK(chunks BETWEEN 1 AND 128)
);
CREATE INDEX IF NOT EXISTS reference_docs_task ON reference_docs(task_id);
CREATE TABLE IF NOT EXISTS reference_chunks (
 doc_id BIGINT REFERENCES reference_docs(id) ON DELETE CASCADE,
 chunk_index INTEGER NOT NULL, content TEXT NOT NULL,
 PRIMARY KEY(doc_id,chunk_index)
);
-- pgvector is optional. The same idempotent DDL can run after an operator
-- installs the extension; keyword indexing does not depend on it.
DO $references$ BEGIN
 IF EXISTS(SELECT 1 FROM pg_extension WHERE extname='vector') THEN
  EXECUTE 'CREATE TABLE IF NOT EXISTS reference_vectors (
   doc_id BIGINT NOT NULL, chunk_index INTEGER NOT NULL, epoch BIGINT NOT NULL,
   embedding vector NOT NULL, PRIMARY KEY(doc_id,chunk_index),
   FOREIGN KEY(doc_id,chunk_index) REFERENCES reference_chunks(doc_id,chunk_index) ON DELETE CASCADE)';
 END IF;
END $references$;
