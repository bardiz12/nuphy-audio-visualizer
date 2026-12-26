package nuphy

import (
	"encoding/hex"
	"fmt"
	"strings"
)

const (
	ReportSize = 64

	HeaderOut byte = 0x55
	HeaderIn  byte = 0xAA

	CmdGeometry    byte = 0xA0
	CmdFirmware    byte = 0xA1
	CmdLightCount  byte = 0xD1
	CmdReadColors  byte = 0xD2
	CmdReadState   byte = 0xD5
	CmdWriteState  byte = 0xD6
	CmdWriteColors byte = 0xD8

	// CustomEffect is the RAM-backed per-key RGB effect index supported by
	// NuPhy S4 firmware (Node 75 LP, Air75 V3, Kick75, etc.).
	CustomEffect byte = 21

	// FallbackRestoreEffect is used only if the keyboard was already stuck in
	// effect 21 and no on-disk lighting backup exists.
	FallbackRestoreEffect byte = 6

	// MaxRecordsPerD8 is the maximum number of [index, R, G, B] records per
	// 0xD8 packet (13 * 4 = 52 bytes <= 56-byte payload window).
	MaxRecordsPerD8 = 13

	// StateLenV1 is the 17-byte lighting state length used by older 1.x S4 firmware.
	StateLenV1 = 17
	// StateLenV2 is the 22-byte lighting state length used by 2.x (e.g. Node 75 LP 2.0.3.8).
	StateLenV2 = 22
	// StateWritePrefixLen is the 17-byte main/side prefix written via 0xD6 so
	// firmware-owned preset fields (bytes 17..21) are preserved untouched.
	StateWritePrefixLen = 17
)

// BuildFrame constructs a 64-byte NuPhy S4 protocol report.
//
// Wire layout:
//
//	[0]   0x55
//	[1]   cmd
//	[2]   0x00
//	[3]   checksum = sum(bytes[4..63]) & 0xFF (computed after XOR)
//	[4]   len        ^ key
//	[5]   addr & FF  ^ key
//	[6]   addr >> 8  ^ key
//	[7]   handle     ^ key (active Mac=0 / Win=1 profile for D5/D6/D8)
//	[8..] data[i]    ^ key (up to 56 bytes; remaining padding bytes stay 0x00)
func BuildFrame(cmd byte, addr uint16, data []byte, handle byte, readLen byte, key byte) [ReportSize]byte {
	var buf [ReportSize]byte
	if len(data) > ReportSize-8 {
		data = data[:ReportSize-8]
	}
	length := byte(len(data))
	if readLen > 0 {
		length = readLen
	}

	buf[0] = HeaderOut
	buf[1] = cmd
	buf[2] = 0x00
	buf[4] = length ^ key
	buf[5] = byte(addr&0xFF) ^ key
	buf[6] = byte(addr>>8) ^ key
	buf[7] = handle ^ key

	for i, b := range data {
		buf[8+i] = b ^ key
	}

	var sum byte
	for i := 4; i < ReportSize; i++ {
		sum += buf[i]
	}
	buf[3] = sum
	return buf
}

// VerifyChecksum checks whether a 64-byte response frame has a valid header and checksum.
func VerifyChecksum(frame []byte) bool {
	if len(frame) < ReportSize || frame[0] != HeaderIn || frame[2] != 0x00 {
		return false
	}
	var sum byte
	for i := 4; i < ReportSize; i++ {
		sum += frame[i]
	}
	return sum == frame[3]
}

// RouteMatches verifies that response routing bytes [4..7] match either the
// plaintext route (used by firmware 2.x) or the XOR-encoded route (firmware 1.x).
func RouteMatches(frame []byte, length byte, addr uint16, handle byte, key byte) bool {
	if len(frame) < 8 {
		return false
	}
	r0, r1, r2, r3 := length, byte(addr&0xFF), byte(addr>>8), handle
	plain := frame[4] == r0 && frame[5] == r1 && frame[6] == r2 && frame[7] == r3
	xored := frame[4] == (r0^key) && frame[5] == (r1^key) && frame[6] == (r2^key) && frame[7] == (r3^key)
	return plain || xored
}

// DeriveSessionKey extracts and verifies the per-session XOR key from an 0xA1
// firmware reply. Payload byte 3 (frame[11]) is always constant 0xAA once
// un-XORed, and routing bytes [4..7] match either plaintext or XORed [8,0,0,0].
func DeriveSessionKey(a1Resp []byte) (byte, error) {
	if len(a1Resp) < ReportSize {
		return 0, fmt.Errorf("A1 response too short (%d bytes)", len(a1Resp))
	}
	if !VerifyChecksum(a1Resp) {
		return 0, fmt.Errorf("A1 response invalid header/checksum (hdr=0x%02X cmd=0x%02X)", a1Resp[0], a1Resp[1])
	}
	if a1Resp[1] != CmdFirmware {
		return 0, fmt.Errorf("unexpected A1 command echo 0x%02X", a1Resp[1])
	}
	key := a1Resp[11] ^ 0xAA
	if !RouteMatches(a1Resp, 8, 0, 0, key) {
		return 0, fmt.Errorf("A1 routing mismatch (route=%02X %02X %02X %02X, key=0x%02X)",
			a1Resp[4], a1Resp[5], a1Resp[6], a1Resp[7], key)
	}
	return key, nil
}

// DecodePayload un-XORs length bytes from frame starting at offset.
func DecodePayload(frame []byte, offset, length int, key byte) []byte {
	if offset >= len(frame) || length <= 0 {
		return nil
	}
	if offset+length > len(frame) {
		length = len(frame) - offset
	}
	out := make([]byte, length)
	for i := 0; i < length; i++ {
		out[i] = frame[offset+i] ^ key
	}
	return out
}

// FormatFirmware formats the 8-byte decoded 0xA1 firmware payload into a human-readable
// dotted version string (e.g. "2.0.3.8" or "1.0.10.6") when possible, falling back to hex.
func FormatFirmware(fw []byte) string {
	if len(fw) >= 6 && fw[3] == 0xAA {
		build := int(fw[4]) + 256*int(fw[5])
		if build > 0 {
			return fmt.Sprintf("%d.%d.%d.%d", fw[2], fw[1], fw[0], build)
		}
		return fmt.Sprintf("%d.%d.%d", fw[2], fw[1], fw[0])
	}
	return strings.ToUpper(hex.EncodeToString(fw))
}

// FirmwareStateLen returns the expected 0xD5 state length for the given firmware.
// Firmware 2.x (e.g. Node 75 LP 2.0.3.8) uses 22 bytes; 1.0.x uses 17 bytes.
func FirmwareStateLen(fw []byte) byte {
	if len(fw) >= 4 && fw[3] == 0xAA && fw[2] >= 2 {
		return StateLenV2
	}
	return StateLenV1
}

// FirmwareRGBCeiling returns the safe per-channel RGB ceiling for the given firmware.
// Firmware 2.x scales/caps channels at 200; 1.x accepts full 0..255.
func FirmwareRGBCeiling(fw []byte) byte {
	if len(fw) >= 4 && fw[3] == 0xAA && fw[2] >= 2 {
		return 200
	}
	return 255
}
