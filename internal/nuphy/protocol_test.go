package nuphy

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/hidraw"
)

type mockTransport struct {
	info       hidraw.DeviceInfo
	key        byte
	plainRoute bool
	firmware   []byte
	profile    byte
	ledCount   int
	state      []byte
	colors     []byte
	d8Writes   int
	d6Writes   int
	pending    [][]byte
}

func newMockTransport(key byte, plainRoute bool, firmware []byte, ledCount int, stateLen int) *mockTransport {
	state := make([]byte, stateLen)
	state[0] = 6  // solid effect
	state[1] = 75 // 75% brightness
	state[4] = 0
	return &mockTransport{
		info: hidraw.DeviceInfo{
			Path:      "/dev/hidraw99",
			Name:      "NuPhy Node 75 LP",
			VendorID:  hidraw.NuPhyVendorID,
			ProductID: 0x1030,
		},
		key:        key,
		plainRoute: plainRoute,
		firmware:   firmware,
		profile:    1, // Win mode
		ledCount:   ledCount,
		state:      state,
		colors:     make([]byte, ledCount*3),
	}
}

func (m *mockTransport) Info() hidraw.DeviceInfo { return m.info }
func (m *mockTransport) Drain()                  {}
func (m *mockTransport) Close() error            { return nil }

func (m *mockTransport) makeReply(cmd byte, addr uint16, handle byte, payload []byte) []byte {
	var r [ReportSize]byte
	r[0] = HeaderIn
	r[1] = cmd
	r[2] = 0
	if m.plainRoute {
		r[4] = byte(len(payload))
		r[5] = byte(addr & 0xFF)
		r[6] = byte(addr >> 8)
		r[7] = handle
	} else {
		r[4] = byte(len(payload)) ^ m.key
		r[5] = byte(addr&0xFF) ^ m.key
		r[6] = byte(addr>>8) ^ m.key
		r[7] = handle ^ m.key
	}
	for i, b := range payload {
		r[8+i] = b ^ m.key
	}
	var sum byte
	for i := 4; i < ReportSize; i++ {
		sum += r[i]
	}
	r[3] = sum
	return r[:]
}

func (m *mockTransport) WriteReport(report []byte) error {
	cmd := report[1]
	handle := report[7] ^ m.key

	switch cmd {
	case CmdFirmware:
		m.pending = append(m.pending, m.makeReply(cmd, 0, 0, m.firmware))
	case CmdGeometry:
		m.pending = append(m.pending, m.makeReply(cmd, 0, 0, []byte{m.profile, 8, 4, 6, 16, 0x85, 0, 0}))
	case CmdLightCount:
		m.pending = append(m.pending, m.makeReply(cmd, 0, 0, []byte{byte(m.ledCount)}))
	case CmdReadState:
		want := int(report[4] ^ m.key)
		if want > len(m.state) {
			want = len(m.state)
		}
		m.pending = append(m.pending, m.makeReply(cmd, 0, handle, m.state[:want]))
	case CmdWriteState:
		m.d6Writes++
		length := int(report[4] ^ m.key)
		addr := int(report[5]^m.key) | (int(report[6]^m.key) << 8)
		data := DecodePayload(report, 8, length, m.key)
		for i, b := range data {
			if addr+i < len(m.state) {
				m.state[addr+i] = b
			}
		}
		m.pending = append(m.pending, m.makeReply(cmd, uint16(addr), handle, data))
	case CmdWriteColors:
		m.d8Writes++
		length := int(report[4] ^ m.key)
		data := DecodePayload(report, 8, length, m.key)
		for i := 0; i+3 < len(data); i += 4 {
			idx := int(data[i])
			if idx*3+2 < len(m.colors) {
				m.colors[idx*3] = data[i+1]
				m.colors[idx*3+1] = data[i+2]
				m.colors[idx*3+2] = data[i+3]
			}
		}
		m.pending = append(m.pending, m.makeReply(cmd, 0, handle, data))
	case CmdReadColors:
		length := int(report[4] ^ m.key)
		addr := int(report[5]^m.key) | (int(report[6]^m.key) << 8)
		end := addr + length
		if end > len(m.colors) {
			end = len(m.colors)
		}
		m.pending = append(m.pending, m.makeReply(cmd, uint16(addr), 0, m.colors[addr:end]))
	}
	return nil
}

func (m *mockTransport) ReadReportTimeout(time.Duration) ([]byte, error) {
	if len(m.pending) == 0 {
		return nil, nil
	}
	out := m.pending[0]
	m.pending = m.pending[1:]
	return out, nil
}

func TestBuildFrameAndChecksum(t *testing.T) {
	key := byte(0x5A)
	f := BuildFrame(CmdWriteColors, 0, []byte{0, 255, 128, 64}, 1, 0, key)
	if f[0] != HeaderOut || f[1] != CmdWriteColors {
		t.Fatalf("unexpected header: %02X %02X", f[0], f[1])
	}
	if f[4]^key != 4 || f[7]^key != 1 {
		t.Fatalf("unexpected len/handle: len=%d handle=%d", f[4]^key, f[7]^key)
	}
	for i := 12; i < ReportSize; i++ {
		if f[i] != 0 {
			t.Fatalf("padding byte %d was 0x%02X, want 0x00", i, f[i])
		}
	}
	var sum byte
	for i := 4; i < ReportSize; i++ {
		sum += f[i]
	}
	if f[3] != sum {
		t.Fatalf("checksum mismatch: got 0x%02X want 0x%02X", f[3], sum)
	}
}

func TestDeriveSessionKey_LiveNode75v2038Capture(t *testing.T) {
	// Real capture from NuPhy Node 75 LP (19f5:1030) running firmware 2.0.3.8:
	// plaintext routing header [08 00 00 00], XORed payload with key=0xB1.
	resp := make([]byte, ReportSize)
	copy(resp, []byte{
		0xAA, 0xA1, 0x00, 0xA3,
		0x08, 0x00, 0x00, 0x00,
		0xB2, 0xB1, 0xB3, 0x1B, 0xB9, 0xB1, 0x00, 0x00,
	})
	key, err := DeriveSessionKey(resp)
	if err != nil {
		t.Fatalf("DeriveSessionKey failed: %v", err)
	}
	if key != 0xB1 {
		t.Fatalf("got key 0x%02X, want 0xB1", key)
	}
	fw := DecodePayload(resp, 8, 8, key)
	if got := FormatFirmware(fw); got != "2.0.3.8" {
		t.Fatalf("got firmware %q, want 2.0.3.8", got)
	}
}

func TestDeviceLifecycle_V2PlaintextAndDeltaPaint(t *testing.T) {
	// Node 75 LP v2.0.3.8: 89 total LEDs (84 keys + 5 side), 22-byte D5, 200 RGB ceiling.
	tr := newMockTransport(0xB1, true, []byte{3, 0, 2, 0xAA, 8, 0, 0, 0}, 89, StateLenV2)
	backupFile := filepath.Join(t.TempDir(), "backup.json")
	dev, err := NewDevice(tr, WithBackupPath(backupFile), WithSleepFunc(func(time.Duration) {}))
	if err != nil {
		t.Fatalf("NewDevice failed: %v", err)
	}

	if dev.Key() != 0xB1 {
		t.Fatalf("got key 0x%02X, want 0xB1", dev.Key())
	}
	if dev.FirmwareVersion() != "2.0.3.8" {
		t.Fatalf("got firmware %q, want 2.0.3.8", dev.FirmwareVersion())
	}
	if dev.Profile() != 1 || dev.ProfileName() != "Win" {
		t.Fatalf("got profile %d (%s), want 1 (Win)", dev.Profile(), dev.ProfileName())
	}
	if dev.LEDCount() != 89 || dev.KeyLEDCount() != 84 {
		t.Fatalf("got leds=%d keys=%d, want 89/84", dev.LEDCount(), dev.KeyLEDCount())
	}
	if dev.RGBCeiling() != 200 {
		t.Fatalf("got ceiling %d, want 200", dev.RGBCeiling())
	}

	if err := dev.Arm(); err != nil {
		t.Fatalf("Arm failed: %v", err)
	}
	if tr.state[0] != CustomEffect || tr.state[1] != 100 || tr.state[4] != 1 {
		t.Fatalf("unexpected armed state: %v", tr.state[:9])
	}
	if tr.d6Writes != 1 {
		t.Fatalf("expected 1 single D6 write on v2 firmware, got %d", tr.d6Writes)
	}

	// First paint sends 84 keys across ceil(84/13) = 7 packets (clamped to ceiling 200).
	frame := make([]byte, 89*3)
	for i := 0; i < 84; i++ {
		frame[3*i] = byte(i)
		frame[3*i+1] = 100
		frame[3*i+2] = 250 // clamped to 200
	}
	if err := dev.Paint(frame); err != nil {
		t.Fatalf("first Paint failed: %v", err)
	}
	if tr.d8Writes != 7 {
		t.Fatalf("expected 7 D8 packets on initial full frame, got %d", tr.d8Writes)
	}

	// Identical second paint must transmit ZERO packets.
	if err := dev.Paint(frame); err != nil {
		t.Fatalf("identical Paint failed: %v", err)
	}
	if tr.d8Writes != 7 {
		t.Fatalf("expected 0 extra D8 packets on unchanged frame, got %d total", tr.d8Writes)
	}

	// Changing 2 keys must transmit exactly 1 D8 packet.
	frame[0] = 180
	frame[3*10+1] = 42
	if err := dev.Paint(frame); err != nil {
		t.Fatalf("delta Paint failed: %v", err)
	}
	if tr.d8Writes != 8 {
		t.Fatalf("expected 1 delta D8 packet (8 total), got %d", tr.d8Writes)
	}

	readback, err := dev.ReadColors()
	if err != nil {
		t.Fatalf("ReadColors failed: %v", err)
	}
	if readback[0] != 180 || readback[2] != 200 {
		t.Fatalf("unexpected readback LED 0: (%d,%d,%d)", readback[0], readback[1], readback[2])
	}

	if err := dev.Restore(); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if tr.state[0] != 6 || tr.state[1] != 75 {
		t.Fatalf("unexpected restored state: effect=%d brightness=%d", tr.state[0], tr.state[1])
	}
}

func TestDeviceLifecycle_V1XORedRoute(t *testing.T) {
	tr := newMockTransport(0x3C, false, []byte{10, 0, 1, 0xAA, 6, 0, 0, 0}, 84, StateLenV1)
	backupFile := filepath.Join(t.TempDir(), "backup-v1.json")
	dev, err := NewDevice(tr, WithBackupPath(backupFile), WithSleepFunc(func(time.Duration) {}))
	if err != nil {
		t.Fatalf("NewDevice v1 failed: %v", err)
	}
	if dev.FirmwareVersion() != "1.0.10.6" || dev.RGBCeiling() != 255 {
		t.Fatalf("unexpected v1 metadata: fw=%q ceiling=%d", dev.FirmwareVersion(), dev.RGBCeiling())
	}
	if err := dev.Arm(); err != nil {
		t.Fatalf("Arm v1 failed: %v", err)
	}
	if tr.d6Writes != 4 {
		t.Fatalf("expected 4 D6 writes on v1 firmware, got %d", tr.d6Writes)
	}
	frame := make([]byte, 84*3)
	frame[0], frame[1], frame[2] = 255, 128, 64
	if err := dev.Paint(frame); err != nil {
		t.Fatalf("Paint v1 failed: %v", err)
	}
	got, err := dev.ReadColors()
	if err != nil || !bytes.Equal(got[:3], []byte{255, 128, 64}) {
		t.Fatalf("v1 ReadColors mismatch: got=%v err=%v", got[:3], err)
	}
}
