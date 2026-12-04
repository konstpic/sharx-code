CREATE TABLE IF NOT EXISTS assistant_udp_measurements (
    id BIGSERIAL PRIMARY KEY,
    owner_id INTEGER NOT NULL,
    node_id INTEGER NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    method TEXT NOT NULL,
    registered_key CHAR(64) NOT NULL,
    peer_key CHAR(64) NOT NULL,
    started_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('complete', 'no_response', 'interrupted')),
    late INTEGER NOT NULL CHECK (late BETWEEN 0 AND 8),
    duplicates INTEGER NOT NULL CHECK (duplicates >= 0),
    samples JSONB NOT NULL CHECK (jsonb_typeof(samples) = 'array' AND jsonb_array_length(samples) BETWEEN 1 AND 8),
    UNIQUE (owner_id, node_id, method, registered_key, peer_key, started_at)
);

CREATE INDEX IF NOT EXISTS idx_assistant_udp_measurements_history
    ON assistant_udp_measurements (owner_id, node_id, started_at DESC, id DESC);
