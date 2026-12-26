package audio

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

const (
	// DefaultMonitorSource tells PipeWire/PulseAudio's parec to capture the
	// monitor of whichever sink is currently the system default output
	// (automatically tracking speaker/headphone/Bluetooth switches).
	DefaultMonitorSource = "@DEFAULT_MONITOR@"
)

// CaptureConfig configures system audio loopback capture via parec.
type CaptureConfig struct {
	Source      string
	SampleRate  int
	LatencyMs   int
	Sensitivity float64
}

// Capturer continuously captures system audio output and feeds an Analyzer.
type Capturer struct {
	cfg      CaptureConfig
	analyzer *Analyzer

	mu         sync.Mutex
	lastPCM    time.Time
	runningErr error
}

// NewCapturer creates a new PipeWire/PulseAudio monitor capturer.
func NewCapturer(cfg CaptureConfig) *Capturer {
	if cfg.Source == "" {
		cfg.Source = DefaultMonitorSource
	}
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = DefaultSampleRate
	}
	if cfg.LatencyMs <= 0 {
		cfg.LatencyMs = 20
	}
	if cfg.Sensitivity <= 0 {
		cfg.Sensitivity = 1.0
	}
	return &Capturer{
		cfg:      cfg,
		analyzer: NewAnalyzer(cfg.SampleRate, DefaultFFTSize, cfg.Sensitivity),
	}
}

// Start launches `parec` in the background and reads PCM chunks until ctx is canceled.
func (c *Capturer) Start(ctx context.Context) error {
	parecBin, err := exec.LookPath("parec")
	if err != nil {
		return fmt.Errorf("parec not found in PATH (install pulseaudio/pipewire-pulse tools): %w", err)
	}

	args := []string{
		"--format=s16le",
		"--rate=" + strconv.Itoa(c.cfg.SampleRate),
		"--channels=2",
		"--raw",
		"--latency-msec=" + strconv.Itoa(c.cfg.LatencyMs),
		"-d", c.cfg.Source,
	}

	cmd := exec.CommandContext(ctx, parecBin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("parec stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start parec: %w", err)
	}

	go func() {
		defer func() {
			_ = cmd.Wait()
		}()
		// ~10ms stereo s16le chunks at 48kHz = 1920 bytes (480 frames * 4 bytes).
		buf := make([]byte, (c.cfg.SampleRate/100)*4)
		for {
			n, err := io.ReadFull(stdout, buf)
			if n > 0 {
				// Ensure 4-byte stereo s16le alignment.
				aligned := n - (n % 4)
				if aligned > 0 {
					c.mu.Lock()
					c.analyzer.PushStereoS16LE(buf[:aligned])
					c.lastPCM = time.Now()
					c.mu.Unlock()
				}
			}
			if err != nil {
				if ctx.Err() == nil {
					c.mu.Lock()
					c.runningErr = fmt.Errorf("audio capture stopped: %w", err)
					c.mu.Unlock()
				}
				return
			}
		}
	}()

	return nil
}

// Snapshot returns the current analyzed audio features. If the PipeWire monitor
// sink is suspended and has emitted no PCM for >120ms, it smoothly decays to silence.
func (c *Capturer) Snapshot() (Features, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.runningErr != nil {
		return Features{}, c.runningErr
	}
	if c.lastPCM.IsZero() || time.Since(c.lastPCM) > 120*time.Millisecond {
		return c.analyzer.StepSilence(), nil
	}
	return c.analyzer.Analyze(), nil
}
