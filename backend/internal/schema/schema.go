package schema

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Schema struct {
	SchemaVersion string        `json:"schema_version"`
	VehicleID     string        `json:"vehicle_id"`
	MQTT          MQTTConfig    `json:"mqtt"`
	PayloadFormat PayloadFormat `json:"payload_format"`
	CANMessages   []CANMessage  `json:"can_messages"`

	RawJSON    []byte                 `json:"-"`
	ByID       map[uint32]*CANMessage `json:"-"`
	TSSize     int                    `json:"-"`
	ByteOrder  string                 `json:"-"`
	Topic      string                 `json:"-"`
}

type MQTTConfig struct {
	TelemetryTopic string  `json:"telemetry_topic"`
	QoS            byte    `json:"qos"`
	DefaultRateHz  float64 `json:"default_rate_hz"`
}

type PayloadFormat struct {
	Mode           string       `json:"mode"`
	SupportedModes []string     `json:"supported_modes"`
	BinaryLayout   BinaryLayout `json:"binary_layout"`
}

type BinaryLayout struct {
	ByteOrder string        `json:"byte_order"`
	Packed    bool          `json:"packed"`
	Fields    []BinaryField `json:"fields"`
}

type BinaryField struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Offset    int    `json:"offset"`
	SizeBytes int    `json:"size_bytes"`
}

type CANMessage struct {
	ID      string   `json:"id"`
	IDE     uint8    `json:"ide"`
	Name    string   `json:"name"`
	DLC     uint8    `json:"dlc"`
	Signals []Signal `json:"signals"`
}

type Signal struct {
	Key         string            `json:"key"`
	Label       string            `json:"label"`
	Unit        string            `json:"unit"`
	Group       string            `json:"group"`
	StartByte   int               `json:"start_byte"`
	LengthBytes int               `json:"length_bytes"`
	Bit         *int              `json:"bit,omitempty"`
	ByteOrder   string            `json:"byte_order"`
	Signed      bool              `json:"signed"`
	Scale       float64           `json:"scale"`
	Offset      float64           `json:"offset"`
	Enum        map[string]string `json:"enum,omitempty"`
}

func Load(path string) (*Schema, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read schema %s: %w", path, err)
	}

	var s Schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("parse schema json: %w", err)
	}

	s.RawJSON = raw
	s.Topic = strings.ReplaceAll(s.MQTT.TelemetryTopic, "{vehicle_id}", s.VehicleID)
	s.ByteOrder = s.PayloadFormat.BinaryLayout.ByteOrder
	if s.ByteOrder == "" {
		s.ByteOrder = "little"
	}

	s.TSSize = 8
	for _, f := range s.PayloadFormat.BinaryLayout.Fields {
		if f.Name == "time_t" && (f.SizeBytes == 4 || f.SizeBytes == 8) {
			s.TSSize = f.SizeBytes
		}
	}

	s.ByID = make(map[uint32]*CANMessage, len(s.CANMessages))
	for i := range s.CANMessages {
		msg := &s.CANMessages[i]
		id, err := ParseCANID(msg.ID)
		if err != nil {
			return nil, fmt.Errorf("invalid CAN id %q in %s: %w", msg.ID, msg.Name, err)
		}
		s.ByID[id] = msg
	}

	return &s, nil
}

func ParseCANID(raw string) (uint32, error) {
	trimmed := strings.TrimSpace(raw)
	base := 10
	if strings.HasPrefix(strings.ToLower(trimmed), "0x") {
		trimmed = trimmed[2:]
		base = 16
	}
	v, err := strconv.ParseUint(trimmed, base, 32)
	if err != nil {
		return 0, err
	}
	return uint32(v), nil
}
