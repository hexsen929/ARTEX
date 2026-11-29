-- Additive POC reference library. Separate from BaaRai's embedded taxonomy and
-- RSI lessons; no task, authentication, secret or execution defaults change.
CREATE TABLE IF NOT EXISTS kb_entries (
    id BIGSERIAL PRIMARY KEY,
    code TEXT NOT NULL UNIQUE,
    body JSONB NOT NULL DEFAULT '{}',
    polarity TEXT NOT NULL DEFAULT 'context'
        CHECK (polarity IN ('positive', 'context', 'negative')),
    hit_count BIGINT NOT NULL DEFAULT 0,
    used_on TEXT NOT NULL DEFAULT '',
    source_finding_id BIGINT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS kb_entries_polarity_updated ON kb_entries(polarity, updated_at DESC);
CREATE INDEX IF NOT EXISTS kb_entries_finding ON kb_entries(source_finding_id)
    WHERE source_finding_id IS NOT NULL;
CREATE TABLE IF NOT EXISTS poc_library_config (
    singleton BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
    body JSONB NOT NULL DEFAULT '{}'
);
