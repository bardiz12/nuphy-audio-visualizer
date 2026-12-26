package hidraw

// DescriptorInfo summarizes the top-level HID collection metadata parsed from a
// Linux /sys/class/hidraw/hidraw*/device/report_descriptor blob.
type DescriptorInfo struct {
	UsagePage      uint16
	Usage          uint16
	HasReportIDs   bool
	InputBytes     int
	OutputBytes    int
	CollectionSeen bool
}

// ParseDescriptor parses enough of a raw USB HID report descriptor to extract
// the first Application collection's UsagePage/Usage, whether numbered Report
// IDs are declared, and the byte lengths of Input/Output reports.
func ParseDescriptor(raw []byte) DescriptorInfo {
	var info DescriptorInfo
	var curUsagePage uint16
	var curUsage uint16
	var hasCurUsage bool
	var reportSize int
	var reportCount int

	for i := 0; i < len(raw); {
		b := raw[i]
		i++

		// Long item (0xFE): 1 byte data size, 1 byte tag, N bytes data.
		if b == 0xFE {
			if i+2 > len(raw) {
				break
			}
			size := int(raw[i])
			i += 2 + size
			continue
		}

		sizeCode := b & 0x03
		var size int
		switch sizeCode {
		case 0:
			size = 0
		case 1:
			size = 1
		case 2:
			size = 2
		case 3:
			size = 4
		}
		if i+size > len(raw) {
			break
		}

		var val uint32
		for j := 0; j < size; j++ {
			val |= uint32(raw[i+j]) << (8 * j)
		}
		i += size

		itemType := (b >> 2) & 0x03 // 0=Main, 1=Global, 2=Local
		tag := (b >> 4) & 0x0F

		switch itemType {
		case 1: // Global
			switch tag {
			case 0x0: // Usage Page
				curUsagePage = uint16(val)
			case 0x7: // Report Size (bits)
				reportSize = int(val)
			case 0x8: // Report ID
				info.HasReportIDs = true
			case 0x9: // Report Count
				reportCount = int(val)
			}
		case 2: // Local
			if tag == 0x0 && !hasCurUsage { // Usage
				curUsage = uint16(val)
				hasCurUsage = true
			}
		case 0: // Main
			switch tag {
			case 0xA: // Collection
				if !info.CollectionSeen && val == 0x01 { // Application collection
					info.UsagePage = curUsagePage
					info.Usage = curUsage
					info.CollectionSeen = true
				}
				hasCurUsage = false
			case 0x8: // Input
				if bits := reportSize * reportCount; bits > 0 {
					bytes := (bits + 7) / 8
					if bytes > info.InputBytes {
						info.InputBytes = bytes
					}
				}
				hasCurUsage = false
			case 0x9: // Output
				if bits := reportSize * reportCount; bits > 0 {
					bytes := (bits + 7) / 8
					if bytes > info.OutputBytes {
						info.OutputBytes = bytes
					}
				}
				hasCurUsage = false
			case 0xB, 0xC: // Feature / End Collection
				hasCurUsage = false
			}
		}
	}

	return info
}
