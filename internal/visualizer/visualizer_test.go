package visualizer

import (
	"testing"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/audio"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/layout"
)

func TestAllModesAndPalettesRender(t *testing.T) {
	board := layout.Node75LP()
	if board.KeyCount != 84 {
		t.Fatalf("expected 84 keys on Node 75 LP, got %d", board.KeyCount)
	}

	active := audio.Features{
		Level:    0.8,
		Left:     0.75,
		Right:    0.85,
		Bass:     0.9,
		Mid:      0.6,
		Treble:   0.5,
		Centroid: 0.45,
		Beat:     0.8,
		Silent:   false,
	}
	for i := range active.Bands {
		active.Bands[i] = 0.7
	}

	for _, mode := range AllModes {
		for _, palette := range AllPalettes {
			r := NewRenderer(board, Config{
				Mode:       mode,
				Palette:    palette,
				Brightness: 80,
				IdleDim:    0.0,
				LEDCount:   89, // Node 75 LP reports 89 (84 keys + 5 side)
			})
			frame := r.Render(active, 1.0/30.0)
			if len(frame) != 89*3 {
				t.Fatalf("mode=%s palette=%s: got %d bytes, want %d", mode, palette, len(frame), 89*3)
			}
			nonZero := 0
			for _, b := range frame[:84*3] {
				if b > 0 {
					nonZero++
				}
			}
			if nonZero == 0 {
				t.Fatalf("mode=%s palette=%s rendered all black on active audio", mode, palette)
			}

			// Silence with IdleDim=0 should render black (for stateless modes).
			if mode != ModePulse {
				silent := r.Render(audio.Features{Silent: true}, 1.0/30.0)
				for i, b := range silent {
					if b != 0 {
						t.Fatalf("mode=%s palette=%s: expected 0 at byte %d on silence, got %d", mode, palette, i, b)
					}
				}
			}
		}
	}
}
