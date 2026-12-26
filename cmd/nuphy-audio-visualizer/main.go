package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/audio"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/bridge"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/hidraw"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/layout"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/nuphy"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/visualizer"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(0)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	var err error
	switch cmd {
	case "run":
		err = cmdRun(args)
	case "bridge":
		err = cmdBridge(args)
	case "probe":
		err = cmdProbe(args)
	case "list":
		err = cmdList(args)
	case "restore":
		err = cmdRestore(args)
	case "test-pattern":
		err = cmdTestPattern(args)
	case "version", "-v", "--version":
		fmt.Printf("nuphy-audio-visualizer %s\n", version)
		return
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", cmd)
		printUsage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`nuphy-audio-visualizer %s — Go HID bridge & PipeWire audio-reactive backlight for NuPhy S4 keyboards

Usage:
  nuphy-audio-visualizer <command> [flags]

Commands:
  run           Run live audio-reactive backlight visualizer (direct HID or --via-bridge)
  bridge        Start localhost WebSocket HID bridge (default ws://127.0.0.1:6645)
  probe         Read-only diagnostic (A1 firmware, session key, D1 LED count, D5 state)
  list          List detected NuPhy /dev/hidraw* interfaces
  restore       Restore original keyboard lighting from saved backup
  test-pattern  Briefly paint a rainbow test pattern (safe RAM-only) and restore
  version       Print version

Run 'nuphy-audio-visualizer <command> -h' for command-specific flags.
`, version)
}

func parseHexPID(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	s = strings.TrimPrefix(strings.ToLower(s), "0x")
	v, err := strconv.ParseUint(s, 16, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid hex PID %q: %w", s, err)
	}
	return uint16(v), nil
}

func openDevice(path, pidHex string) (*nuphy.Device, error) {
	if path != "" {
		return nuphy.OpenPath(path)
	}
	pid, err := parseHexPID(pidHex)
	if err != nil {
		return nil, err
	}
	return nuphy.OpenAuto(pid)
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	all := fs.Bool("all", false, "include non-NuPhy hidraw devices")
	_ = fs.Parse(args)

	var vid uint16 = hidraw.NuPhyVendorID
	if *all {
		vid = 0
	}
	devs, err := hidraw.Enumerate(vid)
	if err != nil {
		return err
	}
	if len(devs) == 0 {
		fmt.Println("No matching /dev/hidraw* devices found.")
		return nil
	}

	for _, d := range devs {
		role := "other"
		if d.IsControlInterface() {
			if d.IsDongleOrUpgrader() {
				role = "dongle/upgrader-control (unsupported for live RGB)"
			} else {
				role = "CONTROL (wired RGB ready)"
			}
		}
		fmt.Printf("%-14s  VID=%04X PID=%04X  page=0x%04X usage=0x%04X  in=%2d out=%2d  %-24s  [%s]\n",
			d.Path, d.VendorID, d.ProductID,
			d.Descriptor.UsagePage, d.Descriptor.Usage,
			d.Descriptor.InputBytes, d.Descriptor.OutputBytes,
			d.Name, role)
	}
	return nil
}

func cmdProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	path := fs.String("path", "", "explicit /dev/hidraw* path")
	pid := fs.String("pid", "", "hex USB product ID (e.g. 1030)")
	readRGB := fs.Bool("colors", false, "also read back current D2 RGB table")
	_ = fs.Parse(args)

	dev, err := openDevice(*path, *pid)
	if err != nil {
		return err
	}
	defer dev.Close()

	state, err := dev.ReadState()
	if err != nil {
		return err
	}

	board := layout.ForDevice(dev.ProductID(), dev.LEDCount())
	fmt.Printf("Device:        %s (%s)\n", dev.ProductName(), dev.DevicePath())
	fmt.Printf("USB ID:        %04X:%04X\n", hidraw.NuPhyVendorID, dev.ProductID())
	fmt.Printf("Firmware:      %s (raw: %s)\n", dev.FirmwareVersion(), strings.ToUpper(dev.FirmwareHex()))
	fmt.Printf("Profile:       %s (handle=%d)\n", dev.ProfileName(), dev.Profile())
	fmt.Printf("Session Key:   0x%02X\n", dev.Key())
	fmt.Printf("LED Count:     %d total / %d keys (layout: %s, RGB ceiling: %d)\n",
		dev.LEDCount(), dev.KeyLEDCount(), board.Name, dev.RGBCeiling())
	fmt.Printf("D5 State (%dB): %s\n", len(state), strings.ToUpper(hex.EncodeToString(state)))
	if len(state) >= 9 {
		fmt.Printf("  Effect=%d  Brightness=%d%%  Speed=%d  Dir=%d  CustomRGB=%d  ColorIdx=%d  RGB=(%d,%d,%d)\n",
			state[0], state[1], state[2], state[3], state[4], state[5], state[6], state[7], state[8])
	}

	if *readRGB {
		rgb, err := dev.ReadColors()
		if err != nil {
			return err
		}
		fmt.Printf("D2 Colors:     %d bytes (first 5 LEDs:", len(rgb))
		for i := 0; i < 5 && i*3+2 < len(rgb); i++ {
			fmt.Printf(" #%d=(%d,%d,%d)", i, rgb[3*i], rgb[3*i+1], rgb[3*i+2])
		}
		fmt.Println(")")
	}
	return nil
}

func cmdRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	path := fs.String("path", "", "explicit /dev/hidraw* path")
	pid := fs.String("pid", "", "hex USB product ID (e.g. 1030)")
	fallbackEffect := fs.Int("effect", -1, "force specific effect index if no backup file exists (e.g. 6)")
	_ = fs.Parse(args)

	dev, err := openDevice(*path, *pid)
	if err != nil {
		return err
	}
	defer dev.Close()

	if *fallbackEffect >= 0 {
		state, err := dev.ReadState()
		if err != nil {
			return err
		}
		state[0] = byte(*fallbackEffect)
		if err := dev.WriteState(state); err != nil {
			return err
		}
		fmt.Printf("Set keyboard lighting effect to %d.\n", *fallbackEffect)
		return nil
	}

	if err := dev.Restore(); err != nil {
		return err
	}
	state, err := dev.ReadState()
	if err == nil && len(state) >= 2 {
		fmt.Printf("Restored lighting state (effect=%d, brightness=%d%%).\n", state[0], state[1])
	} else {
		fmt.Println("Restored lighting state.")
	}
	return nil
}

func cmdBridge(args []string) error {
	fs := flag.NewFlagSet("bridge", flag.ExitOnError)
	addr := fs.String("addr", envOrDefault("NUPHY_BRIDGE_ADDR", bridge.DefaultAddr), "listen address (host:port)")
	path := fs.String("path", "", "explicit /dev/hidraw* path")
	pid := fs.String("pid", os.Getenv("NUPHY_BRIDGE_PID"), "hex USB product ID (e.g. 1030)")
	_ = fs.Parse(args)

	if portEnv := os.Getenv("NUPHY_BRIDGE_PORT"); portEnv != "" && *addr == bridge.DefaultAddr {
		*addr = "127.0.0.1:" + portEnv
	}

	logger := log.New(os.Stdout, "[bridge] ", log.LstdFlags)
	srv := bridge.NewServer(bridge.Config{
		Addr:   *addr,
		Logger: logger,
		Opener: func() (nuphy.Controller, error) {
			return openDevice(*path, *pid)
		},
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	return srv.Run(ctx)
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	modeStr := fs.String("mode", string(visualizer.ModeAmbient), "visualizer mode: ambient, spectrum, pulse, vu, wave")
	paletteStr := fs.String("palette", string(visualizer.PaletteNeon), "color palette: neon, fire, ocean, cyber, mono")
	fps := fs.Int("fps", 30, "target frames per second (10..60)")
	brightness := fs.Int("brightness", 80, "software brightness cap in percent (1..100)")
	sensitivity := fs.Float64("sensitivity", 1.0, "audio gain multiplier (e.g. 0.5..3.0)")
	idleDim := fs.Float64("idle-dim", 0.08, "resting glow level when silent (0.0=off .. 0.35)")
	source := fs.String("source", audio.DefaultMonitorSource, "PipeWire/PulseAudio monitor source")
	viaBridge := fs.String("via-bridge", "", "connect to WebSocket bridge URL instead of direct HID (e.g. ws://127.0.0.1:6645)")
	path := fs.String("path", "", "explicit /dev/hidraw* path (direct mode)")
	pid := fs.String("pid", "", "hex USB product ID (e.g. 1030)")
	_ = fs.Parse(args)

	mode, err := visualizer.ParseMode(*modeStr)
	if err != nil {
		return err
	}
	palette, err := visualizer.ParsePalette(*paletteStr)
	if err != nil {
		return err
	}
	if *fps < 5 {
		*fps = 5
	}
	if *fps > 60 {
		*fps = 60
	}

	var ctrl nuphy.Controller
	if *viaBridge != "" {
		ctrl, err = bridge.Dial(*viaBridge, 5*time.Second)
		if err != nil {
			return fmt.Errorf("connect to bridge %s: %w", *viaBridge, err)
		}
		fmt.Printf("Connected via bridge %s -> %s (%d LEDs, fw %s)\n",
			*viaBridge, ctrl.ProductName(), ctrl.LEDCount(), ctrl.FirmwareVersion())
	} else {
		dev, err := openDevice(*path, *pid)
		if err != nil {
			return err
		}
		ctrl = dev
		fmt.Printf("Connected directly to %s (%s, %d LEDs, fw %s)\n",
			dev.ProductName(), dev.DevicePath(), dev.LEDCount(), dev.FirmwareVersion())
	}
	defer ctrl.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	capturer := audio.NewCapturer(audio.CaptureConfig{
		Source:      *source,
		SampleRate:  audio.DefaultSampleRate,
		LatencyMs:   20,
		Sensitivity: *sensitivity,
	})
	if err := capturer.Start(ctx); err != nil {
		return err
	}

	if err := ctrl.Arm(); err != nil {
		return err
	}
	defer func() {
		fmt.Println("\nRestoring original keyboard lighting...")
		if err := ctrl.Restore(); err != nil {
			fmt.Fprintf(os.Stderr, "warning: restore failed: %v\n", err)
		}
	}()

	board := layout.ForDevice(ctrl.ProductID(), ctrl.LEDCount())
	renderer := visualizer.NewRenderer(board, visualizer.Config{
		Mode:       mode,
		Palette:    palette,
		Brightness: *brightness,
		IdleDim:    *idleDim,
		LEDCount:   ctrl.LEDCount(),
	})

	fmt.Printf("Running mode=%s palette=%s fps=%d brightness=%d%% source=%s (Ctrl+C to stop & restore)\n",
		mode, palette, *fps, *brightness, *source)

	framePeriod := time.Second / time.Duration(*fps)
	ticker := time.NewTicker(framePeriod)
	defer ticker.Stop()

	lastTick := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			dt := now.Sub(lastTick).Seconds()
			lastTick = now

			features, err := capturer.Snapshot()
			if err != nil {
				return err
			}
			frame := renderer.Render(features, dt)
			if err := ctrl.Paint(frame); err != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return nil
				}
				return fmt.Errorf("paint frame: %w", err)
			}
		}
	}
}

func cmdTestPattern(args []string) error {
	fs := flag.NewFlagSet("test-pattern", flag.ExitOnError)
	path := fs.String("path", "", "explicit /dev/hidraw* path")
	pid := fs.String("pid", "", "hex USB product ID (e.g. 1030)")
	duration := fs.Duration("duration", 2*time.Second, "how long to show test pattern before restoring")
	brightness := fs.Int("brightness", 70, "brightness percent (1..100)")
	_ = fs.Parse(args)

	dev, err := openDevice(*path, *pid)
	if err != nil {
		return err
	}
	defer dev.Close()

	fmt.Printf("Arming %s (%d LEDs, fw %s) for %s test pattern...\n",
		dev.ProductName(), dev.LEDCount(), dev.FirmwareVersion(), *duration)
	if err := dev.Arm(); err != nil {
		return err
	}
	defer func() {
		if err := dev.Restore(); err != nil {
			fmt.Fprintf(os.Stderr, "warning: restore failed: %v\n", err)
		} else {
			fmt.Println("Restored original keyboard lighting.")
		}
	}()

	board := layout.ForDevice(dev.ProductID(), dev.LEDCount())
	renderer := visualizer.NewRenderer(board, visualizer.Config{
		Mode:       visualizer.ModeWave,
		Palette:    visualizer.PaletteNeon,
		Brightness: *brightness,
		IdleDim:    0.1,
		LEDCount:   dev.LEDCount(),
	})

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	end := time.After(*duration)
	ticker := time.NewTicker(time.Second / 25)
	defer ticker.Stop()

	synth := audio.Features{
		Level:    0.85,
		Bass:     0.8,
		Mid:      0.7,
		Treble:   0.6,
		Centroid: 0.5,
	}
	for i := range synth.Bands {
		synth.Bands[i] = 0.75
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-end:
			return nil
		case <-ticker.C:
			frame := renderer.Render(synth, 1.0/25.0)
			if err := dev.Paint(frame); err != nil {
				return err
			}
		}
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
