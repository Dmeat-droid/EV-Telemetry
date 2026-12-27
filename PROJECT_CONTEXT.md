# EV Formula Telemetry System — Project Context (MVP Baseline)

> Paste this document at the start of any new LLM chat (or keep it at the root of your repo as `PROJECT_CONTEXT.md`). It reflects the **current stripped-down MVP scope** — focus on getting MQTT data ingested, stored, visualized live, and replayed before adding fail-handling or hardening.

## 1. User & Collaboration Preferences
- **Name:** Awisy
- **Language:** Indonesian (keep standard English engineering terms as-is).
- **Style:** Lead with a concise **TL;DR**. Give objective, candid engineering feedback without sugarcoating. Avoid over-engineering until the MVP works end-to-end.

## 2. Project Goal
Build a cross-platform Web telemetry system for an EV Formula car. On-car hardware already publishes data via **MQTT**.

**MVP Scope (Current Priority):**
1. **Receive & Display Live:** subscribe to car MQTT data over WSS and display easy-to-read visualizations in a browser.
2. **Record Sessions:** store incoming MQTT payloads into TimescaleDB on the VPS grouped by session (date/time start & end).
3. **Basic Replay:** list recorded sessions and play back their stored data on the same UI.

**Explicitly OUT of MVP (Deferred Post-MVP):**
- Fail-handling mechanisms (`recorder_state`, auto-reconnect queues, `LWT`/heartbeat, `stale guard`, `packet_loss` tracking, `seq_num` checks, hysteresis/cooldown).
- `session_events` table and automatic edge-detection markers.
- `schema_snapshot` versioning inside `sessions`, metadata fields (`driver`, `track_location`, `notes`), typed wide columns + compression policies, CSV/Parquet archive export, auth/roles.

## 3. Confirmed Architecture & Infrastructure

```text
EV Car (MQTT Publisher)
  -> Managed Cloud MQTT Broker (Indonesia region, TLS + WSS)
      |-> [Live Path]   Web UI connects directly via WSS
      |-> [Record Path] VPS Recorder Service -> TimescaleDB (Docker on VPS)
                                              -> REST API -> Web UI (Replay)
```

- **Frontend UI:** Cross-platform **Web app** (laptop/tablet browsers; recommended chart library: **uPlot** for lightweight Canvas rendering).
- **MQTT Broker:** **Managed Cloud MQTT Service** (Indonesia region). Quota assumed sufficient; supports **WSS** (for Web UI) and **MQTTS/TCP+TLS** (for car & VPS).
- **VPS (Self-hosted DB, Recorder, API, Reverse Proxy, Web Hosting):**
  - `4 vCPU / 8 GiB RAM` (plenty of headroom)
  - `20 GiB disk` (keep an eye on disk later once sessions grow)
  - `5 snapshots`
  - `100 GiB egress / month` (safe because live MQTT traffic bypasses VPS egress)
- **Database:** **TimescaleDB** in Docker on the VPS.
  - *Why self-hosted over Supabase Free:* VPS is already paid for (Rp 0 extra), ~11–14 GiB usable disk vs 500 MB, 100 GiB egress vs 5 GB, no 7-day auto-pause, `localhost` latency, and native TimescaleDB (`hypertable`, `time_bucket`, future compression) — whereas Supabase dropped `timescaledb` on Postgres 17.
  - *Why TimescaleDB over InfluxDB / plain Postgres:* stays standard SQL/PostgreSQL (one DB for sessions + telemetry) while adding native time-series features (`hypertable`, `time_bucket()`, compression later).
- **Payload Flexibility:** Driven by customizable **`telemetry_schema.json`** (currently `json` / `csv_compact`, easy to extend later).

## 4. MVP Database Schema (2 Tables Only)

```sql
CREATE EXTENSION IF NOT EXISTS timescaledb;

-- 1. Sessions (only date & time)
CREATE TABLE sessions (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    started_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at    TIMESTAMPTZ
);

-- 2. Raw MQTT telemetry stored flexibly as JSONB
CREATE TABLE telemetry (
    time        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    session_id  UUID NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    data        JSONB NOT NULL
);

SELECT create_hypertable('telemetry', 'time', chunk_time_interval => INTERVAL '1 day');
CREATE INDEX idx_telemetry_session_time ON telemetry (session_id, time);
```

*Why `data JSONB` for MVP:* Awisy can change/add fields in `telemetry_schema.json` or the car's MQTT payload without altering the database schema. Migrate hot signals to typed `REAL`/`INT` columns + compression policies **only after** MVP works.

## 5. MVP Data Flows & Minimal API

- **Recording:** `Start` button calls `POST /sessions` -> VPS Recorder saves every incoming MQTT message to `telemetry` with the active `session_id` -> `Stop` button calls `POST /sessions/{id}/stop` (sets `ended_at`).
- **Live Display:** Web UI connects directly to the managed MQTT broker over **WSS** (never via DB). Render uses a bounded ring buffer (e.g., last 30–60 s) and throttled updates (~10–20 FPS).
- **Replay Display:** Web UI calls `GET /sessions` to pick a session, then `GET /sessions/{id}/data` (ordered by `time ASC`, optionally filtered by `from`/`to` later) and feeds the exact same UI frame shape as Live mode.

### Minimal REST API Endpoints
- `POST /sessions` — create session row (`started_at = NOW()`), set active session in recorder
- `POST /sessions/{id}/stop` — set `ended_at = NOW()`, stop recording
- `GET /sessions` — list sessions (`id`, `started_at`, `ended_at`)
- `GET /sessions/{id}/data` — return telemetry rows (`time`, `data`) ordered by `time ASC`

## 6. Existing Assets Already Created
1. **`telemetry_schema.json`** — customizable schema defining `vehicle_id`, MQTT topics/QoS, `payload_format` (`json` / `csv_compact`), and EV Formula signal definitions (speed, RPM, APPS, brake, pack voltage/current, cell min/max V, SOC, BMS/inverter/motor temps, `ts_active`).
2. **`mock_publisher.py`** — runnable Python MQTT simulator (`paho-mqtt` v1 & v2 compatible) reading `telemetry_schema.json`. Simulates EV Formula cycles (`READY -> ACCEL -> CRUISE -> BRAKE_REGEN`), voltage sag, SOC drain, thermal drift, heartbeat, LWT, and optional warnings. Supports `--dry-run`, `--wss`, `--tls`, `--format`, `--rate`, `--fault-every`, and `--duration`. Tested working in `json` and `csv_compact` dry-run modes.

## 7. Open Decisions Before Writing Core MVP Code
- [ ] Backend language for VPS Recorder + API (Go, C# ASP.NET Core, or Python FastAPI)
- [ ] Frontend Web framework (React, Vue, or Svelte + uPlot)
- [ ] Exact MQTT topic & real-car payload sample (once ready to switch from `mock_publisher.py`)

## 8. Post-MVP Roadmap (Do NOT Build Until MVP Works)
- Typed columns (`REAL`/`INT`) + `extra JSONB` + TimescaleDB compression policy (protect 20 GiB disk)
- `session_events` table (MQTT `events` topic + Recorder edge-detection with hysteresis)
- Fail handling: `recorder_state` persistence, batch insert queues (100–500 ms), auto-reconnect, `seq_num` packet-loss tracking, `heartbeat`/LWT, UI `STALE/OFFLINE` guard
- Replay polish: Virtual Clock (`0.5x–5x`), windowed fetch (`[cursor - 10s, cursor + 15s]`), `time_bucket()` overview downsampling, CSV/Parquet export
- Session metadata (`driver`, `track_location`, `notes`, `schema_snapshot`)

---

**Instructions for the next LLM:** Treat this document as the authoritative MVP baseline. Keep implementations minimal and focused on receiving MQTT data, saving it to the 2-table TimescaleDB schema, viewing it live over WSS, and replaying recorded sessions. Do **not** re-introduce fail handling, `session_events`, `recorder_state`, or Supabase unless Awisy explicitly asks for them.