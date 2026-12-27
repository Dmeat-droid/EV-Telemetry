#!/usr/bin/env python3
"""MVP CAN binary-frame mock MQTT publisher for EV Formula telemetry.

Reads `../schemas/telemetry_schema.json` (v3.0.0), packs signals into 8-byte
CAN payloads, wraps them in the firmware's exact binary frame layout:

    1. id      (uint32_t, 4 bytes)
    2. dlc     (uint8_t,  1 byte)
    3. ide     (uint8_t,  1 byte)
    4. data[8] (bytes,    8 bytes)
    5. time_t  (epoch s,  sizeof(time_t): 8 bytes default, 4 bytes configurable)

Examples:
    python mock_publisher.py --dry-run --duration 0.6
    python mock_publisher.py --dry-run --ts-size 4 --duration 0.6
    python mock_publisher.py --broker HOST --port 8084 --wss --tls --username USER --password PASS
"""

from __future__ import annotations

import argparse
import json
import math
import random
import ssl
import struct
import sys
import threading
import time
from pathlib import Path
from typing import Any


DEFAULT_SCHEMA = Path(__file__).resolve().parent.parent / "schemas" / "telemetry_schema.json"
DEFAULT_CONFIG = Path(__file__).resolve().parent / "mqtt_config.json"
STATE_TO_CODE = {"READY": 0, "ACCEL": 1, "CRUISE": 2, "BRAKE_REGEN": 3}


def load_schema(path: Path) -> dict[str, Any]:
    with path.open("r", encoding="utf-8") as f:
        return json.load(f)


def clamp(val: float, lo: float, hi: float) -> float:
    return max(lo, min(hi, val))


def encode_can_data(msg_def: dict[str, Any], values: dict[str, Any]) -> bytes:
    """Pack physical values into an 8-byte CAN data field."""
    buf = bytearray(8)
    for sig in msg_def["signals"]:
        key = sig["key"]
        if key not in values:
            continue

        start_byte = int(sig["start_byte"])
        length = int(sig.get("length_bytes", 1))
        byte_order = sig.get("byte_order", "little")
        signed = bool(sig.get("signed", False))
        scale = float(sig.get("scale", 1.0))
        offset = float(sig.get("offset", 0.0))

        raw_val = values[key]
        if "bit" in sig:
            bit_idx = int(sig["bit"])
            if bool(raw_val):
                buf[start_byte] |= 1 << bit_idx
            else:
                buf[start_byte] &= ~(1 << bit_idx) & 0xFF
            continue

        int_val = int(round((float(raw_val) - offset) / scale))
        min_int = -(1 << (8 * length - 1)) if signed else 0
        max_int = (1 << (8 * length - 1)) - 1 if signed else (1 << (8 * length)) - 1
        int_val = max(min_int, min(max_int, int_val))
        buf[start_byte : start_byte + length] = int_val.to_bytes(length, byteorder=byte_order, signed=signed)

    return bytes(buf)


def pack_can_binary_frame(
    can_id: int,
    dlc: int,
    ide: int,
    data8: bytes,
    epoch_s: int,
    byte_order: str = "little",
    ts_size: int = 8,
) -> bytes:
    """Pack [id(4), dlc(1), ide(1), data[8], time_t(4|8)] binary packet."""
    if len(data8) != 8:
        raise ValueError(f"data8 must be exactly 8 bytes, got {len(data8)}")
    endian_prefix = "<" if byte_order == "little" else ">"
    ts_fmt = "q" if ts_size == 8 else "i"
    return struct.pack(f"{endian_prefix}IBB8s{ts_fmt}", can_id, dlc, ide, data8, int(epoch_s))


def format_payload(
    msg_def: dict[str, Any],
    data8: bytes,
    epoch_s: int,
    fmt: str,
    byte_order: str,
    ts_size: int,
) -> bytes | str:
    can_id_str = msg_def["id"]
    can_id = int(can_id_str, 16) if isinstance(can_id_str, str) else int(can_id_str)
    dlc = int(msg_def.get("dlc", 8))
    ide = int(msg_def.get("ide", 0))

    if fmt == "can_binary":
        return pack_can_binary_frame(can_id, dlc, ide, data8, epoch_s, byte_order=byte_order, ts_size=ts_size)
    if fmt == "can_json":
        return json.dumps(
            {"id": can_id_str, "dlc": dlc, "ide": ide, "data": data8.hex().upper(), "time_t": int(epoch_s)},
            separators=(",", ":"),
        )
    if fmt == "can_hex":
        clean_id = f"{can_id:X}"
        return f"{clean_id}#{data8.hex().upper()}"
    raise ValueError(f"Unsupported format: {fmt}")


class EVSimulator:
    def __init__(self, seed: int = 42) -> None:
        self.rng = random.Random(seed)
        self.start = time.monotonic()
        self.prev_t = 0.0
        self.speed_kmh = 0.0
        self.soc_pct = 92.0
        self.bms_temp_c = 31.0
        self.inv_temp_c = 38.0
        self.motor_temp_c = 42.0

    def step(self) -> dict[str, Any]:
        t = time.monotonic() - self.start
        dt = max(0.01, min(t - self.prev_t, 0.5))
        self.prev_t = t

        phase = t % 24.0
        if phase < 2.0:
            state, apps_pct, brake_bar, target_speed = "READY", 0.0, 18.0, 0.0
        elif phase < 10.0:
            state = "ACCEL"
            apps_pct = clamp(35.0 + 60.0 * math.sin((phase - 2.0) / 8.0 * math.pi), 0, 100)
            brake_bar = 0.0
            target_speed = 20.0 + 88.0 * ((phase - 2.0) / 8.0)
        elif phase < 17.0:
            state = "CRUISE"
            apps_pct = 38.0 + 14.0 * math.sin(phase * 1.4)
            brake_bar = 0.0
            target_speed = 92.0 + 10.0 * math.sin(phase * 0.9)
        else:
            state = "BRAKE_REGEN"
            apps_pct = 0.0
            brake_bar = clamp(45.0 * math.sin((phase - 17.0) / 7.0 * math.pi) + 10.0, 0, 95)
            target_speed = max(0.0, 92.0 * (1.0 - (phase - 17.0) / 7.0))

        self.speed_kmh += (target_speed - self.speed_kmh) * min(1.0, dt * 2.8)
        self.speed_kmh = clamp(self.speed_kmh + self.rng.uniform(-0.4, 0.4), 0.0, 130.0)
        motor_rpm = int(self.speed_kmh * 52.0)

        if state == "BRAKE_REGEN" and self.speed_kmh > 10.0:
            pack_current_a = -clamp(brake_bar * 0.75, 5.0, 55.0)
        elif state in ("ACCEL", "CRUISE"):
            pack_current_a = clamp(apps_pct * 2.15 + self.rng.uniform(-3.0, 3.0), 0.0, 225.0)
        else:
            pack_current_a = self.rng.uniform(0.5, 2.0)

        ocv = 330.0 + 0.78 * self.soc_pct
        pack_voltage_v = clamp(ocv - 0.14 * pack_current_a, 275.0, 415.0)
        self.soc_pct = clamp(self.soc_pct - max(0.0, pack_current_a) * dt * 0.0005, 5.0, 100.0)

        cell_avg = pack_voltage_v / 96.0
        heat = abs(pack_current_a) / 200.0
        self.bms_temp_c = clamp(self.bms_temp_c + (heat * 0.25 - 0.03) * dt, 25.0, 65.0)
        self.inv_temp_c = clamp(self.inv_temp_c + (heat * 0.70 - 0.08) * dt, 28.0, 96.0)
        self.motor_temp_c = clamp(self.motor_temp_c + (heat * 0.90 - 0.07) * dt, 30.0, 120.0)

        return {
            "speed_kmh": self.speed_kmh,
            "motor_rpm": motor_rpm,
            "apps_pct": apps_pct,
            "brake_bar": brake_bar,
            "state_code": STATE_TO_CODE[state],
            "ts_active": True,
            "pack_voltage_v": pack_voltage_v,
            "pack_current_a": pack_current_a,
            "cell_v_min": cell_avg - self.rng.uniform(0.015, 0.045),
            "cell_v_max": cell_avg + self.rng.uniform(0.010, 0.035),
            "soc_pct": self.soc_pct,
            "bms_temp_max_c": self.bms_temp_c,
            "inv_temp_c": self.inv_temp_c,
            "motor_temp_c": self.motor_temp_c,
        }


def build_client(args: argparse.Namespace):
    try:
        import paho.mqtt.client as mqtt
    except ImportError:
        print("Error: paho-mqtt belum terpasang. Jalankan: pip install paho-mqtt", file=sys.stderr)
        raise SystemExit(1)

    transport = "websockets" if args.wss else "tcp"
    if hasattr(mqtt, "CallbackAPIVersion"):
        client = mqtt.Client(mqtt.CallbackAPIVersion.VERSION2, transport=transport)
    else:
        client = mqtt.Client(transport=transport)

    if args.wss and args.ws_path:
        client.ws_set_options(path=args.ws_path)
    if args.username:
        client.username_pw_set(args.username, args.password)
    if args.tls:
        client.tls_set(cert_reqs=ssl.CERT_REQUIRED)
    return client


def load_mqtt_config(config_path: Path | None) -> dict[str, Any]:
    """Load MQTT connection/credential settings from a JSON file."""
    if config_path is not None:
        if not config_path.is_file():
            raise FileNotFoundError(f"Config file not found: {config_path}")
        with config_path.open("r", encoding="utf-8") as f:
            return json.load(f)
    if DEFAULT_CONFIG.is_file():
        with DEFAULT_CONFIG.open("r", encoding="utf-8") as f:
            return json.load(f)
    return {}


def apply_mqtt_config(args: argparse.Namespace) -> None:
    """Merge CLI arguments over JSON config and built-in defaults."""
    cfg = load_mqtt_config(args.config)
    defaults = {
        "broker": "localhost",
        "port": 1883,
        "wss": False,
        "ws_path": "/mqtt",
        "tls": False,
        "username": "",
        "password": "",
    }
    for key, fallback in defaults.items():
        if getattr(args, key) is None:
            setattr(args, key, cfg.get(key, fallback))


def parse_args() -> argparse.Namespace:
    p = argparse.ArgumentParser(description="MVP CAN Binary-Frame Mock MQTT Publisher")
    p.add_argument("--schema", type=Path, default=DEFAULT_SCHEMA)
    p.add_argument("--config", type=Path, default=None, help=f"Path to MQTT JSON config (default: {DEFAULT_CONFIG.name} if present)")
    p.add_argument("--broker", default=None)
    p.add_argument("--port", type=int, default=None)
    p.add_argument("--wss", action="store_true", default=None)
    p.add_argument("--ws-path", default=None)
    p.add_argument("--tls", action="store_true", default=None)
    p.add_argument("--username", default=None)
    p.add_argument("--password", default=None)
    p.add_argument("--rate", type=float, default=0.0, help="Override cycle rate (Hz)")
    p.add_argument("--format", choices=["can_binary", "can_json", "can_hex"], default="")
    p.add_argument("--ts-size", type=int, choices=[4, 8], default=0, help="Override sizeof(time_t) in bytes (4 or 8)")
    p.add_argument("--endian", choices=["little", "big"], default="", help="Override binary byte_order")
    p.add_argument("--duration", type=float, default=0.0, help="Stop after N seconds (0=forever)")
    p.add_argument("--dry-run", action="store_true")
    return p.parse_args()


def main() -> int:
    args = parse_args()
    apply_mqtt_config(args)
    schema = load_schema(args.schema)

    vehicle_id = schema.get("vehicle_id", "test")
    mqtt_cfg = schema["mqtt"]
    topic = mqtt_cfg["telemetry_topic"].format(vehicle_id=vehicle_id)
    qos = int(mqtt_cfg.get("qos", 0))
    rate_hz = args.rate if args.rate > 0 else float(mqtt_cfg.get("default_rate_hz", 20))
    fmt = args.format or schema["payload_format"]["mode"]

    bin_cfg = schema["payload_format"].get("binary_layout", {})
    byte_order = args.endian or bin_cfg.get("byte_order", "little")
    schema_ts_size = next(
        (int(f["size_bytes"]) for f in bin_cfg.get("fields", []) if f.get("name") == "time_t"),
        8,
    )
    ts_size = args.ts_size if args.ts_size in (4, 8) else schema_ts_size
    can_messages = schema["can_messages"]

    client = None
    if not args.dry_run:
        client = build_client(args)
        connected = threading.Event()
        connection_error: list[str] = []

        def on_connect(_client, _userdata, _flags, reason_code, _properties=None):
            rc = getattr(reason_code, "value", reason_code)
            if rc == 0:
                connected.set()
                print(
                    f"Connected {args.broker}:{args.port} | topic={topic} | rate={rate_hz} Hz "
                    f"| format={fmt} | endian={byte_order} | ts_size={ts_size}B"
                )
            else:
                connection_error.append(str(reason_code))
                connected.set()

        def on_disconnect(_client, _userdata, reason_code, _properties=None):
            if reason_code not in (0, None):
                print(f"MQTT disconnected unexpectedly: {reason_code}", file=sys.stderr)

        client.on_connect = on_connect
        client.on_disconnect = on_disconnect

        try:
            rc = client.connect(args.broker, args.port, keepalive=30)
            if rc != 0:
                print(f"MQTT connect failed: return_code={rc}", file=sys.stderr)
                return 1
            client.loop_start()
            if not connected.wait(timeout=10.0):
                print("MQTT CONNACK timeout after 10 seconds", file=sys.stderr)
                return 1
            if connection_error:
                print(
                    f"MQTT broker rejected connection: reason={connection_error[0]}",
                    file=sys.stderr,
                )
                return 1
        except Exception as exc:
            print(f"MQTT connection error: {exc}", file=sys.stderr)
            return 1
    else:
        print(
            f"[DRY-RUN] topic={topic} | rate={rate_hz} Hz | format={fmt} "
            f"| endian={byte_order} | ts_size={ts_size}B | pkt_size={14 + ts_size}B"
        )

    sim = EVSimulator()
    period = 1.0 / rate_hz
    t0 = time.monotonic()
    next_tick = t0

    try:
        while True:
            if args.duration > 0 and (time.monotonic() - t0) >= args.duration:
                break
            values = sim.step()
            epoch_s = int(time.time())
            for msg_def in can_messages:
                data8 = encode_can_data(msg_def, values)
                payload = format_payload(msg_def, data8, epoch_s, fmt, byte_order, ts_size)
                if args.dry_run:
                    if isinstance(payload, bytes):
                        print(
                            f"[{msg_def['id']} len={len(payload)}B] "
                            f"id={payload[0:4].hex().upper()} "
                            f"dlc={payload[4]} ide={payload[5]} "
                            f"data={payload[6:14].hex().upper()} "
                            f"time_t={payload[14:].hex().upper()} (epoch={epoch_s})"
                        )
                    else:
                        print(payload)
                else:
                    client.publish(topic, payload, qos=qos)

            next_tick += period
            sleep_s = next_tick - time.monotonic()
            if sleep_s > 0:
                time.sleep(sleep_s)
            else:
                next_tick = time.monotonic()
    except KeyboardInterrupt:
        pass
    finally:
        if client is not None:
            client.loop_stop()
            client.disconnect()
        print("Mock publisher stopped.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
