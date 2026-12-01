-- Export-only, expiring capability tokens. Plaintext is never persisted.
CREATE TABLE IF NOT EXISTS kb_share_tokens (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 digest TEXT NOT NULL UNIQUE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL,
 revoked BOOLEAN NOT NULL DEFAULT false
);

-- The runtime seeds the host-tool schemas with first-insert-only semantics.
-- Do not insert empty parameter schemas here: those would hide the required
-- query input and prevent SeedTool from installing its code-defined schema.
