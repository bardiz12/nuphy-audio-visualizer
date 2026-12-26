package hidraw

import "testing"

func TestParseDescriptor_Node75Control(t *testing.T) {
	// Captured from live NuPhy Node 75 LP (19f5:1030) /dev/hidraw7 (input3)
	raw := []byte{
		0x06, 0x01, 0x00, 0x09, 0x00, 0xa1, 0x01,
		0x09, 0x02, 0x15, 0x00, 0x26, 0xff, 0x00, 0x95, 0x40, 0x75, 0x08, 0x81, 0x02,
		0x09, 0x02, 0x15, 0x00, 0x26, 0xff, 0x00, 0x95, 0x40, 0x75, 0x08, 0x91, 0x02,
		0xc0,
	}
	info := ParseDescriptor(raw)
	if !info.CollectionSeen {
		t.Fatalf("expected CollectionSeen=true")
	}
	if info.UsagePage != 0x0001 || info.Usage != 0x0000 {
		t.Fatalf("got page=0x%04X usage=0x%04X, want 0x0001/0x0000", info.UsagePage, info.Usage)
	}
	if info.InputBytes != 64 || info.OutputBytes != 64 {
		t.Fatalf("got in=%d out=%d, want 64/64", info.InputBytes, info.OutputBytes)
	}
	if info.HasReportIDs {
		t.Fatalf("expected HasReportIDs=false")
	}

	dev := DeviceInfo{
		VendorID:   NuPhyVendorID,
		ProductID:  0x1030,
		Name:       "NuPhy Node 75 LP",
		Descriptor: info,
	}
	if !dev.IsControlInterface() {
		t.Fatalf("expected IsControlInterface()=true")
	}
	if dev.IsDongleOrUpgrader() {
		t.Fatalf("expected IsDongleOrUpgrader()=false")
	}
}

func TestParseDescriptor_KeyboardAndDongleExclusion(t *testing.T) {
	// Standard boot keyboard descriptor (input0)
	kbd := []byte{
		0x05, 0x01, 0x09, 0x06, 0xa1, 0x01,
		0x05, 0x07, 0x19, 0xe0, 0x29, 0xe7, 0x15, 0x00, 0x25, 0x01, 0x75, 0x01, 0x95, 0x08, 0x81, 0x02,
		0xc0,
	}
	info := ParseDescriptor(kbd)
	if info.UsagePage != 0x0001 || info.Usage != 0x0006 {
		t.Fatalf("got page=0x%04X usage=0x%04X, want 0x0001/0x0006", info.UsagePage, info.Usage)
	}
	kbdDev := DeviceInfo{VendorID: NuPhyVendorID, ProductID: 0x1030, Descriptor: info}
	if kbdDev.IsControlInterface() {
		t.Fatalf("boot keyboard should not match IsControlInterface()")
	}

	dongle := DeviceInfo{VendorID: NuPhyVendorID, ProductID: DonglePID, Name: "NuPhy NuPhy Dongle"}
	if !dongle.IsDongleOrUpgrader() {
		t.Fatalf("dongle PID 0x2620 must be detected as dongle")
	}
}
