-- Static, passive assessment metadata only: no captured bodies or credentials.
CREATE TABLE IF NOT EXISTS asset_honeypot_signals (
  asset_id BIGINT NOT NULL REFERENCES assets(id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK (source IN ('agent_reported', 'http_enrichment')),
  score DOUBLE PRECISION NOT NULL CHECK (score >= 0 AND score <= 1),
  assessment JSONB NOT NULL CHECK (jsonb_typeof(assessment) = 'object'),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (asset_id, source)
);
CREATE INDEX IF NOT EXISTS asset_honeypot_signals_score_idx ON asset_honeypot_signals(score DESC, asset_id);
