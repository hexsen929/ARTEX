-- Restore operator testing presets and runtime records additively.
CREATE TABLE IF NOT EXISTS armor_presets (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    text       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS refusal_samples (
    id         BIGSERIAL PRIMARY KEY,
    text_head  TEXT        NOT NULL,
    hits       TEXT[]      NOT NULL DEFAULT '{}',
    rounds     INTEGER     NOT NULL DEFAULT 0,
    model      TEXT        NOT NULL DEFAULT '',
    agent_key  TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS refusal_samples_created_idx ON refusal_samples(created_at DESC);


CREATE TABLE IF NOT EXISTS goaltext_rules (
    id         BIGSERIAL PRIMARY KEY,
    from_text  TEXT        NOT NULL UNIQUE,
    to_text    TEXT        NOT NULL,
    enabled    BOOLEAN     NOT NULL DEFAULT TRUE,
    note       TEXT        NOT NULL DEFAULT '',
    source     TEXT        NOT NULL DEFAULT 'manual',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS goaltext_rules_enabled_idx ON goaltext_rules(enabled);
