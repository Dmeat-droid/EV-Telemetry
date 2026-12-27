package decoder

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"ev-telemetry/backend/internal/schema"
)

type Decoder struct {
	schema *schema.Schema
}

func New(s *schema.Schema) *Decoder {
	return &Decoder{schema: s}
}

type Frame struct {
	ID      uint32
	DLC     uint8
	IDE     uint8
	Data    [8]byte
	EpochS  int64
	HasTime bool
}

// Decode converts an incoming MQTT payload into a JSON-ready map according to schema.
func (d *Decoder) Decode(payload []byte) (map[string]any, error) {
	frame, err := d.parseEnvelope(payload)
	if err != nil {
		return nil, err
	}

	out := map[string]any{
		"can_id":   fmt.Sprintf("0x%X", frame.ID),
		"dlc":      frame.DLC,
		"ide":      frame.IDE,
		"raw_hex":  strings.ToUpper(hex.EncodeToString(frame.Data[:])),
	}
	if frame.HasTime {
		out["time_t"] = frame.EpochS
	}

	msgDef, ok := d.schema.ByID[frame.ID]
	if !ok {
		out["unknown_id"] = true
		return out, nil
	}

	out["message"] = msgDef.Name
	signals := make(map[string]any, len(msgDef.Signals))
	for _, sig := range msgDef.Signals {
		signals[sig.Key] = decodeSignal(sig, frame.Data[:])
	}
	out["signals"] = signals
	return out, nil
}

func (d *Decoder) parseEnvelope(payload []byte) (Frame, error) {
	switch d.schema.PayloadFormat.Mode {
	case "can_binary":
		return d.parseBinary(payload)
	case "can_json":
		return parseJSON(payload)
	case "can_hex":
		return parseHex(payload)
	default:
		return Frame{}, fmt.Errorf("unsupported payload_format.mode: %q", d.schema.PayloadFormat.Mode)
	}
}

func (d *Decoder) parseBinary(payload []byte) (Frame, error) {
	expectedLen := 14 + d.schema.TSSize
	if len(payload) != expectedLen {
		return Frame{}, fmt.Errorf("invalid can_binary length: got %d bytes, want %d", len(payload), expectedLen)
	}

	var order binary.ByteOrder = binary.LittleEndian
	if d.schema.ByteOrder == "big" {
		order = binary.BigEndian
	}

	var f Frame
	f.ID = order.Uint32(payload[0:4])
	f.DLC = payload[4]
	f.IDE = payload[5]
	copy(f.Data[:], payload[6:14])
	if d.schema.TSSize == 8 {
		f.EpochS = int64(order.Uint64(payload[14:22]))
	} else {
		f.EpochS = int64(int32(order.Uint32(payload[14:18])))
	}
	f.HasTime = true
	return f, nil
}

func parseJSON(payload []byte) (Frame, error) {
	var env struct {
		ID    string `json:"id"`
		DLC   uint8  `json:"dlc"`
		IDE   uint8  `json:"ide"`
		Data  string `json:"data"`
		TimeT *int64 `json:"time_t"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return Frame{}, fmt.Errorf("parse can_json: %w", err)
	}
	id, err := schema.ParseCANID(env.ID)
	if err != nil {
		return Frame{}, fmt.Errorf("invalid can_json id %q: %w", env.ID, err)
	}
	rawData, err := hex.DecodeString(strings.TrimSpace(env.Data))
	if err != nil || len(rawData) > 8 {
		return Frame{}, fmt.Errorf("invalid can_json data hex: %q", env.Data)
	}
	var f Frame
	f.ID = id
	f.DLC = env.DLC
	f.IDE = env.IDE
	copy(f.Data[:], rawData)
	if env.TimeT != nil {
		f.EpochS = *env.TimeT
		f.HasTime = true
	}
	return f, nil
}

func parseHex(payload []byte) (Frame, error) {
	parts := strings.SplitN(strings.TrimSpace(string(payload)), "#", 2)
	if len(parts) != 2 {
		return Frame{}, fmt.Errorf("invalid can_hex payload: %q", string(payload))
	}
	idVal, err := strconv.ParseUint(parts[0], 16, 32)
	if err != nil {
		return Frame{}, fmt.Errorf("invalid can_hex id %q: %w", parts[0], err)
	}
	rawData, err := hex.DecodeString(parts[1])
	if err != nil || len(rawData) > 8 {
		return Frame{}, fmt.Errorf("invalid can_hex data %q", parts[1])
	}
	var f Frame
	f.ID = uint32(idVal)
	f.DLC = uint8(len(rawData))
	copy(f.Data[:], rawData)
	return f, nil
}

func decodeSignal(sig schema.Signal, data []byte) any {
	if sig.StartByte < 0 || sig.StartByte >= len(data) {
		return nil
	}

	if sig.Bit != nil {
		return (data[sig.StartByte]>>uint(*sig.Bit))&1 == 1
	}

	length := sig.LengthBytes
	if length <= 0 {
		length = 1
	}
	if sig.StartByte+length > len(data) {
		return nil
	}
	chunk := data[sig.StartByte : sig.StartByte+length]

	var raw uint64
	if sig.ByteOrder == "big" {
		for _, b := range chunk {
			raw = (raw << 8) | uint64(b)
		}
	} else {
		for i := len(chunk) - 1; i >= 0; i-- {
			raw = (raw << 8) | uint64(chunk[i])
		}
	}

	var num float64
	if sig.Signed {
		bits := uint(length * 8)
		signBit := uint64(1) << (bits - 1)
		if raw&signBit != 0 {
			signedVal := int64(raw - (uint64(1) << bits))
			num = float64(signedVal)
		} else {
			num = float64(raw)
		}
	} else {
		num = float64(raw)
	}

	scale := sig.Scale
	if scale == 0 {
		scale = 1
	}
	val := num*scale + sig.Offset

	if len(sig.Enum) > 0 {
		key := strconv.Itoa(int(math.Round(val)))
		if label, ok := sig.Enum[key]; ok {
			return label
		}
	}

	return math.Round(val*10000) / 10000
}
