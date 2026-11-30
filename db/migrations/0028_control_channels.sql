CREATE TABLE IF NOT EXISTS c2_events (
    id BIGSERIAL PRIMARY KEY,
    level text DEFAULT 'info'::text NOT NULL,
    category text DEFAULT 'listener'::text NOT NULL,
    listener_id bigint,
    session_id bigint,
    task_id bigint,
    message text DEFAULT ''::text NOT NULL,
    data jsonb DEFAULT '{}'::jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT c2_events_category_check CHECK ((category = ANY (ARRAY['listener'::text, 'session'::text, 'task'::text, 'payload'::text, 'opsec'::text]))),
    CONSTRAINT c2_events_level_check CHECK ((level = ANY (ARRAY['info'::text, 'warn'::text, 'critical'::text])))
);
CREATE TABLE IF NOT EXISTS c2_files (
    id BIGSERIAL PRIMARY KEY,
    session_id bigint NOT NULL,
    task_id bigint,
    direction text NOT NULL,
    remote_path text DEFAULT ''::text NOT NULL,
    local_path text DEFAULT ''::text NOT NULL,
    size_bytes bigint DEFAULT 0 NOT NULL,
    sha256 text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT c2_files_direction_check CHECK ((direction = ANY (ARRAY['upload'::text, 'download'::text])))
);
CREATE TABLE IF NOT EXISTS c2_listeners (
    id BIGSERIAL PRIMARY KEY,
    name text DEFAULT ''::text NOT NULL,
    kind text NOT NULL,
    bind_host text DEFAULT '127.0.0.1'::text NOT NULL,
    bind_port integer NOT NULL,
    path text DEFAULT '/updates/check'::text NOT NULL,
    encryption_key text DEFAULT ''::text NOT NULL,
    implant_token text DEFAULT ''::text NOT NULL,
    envelope text DEFAULT 'auto'::text NOT NULL,
    status text DEFAULT 'stopped'::text NOT NULL,
    remark text DEFAULT ''::text NOT NULL,
    last_error text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    started_at timestamp with time zone,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT c2_listeners_bind_port_check CHECK (((bind_port >= 1) AND (bind_port <= 65535))),
    CONSTRAINT c2_listeners_envelope_check CHECK ((envelope = ANY (ARRAY['auto'::text, 'gcm'::text, 'cbc-hmac'::text]))),
    CONSTRAINT c2_listeners_kind_check CHECK ((kind = ANY (ARRAY['http_beacon'::text, 'tcp_reverse'::text]))),
    CONSTRAINT c2_listeners_status_check CHECK ((status = ANY (ARRAY['stopped'::text, 'running'::text, 'error'::text])))
);
CREATE TABLE IF NOT EXISTS c2_sessions (
    id BIGSERIAL PRIMARY KEY,
    listener_id bigint NOT NULL,
    implant_uuid text NOT NULL,
    hostname text DEFAULT ''::text NOT NULL,
    username text DEFAULT ''::text NOT NULL,
    os text DEFAULT ''::text NOT NULL,
    arch text DEFAULT ''::text NOT NULL,
    pid integer DEFAULT 0 NOT NULL,
    process_name text DEFAULT ''::text NOT NULL,
    is_admin boolean DEFAULT false NOT NULL,
    internal_ip text DEFAULT ''::text NOT NULL,
    external_ip text DEFAULT ''::text NOT NULL,
    user_agent text DEFAULT ''::text NOT NULL,
    sleep_seconds integer DEFAULT 5 NOT NULL,
    status text DEFAULT 'active'::text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    first_seen_at timestamp with time zone DEFAULT now() NOT NULL,
    last_check_in timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT c2_sessions_status_check CHECK ((status = ANY (ARRAY['active'::text, 'dead'::text, 'killed'::text])))
);
CREATE TABLE IF NOT EXISTS c2_tasks (
    id BIGSERIAL PRIMARY KEY,
    session_id bigint NOT NULL,
    task_type text DEFAULT 'shell'::text NOT NULL,
    payload jsonb DEFAULT '{}'::jsonb NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    result_text text DEFAULT ''::text NOT NULL,
    error text DEFAULT ''::text NOT NULL,
    source text DEFAULT 'manual'::text NOT NULL,
    approval_status text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    sent_at timestamp with time zone,
    completed_at timestamp with time zone,
    duration_ms bigint DEFAULT 0 NOT NULL,
    CONSTRAINT c2_tasks_approval_status_check CHECK ((approval_status = ANY (ARRAY[''::text, 'pending'::text, 'approved'::text, 'rejected'::text]))),
    CONSTRAINT c2_tasks_source_check CHECK ((source = ANY (ARRAY['manual'::text, 'ai'::text]))),
    CONSTRAINT c2_tasks_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'sent'::text, 'running'::text, 'success'::text, 'failed'::text, 'cancelled'::text, 'blocked'::text, 'awaiting_approval'::text])))
);

CREATE UNIQUE INDEX IF NOT EXISTS c2_session_identity ON c2_sessions(listener_id,implant_uuid);
CREATE INDEX IF NOT EXISTS c2_pending_tasks ON c2_tasks(session_id,status,id);
