CREATE EXTENSION IF NOT EXISTS timescaledb;

-- Session metadata is intentionally kept minimal for the MVP.
CREATE TABLE sessions (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at   TIMESTAMPTZ
);

-- Flexible JSONB payload keeps schema evolution independent of database DDL.
CREATE TABLE telemetry (
    time       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    session_id UUID NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    data       JSONB NOT NULL
);

SELECT create_hypertable(
    'telemetry',
    'time',
    chunk_time_interval => INTERVAL '1 day'
);

CREATE INDEX idx_telemetry_session_time
    ON telemetry (session_id, time);