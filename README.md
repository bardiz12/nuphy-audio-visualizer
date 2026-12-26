# nuphy-audio-visualizer

Pure-Go (zero CGo, zero third-party Go dependencies) HID bridge and real-time PipeWire audio-reactive backlight visualizer for **NuPhy S4 keyboards** (tested on **NuPhy Node 75 LP**, `19f5:1030`, wired USB).

## Highlights

- **100% RAM-Only Streaming (Zero Flash Wear)**: Uses the NuPhy S4 volatile `0xD8` per-key RGB command under backlight effect `21`, updating only changed LEDs (delta-diffing, zero USB traffic during silence).
- **Safe Automatic Restore**: Saves your original `0xD5` lighting state in memory and to `~/.local/state/nuphy-audio-visualizer/lighting-backup.json` before arming, and automatically restores it on `SIGINT`/`SIGTERM` (or manually via `restore`).
- **Dual Mode — Direct HID or Localhost WebSocket Bridge**:
  - `run` talks directly to `/dev/hidraw*` in a single process.
  - `bridge` exposes `ws://127.0.0.1:6645` (compatible with [ShallowRed/nuphy-leds](https://github.com/ShallowRed/nuphy-leds) browser/script clients), and `run --via-bridge ws://127.0.0.1:6645` streams audio through it.
- **PipeWire / PulseAudio Default Sink Tracking**: Captures `@DEFAULT_MONITOR@` via `parec`, automatically following output switches (speakers, headphones, Bluetooth, HDMI, EasyEffects).
- **5 Built-in Visualizer Modes & 5 Color Palettes**:
  - Modes: `ambient` (default), `spectrum`, `pulse`, `vu`, `wave`
  - Palettes: `neon` (default), `fire`, `ocean`, `cyber`, `mono`
- **Verified NuPhy Node 75 LP 84-key physical geometry** (with automatic fallback grid for other NuPhy S4 boards).

## Requirements

- **Linux** with **wired USB connection** (the 2.4G dongle `19f5:2620` does not support real-time `0xD8` streaming).
- **udev permission** for NuPhy VID `19f5` (e.g., `/etc/udev/rules.d/99-nuphy.rules`):
  ```udev
  KERNEL=="hidraw*", ATTRS{idVendor}=="19f5", MODE="0666", TAG+="uaccess"
  ```
- **`parec`** from PipeWire PulseAudio compat (`pipewire-pulse` / `pulseaudio` tools) — automatically wrapped when built with Nix.

## Installation

### With Nix Flakes

```bash
nix run github:bardiz12/nuphy-audio-visualizer -- probe
nix run github:bardiz12/nuphy-audio-visualizer -- run --mode spectrum
```

### From Source (Go 1.24+)

```bash
go build ./cmd/nuphy-audio-visualizer
```

## Usage

### 1. List & Probe Hardware (Read-Only)

```bash
# List all NuPhy /dev/hidraw* interfaces
nuphy-audio-visualizer list

# Read-only protocol handshake (A1 firmware, session key, D1 LED count, D5 lighting state)
nuphy-audio-visualizer probe
```

### 2. Run Audio Visualizer (Direct USB)

```bash
# Whole-board color & luminance following audio output (default)
nuphy-audio-visualizer run

# 16-column equalizer rising bottom-to-top
nuphy-audio-visualizer run --mode spectrum --palette cyber --brightness 85

# Radial beat wave pulsing from center of keyboard
nuphy-audio-visualizer run --mode pulse --palette fire

# Stereo center-out VU meter
nuphy-audio-visualizer run --mode vu

# Flowing multi-band frequency wave
nuphy-audio-visualizer run --mode wave --palette ocean --idle-dim 0.05
```

Press `Ctrl+C` at any time to cleanly restore your original keyboard backlight.

### 3. Run Localhost WebSocket Bridge

```bash
# Terminal 1: start WebSocket HID bridge (default ws://127.0.0.1:6645)
nuphy-audio-visualizer bridge

# Terminal 2: drive the keyboard through the bridge
nuphy-audio-visualizer run --via-bridge ws://127.0.0.1:6645 --mode spectrum
```

Bridge WebSocket wire protocol:
- On connect / reconnect: `{"event":"hello","connected":true,"ledCount":84,"firmware":[...],"firmwareVersion":"1.0.10.6"}`
- Text commands: `{"op":"arm"}`, `{"op":"restore"}`, `{"op":"colors"}`
- Binary frame: raw `3 * ledCount` RGB byte slice (latest-frame-wins)
- Health endpoint: `GET http://127.0.0.1:6645/health`

### 4. Recovery / Pattern Test

```bash
# 2-second safe RAM-only rainbow pattern + automatic restore
nuphy-audio-visualizer test-pattern

# Manually restore saved lighting state if process was hard-killed
nuphy-audio-visualizer restore
```

## Credits

Protocol documentation and keyboard layout geometry were informed by the community research in:
- [ShallowRed/nuphy-leds](https://github.com/ShallowRed/nuphy-leds)
- [NuPhyLab/Air75-V3-RGB-Lab](https://github.com/NuPhyLab/Air75-V3-RGB-Lab)
- [bohu8264/NuPhyLab-next](https://github.com/bohu8264/NuPhyLab-next)

## License

MIT
