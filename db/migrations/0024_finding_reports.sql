-- Compatible additions to BaaRai's finding/evidence model. These do not grant
-- verification, change approvals, or replace the base schema or report body.
ALTER TABLE findings ADD COLUMN IF NOT EXISTS reproduction JSONB;
CREATE TABLE IF NOT EXISTS report_templates (
    id BIGSERIAL PRIMARY KEY,
    version BIGINT NOT NULL DEFAULT 1 CHECK (version > 0),
    body JSONB NOT NULL CHECK (jsonb_typeof(body) = 'object'),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
