-- Proxy nodes, subscriptions and their credentials are sealed by the native
-- instance secret key. No default row or enabled state is created.
CREATE TABLE IF NOT EXISTS proxy_pool_config (
 id SMALLINT PRIMARY KEY CHECK (id = 1),
 config JSONB NOT NULL DEFAULT '{}',
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

