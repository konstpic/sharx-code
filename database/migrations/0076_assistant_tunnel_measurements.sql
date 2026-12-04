CREATE TABLE IF NOT EXISTS assistant_tunnel_measurements (
    id              BIGSERIAL PRIMARY KEY,
    run_key         UUID NOT NULL UNIQUE,
    owner_id        INTEGER NOT NULL,
    inbound_id      INTEGER NOT NULL REFERENCES inbounds(id) ON DELETE CASCADE,
    client_id       INTEGER NOT NULL REFERENCES client_entities(id) ON DELETE CASCADE,
    node_id         INTEGER REFERENCES nodes(id) ON DELETE CASCADE,
    target_key      CHAR(64) NOT NULL,
    baseline        BOOLEAN NOT NULL,
    started_at      TIMESTAMPTZ NOT NULL,
    attempt_count   INTEGER NOT NULL CHECK (attempt_count BETWEEN 2 AND 8),
    interval_ms     INTEGER NOT NULL CHECK (interval_ms BETWEEN 0 AND 2000),
    samples         JSONB NOT NULL CHECK (jsonb_typeof(samples) = 'array' AND jsonb_array_length(samples) <= attempt_count),
    interruption    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_assistant_measurement_history ON assistant_tunnel_measurements
    (owner_id, inbound_id, client_id, node_id, target_key, started_at DESC, id DESC);
