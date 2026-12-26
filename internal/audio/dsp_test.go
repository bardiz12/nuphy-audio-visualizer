package audio

import (
	"math"
	"testing"
)

func TestAnalyzer_FrequencySeparation(t *testing.T) {
	// Pure 100 Hz bass sine wave should dominate Bass over Treble.
	bassAnalyzer := NewAnalyzer(48000, 2048, 1.0)
	samples := make([]float64, 2048)
	for i := range samples {
		samples[i] = 0.6 * math.Sin(2*math.Pi*100.0*float64(i)/48000.0)
	}
	bassAnalyzer.PushMonoFloat64(samples)
	fBass := bassAnalyzer.Analyze()
	if fBass.Silent {
		t.Fatalf("expected non-silent bass features")
	}
	if fBass.Bass <= fBass.Treble*3 {
		t.Fatalf("100 Hz sine should strongly favor bass: bass=%.3f treble=%.3f", fBass.Bass, fBass.Treble)
	}

	// Pure 6000 Hz treble sine wave should dominate Treble over Bass.
	trebleAnalyzer := NewAnalyzer(48000, 2048, 1.0)
	for i := range samples {
		samples[i] = 0.6 * math.Sin(2*math.Pi*6000.0*float64(i)/48000.0)
	}
	trebleAnalyzer.PushMonoFloat64(samples)
	fTreble := trebleAnalyzer.Analyze()
	if fTreble.Treble <= fTreble.Bass*3 {
		t.Fatalf("6000 Hz sine should strongly favor treble: treble=%.3f bass=%.3f", fTreble.Treble, fTreble.Bass)
	}
	if fTreble.Centroid <= fBass.Centroid {
		t.Fatalf("6000 Hz centroid (%.3f) should exceed 100 Hz centroid (%.3f)", fTreble.Centroid, fBass.Centroid)
	}
}

func TestAnalyzer_SilenceDecay(t *testing.T) {
	a := NewAnalyzer(48000, 2048, 1.0)
	samples := make([]float64, 2048)
	for i := range samples {
		samples[i] = 0.5 * math.Sin(2*math.Pi*440.0*float64(i)/48000.0)
	}
	a.PushMonoFloat64(samples)
	if a.Analyze().Silent {
		t.Fatalf("expected active audio")
	}

	var f Features
	for i := 0; i < 40; i++ {
		f = a.StepSilence()
	}
	if !f.Silent || f.Level != 0 {
		t.Fatalf("expected silence after decay, got silent=%v level=%.4f", f.Silent, f.Level)
	}
}
