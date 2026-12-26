package nuphy

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/hidraw"
)

// Transport abstracts low-level 64-byte HID report exchange so the protocol
// layer can be tested with a mock device without physical hardware.
type Transport interface {
	Info() hidraw.DeviceInfo
	Drain()
	WriteReport(report []byte) error
	ReadReportTimeout(timeout time.Duration) ([]byte, error)
	Close() error
}

// Controller is the common LED control interface implemented by both direct
// hidraw (*Device) and the WebSocket bridge client (*bridge.Client).
type Controller interface {
	LEDCount() int
	Firmware() []byte
	FirmwareVersion() string
	ProductName() string
	ProductID() uint16
	Arm() error
	Paint(rgb []byte) error
	Restore() error
	ReadColors() ([]byte, error)
	Close() error
}

// StateBackup is persisted to disk before arming effect 21 so the user's
// original keyboard lighting can always be recovered even after SIGKILL/crash.
type StateBackup struct {
	ProductName     string    `json:"product_name"`
	ProductID       uint16    `json:"product_id"`
	Firmware        string    `json:"firmware"`
	LightingProfile byte      `json:"lighting_profile"`
	State           []byte    `json:"state"`
	SavedAt         time.Time `json:"saved_at"`
}

// Device manages a wired NuPhy S4 keyboard session over HID.
type Device struct {
	mu         sync.Mutex
	tr         Transport
	key        byte
	firmware   []byte
	geometry   []byte
	profile    byte // 0 = Mac, 1 = Win (from A0[0])
	stateLen   byte // 17 (fw 1.x) or 22 (fw 2.x)
	ledCount   int  // total LEDs reported by D1 (keys + side)
	keyCount   int  // addressable per-key LEDs (clamped for D8)
	rgbCeiling byte
	savedState []byte
	armed      bool
	lastFrame  []byte
	backupPath string
	sleepFn    func(time.Duration)
}

// Option customizes a Device instance.
type Option func(*Device)

// WithBackupPath overrides where original lighting state backups are stored.
// Pass an empty string to disable disk backups (useful in tests).
func WithBackupPath(path string) Option {
	return func(d *Device) {
		d.backupPath = path
	}
}

// WithSleepFunc overrides time.Sleep (useful in unit tests).
func WithSleepFunc(fn func(time.Duration)) Option {
	return func(d *Device) {
		d.sleepFn = fn
	}
}

// DefaultBackupPath returns ~/.local/state/nuphy-audio-visualizer/lighting-backup.json
// (respecting XDG_STATE_HOME).
func DefaultBackupPath() string {
	stateHome := os.Getenv("XDG_STATE_HOME")
	if stateHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			stateHome = filepath.Join(home, ".local", "state")
		}
	}
	if stateHome == "" {
		return ""
	}
	return filepath.Join(stateHome, "nuphy-audio-visualizer", "lighting-backup.json")
}

// NewDevice wraps an open Transport and performs the A1 handshake, A0 profile
// read, and D1 LED count query.
func NewDevice(tr Transport, opts ...Option) (*Device, error) {
	d := &Device{
		tr:         tr,
		stateLen:   StateLenV1,
		rgbCeiling: 255,
		backupPath: DefaultBackupPath(),
		sleepFn:    time.Sleep,
	}
	for _, opt := range opts {
		opt(d)
	}
	if err := d.handshake(); err != nil {
		return nil, err
	}
	return d, nil
}

// OpenAuto discovers and opens the first wired NuPhy keyboard matching pid
// (or any non-dongle NuPhy keyboard when pid == 0).
func OpenAuto(pid uint16, opts ...Option) (*Device, error) {
	candidates, err := hidraw.FindNuPhyCandidates(pid)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, errors.New("no wired NuPhy control HID interface found (plug keyboard via USB cable; 2.4G dongle does not support live RGB)")
	}

	var lastErr error
	for _, info := range candidates {
		raw, err := hidraw.Open(info)
		if err != nil {
			lastErr = err
			continue
		}
		dev, err := NewDevice(raw, opts...)
		if err != nil {
			_ = raw.Close()
			lastErr = fmt.Errorf("%s (%s): %w", info.Path, info.Name, err)
			continue
		}
		return dev, nil
	}
	return nil, fmt.Errorf("found %d NuPhy candidate(s), none responded to A1: %w", len(candidates), lastErr)
}

// OpenPath opens a specific /dev/hidraw* device path.
func OpenPath(path string, opts ...Option) (*Device, error) {
	raw, err := hidraw.OpenPath(path)
	if err != nil {
		return nil, err
	}
	dev, err := NewDevice(raw, opts...)
	if err != nil {
		_ = raw.Close()
		return nil, err
	}
	return dev, nil
}

func (d *Device) handshake() error {
	d.tr.Drain()
	d.key = 0

	// 1. 0xA1: identify firmware and derive per-session XOR key.
	a1Frame := BuildFrame(CmdFirmware, 0, nil, 0, 8, 0)
	resp, err := d.exchangeLocked(a1Frame, 600*time.Millisecond)
	if err != nil {
		return fmt.Errorf("A1 handshake: %w", err)
	}
	if resp == nil {
		return errors.New("no response to A1 (wrong HID collection, dongle, or NuPhy IO holding device)")
	}

	key, err := DeriveSessionKey(resp)
	if err != nil {
		return err
	}
	d.key = key
	d.firmware = DecodePayload(resp, 8, 8, key)
	d.stateLen = FirmwareStateLen(d.firmware)
	d.rgbCeiling = FirmwareRGBCeiling(d.firmware)

	// 2. 0xA0: read active Mac (0) / Win (1) lighting profile and geometry.
	a0Frame := BuildFrame(CmdGeometry, 0, nil, 0, 8, d.key)
	if a0Resp, err := d.exchangeLocked(a0Frame, 400*time.Millisecond); err == nil && a0Resp != nil && VerifyChecksum(a0Resp) {
		d.geometry = DecodePayload(a0Resp, 8, 8, d.key)
		if len(d.geometry) > 0 && (d.geometry[0] == 0 || d.geometry[0] == 1) {
			d.profile = d.geometry[0]
		}
	}

	// 3. 0xD1: read LED count (strictly 1-byte payload; requesting 2 bytes with a
	// non-zero session key would XOR unencrypted padding into the high byte).
	d1Frame := BuildFrame(CmdLightCount, 0, nil, 0, 1, d.key)
	d1Resp, err := d.exchangeLocked(d1Frame, 600*time.Millisecond)
	if err != nil {
		return fmt.Errorf("D1 light count: %w", err)
	}
	if d1Resp == nil || !VerifyChecksum(d1Resp) {
		return errors.New("no valid response to D1 light count query")
	}
	d.ledCount = int(d1Resp[8] ^ d.key)
	if d.ledCount <= 0 || d.ledCount > 255 {
		return fmt.Errorf("invalid D1 LED count %d", d.ledCount)
	}

	// Determine addressable key LED count (stock firmware ignores side LEDs in 0xD8).
	d.keyCount = d.ledCount
	if d.tr.Info().ProductID == 0x1030 && d.ledCount == 89 {
		d.keyCount = 84 // Node 75 LP: 84 keys + 5 side LEDs
	} else if d.tr.Info().ProductID == 0x1028 && d.ledCount == 104 {
		d.keyCount = 84 // Air75 V3: 84 keys + 20 side LEDs
	}
	return nil
}

func (d *Device) exchangeLocked(frame [ReportSize]byte, timeout time.Duration) ([]byte, error) {
	if err := d.tr.WriteReport(frame[:]); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return nil, nil
		}
		resp, err := d.tr.ReadReportTimeout(rem)
		if err != nil {
			return nil, err
		}
		if resp == nil {
			return nil, nil
		}
		if len(resp) >= ReportSize && resp[0] == HeaderIn && resp[1] == frame[1] {
			return resp, nil
		}
	}
}

// LEDCount returns the total LED count reported by D1.
func (d *Device) LEDCount() int {
	return d.ledCount
}

// KeyLEDCount returns the number of per-key LEDs addressed via 0xD8.
func (d *Device) KeyLEDCount() int {
	return d.keyCount
}

// Profile returns the active keyboard lighting profile (0 = Mac, 1 = Win).
func (d *Device) Profile() byte {
	return d.profile
}

// ProfileName returns "Mac" or "Win".
func (d *Device) ProfileName() string {
	if d.profile == 1 {
		return "Win"
	}
	return "Mac"
}

// Key returns the derived session XOR key.
func (d *Device) Key() byte {
	return d.key
}

// Firmware returns a copy of the raw 8-byte decoded firmware payload.
func (d *Device) Firmware() []byte {
	out := make([]byte, len(d.firmware))
	copy(out, d.firmware)
	return out
}

// FirmwareVersion returns the formatted firmware version string (e.g. "2.0.3.8").
func (d *Device) FirmwareVersion() string {
	return FormatFirmware(d.firmware)
}

// FirmwareHex returns the lowercase hex string of the 8-byte firmware payload.
func (d *Device) FirmwareHex() string {
	return hex.EncodeToString(d.firmware)
}

// RGBCeiling returns the safe RGB channel ceiling for this firmware.
func (d *Device) RGBCeiling() byte {
	return d.rgbCeiling
}

// ProductName returns the sysfs HID product name.
func (d *Device) ProductName() string {
	return d.tr.Info().Name
}

// ProductID returns the USB product ID.
func (d *Device) ProductID() uint16 {
	return d.tr.Info().ProductID
}

// DevicePath returns the Linux /dev/hidraw* path.
func (d *Device) DevicePath() string {
	return d.tr.Info().Path
}

// ReadState reads the 17- or 22-byte lighting state via 0xD5 for the active profile.
func (d *Device) ReadState() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.readStateLocked()
}

func (d *Device) readStateLocked() ([]byte, error) {
	want := d.stateLen
	frame := BuildFrame(CmdReadState, 0, nil, d.profile, want, d.key)
	resp, err := d.exchangeLocked(frame, 600*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("D5 read state: %w", err)
	}
	if resp == nil || !VerifyChecksum(resp) {
		return nil, errors.New("no valid response to D5 read state")
	}
	return DecodePayload(resp, 8, int(want), d.key), nil
}

// WriteState writes the main/side 17-byte lighting state prefix via 0xD6
// (preserving bytes 17..21 preset parameters on firmware 2.x).
func (d *Device) WriteState(state []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writeStateLocked(state)
}

func (d *Device) writeStateLocked(state []byte) error {
	if len(state) < 2 {
		return fmt.Errorf("lighting state too short (%d bytes)", len(state))
	}
	prefix := state
	if len(prefix) > StateWritePrefixLen {
		prefix = prefix[:StateWritePrefixLen]
	}

	// On firmware 2.x, a single 17-byte D6 write at addr=0 is preferred (avoids
	// rescaling RGB bytes via addr=1). On firmware 1.x, paced+doubled writes
	// prevent occasional silent drops.
	if d.stateLen == StateLenV2 {
		blockFrame := BuildFrame(CmdWriteState, 0, prefix, d.profile, 0, d.key)
		resp, err := d.exchangeLocked(blockFrame, 600*time.Millisecond)
		if err != nil {
			return fmt.Errorf("D6 write: %w", err)
		}
		if resp == nil || !VerifyChecksum(resp) {
			return errors.New("no valid ACK to D6 write")
		}
		return nil
	}

	brightness := prefix[1]
	for rep := 0; rep < 2; rep++ {
		blockFrame := BuildFrame(CmdWriteState, 0, prefix, d.profile, 0, d.key)
		if _, err := d.exchangeLocked(blockFrame, 600*time.Millisecond); err != nil {
			return fmt.Errorf("D6 block write (rep %d): %w", rep+1, err)
		}
		d.sleepFn(40 * time.Millisecond)

		brightFrame := BuildFrame(CmdWriteState, 1, []byte{brightness}, d.profile, 0, d.key)
		if _, err := d.exchangeLocked(brightFrame, 600*time.Millisecond); err != nil {
			return fmt.Errorf("D6 brightness commit (rep %d): %w", rep+1, err)
		}
		d.sleepFn(40 * time.Millisecond)
	}
	return nil
}

// Arm saves the current lighting state (in memory and on disk) and switches the
// keyboard to effect 21 (per-key custom RGB) at brightness 100 / isRGB=1.
// Brightness scaling is performed in software so 0xD6 is never called during streaming.
func (d *Device) Arm() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	saved, err := d.readStateLocked()
	if err != nil {
		return fmt.Errorf("read lighting state before arm: %w", err)
	}

	// If keyboard is already in effect 21 (e.g., previous run crashed), prefer
	// restoring from our durable disk backup rather than saving effect 21.
	if saved[0] == CustomEffect {
		if disk, err := d.loadBackupLocked(); err == nil && len(disk.State) >= 9 && disk.State[0] != CustomEffect {
			saved = disk.State
		} else {
			saved[0] = FallbackRestoreEffect
		}
	} else {
		_ = d.saveBackupLocked(saved)
	}

	d.savedState = append([]byte(nil), saved...)

	next := append([]byte(nil), saved...)
	next[0] = CustomEffect
	next[1] = 100
	if len(next) > 4 {
		next[4] = 1 // custom RGB flag
	}
	if len(next) > 8 && d.stateLen == StateLenV2 {
		// Firmware 2.x scales custom output by main color; set white for true RGB.
		next[6], next[7], next[8] = 255, 255, 255
	}

	if err := d.writeStateLocked(next); err != nil {
		return fmt.Errorf("arm effect 21: %w", err)
	}
	d.sleepFn(120 * time.Millisecond)

	back, err := d.readStateLocked()
	if err != nil {
		_ = d.writeStateLocked(saved)
		return fmt.Errorf("verify effect 21: %w", err)
	}
	if back[0] != CustomEffect {
		_ = d.writeStateLocked(saved)
		return fmt.Errorf("effect 21 rejected by firmware (readback effect=%d; ensure backlight is not turned off via Fn+Up)", back[0])
	}

	d.armed = true
	d.lastFrame = nil // force full frame on first Paint
	return nil
}

// ResetDiff clears the delta-diff cache so the next Paint writes every key LED.
func (d *Device) ResetDiff() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastFrame = nil
}

// Paint writes per-key RGB colors using 0xD8. Only LEDs whose (R, G, B) changed
// since the last Paint are transmitted. Side-bar indices beyond keyCount are
// skipped because stock firmware ignores them in 0xD8.
func (d *Device) Paint(rgb []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	total := d.keyCount
	if total <= 0 {
		return errors.New("device not initialized")
	}

	cur := make([]byte, 3*total)
	ceiling := d.rgbCeiling
	for i := 0; i < total; i++ {
		var r, g, b byte
		off := 3 * i
		if off+2 < len(rgb) {
			r, g, b = rgb[off], rgb[off+1], rgb[off+2]
		}
		if r > ceiling {
			r = ceiling
		}
		if g > ceiling {
			g = ceiling
		}
		if b > ceiling {
			b = ceiling
		}
		cur[off] = r
		cur[off+1] = g
		cur[off+2] = b
	}

	fullSend := len(d.lastFrame) != len(cur)
	records := make([]byte, 0, 4*total)
	for i := 0; i < total; i++ {
		off := 3 * i
		r, g, b := cur[off], cur[off+1], cur[off+2]
		if !fullSend && d.lastFrame[off] == r && d.lastFrame[off+1] == g && d.lastFrame[off+2] == b {
			continue
		}
		records = append(records, byte(i), r, g, b)
	}

	// Nothing changed: zero HID traffic.
	if len(records) == 0 {
		return nil
	}

	const chunkBytes = MaxRecordsPerD8 * 4 // 52 bytes
	for start := 0; start < len(records); start += chunkBytes {
		end := start + chunkBytes
		if end > len(records) {
			end = len(records)
		}
		frame := BuildFrame(CmdWriteColors, 0, records[start:end], d.profile, 0, d.key)
		if _, err := d.exchangeLocked(frame, 150*time.Millisecond); err != nil {
			return fmt.Errorf("D8 paint chunk %d: %w", start/chunkBytes, err)
		}
	}

	d.lastFrame = cur
	return nil
}

// ReadColors reads back the rendered RGB table (3 * ledCount bytes) via 0xD2.
func (d *Device) ReadColors() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	size := 3 * d.ledCount
	out := make([]byte, size)
	for addr := 0; addr < size; addr += 54 {
		want := 54
		if addr+want > size {
			want = size - addr
		}
		frame := BuildFrame(CmdReadColors, uint16(addr), nil, 0, byte(want), d.key)
		resp, err := d.exchangeLocked(frame, 600*time.Millisecond)
		if err != nil {
			return nil, fmt.Errorf("D2 read colors at %d: %w", addr, err)
		}
		if resp == nil || !VerifyChecksum(resp) {
			return nil, fmt.Errorf("no valid response to D2 at offset %d", addr)
		}
		// Extract length from plaintext or XORed route byte.
		gotLen := int(resp[4])
		if gotLen > want {
			gotLen = int(resp[4] ^ d.key)
		}
		if gotLen > want {
			gotLen = want
		}
		decoded := DecodePayload(resp, 8, gotLen, d.key)
		copy(out[addr:addr+len(decoded)], decoded)
		d.sleepFn(25 * time.Millisecond)
	}
	return out, nil
}

// Restore restores the keyboard's original lighting state saved by Arm() or
// from the on-disk backup file if present.
func (d *Device) Restore() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	target := d.savedState
	if len(target) == 0 {
		if disk, err := d.loadBackupLocked(); err == nil && len(disk.State) >= 2 {
			target = disk.State
		}
	}
	if len(target) == 0 {
		return nil
	}

	if err := d.writeStateLocked(target); err != nil {
		return fmt.Errorf("restore lighting state: %w", err)
	}
	d.sleepFn(120 * time.Millisecond)
	d.armed = false
	d.lastFrame = nil
	d.removeBackupLocked()
	return nil
}

// Close closes the underlying HID transport without altering lighting state.
// Call Restore() before Close() if Arm() was called.
func (d *Device) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tr.Close()
}

func (d *Device) saveBackupLocked(state []byte) error {
	if d.backupPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(d.backupPath), 0o755); err != nil {
		return err
	}
	b := StateBackup{
		ProductName:     d.tr.Info().Name,
		ProductID:       d.tr.Info().ProductID,
		Firmware:        FormatFirmware(d.firmware),
		LightingProfile: d.profile,
		State:           append([]byte(nil), state...),
		SavedAt:         time.Now().UTC(),
	}
	raw, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(d.backupPath, raw, 0o600)
}

func (d *Device) loadBackupLocked() (StateBackup, error) {
	var b StateBackup
	if d.backupPath == "" {
		return b, os.ErrNotExist
	}
	raw, err := os.ReadFile(d.backupPath)
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, err
	}
	return b, nil
}

func (d *Device) removeBackupLocked() {
	if d.backupPath != "" {
		_ = os.Remove(d.backupPath)
	}
}
