package config

import (
	"bufio"
	"log"
	"os"
	"strings"
)

type Config struct {
	HTTPAddr     string
	DatabaseURL  string
	SchemaPath   string
	MQTTBroker   string
	MQTTClientID string
	MQTTUsername string
	MQTTPassword string
}

func Load() Config {
	loadEnvFiles(".env.mqtt", "backend/.env", "backend/.env.mqtt")

	return Config{
		HTTPAddr:     envOr("HTTP_ADDR", ":8080"),
		DatabaseURL:  envOr("DATABASE_URL", "postgres://ev_admin:change-this-password@127.0.0.1:5432/telemetry?sslmode=disable"),
		SchemaPath:   envOr("SCHEMA_PATH", "../schemas/telemetry_schema.json"),
		MQTTBroker:   envOr("MQTT_BROKER_URL", "wss://broker.avisha.id:8084/mqtt"),
		MQTTClientID: envOr("MQTT_CLIENT_ID", "ev-telemetry-recorder"),
		MQTTUsername: os.Getenv("MQTT_USERNAME"),
		MQTTPassword: os.Getenv("MQTT_PASSWORD"),
	}
}

func loadEnvFiles(paths ...string) {
	seen := make(map[string]bool)
	for _, path := range paths {
		if seen[path] {
			continue
		}
		seen[path] = true

		f, err := os.Open(path)
		if err != nil {
			continue
		}

		loaded := 0
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			line = strings.TrimPrefix(line, "export ")
			key, val, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if _, exists := os.LookupEnv(key); exists {
				continue
			}
			val = strings.TrimSpace(val)
			if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
				val = val[1 : len(val)-1]
			}
			if err := os.Setenv(key, val); err == nil {
				loaded++
			}
		}
		_ = f.Close()
		if err := scanner.Err(); err != nil {
			log.Printf("warning: error reading %s: %v", path, err)
			continue
		}
		log.Printf("Loaded %d env var(s) from %s", loaded, path)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
