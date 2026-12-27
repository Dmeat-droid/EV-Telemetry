package recorder

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"ev-telemetry/backend/internal/config"
	"ev-telemetry/backend/internal/decoder"
	"ev-telemetry/backend/internal/schema"
	"ev-telemetry/backend/internal/store"
)

const logEveryN = 20

type Recorder struct {
	schema  *schema.Schema
	decoder *decoder.Decoder
	store   *store.Store
	client  mqtt.Client

	mu              sync.RWMutex
	activeSessionID string

	rxCount      atomic.Uint64
	skippedCount atomic.Uint64
	savedCount   atomic.Uint64
}

func New(cfg config.Config, s *schema.Schema, d *decoder.Decoder, st *store.Store) (*Recorder, error) {
	r := &Recorder{
		schema:  s,
		decoder: d,
		store:   st,
	}

	opts := mqtt.NewClientOptions().
		AddBroker(cfg.MQTTBroker).
		SetClientID(cfg.MQTTClientID).
		SetKeepAlive(30 * time.Second).
		SetPingTimeout(10 * time.Second).
		SetAutoReconnect(true).
		SetConnectTimeout(5 * time.Second).
		SetOnConnectHandler(func(c mqtt.Client) {
			log.Printf("MQTT connected: %s | subscribing topic=%s qos=%d", cfg.MQTTBroker, s.Topic, s.MQTT.QoS)
			tok := c.Subscribe(s.Topic, s.MQTT.QoS, r.handleMessage)
			if tok.Wait() && tok.Error() != nil {
				log.Printf("MQTT subscribe error: %v", tok.Error())
				return
			}
			log.Printf("MQTT subscribed OK: topic=%s qos=%d", s.Topic, s.MQTT.QoS)
		}).
		SetConnectionLostHandler(func(_ mqtt.Client, err error) {
			log.Printf("MQTT connection lost: %v", err)
		})

	if cfg.MQTTUsername != "" {
		opts.SetUsername(cfg.MQTTUsername)
		opts.SetPassword(cfg.MQTTPassword)
	}

	r.client = mqtt.NewClient(opts)
	tok := r.client.Connect()
	if tok.Wait() && tok.Error() != nil {
		log.Printf("MQTT unavailable at %s: %v (will retry in background)", cfg.MQTTBroker, tok.Error())
	}
	return r, nil
}

func (r *Recorder) Close() {
	if r.client != nil && r.client.IsConnected() {
		r.client.Disconnect(250)
	}
}

func (r *Recorder) SetActiveSession(sessionID string) {
	r.mu.Lock()
	r.activeSessionID = sessionID
	r.mu.Unlock()
	if sessionID == "" {
		log.Printf("Recording stopped (saved=%d, skipped=%d, rx=%d)", r.savedCount.Load(), r.skippedCount.Load(), r.rxCount.Load())
		return
	}
	r.savedCount.Store(0)
	r.skippedCount.Store(0)
	log.Printf("Recording started: session=%s", sessionID)
}

func (r *Recorder) ActiveSessionID() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.activeSessionID
}

func (r *Recorder) handleMessage(_ mqtt.Client, msg mqtt.Message) {
	rx := r.rxCount.Add(1)
	payload := msg.Payload()

	sessionID := r.ActiveSessionID()
	if sessionID == "" {
		skipped := r.skippedCount.Add(1)
		if skipped == 1 || skipped%logEveryN == 0 {
			log.Printf("MQTT rx (ignored, no active session): topic=%s bytes=%d rx=%d skipped=%d", msg.Topic(), len(payload), rx, skipped)
		}
		return
	}

	decoded, err := r.decoder.Decode(payload)
	if err != nil {
		log.Printf("decode error (topic=%s bytes=%d rx=%d): %v", msg.Topic(), len(payload), rx, err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := r.store.InsertTelemetry(ctx, sessionID, decoded); err != nil {
		log.Printf("insert telemetry error (session=%s can_id=%v): %v", sessionID, decoded["can_id"], err)
		return
	}

	saved := r.savedCount.Add(1)
	if saved == 1 || saved%logEveryN == 0 {
		log.Printf("MQTT rx -> DB ok: session=%s can_id=%v msg=%v bytes=%d saved=%d", sessionID, decoded["can_id"], decoded["message"], len(payload), saved)
	}
}
