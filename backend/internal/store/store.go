package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool *pgxpool.Pool
}

type Session struct {
	ID        string     `json:"id"`
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

type TelemetryRow struct {
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
}

func Connect(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

func (s *Store) CreateSession(ctx context.Context) (Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx,
		`INSERT INTO sessions DEFAULT VALUES RETURNING id::text, started_at, ended_at`,
	).Scan(&sess.ID, &sess.StartedAt, &sess.EndedAt)
	return sess, err
}

func (s *Store) StopSession(ctx context.Context, id string) (Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx,
		`UPDATE sessions SET ended_at = NOW() WHERE id = $1::uuid RETURNING id::text, started_at, ended_at`,
		id,
	).Scan(&sess.ID, &sess.StartedAt, &sess.EndedAt)
	return sess, err
}

func (s *Store) ListSessions(ctx context.Context) ([]Session, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, started_at, ended_at FROM sessions ORDER BY started_at DESC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	sessions := make([]Session, 0)
	for rows.Next() {
		var sess Session
		if err := rows.Scan(&sess.ID, &sess.StartedAt, &sess.EndedAt); err != nil {
			return nil, err
		}
		sessions = append(sessions, sess)
	}
	return sessions, rows.Err()
}

func (s *Store) InsertTelemetry(ctx context.Context, sessionID string, data map[string]any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`INSERT INTO telemetry (time, session_id, data) VALUES (NOW(), $1::uuid, $2::jsonb)`,
		sessionID, raw,
	)
	return err
}

func (s *Store) GetSessionData(ctx context.Context, sessionID string) ([]TelemetryRow, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT time, data FROM telemetry WHERE session_id = $1::uuid ORDER BY time ASC`,
		sessionID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]TelemetryRow, 0)
	for rows.Next() {
		var r TelemetryRow
		if err := rows.Scan(&r.Time, &r.Data); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
