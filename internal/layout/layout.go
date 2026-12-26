package layout

import "math"

// Key describes the physical geometry and normalized coordinates of one key LED.
type Key struct {
	Index int
	Code  string
	Label string
	X     float64 // raw key-unit X (left edge)
	Y     float64 // raw key-unit Y (top edge)
	W     float64 // raw key-unit width
	H     float64 // raw key-unit height

	// Normalized center coordinates in [0.0, 1.0]:
	// NX: 0.0 = left edge, 1.0 = right edge
	// NY: 0.0 = top row (Esc/F-row), 1.0 = bottom row (Ctrl/Space/Arrows)
	NX float64
	NY float64
	// Row index (0 = top row, Rows-1 = bottom row)
	Row int
}

// Board represents a keyboard's physical LED layout.
type Board struct {
	Name      string
	ProductID uint16
	KeyCount  int
	Rows      int
	Columns   int
	Keys      []Key
}

const (
	// Node75LPProductID is the wired USB PID for NuPhy Node 75 LP (0x1030 / 4144).
	Node75LPProductID uint16 = 0x1030
)

// ForDevice selects the exact physical layout when known (e.g. NuPhy Node 75 LP)
// and falls back to a clean grid layout for any other NuPhy S4 keyboard.
func ForDevice(productID uint16, ledCount int) Board {
	if productID == Node75LPProductID || ledCount == 84 || ledCount == 89 {
		return Node75LP()
	}
	return GenericGrid(ledCount)
}

// Node75LP returns the verified 84-key physical layout for the NuPhy Node 75 LP.
func Node75LP() Board {
	raw := []Key{
		// Row 0 (F-row, y=0.0)
		{Index: 0, Code: "Escape", Label: "Esc", X: 0.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 1, Code: "F1", Label: "F1", X: 1.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 2, Code: "F2", Label: "F2", X: 2.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 3, Code: "F3", Label: "F3", X: 3.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 4, Code: "F4", Label: "F4", X: 4.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 5, Code: "F5", Label: "F5", X: 5.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 6, Code: "F6", Label: "F6", X: 6.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 7, Code: "F7", Label: "F7", X: 7.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 8, Code: "F8", Label: "F8", X: 8.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 9, Code: "F9", Label: "F9", X: 9.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 10, Code: "F10", Label: "F10", X: 10.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 11, Code: "F11", Label: "F11", X: 11.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 12, Code: "F12", Label: "F12", X: 12.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 13, Code: "PrintScreen", Label: "PrtSc", X: 13.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 14, Code: "Insert", Label: "Ins", X: 14.0, Y: 0.0, W: 1, H: 1, Row: 0},
		{Index: 15, Code: "Delete", Label: "Del", X: 15.0, Y: 0.0, W: 1, H: 1, Row: 0},

		// Row 1 (Number row, y=1.04)
		{Index: 16, Code: "Backquote", Label: "`", X: 0.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 17, Code: "Digit1", Label: "1", X: 1.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 18, Code: "Digit2", Label: "2", X: 2.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 19, Code: "Digit3", Label: "3", X: 3.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 20, Code: "Digit4", Label: "4", X: 4.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 21, Code: "Digit5", Label: "5", X: 5.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 22, Code: "Digit6", Label: "6", X: 6.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 23, Code: "Digit7", Label: "7", X: 7.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 24, Code: "Digit8", Label: "8", X: 8.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 25, Code: "Digit9", Label: "9", X: 9.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 26, Code: "Digit0", Label: "0", X: 10.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 27, Code: "Minus", Label: "-", X: 11.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 28, Code: "Equal", Label: "=", X: 12.0, Y: 1.04, W: 1, H: 1, Row: 1},
		{Index: 29, Code: "Backspace", Label: "Bksp", X: 13.0, Y: 1.04, W: 2.0, H: 1, Row: 1},
		{Index: 30, Code: "Home", Label: "Home", X: 15.0, Y: 1.04, W: 1, H: 1, Row: 1},

		// Row 2 (QWERTY row, y=2.08)
		{Index: 31, Code: "Tab", Label: "Tab", X: 0.0, Y: 2.08, W: 1.5, H: 1, Row: 2},
		{Index: 32, Code: "KeyQ", Label: "Q", X: 1.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 33, Code: "KeyW", Label: "W", X: 2.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 34, Code: "KeyE", Label: "E", X: 3.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 35, Code: "KeyR", Label: "R", X: 4.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 36, Code: "KeyT", Label: "T", X: 5.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 37, Code: "KeyY", Label: "Y", X: 6.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 38, Code: "KeyU", Label: "U", X: 7.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 39, Code: "KeyI", Label: "I", X: 8.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 40, Code: "KeyO", Label: "O", X: 9.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 41, Code: "KeyP", Label: "P", X: 10.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 42, Code: "BracketLeft", Label: "[", X: 11.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 43, Code: "BracketRight", Label: "]", X: 12.5, Y: 2.08, W: 1, H: 1, Row: 2},
		{Index: 44, Code: "Backslash", Label: "\\", X: 13.5, Y: 2.08, W: 1.5, H: 1, Row: 2},
		{Index: 45, Code: "End", Label: "End", X: 15.0, Y: 2.08, W: 1, H: 1, Row: 2},

		// Row 3 (Home row, y=3.12)
		{Index: 46, Code: "CapsLock", Label: "Caps", X: 0.0, Y: 3.12, W: 1.8, H: 1, Row: 3},
		{Index: 47, Code: "KeyA", Label: "A", X: 1.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 48, Code: "KeyS", Label: "S", X: 2.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 49, Code: "KeyD", Label: "D", X: 3.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 50, Code: "KeyF", Label: "F", X: 4.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 51, Code: "KeyG", Label: "G", X: 5.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 52, Code: "KeyH", Label: "H", X: 6.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 53, Code: "KeyJ", Label: "J", X: 7.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 54, Code: "KeyK", Label: "K", X: 8.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 55, Code: "KeyL", Label: "L", X: 9.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 56, Code: "Semicolon", Label: ";", X: 10.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 57, Code: "Quote", Label: "'", X: 11.8, Y: 3.12, W: 1, H: 1, Row: 3},
		{Index: 58, Code: "Enter", Label: "Enter", X: 12.8, Y: 3.12, W: 2.24, H: 1, Row: 3},
		{Index: 59, Code: "PageUp", Label: "PgUp", X: 15.04, Y: 3.12, W: 1, H: 1, Row: 3},

		// Row 4 (Shift row, y=4.16)
		{Index: 60, Code: "ShiftLeft", Label: "LShift", X: 0.0, Y: 4.16, W: 2.3, H: 1, Row: 4},
		{Index: 61, Code: "KeyZ", Label: "Z", X: 2.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 62, Code: "KeyX", Label: "X", X: 3.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 63, Code: "KeyC", Label: "C", X: 4.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 64, Code: "KeyV", Label: "V", X: 5.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 65, Code: "KeyB", Label: "B", X: 6.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 66, Code: "KeyN", Label: "N", X: 7.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 67, Code: "KeyM", Label: "M", X: 8.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 68, Code: "Comma", Label: ",", X: 9.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 69, Code: "Period", Label: ".", X: 10.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 70, Code: "Slash", Label: "/", X: 11.3, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 71, Code: "ShiftRight", Label: "RShift", X: 12.34, Y: 4.16, W: 1.7, H: 1, Row: 4},
		{Index: 72, Code: "ArrowUp", Label: "Up", X: 14.04, Y: 4.16, W: 1, H: 1, Row: 4},
		{Index: 73, Code: "PageDown", Label: "PgDn", X: 15.04, Y: 4.16, W: 1, H: 1, Row: 4},

		// Row 5 (Bottom row, y=5.2)
		{Index: 74, Code: "ControlLeft", Label: "LCtrl", X: 0.0, Y: 5.2, W: 1.25, H: 1, Row: 5},
		{Index: 75, Code: "MetaLeft", Label: "Meta", X: 1.25, Y: 5.2, W: 1.25, H: 1, Row: 5},
		{Index: 76, Code: "AltLeft", Label: "LAlt", X: 2.5, Y: 5.2, W: 1.25, H: 1, Row: 5},
		{Index: 77, Code: "Space", Label: "Space", X: 3.75, Y: 5.2, W: 5.71, H: 1, Row: 5},
		{Index: 78, Code: "AltRight", Label: "RAlt", X: 9.46, Y: 5.2, W: 1.25, H: 1, Row: 5},
		{Index: 79, Code: "Fn", Label: "Fn", X: 10.7, Y: 5.2, W: 1.25, H: 1, Row: 5},
		{Index: 80, Code: "ControlRight", Label: "RCtrl", X: 11.95, Y: 5.2, W: 1.25, H: 1, Row: 5},
		{Index: 81, Code: "ArrowLeft", Label: "Left", X: 13.2, Y: 5.2, W: 1, H: 1, Row: 5},
		{Index: 82, Code: "ArrowDown", Label: "Down", X: 14.2, Y: 5.2, W: 1, H: 1, Row: 5},
		{Index: 83, Code: "ArrowRight", Label: "Right", X: 15.2, Y: 5.2, W: 1, H: 1, Row: 5},
	}
	normalize(raw)
	return Board{
		Name:      "NuPhy Node 75 LP",
		ProductID: Node75LPProductID,
		KeyCount:  len(raw),
		Rows:      6,
		Columns:   16,
		Keys:      raw,
	}
}

// GenericGrid builds a fallback 6-row grid layout for unknown NuPhy S4 boards.
func GenericGrid(ledCount int) Board {
	if ledCount <= 0 {
		ledCount = 84
	}
	rows := 6
	cols := int(math.Ceil(float64(ledCount) / float64(rows)))
	keys := make([]Key, ledCount)
	for i := 0; i < ledCount; i++ {
		r := i / cols
		c := i % cols
		keys[i] = Key{
			Index: i,
			X:     float64(c),
			Y:     float64(r),
			W:     1,
			H:     1,
			Row:   r,
		}
	}
	normalize(keys)
	return Board{
		Name:     "Generic NuPhy S4",
		KeyCount: ledCount,
		Rows:     rows,
		Columns:  cols,
		Keys:     keys,
	}
}

func normalize(keys []Key) {
	if len(keys) == 0 {
		return
	}
	minX, maxX := math.Inf(1), math.Inf(-1)
	minY, maxY := math.Inf(1), math.Inf(-1)
	for _, k := range keys {
		cx := k.X + k.W*0.5
		cy := k.Y + k.H*0.5
		if cx < minX {
			minX = cx
		}
		if cx > maxX {
			maxX = cx
		}
		if cy < minY {
			minY = cy
		}
		if cy > maxY {
			maxY = cy
		}
	}
	spanX := maxX - minX
	spanY := maxY - minY
	if spanX <= 0 {
		spanX = 1
	}
	if spanY <= 0 {
		spanY = 1
	}
	for i := range keys {
		cx := keys[i].X + keys[i].W*0.5
		cy := keys[i].Y + keys[i].H*0.5
		keys[i].NX = (cx - minX) / spanX
		keys[i].NY = (cy - minY) / spanY
	}
}
