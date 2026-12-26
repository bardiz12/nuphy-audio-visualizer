package visualizer

import (
	"fmt"
	"math"
	"strings"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/audio"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/layout"
)

// Mode identifies a visualizer rendering style.
type Mode string

const (
	ModeAmbient  Mode = "ambient"
	ModeSpectrum Mode = "spectrum"
	ModePulse    Mode = "pulse"
	ModeVU       Mode = "vu"
	ModeWave     Mode = "wave"
)

// AllModes lists all supported visualizer modes.
var AllModes = []Mode{ModeAmbient, ModeSpectrum, ModePulse, ModeVU, ModeWave}

// Palette identifies a color theme.
type Palette string

const (
	PaletteNeon  Palette = "neon"
	PaletteFire  Palette = "fire"
	PaletteOcean Palette = "ocean"
	PaletteCyber Palette = "cyber"
	PaletteMono  Palette = "mono"
)

// AllPalettes lists all supported color palettes.
var AllPalettes = []Palette{PaletteNeon, PaletteFire, PaletteOcean, PaletteCyber, PaletteMono}

// ParseMode validates a mode string.
func ParseMode(s string) (Mode, error) {
	m := Mode(strings.ToLower(strings.TrimSpace(s)))
	for _, valid := range AllModes {
		if m == valid {
			return m, nil
		}
	}
	return "", fmt.Errorf("unknown mode %q (choose from: ambient, spectrum, pulse, vu, wave)", s)
}

// ParsePalette validates a palette string.
func ParsePalette(s string) (Palette, error) {
	p := Palette(strings.ToLower(strings.TrimSpace(s)))
	for _, valid := range AllPalettes {
		if p == valid {
			return p, nil
		}
	}
	return "", fmt.Errorf("unknown palette %q (choose from: neon, fire, ocean, cyber, mono)", s)
}

// Config configures a Visualizer Renderer.
type Config struct {
	Mode       Mode
	Palette    Palette
	Brightness int     // 1..100 software brightness percentage
	IdleDim    float64 // 0.0 (off on silence) .. 0.35 (subtle resting glow)
	LEDCount   int     // total LED count reported by keyboard (may include side LEDs)
}

// Renderer maps Audio Features onto a keyboard's per-key RGB buffer.
type Renderer struct {
	board      layout.Board
	cfg        Config
	phase      float64
	pulseRings []pulseRing
	lastBeat   float64
	buf        []byte
}

type pulseRing struct {
	radius float64
	hue    float64
	energy float64
}

// NewRenderer creates a visualizer renderer for the given keyboard layout.
func NewRenderer(board layout.Board, cfg Config) *Renderer {
	if cfg.Mode == "" {
		cfg.Mode = ModeAmbient
	}
	if cfg.Palette == "" {
		cfg.Palette = PaletteNeon
	}
	if cfg.Brightness <= 0 {
		cfg.Brightness = 80
	}
	if cfg.Brightness > 100 {
		cfg.Brightness = 100
	}
	if cfg.IdleDim < 0 {
		cfg.IdleDim = 0
	}
	if cfg.IdleDim > 0.5 {
		cfg.IdleDim = 0.5
	}
	total := cfg.LEDCount
	if total < board.KeyCount {
		total = board.KeyCount
	}
	return &Renderer{
		board: board,
		cfg:   cfg,
		buf:   make([]byte, total*3),
	}
}

// Render generates the next RGB frame (3 bytes per LED) for the given audio features
// and elapsed frame time dtSeconds.
func (r *Renderer) Render(f audio.Features, dtSeconds float64) []byte {
	if dtSeconds <= 0 || dtSeconds > 0.25 {
		dtSeconds = 1.0 / 30.0
	}
	r.phase += dtSeconds

	// Clear buffer.
	for i := range r.buf {
		r.buf[i] = 0
	}

	scale := float64(r.cfg.Brightness) / 100.0

	switch r.cfg.Mode {
	case ModeSpectrum:
		r.renderSpectrum(f, scale)
	case ModePulse:
		r.renderPulse(f, dtSeconds, scale)
	case ModeVU:
		r.renderVU(f, scale)
	case ModeWave:
		r.renderWave(f, scale)
	default:
		r.renderAmbient(f, scale)
	}

	out := make([]byte, len(r.buf))
	copy(out, r.buf)
	return out
}

func (r *Renderer) setKeyRGB(idx int, red, green, blue float64, scale float64) {
	off := idx * 3
	if off < 0 || off+2 >= len(r.buf) {
		return
	}
	r.buf[off] = toByte(red * scale)
	r.buf[off+1] = toByte(green * scale)
	r.buf[off+2] = toByte(blue * scale)
}

func toByte(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return byte(math.Round(v * 255.0))
}

// paletteColor maps t in [0, 1] and brightness v in [0, 1] to (R, G, B) in [0, 1].
func paletteColor(p Palette, t, v float64) (float64, float64, float64) {
	t = clamp01(t)
	v = clamp01(v)
	switch p {
	case PaletteFire:
		// Deep crimson (0°) -> orange (32°) -> warm gold/white (52°)
		h := t * 52.0
		s := 1.0 - 0.35*math.Pow(t, 2.2)
		return hsvToRGB(h, s, v)
	case PaletteOcean:
		// Deep cobalt (225°) -> cyan (185°) -> seafoam (150°)
		h := 225.0 - t*75.0
		s := 0.92 - 0.15*t
		return hsvToRGB(h, s, v)
	case PaletteCyber:
		// Electric magenta (315°) -> violet (275°) -> cyan (185°)
		h := 315.0 - t*130.0
		return hsvToRGB(h, 0.95, v)
	case PaletteMono:
		// Crisp cool-white with slight cyan tint on peaks
		return v * (0.88 + 0.12*t), v * (0.93 + 0.07*t), v
	default: // PaletteNeon
		// Bass rose-red (340°) -> amber (40°) -> emerald (140°) -> cyan (195°) -> violet (275°)
		h := math.Mod(340.0+t*295.0, 360.0)
		return hsvToRGB(h, 0.96, v)
	}
}

func hsvToRGB(h, s, v float64) (float64, float64, float64) {
	h = math.Mod(h, 360.0)
	if h < 0 {
		h += 360.0
	}
	c := v * s
	x := c * (1.0 - math.Abs(math.Mod(h/60.0, 2.0)-1.0))
	m := v - c

	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return r + m, g + m, b + m
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
