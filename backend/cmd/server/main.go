package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"ev-telemetry/backend/internal/api"
	"ev-telemetry/backend/internal/config"
	"ev-telemetry/backend/internal/decoder"
	"ev-telemetry/backend/internal/recorder"
	"ev-telemetry/backend/internal/schema"
	"ev-telemetry/backend/internal/store"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	cfg := config.Load()
	log.Printf("MQTT config | broker=%s | client_id=%s | username_set=%t | password_set=%t",
		cfg.MQTTBroker, cfg.MQTTClientID, cfg.MQTTUsername != "", cfg.MQTTPassword != "")

	schemaPath, err := resolveSchemaPath(cfg.SchemaPath)
	if err != nil {
		return err
	}

	sc, err := schema.Load(schemaPath)
	if err != nil {
		return fmt.Errorf("load schema: %w", err)
	}
	log.Printf("Loaded schema v%s | topic=%s | mode=%s | time_t=%dB | messages=%d",
		sc.SchemaVersion, sc.Topic, sc.PayloadFormat.Mode, sc.TSSize, len(sc.CANMessages))

	// Coba connect ke db timeout 10 detik
	dbCtx, dbCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer dbCancel()
	st, err := store.Connect(dbCtx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("connect database: %w", err)
	}
	defer st.Close()

	// Start decoder dan recorder
	dec := decoder.New(sc)
	rec, err := recorder.New(cfg, sc, dec, st)
	if err != nil {
		return fmt.Errorf("start recorder: %w", err)
	}
	defer rec.Close()

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           api.New(sc, st, rec),
		ReadHeaderTimeout: 5 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Printf("HTTP API listening on %s", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-serverErr:
		if err != nil {
			return fmt.Errorf("HTTP server: %w", err)
		}
		return nil
	case <-ctx.Done():
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shutdownCancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown HTTP server: %w", err)
		}
		log.Println("Server stopped.")
		return nil
	}
}

func resolveSchemaPath(configuredPath string) (string, error) {
	candidates := []string{configuredPath}
	if filepath.IsAbs(configuredPath) {
		candidates = []string{configuredPath}
	} else {
		baseName := filepath.Base(configuredPath)
		candidates = append(candidates,
			filepath.Join("schemas", baseName),
			filepath.Join("..", "schemas", baseName),
			filepath.Join("..", configuredPath),
			filepath.Join("..", "..", configuredPath),
		)
	}

	var missing []string
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			abs, err := filepath.Abs(candidate)
			if err != nil {
				return "", fmt.Errorf("resolve schema path %q: %w", candidate, err)
			}
			return abs, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("inspect schema path %q: %w", candidate, err)
		}
		missing = append(missing, candidate)
	}

	return "", fmt.Errorf("schema file not found (checked: %v)", missing)
}
