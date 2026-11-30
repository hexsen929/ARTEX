CREATE TABLE IF NOT EXISTS vps_hosts (
    id BIGSERIAL PRIMARY KEY,
    kind text DEFAULT 'ssh'::text NOT NULL,
    label text DEFAULT ''::text NOT NULL,
    host text NOT NULL,
    port integer DEFAULT 22 NOT NULL,
    user_name text DEFAULT 'root'::text NOT NULL,
    ssh_key text DEFAULT ''::text NOT NULL,
    ssh_password text DEFAULT ''::text NOT NULL,
    key_path text DEFAULT ''::text NOT NULL,
    note text DEFAULT ''::text NOT NULL,
    prefer_callback boolean DEFAULT false NOT NULL,
    enabled boolean DEFAULT true NOT NULL,
    last_check_at timestamp with time zone DEFAULT '1970-01-01 08:00:00+08'::timestamp with time zone NOT NULL,
    last_check_ok boolean DEFAULT false NOT NULL,
    last_check_msg text DEFAULT ''::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    socks_user text DEFAULT ''::text NOT NULL,
    socks_password text DEFAULT ''::text NOT NULL,
    prefer_egress boolean DEFAULT false NOT NULL
);
ALTER TABLE vps_hosts ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1;
ALTER TABLE vps_hosts ADD COLUMN IF NOT EXISTS host_key_sha256 TEXT NOT NULL DEFAULT '';
