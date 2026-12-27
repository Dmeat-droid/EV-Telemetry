package decoder

import (
	"encoding/hex"
	"path/filepath"
	"testing"

	"ev-telemetry/backend/internal/schema"
)

func TestDecodeBinaryFramesFromMockPublisher(t *testing.T) {
	schemaPath := filepath.Join("..", "..", "..", "schemas", "telemetry_schema.json")
	sc, err := schema.Load(schemaPath)
	if err != nil {
		t.Fatalf("load schema: %v", err)
	}
	dec := New(sc)

	// Exact 22-byte output produced by mock_publisher.py (ts_size=8B, little-endian)
	tests := []struct {
		name     string
		hexFrame string
		wantMsg  string
		wantKey  string
		wantVal  any
	}{
		{
			name:     "0x100 VCU_DriveState speed_kmh",
			hexFrame: "00010000080001000500002400010FA7306B00000000",
			wantMsg:  "VCU_DriveState",
			wantKey:  "speed_kmh",
			wantVal:  0.1,
		},
		{
			name:     "0x100 VCU_DriveState state_code",
			hexFrame: "00010000080001000500002400010FA7306B00000000",
			wantMsg:  "VCU_DriveState",
			wantKey:  "state_code",
			wantVal:  "READY",
		},
		{
			name:     "0x100 VCU_DriveState ts_active",
			hexFrame: "00010000080001000500002400010FA7306B00000000",
			wantMsg:  "VCU_DriveState",
			wantKey:  "ts_active",
			wantVal:  true,
		},
		{
			name:     "0x101 BMS_PackStatus pack_voltage_v",
			hexFrame: "010100000800B10F0500411068100FA7306B00000000",
			wantMsg:  "BMS_PackStatus",
			wantKey:  "pack_voltage_v",
			wantVal:  401.7,
		},
		{
			name:     "0x102 Thermal_SOC bms_temp_max_c",
			hexFrame: "020100000800B81F262A000000000FA7306B00000000",
			wantMsg:  "Thermal_SOC",
			wantKey:  "bms_temp_max_c",
			wantVal:  float64(31),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := hex.DecodeString(tc.hexFrame)
			if err != nil {
				t.Fatalf("hex decode: %v", err)
			}
			got, err := dec.Decode(raw)
			if err != nil {
				t.Fatalf("Decode error: %v", err)
			}
			if got["message"] != tc.wantMsg {
				t.Fatalf("message=%v, want %v", got["message"], tc.wantMsg)
			}
			if got["time_t"] != int64(1798350607) {
				t.Fatalf("time_t=%v, want 1798350607", got["time_t"])
			}
			sigs := got["signals"].(map[string]any)
			if sigs[tc.wantKey] != tc.wantVal {
				t.Fatalf("%s=%v (%T), want %v (%T)", tc.wantKey, sigs[tc.wantKey], sigs[tc.wantKey], tc.wantVal, tc.wantVal)
			}
		})
	}
}
