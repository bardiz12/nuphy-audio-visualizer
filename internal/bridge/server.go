package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/nuphy"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/ws"
)

const (
	// DefaultAddr matches NuPhy VID 0x19F5 (6645) on localhost, compatible with
	// ShallowRed/nuphy-leds WebSocket bridge clients.
	DefaultAddr = "127.0.0.1:6645"
)

// Opener opens a NuPhy keyboard controller (injected for testing or USB auto-discovery).
type Opener func() (nuphy.Controller, error)

// Server exposes a wired NuPhy keyboard over a localhost WebSocket bridge.
//
// Wire protocol (compatible with ShallowRed/nuphy-leds):
//   - Server -> Client on connect / reconnect / disconnect:
//     {"event":"hello","connected":true,"ledCount":84,"firmware":[...],"firmwareVersion":"1.0.10.6","productName":"...","productId":4144}
//   - Client -> Server JSON ops:
//     {"op":"arm"}     -> {"event":"armed"}
//     {"op":"restore"} -> {"event":"restored"}
//     {"op":"colors"}  -> {"event":"colors","rgb":[...]}
//   - Client -> Server Binary frames:
//     raw RGB bytes (3 * ledCount) painted to volatile RAM via 0xD8 (latest-frame-wins).
type Server struct {
	addr          string
	opener        Opener
	retryInterval time.Duration
	logger        *log.Logger

	mu          sync.Mutex
	dev         nuphy.Controller
	clients     map[*ws.Conn]struct{}
	latestFrame []byte
	paintNotify chan struct{}
}

// Config configures a Bridge Server.
type Config struct {
	Addr          string
	Opener        Opener
	RetryInterval time.Duration
	Logger        *log.Logger
}

// NewServer creates a new WebSocket HID bridge server.
func NewServer(cfg Config) *Server {
	if cfg.Addr == "" {
		cfg.Addr = DefaultAddr
	}
	if cfg.RetryInterval <= 0 {
		cfg.RetryInterval = 3 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(io.Discard, "", 0)
	}
	return &Server{
		addr:          cfg.Addr,
		opener:        cfg.Opener,
		retryInterval: cfg.RetryInterval,
		logger:        cfg.Logger,
		clients:       make(map[*ws.Conn]struct{}),
		paintNotify:   make(chan struct{}, 1),
	}
}

// Run starts the localhost WebSocket server and keyboard reconnect loop,
// blocking until ctx is canceled. On shutdown it restores the keyboard state.
func (s *Server) Run(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.addr, err)
	}
	return s.Serve(ctx, ln)
}

// Serve runs the bridge on an existing net.Listener (useful in tests with :0).
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleWS)
	mux.HandleFunc("/health", s.handleHealth)

	httpSrv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		s.keepConnectedLoop(ctx)
	}()
	go func() {
		defer wg.Done()
		s.paintWorker(ctx)
	}()

	errCh := make(chan error, 1)
	go func() {
		s.logger.Printf("bridge listening on ws://%s", ln.Addr().String())
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errCh:
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)

	// Close all active client sockets so handler goroutines unwind.
	s.mu.Lock()
	for c := range s.clients {
		_ = c.Close()
	}
	dev := s.dev
	s.dev = nil
	s.mu.Unlock()

	if dev != nil {
		s.logger.Printf("restoring keyboard lighting state...")
		if err := dev.Restore(); err != nil {
			s.logger.Printf("warning: restore failed: %v", err)
		}
		_ = dev.Close()
	}

	wg.Wait()
	return serveErr
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(s.helloJSON())
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.clients, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()

	s.mu.Lock()
	s.clients[conn] = struct{}{}
	s.mu.Unlock()

	if err := conn.WriteText(s.helloJSON()); err != nil {
		return
	}

	for {
		op, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if op == ws.OpBinary {
			s.enqueueFrame(payload)
			continue
		}
		if op == ws.OpText {
			s.handleTextOp(conn, payload)
		}
	}
}

func (s *Server) enqueueFrame(frame []byte) {
	cp := make([]byte, len(frame))
	copy(cp, frame)
	s.mu.Lock()
	s.latestFrame = cp
	s.mu.Unlock()

	select {
	case s.paintNotify <- struct{}{}:
	default:
	}
}

func (s *Server) paintWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.paintNotify:
			for {
				s.mu.Lock()
				frame := s.latestFrame
				s.latestFrame = nil
				dev := s.dev
				s.mu.Unlock()

				if frame == nil || dev == nil {
					break
				}
				if err := dev.Paint(frame); err != nil {
					s.logger.Printf("paint error (dropping keyboard): %v", err)
					s.dropKeyboard(dev)
					break
				}
			}
		}
	}
}

type clientOp struct {
	Op string `json:"op"`
}

func (s *Server) handleTextOp(conn *ws.Conn, raw []byte) {
	var req clientOp
	if err := json.Unmarshal(raw, &req); err != nil || req.Op == "" {
		return
	}

	s.mu.Lock()
	dev := s.dev
	s.mu.Unlock()

	if dev == nil {
		s.sendJSON(conn, map[string]any{
			"event":   "error",
			"op":      req.Op,
			"message": "keyboard disconnected",
		})
		return
	}

	switch req.Op {
	case "arm":
		if err := dev.Arm(); err != nil {
			s.sendJSON(conn, map[string]any{"event": "error", "op": req.Op, "message": err.Error()})
			s.dropKeyboard(dev)
			return
		}
		s.sendJSON(conn, map[string]any{"event": "armed"})
	case "restore":
		if err := dev.Restore(); err != nil {
			s.sendJSON(conn, map[string]any{"event": "error", "op": req.Op, "message": err.Error()})
			return
		}
		s.sendJSON(conn, map[string]any{"event": "restored"})
	case "colors":
		rgb, err := dev.ReadColors()
		if err != nil {
			s.sendJSON(conn, map[string]any{"event": "error", "op": req.Op, "message": err.Error()})
			return
		}
		ints := make([]int, len(rgb))
		for i, b := range rgb {
			ints[i] = int(b)
		}
		s.sendJSON(conn, map[string]any{"event": "colors", "rgb": ints})
	default:
		s.sendJSON(conn, map[string]any{"event": "error", "op": req.Op, "message": "unknown op"})
	}
}

func (s *Server) keepConnectedLoop(ctx context.Context) {
	s.tryConnect()
	ticker := time.NewTicker(s.retryInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tryConnect()
		}
	}
}

func (s *Server) tryConnect() {
	s.mu.Lock()
	hasDev := s.dev != nil
	s.mu.Unlock()
	if hasDev || s.opener == nil {
		return
	}

	dev, err := s.opener()
	if err != nil {
		s.logger.Printf("waiting for keyboard: %v", err)
		return
	}

	s.mu.Lock()
	s.dev = dev
	s.mu.Unlock()

	s.logger.Printf("keyboard connected: %s (PID 0x%04X, %d LEDs, fw %s)",
		dev.ProductName(), dev.ProductID(), dev.LEDCount(), dev.FirmwareVersion())
	s.broadcast(s.helloJSON())
}

func (s *Server) dropKeyboard(target nuphy.Controller) {
	s.mu.Lock()
	if s.dev != target {
		s.mu.Unlock()
		return
	}
	s.dev = nil
	s.latestFrame = nil
	s.mu.Unlock()

	_ = target.Close()
	s.broadcast(s.helloJSON())
}

func (s *Server) helloJSON() []byte {
	s.mu.Lock()
	dev := s.dev
	s.mu.Unlock()

	msg := HelloEvent{
		Event:     "hello",
		Connected: dev != nil,
		Firmware:  []int{},
	}
	if dev != nil {
		msg.LEDCount = dev.LEDCount()
		msg.FirmwareVersion = dev.FirmwareVersion()
		msg.ProductName = dev.ProductName()
		msg.ProductID = dev.ProductID()
		fw := dev.Firmware()
		msg.Firmware = make([]int, len(fw))
		for i, b := range fw {
			msg.Firmware[i] = int(b)
		}
	}
	raw, _ := json.Marshal(msg)
	return raw
}

func (s *Server) broadcast(msg []byte) {
	s.mu.Lock()
	conns := make([]*ws.Conn, 0, len(s.clients))
	for c := range s.clients {
		conns = append(conns, c)
	}
	s.mu.Unlock()

	for _, c := range conns {
		_ = c.WriteText(msg)
	}
}

func (s *Server) sendJSON(conn *ws.Conn, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = conn.WriteText(raw)
}

// HelloEvent is sent by the bridge upon client connection and keyboard state changes.
type HelloEvent struct {
	Event           string `json:"event"`
	Connected       bool   `json:"connected"`
	LEDCount        int    `json:"ledCount"`
	Firmware        []int  `json:"firmware"`
	FirmwareVersion string `json:"firmwareVersion,omitempty"`
	ProductName     string `json:"productName,omitempty"`
	ProductID       uint16 `json:"productId,omitempty"`
}
