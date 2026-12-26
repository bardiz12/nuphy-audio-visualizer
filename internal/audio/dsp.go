package audio

import (
	"math"
	"math/cmplx"
)

const (
	DefaultSampleRate = 48000
	DefaultChannels   = 2
	DefaultFFTSize    = 2048
	NumBands          = 16
)

// Features holds the real-time audio analysis snapshot used by visualizers.
type Features struct {
	// Overall & stereo RMS levels normalized to [0, 1].
	Level float64
	Left  float64
	Right float64

	// Aggregate frequency groups normalized to [0, 1].
	Bass   float64 // ~40–250 Hz
	Mid    float64 // ~250–2500 Hz
	Treble float64 // ~2500–14000 Hz

	// 16 log-spaced spectrum bands (40 Hz .. 14 kHz), each in [0, 1].
	Bands [NumBands]float64

	// Spectral centroid in [0, 1] (0 = deep bass, 1 = bright treble).
	Centroid float64

	// Beat pulse in [0, 1] (spikes on bass transients, decays smoothly).
	Beat float64

	// Silent is true when input RMS is below the noise gate.
	Silent bool
}

// Analyzer performs real-time windowed FFT, multi-band spectrum extraction,
// adaptive auto-gain (AGC), smoothing, and beat detection in pure Go.
type Analyzer struct {
	sampleRate  int
	fftSize     int
	sensitivity float64
	noiseGate   float64

	ring    []float64
	ringPos int
	window  []float64
	fftBuf  []complex128

	bandEdges [NumBands + 1]int

	agcPeak       float64
	bassAvg       float64
	beatEnv       float64
	smoothBands   [NumBands]float64
	smoothLevel   float64
	smoothLeft    float64
	smoothRight   float64
	smoothBass    float64
	smoothMid     float64
	smoothTreble  float64
	smoothCentr   float64
	lastLeftRMS   float64
	lastRightRMS  float64
}

// NewAnalyzer creates a pure-Go FFT audio analyzer.
func NewAnalyzer(sampleRate, fftSize int, sensitivity float64) *Analyzer {
	if sampleRate <= 0 {
		sampleRate = DefaultSampleRate
	}
	if fftSize <= 0 || (fftSize&(fftSize-1)) != 0 {
		fftSize = DefaultFFTSize
	}
	if sensitivity <= 0 {
		sensitivity = 1.0
	}

	a := &Analyzer{
		sampleRate:  sampleRate,
		fftSize:     fftSize,
		sensitivity: sensitivity,
		noiseGate:   0.0025,
		ring:        make([]float64, fftSize),
		window:      make([]float64, fftSize),
		fftBuf:      make([]complex128, fftSize),
		agcPeak:     0.05,
	}

	// Precompute Hann window.
	for i := 0; i < fftSize; i++ {
		a.window[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(fftSize-1)))
	}

	// Precompute 16 log-spaced frequency band bin edges from 40 Hz to 14 kHz.
	const minFreq = 40.0
	maxFreq := math.Min(14000.0, float64(sampleRate)*0.45)
	binHz := float64(sampleRate) / float64(fftSize)
	maxBin := fftSize/2 - 1

	for i := 0; i <= NumBands; i++ {
		t := float64(i) / float64(NumBands)
		freq := minFreq * math.Pow(maxFreq/minFreq, t)
		bin := int(math.Round(freq / binHz))
		if bin < 1 {
			bin = 1
		}
		if bin > maxBin {
			bin = maxBin
		}
		if i > 0 && bin <= a.bandEdges[i-1] && a.bandEdges[i-1] < maxBin {
			bin = a.bandEdges[i-1] + 1
		}
		a.bandEdges[i] = bin
	}

	return a
}

// PushStereoS16LE ingests raw interleaved signed 16-bit little-endian stereo PCM bytes.
func (a *Analyzer) PushStereoS16LE(pcm []byte) {
	frames := len(pcm) / 4
	if frames == 0 {
		return
	}
	var sumL, sumR float64
	const inv32768 = 1.0 / 32768.0
	for i := 0; i < frames; i++ {
		off := i * 4
		l := float64(int16(uint16(pcm[off])|uint16(pcm[off+1])<<8)) * inv32768
		r := float64(int16(uint16(pcm[off+2])|uint16(pcm[off+3])<<8)) * inv32768
		sumL += l * l
		sumR += r * r

		mono := 0.5 * (l + r)
		a.ring[a.ringPos] = mono
		a.ringPos++
		if a.ringPos >= a.fftSize {
			a.ringPos = 0
		}
	}
	a.lastLeftRMS = math.Sqrt(sumL / float64(frames))
	a.lastRightRMS = math.Sqrt(sumR / float64(frames))
}

// PushMonoFloat64 ingests mono samples in [-1, 1] (handy for tests and mono sources).
func (a *Analyzer) PushMonoFloat64(samples []float64) {
	if len(samples) == 0 {
		return
	}
	var sum float64
	for _, s := range samples {
		sum += s * s
		a.ring[a.ringPos] = s
		a.ringPos++
		if a.ringPos >= a.fftSize {
			a.ringPos = 0
		}
	}
	rms := math.Sqrt(sum / float64(len(samples)))
	a.lastLeftRMS = rms
	a.lastRightRMS = rms
}

// StepSilence advances the analyzer smoothly toward zero when the audio stream
// is suspended/silent (e.g., PipeWire sink paused).
func (a *Analyzer) StepSilence() Features {
	a.lastLeftRMS = 0
	a.lastRightRMS = 0
	for i := range a.ring {
		a.ring[i] = 0
	}
	return a.Analyze()
}

// Analyze computes the latest audio features from the current ring buffer.
func (a *Analyzer) Analyze() Features {
	rawRMS := math.Sqrt(0.5 * (a.lastLeftRMS*a.lastLeftRMS + a.lastRightRMS*a.lastRightRMS))
	silent := rawRMS < a.noiseGate

	if silent {
		// Smooth decay to zero.
		const decay = 0.80
		a.smoothLevel *= decay
		a.smoothLeft *= decay
		a.smoothRight *= decay
		a.smoothBass *= decay
		a.smoothMid *= decay
		a.smoothTreble *= decay
		a.beatEnv *= 0.75
		for i := range a.smoothBands {
			a.smoothBands[i] *= decay
			if a.smoothBands[i] < 0.005 {
				a.smoothBands[i] = 0
			}
		}
		if a.smoothLevel < 0.005 {
			a.smoothLevel = 0
			a.smoothLeft = 0
			a.smoothRight = 0
			a.smoothBass = 0
			a.smoothMid = 0
			a.smoothTreble = 0
			a.beatEnv = 0
		}
		return Features{
			Level:    a.smoothLevel,
			Left:     a.smoothLeft,
			Right:    a.smoothRight,
			Bass:     a.smoothBass,
			Mid:      a.smoothMid,
			Treble:   a.smoothTreble,
			Bands:    a.smoothBands,
			Centroid: a.smoothCentr,
			Beat:     a.beatEnv,
			Silent:   a.smoothLevel == 0,
		}
	}

	// Copy ring buffer in chronological order with Hann window.
	n := a.fftSize
	for i := 0; i < n; i++ {
		idx := (a.ringPos + i) % n
		a.fftBuf[i] = complex(a.ring[idx]*a.window[i], 0)
	}
	fftInPlace(a.fftBuf)

	// Extract 16 log-spaced band magnitudes with gentle high-frequency compensation.
	var rawBands [NumBands]float64
	normFactor := 2.0 / float64(n)
	maxBand := 0.0
	var weightedSum, totalMag float64

	for b := 0; b < NumBands; b++ {
		lo := a.bandEdges[b]
		hi := a.bandEdges[b+1]
		if hi <= lo {
			hi = lo + 1
		}
		if hi > n/2 {
			hi = n / 2
		}
		var sumSq float64
		count := 0
		for k := lo; k < hi; k++ {
			mag := cmplx.Abs(a.fftBuf[k]) * normFactor
			sumSq += mag * mag
			count++
		}
		if count == 0 {
			continue
		}
		bandRMS := math.Sqrt(sumSq / float64(count))
		// Perceptual tilt: treble has lower natural energy than bass in music.
		tilt := 1.0 + 1.8*(float64(b)/float64(NumBands-1))
		val := bandRMS * tilt
		rawBands[b] = val
		if val > maxBand {
			maxBand = val
		}
		weightedSum += float64(b) * val
		totalMag += val
	}

	// Adaptive AGC: fast attack, slow release with a sensible noise floor.
	targetPeak := math.Max(maxBand, rawRMS*0.85)
	if targetPeak > a.agcPeak {
		a.agcPeak = a.agcPeak*0.65 + targetPeak*0.35
	} else {
		a.agcPeak = math.Max(0.02, a.agcPeak*0.992)
	}

	gain := a.sensitivity / math.Max(a.agcPeak, 0.02)

	// Normalize bands with soft log-like compression for pleasant visual response.
	for b := 0; b < NumBands; b++ {
		norm := clamp01(math.Pow(clamp01(rawBands[b]*gain), 0.78))
		if norm > a.smoothBands[b] {
			a.smoothBands[b] = a.smoothBands[b]*0.35 + norm*0.65 // snappy attack
		} else {
			a.smoothBands[b] = a.smoothBands[b]*0.72 + norm*0.28 // smooth decay
		}
	}

	// Compute Bass (bands 0..3), Mid (bands 4..10), Treble (bands 11..15).
	bass := meanSlice(a.smoothBands[0:4])
	mid := meanSlice(a.smoothBands[4:11])
	treble := meanSlice(a.smoothBands[11:16])

	// Normalize stereo RMS against AGC peak.
	lvl := clamp01(rawRMS * gain * 1.1)
	left := clamp01(a.lastLeftRMS * gain * 1.1)
	right := clamp01(a.lastRightRMS * gain * 1.1)

	a.smoothLevel = smoothStep(a.smoothLevel, lvl, 0.55, 0.25)
	a.smoothLeft = smoothStep(a.smoothLeft, left, 0.55, 0.25)
	a.smoothRight = smoothStep(a.smoothRight, right, 0.55, 0.25)
	a.smoothBass = smoothStep(a.smoothBass, bass, 0.65, 0.28)
	a.smoothMid = smoothStep(a.smoothMid, mid, 0.55, 0.25)
	a.smoothTreble = smoothStep(a.smoothTreble, treble, 0.55, 0.25)

	// Spectral centroid in [0, 1].
	if totalMag > 1e-9 {
		centr := clamp01((weightedSum / totalMag) / float64(NumBands-1))
		a.smoothCentr = a.smoothCentr*0.80 + centr*0.20
	}

	// Beat onset detector: spike when bass exceeds rolling average by >30%.
	a.bassAvg = a.bassAvg*0.90 + bass*0.10
	if bass > 0.22 && bass > a.bassAvg*1.28 {
		strength := clamp01((bass - a.bassAvg) * 3.0)
		if strength > a.beatEnv {
			a.beatEnv = strength
		}
	} else {
		a.beatEnv *= 0.82
		if a.beatEnv < 0.01 {
			a.beatEnv = 0
		}
	}

	return Features{
		Level:    a.smoothLevel,
		Left:     a.smoothLeft,
		Right:    a.smoothRight,
		Bass:     a.smoothBass,
		Mid:      a.smoothMid,
		Treble:   a.smoothTreble,
		Bands:    a.smoothBands,
		Centroid: a.smoothCentr,
		Beat:     a.beatEnv,
		Silent:   false,
	}
}

// fftInPlace computes an in-place iterative Cooley-Tukey Radix-2 FFT.
// len(a) must be a power of 2.
func fftInPlace(a []complex128) {
	n := len(a)
	if n <= 1 {
		return
	}

	// Bit-reversal permutation.
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			a[i], a[j] = a[j], a[i]
		}
	}

	// Butterfly passes.
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		angle := -2.0 * math.Pi / float64(size)
		wStep := complex(math.Cos(angle), math.Sin(angle))
		for start := 0; start < n; start += size {
			w := complex(1, 0)
			for k := 0; k < half; k++ {
				u := a[start+k]
				v := a[start+k+half] * w
				a[start+k] = u + v
				a[start+k+half] = u - v
				w *= wStep
			}
		}
	}
}

func meanSlice(s []float64) float64 {
	if len(s) == 0 {
		return 0
	}
	var sum float64
	for _, v := range s {
		sum += v
	}
	return sum / float64(len(s))
}

func smoothStep(prev, cur, attack, release float64) float64 {
	if cur > prev {
		return prev*(1-attack) + cur*attack
	}
	return prev*(1-release) + cur*release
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
