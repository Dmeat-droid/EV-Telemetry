package api

import (
	"encoding/json"
	"net/http"

	"ev-telemetry/backend/internal/recorder"
	"ev-telemetry/backend/internal/schema"
	"ev-telemetry/backend/internal/store"
)

type Server struct {
	schema   *schema.Schema
	store    *store.Store
	recorder *recorder.Recorder
}

func New(s *schema.Schema, st *store.Store, r *recorder.Recorder) http.Handler {
	srv := &Server{schema: s, store: st, recorder: r}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("GET /schema", srv.handleSchema)
	mux.HandleFunc("POST /sessions", srv.handleCreateSession)
	mux.HandleFunc("POST /sessions/{id}/stop", srv.handleStopSession)
	mux.HandleFunc("GET /sessions", srv.handleListSessions)
	mux.HandleFunc("GET /sessions/{id}/data", srv.handleGetSessionData)

	return withCORS(mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":            "ok",
		"active_session_id": s.recorder.ActiveSessionID(),
		"mqtt_topic":        s.schema.Topic,
		"payload_mode":      s.schema.PayloadFormat.Mode,
	})
}

func (s *Server) handleSchema(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.schema.RawJSON)
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	sess, err := s.store.CreateSession(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.recorder.SetActiveSession(sess.ID)
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleStopSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.StopSession(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if s.recorder.ActiveSessionID() == id {
		s.recorder.SetActiveSession("")
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.store.ListSessions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (s *Server) handleGetSessionData(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	rows, err := s.store.GetSessionData(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
