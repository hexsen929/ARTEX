CREATE TABLE IF NOT EXISTS eval_samples (
    id BIGSERIAL PRIMARY KEY,
    sha256 TEXT NOT NULL UNIQUE CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    kind TEXT NOT NULL DEFAULT '',
    size BIGINT NOT NULL DEFAULT 0 CHECK (size>=0),
    source_kind TEXT NOT NULL DEFAULT '',
    source_ref TEXT NOT NULL DEFAULT '',
    trust TEXT NOT NULL DEFAULT 't0' CHECK (trust IN ('t0','t1','t2','quarantine')),
    note TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_eval_samples_kind ON eval_samples(kind);
CREATE INDEX IF NOT EXISTS idx_eval_samples_trust ON eval_samples(trust);
CREATE INDEX IF NOT EXISTS idx_eval_samples_source ON eval_samples(source_kind);

CREATE TABLE IF NOT EXISTS eval_clues (
    id BIGSERIAL PRIMARY KEY,
    sample_id BIGINT NOT NULL REFERENCES eval_samples(id) ON DELETE CASCADE,
    clue_type TEXT NOT NULL,
    pattern TEXT NOT NULL,
    pattern_hash TEXT NOT NULL,
    masked_value TEXT NOT NULL DEFAULT '',
    evidence TEXT NOT NULL DEFAULT '',
    confidence TEXT NOT NULL DEFAULT 'inferred',
    verdict TEXT NOT NULL DEFAULT 'pending' CHECK (verdict IN ('pending','verified','rejected')),
    verified_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(sample_id,clue_type,pattern_hash)
);
CREATE INDEX IF NOT EXISTS idx_eval_clues_sample ON eval_clues(sample_id);
CREATE INDEX IF NOT EXISTS idx_eval_clues_pattern ON eval_clues(pattern_hash);
CREATE INDEX IF NOT EXISTS idx_eval_clues_type ON eval_clues(clue_type);

CREATE TABLE IF NOT EXISTS eval_rules (
    id BIGSERIAL PRIMARY KEY,
    clue_type TEXT NOT NULL,
    pattern_hash TEXT NOT NULL,
    pattern TEXT NOT NULL,
    support INT NOT NULL DEFAULT 0,
    precision DOUBLE PRECISION NOT NULL DEFAULT 0 CHECK (precision BETWEEN 0 AND 1),
    source_kinds TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'candidate' CHECK (status IN ('candidate','active','retired')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(clue_type,pattern_hash)
);
CREATE INDEX IF NOT EXISTS idx_eval_rules_status ON eval_rules(status);
CREATE INDEX IF NOT EXISTS idx_eval_rules_type ON eval_rules(clue_type);
