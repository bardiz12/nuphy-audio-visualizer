package bridge

import (
	"bytes"
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/nuphy"
)

type fakeController struct {
	mu       sync.Mutex
	armed    bool
	restored bool
	lastRGB  []byte
	paintCh  chan []byte
}

func (f *fakeController) LEDCount() int           { return 84 }
func (f *fakeController) Firmware() []byte        { return []byte{10, 0, 1, 0xAA, 6, 0, 0, 0} }
func (f *fakeController) FirmwareVersion() string { return "1.0.10.6" }
func (f *fakeController) ProductName() string     { return "NuPhy Node 75 LP" }
func (f *fakeController) ProductID() uint16       { return 0x1030 }
func (f *fakeController) Close() error            { return nil }

func (f *fakeController) Arm() error {
	f.mu.Lock()
	f.armed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeController) Paint(rgb []byte) error {
	cp := append([]byte(nil), rgb...)
	f.mu.Lock()
	f.lastRGB = cp
	f.mu.Unlock()
	select {
	case f.paintCh <- cp:
	default:
	}
	return nil
}

func (f *fakeController) Restore() error {
	f.mu.Lock()
	f.restored = true
	f.mu.Unlock()
	return nil
}

func (f *fakeController) ReadColors() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastRGB == nil {
		return make([]byte, 84*3), nil
	}
	return append([]byte(nil), f.lastRGB...), nil
}

func TestBridgeServerAndClient(t *testing.T) {
	fake := &fakeController{paintCh: make(chan []byte, 4)}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := NewServer(Config{
		Opener: func() (nuphy.Controller, error) {
			return fake, nil
		},
		RetryInterval: 50 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx, ln)
	}()

	// Wait briefly for initial opener call.
	time.Sleep(40 * time.Millisecond)

	client, err := Dial("ws://"+ln.Addr().String(), 2*time.Second)
	if err != nil {
		cancel()
		t.Fatalf("Dial bridge: %v", err)
	}
	defer client.Close()

	if client.LEDCount() != 84 || client.FirmwareVersion() != "1.0.10.6" {
		t.Fatalf("unexpected hello metadata: leds=%d fw=%q", client.LEDCount(), client.FirmwareVersion())
	}

	if err := client.Arm(); err != nil {
		t.Fatalf("Arm via bridge: %v", err)
	}

	frame := make([]byte, 84*3)
	frame[0], frame[1], frame[2] = 10, 200, 50
	if err := client.Paint(frame); err != nil {
		t.Fatalf("Paint via bridge: %v", err)
	}

	select {
	case got := <-fake.paintCh:
		if !bytes.Equal(got, frame) {
			t.Fatalf("painted RGB mismatch")
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for bridge to paint frame")
	}

	colors, err := client.ReadColors()
	if err != nil {
		t.Fatalf("ReadColors via bridge: %v", err)
	}
	if !bytes.Equal(colors, frame) {
		t.Fatalf("ReadColors mismatch")
	}

	if err := client.Restore(); err != nil {
		t.Fatalf("Restore via bridge: %v", err)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("server exit error: %v", err)
	}

	fake.mu.Lock()
	restored := fake.restored
	fake.mu.Unlock()
	if !restored {
		t.Fatalf("expected keyboard to be restored on shutdown")
	}
}
