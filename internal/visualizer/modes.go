package visualizer

import (
	"math"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/audio"
)

// renderAmbient paints the entire keyboard with lush audio-reactive color:
// spectral centroid + bass/mid/treble balance shifts the hue, overall level
// drives brightness, and bass beats create a subtle warm shimmer across keys.
func (r *Renderer) renderAmbient(f audio.Features, scale float64) {
	if f.Silent && r.cfg.IdleDim <= 0 {
		return
	}

	energy := clamp01(0.45*f.Level + 0.35*f.Bass + 0.20*f.Mid)
	baseLum := r.cfg.IdleDim + (1.0-r.cfg.IdleDim)*math.Pow(energy, 0.85)
	if f.Silent {
		baseLum = r.cfg.IdleDim
	}

	// Shift palette position smoothly with spectral centroid and bass/treble contrast.
	tone := clamp01(0.55*f.Centroid + 0.30*f.Treble - 0.20*f.Bass + 0.25)

	for _, k := range r.board.Keys {
		// Gentle horizontal gradient + subtle vertical depth so the board feels alive.
		t := clamp01(tone + (k.NX-0.5)*0.28 + 0.06*math.Sin(r.phase*0.8+k.NX*2.5))
		lum := baseLum * (0.82 + 0.18*(1.0-math.Abs(k.NY-0.5)*1.4))

		// Subtle beat flash radiating slightly stronger from the center.
		if f.Beat > 0.05 {
			dx := k.NX - 0.5
			dy := k.NY - 0.5
			dist := math.Sqrt(dx*dx + dy*dy)
			boost := f.Beat * 0.35 * clamp01(1.0-dist*1.1)
			lum = clamp01(lum + boost)
		}

		red, green, blue := paletteColor(r.cfg.Palette, t, lum)
		r.setKeyRGB(k.Index, red, green, blue, scale)
	}
}

// renderSpectrum draws a 16-band equalizer rising from the bottom row (Ctrl/Space)
// to the top row (F-row), mapped to each key's exact horizontal position.
func (r *Renderer) renderSpectrum(f audio.Features, scale float64) {
	if f.Silent && r.cfg.IdleDim <= 0 {
		return
	}

	for _, k := range r.board.Keys {
		// Map key NX [0..1] to band [0..15] with linear interpolation between neighbors.
		pos := k.NX * float64(audio.NumBands-1)
		b0 := int(math.Floor(pos))
		b1 := b0 + 1
		if b1 >= audio.NumBands {
			b1 = audio.NumBands - 1
		}
		frac := pos - float64(b0)
		amp := f.Bands[b0]*(1.0-frac) + f.Bands[b1]*frac

		// Height from bottom (0.0 at bottom row, 1.0 at top F-row).
		keyHeight := 1.0 - k.NY

		var lum float64
		if amp > 0.01 {
			// Soft anti-aliased bar top over 1 row thickness (~0.18).
			diff := amp - keyHeight
			if diff >= 0 {
				lum = 0.55 + 0.45*clamp01(amp)
			} else if diff > -0.22 {
				lum = (1.0 + diff/0.22) * (0.45 + 0.45*amp)
			}
		}

		if lum < r.cfg.IdleDim {
			lum = r.cfg.IdleDim
		}

		// Color shifts horizontally across bands and brighter near the top of bars.
		t := clamp01(0.75*k.NX + 0.25*keyHeight)
		red, green, blue := paletteColor(r.cfg.Palette, t, lum)
		r.setKeyRGB(k.Index, red, green, blue, scale)
	}
}

// renderPulse emits radial rings from the center of the keyboard on every beat,
// layered over a soft ambient mid/treble bed.
func (r *Renderer) renderPulse(f audio.Features, dt float64, scale float64) {
	// Spawn a new ring on rising beat edge.
	if f.Beat > 0.35 && f.Beat > r.lastBeat+0.08 {
		r.pulseRings = append(r.pulseRings, pulseRing{
			radius: 0.02,
			hue:    clamp01(0.2 + 0.7*f.Centroid),
			energy: clamp01(0.55 + 0.45*f.Beat),
		})
		if len(r.pulseRings) > 6 {
			r.pulseRings = r.pulseRings[len(r.pulseRings)-6:]
		}
	}
	r.lastBeat = f.Beat

	// Advance existing rings outward.
	alive := r.pulseRings[:0]
	for _, ring := range r.pulseRings {
		ring.radius += dt * 1.45
		ring.energy *= math.Pow(0.28, dt)
		if ring.radius < 1.1 && ring.energy > 0.03 {
			alive = append(alive, ring)
		}
	}
	r.pulseRings = alive

	if f.Silent && len(r.pulseRings) == 0 && r.cfg.IdleDim <= 0 {
		return
	}

	for _, k := range r.board.Keys {
		dx := k.NX - 0.5
		dy := (k.NY - 0.5) * 0.65 // aspect-ratio compensation for wide keyboard
		dist := math.Sqrt(dx*dx + dy*dy)

		// Soft background glow driven by mid/treble energy.
		bgLum := r.cfg.IdleDim + (1.0-r.cfg.IdleDim)*0.35*(0.6*f.Mid+0.4*f.Treble)
		red, green, blue := paletteColor(r.cfg.Palette, clamp01(f.Centroid*0.8+0.1), bgLum)

		// Additive contribution from expanding beat rings.
		for _, ring := range r.pulseRings {
			d := math.Abs(dist - ring.radius)
			if d < 0.18 {
				w := (1.0 - d/0.18) * ring.energy
				rr, rg, rb := paletteColor(r.cfg.Palette, ring.hue, w)
				red = clamp01(red + rr)
				green = clamp01(green + rg)
				blue = clamp01(blue + rb)
			}
		}

		r.setKeyRGB(k.Index, red, green, blue, scale)
	}
}

// renderVU draws a crisp stereo center-out VU meter (left channel extends left
// from center, right channel extends right from center) with green->amber->red
// peak colors (or selected palette).
func (r *Renderer) renderVU(f audio.Features, scale float64) {
	if f.Silent && r.cfg.IdleDim <= 0 {
		return
	}

	for _, k := range r.board.Keys {
		var distFromCenter, chanLevel float64
		if k.NX < 0.5 {
			distFromCenter = (0.5 - k.NX) * 2.0
			chanLevel = f.Left
		} else {
			distFromCenter = (k.NX - 0.5) * 2.0
			chanLevel = f.Right
		}

		var lum float64
		diff := chanLevel - distFromCenter
		if diff >= 0 {
			lum = 0.65 + 0.35*chanLevel
		} else if diff > -0.14 {
			lum = (1.0 + diff/0.14) * 0.6
		}
		if lum < r.cfg.IdleDim {
			lum = r.cfg.IdleDim
		}

		var red, green, blue float64
		if r.cfg.Palette == PaletteNeon {
			// Classic VU meter color ramp: emerald -> yellow -> red at peaks.
			h := 130.0 * (1.0 - clamp01(distFromCenter*1.05))
			red, green, blue = hsvToRGB(h, 0.96, lum)
		} else {
			red, green, blue = paletteColor(r.cfg.Palette, distFromCenter, lum)
		}
		r.setKeyRGB(k.Index, red, green, blue, scale)
	}
}

// renderWave renders a flowing multi-band wave across the keyboard whose speed,
// amplitude, and color spectrum respond continuously to live music.
func (r *Renderer) renderWave(f audio.Features, scale float64) {
	if f.Silent && r.cfg.IdleDim <= 0 {
		return
	}

	speed := 1.4 + 3.2*f.Level
	for _, k := range r.board.Keys {
		// Traveling wave crest along X with vertical modulation.
		wave := 0.5 + 0.5*math.Sin(k.NX*5.0-r.phase*speed+k.NY*1.6)
		bandIdx := int(clamp01(k.NX) * float64(audio.NumBands-1))
		bandAmp := f.Bands[bandIdx]

		lum := r.cfg.IdleDim + (1.0-r.cfg.IdleDim)*clamp01(0.35*f.Level+0.65*bandAmp)*(0.45+0.55*wave)
		if f.Silent {
			lum = r.cfg.IdleDim
		}

		t := math.Mod(k.NX*0.7+f.Centroid*0.4+r.phase*0.12, 1.0)
		red, green, blue := paletteColor(r.cfg.Palette, t, lum)
		r.setKeyRGB(k.Index, red, green, blue, scale)
	}
}
