package hidraw

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	// NuPhyVendorID is the USB vendor ID used by NuPhy keyboards (0x19F5 / 6645).
	NuPhyVendorID uint16 = 0x19F5

	// ControlUsagePage and ControlUsage identify the 64-byte vendor/control HID
	// interface exposed by NuPhy S4 firmware keyboards (usage_page=0x0001, usage=0x0000).
	ControlUsagePage uint16 = 0x0001
	ControlUsage     uint16 = 0x0000

	// Known non-keyboard NuPhy PIDs that share the same HID descriptor shape but
	// do not support wired 0xD8 per-key RGB streaming.
	DonglePID         uint16 = 0x2620
	DongleUpgraderPID uint16 = 0x1020
	LegacyUpgraderPID uint16 = 0x0730
)

// DeviceInfo describes a Linux /dev/hidraw* node discovered via sysfs.
type DeviceInfo struct {
	Path       string
	Name       string
	Phys       string
	Uniq       string
	Bus        uint16
	VendorID   uint16
	ProductID  uint16
	Descriptor DescriptorInfo
}

// IsDongleOrUpgrader reports whether this PID is a known 2.4G dongle or
// firmware upgrader bootloader rather than a wired keyboard.
func (d DeviceInfo) IsDongleOrUpgrader() bool {
	if d.ProductID == DonglePID || d.ProductID == DongleUpgraderPID || d.ProductID == LegacyUpgraderPID {
		return true
	}
	lower := strings.ToLower(d.Name)
	return strings.Contains(lower, "dongle") || strings.Contains(lower, "upgrader")
}

// IsControlInterface reports whether this hidraw node matches the NuPhy 64-byte
// control collection (usagePage 0x0001, usage 0x0000, 64-byte in/out reports).
func (d DeviceInfo) IsControlInterface() bool {
	return d.Descriptor.CollectionSeen &&
		d.Descriptor.UsagePage == ControlUsagePage &&
		d.Descriptor.Usage == ControlUsage &&
		d.Descriptor.InputBytes == 64 &&
		d.Descriptor.OutputBytes == 64
}

// Enumerate scans /sys/class/hidraw and returns all matching hidraw devices.
// If vendorID != 0, only devices with that USB/HID vendor ID are returned.
func Enumerate(vendorID uint16) ([]DeviceInfo, error) {
	entries, err := filepath.Glob("/sys/class/hidraw/hidraw*")
	if err != nil {
		return nil, fmt.Errorf("glob sysfs hidraw: %w", err)
	}
	sort.Strings(entries)

	var devices []DeviceInfo
	for _, sysDir := range entries {
		base := filepath.Base(sysDir)
		info, err := readSysfsDevice(sysDir, "/dev/"+base)
		if err != nil {
			continue
		}
		if vendorID != 0 && info.VendorID != vendorID {
			continue
		}
		devices = append(devices, info)
	}
	return devices, nil
}

// FindNuPhyCandidates returns wired NuPhy control hidraw devices sorted
// deterministically. If pid != 0, filters to that specific Product ID.
func FindNuPhyCandidates(pid uint16) ([]DeviceInfo, error) {
	all, err := Enumerate(NuPhyVendorID)
	if err != nil {
		return nil, err
	}

	var matched []DeviceInfo
	for _, d := range all {
		if pid != 0 && d.ProductID != pid {
			continue
		}
		if pid == 0 && d.IsDongleOrUpgrader() {
			continue
		}
		if d.IsControlInterface() {
			matched = append(matched, d)
		}
	}
	return matched, nil
}

func readSysfsDevice(sysDir, devPath string) (DeviceInfo, error) {
	info := DeviceInfo{Path: devPath}

	ueventFile, err := os.Open(filepath.Join(sysDir, "device", "uevent"))
	if err != nil {
		return info, err
	}
	defer ueventFile.Close()

	scanner := bufio.NewScanner(ueventFile)
	for scanner.Scan() {
		line := scanner.Text()
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "HID_NAME":
			info.Name = val
		case "HID_PHYS":
			info.Phys = val
		case "HID_UNIQ":
			info.Uniq = val
		case "HID_ID":
			// Format: BBBB:VVVVVVVV:PPPPPPPP
			parts := strings.Split(val, ":")
			if len(parts) == 3 {
				if bus, err := strconv.ParseUint(parts[0], 16, 16); err == nil {
					info.Bus = uint16(bus)
				}
				if vid, err := strconv.ParseUint(parts[1], 16, 16); err == nil {
					info.VendorID = uint16(vid)
				}
				if pid, err := strconv.ParseUint(parts[2], 16, 16); err == nil {
					info.ProductID = uint16(pid)
				}
			}
		}
	}

	if rawDesc, err := os.ReadFile(filepath.Join(sysDir, "device", "report_descriptor")); err == nil {
		info.Descriptor = ParseDescriptor(rawDesc)
	}

	return info, nil
}

// Device is an open non-blocking Linux /dev/hidraw* handle.
type Device struct {
	fd   int
	info DeviceInfo
}

// Open opens a Linux /dev/hidraw* node in non-blocking read/write mode.
func Open(info DeviceInfo) (*Device, error) {
	fd, err := syscall.Open(info.Path, syscall.O_RDWR|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w (check udev permissions for VID 0x19f5)", info.Path, err)
	}
	return &Device{fd: fd, info: info}, nil
}

// OpenPath opens an explicit /dev/hidraw* path, enriching it with sysfs info when available.
func OpenPath(path string) (*Device, error) {
	base := filepath.Base(path)
	info, err := readSysfsDevice(filepath.Join("/sys/class/hidraw", base), path)
	if err != nil {
		info = DeviceInfo{Path: path}
	}
	return Open(info)
}

// Info returns the sysfs metadata for this device.
func (d *Device) Info() DeviceInfo {
	return d.info
}

// Close closes the underlying hidraw file descriptor.
func (d *Device) Close() error {
	if d.fd < 0 {
		return nil
	}
	fd := d.fd
	d.fd = -1
	return syscall.Close(fd)
}

// Drain discards any stale unread HID input reports currently buffered by the kernel.
func (d *Device) Drain() {
	var buf [65]byte
	for {
		n, err := syscall.Read(d.fd, buf[:])
		if n <= 0 || err != nil {
			return
		}
	}
}

// WriteReport sends a 64-byte HID output report with Report ID 0x00 prepended
// (Linux hidraw always treats byte 0 of write() as the report number).
func (d *Device) WriteReport(report []byte) error {
	if d.fd < 0 {
		return errors.New("hidraw device closed")
	}
	buf := make([]byte, len(report)+1)
	buf[0] = 0x00 // Report ID 0
	copy(buf[1:], report)

	n, err := syscall.Write(d.fd, buf)
	if err != nil {
		return fmt.Errorf("hidraw write %s: %w", d.info.Path, err)
	}
	if n != len(buf) {
		return fmt.Errorf("hidraw short write %s: %d/%d", d.info.Path, n, len(buf))
	}
	return nil
}

type pollFD struct {
	fd      int32
	events  int16
	revents int16
}

const (
	pollIN  = 0x0001
	pollERR = 0x0008
	pollHUP = 0x0010
	pollNVAL = 0x0020
)

// ReadReportTimeout waits up to timeout for a HID input report and returns it.
// Returns (nil, nil) on timeout.
func (d *Device) ReadReportTimeout(timeout time.Duration) ([]byte, error) {
	if d.fd < 0 {
		return nil, errors.New("hidraw device closed")
	}
	deadline := time.Now().Add(timeout)
	var buf [65]byte

	for {
		rem := time.Until(deadline)
		if rem <= 0 {
			return nil, nil
		}
		ms := int(rem.Milliseconds())
		if ms < 1 {
			ms = 1
		}

		pfd := pollFD{fd: int32(d.fd), events: pollIN}
		n, _, errno := syscall.Syscall(
			syscall.SYS_POLL,
			uintptr(unsafe.Pointer(&pfd)),
			1,
			uintptr(ms),
		)
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return nil, fmt.Errorf("poll %s: %w", d.info.Path, errno)
		}
		if n == 0 {
			return nil, nil
		}
		if pfd.revents&(pollERR|pollHUP|pollNVAL) != 0 {
			return nil, io.EOF
		}

		r, err := syscall.Read(d.fd, buf[:])
		if err != nil {
			if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EINTR) {
				continue
			}
			return nil, fmt.Errorf("hidraw read %s: %w", d.info.Path, err)
		}
		if r == 0 {
			return nil, io.EOF
		}

		// When a device uses no numbered reports (like NuPhy S4), Linux hidraw
		// returns exactly 64 bytes with no leading Report ID byte. If 65 bytes
		// arrive with leading 0x00, strip the Report ID byte.
		if r == 65 && buf[0] == 0x00 {
			out := make([]byte, 64)
			copy(out, buf[1:65])
			return out, nil
		}
		out := make([]byte, r)
		copy(out, buf[:r])
		return out, nil
	}
}
