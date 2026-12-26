package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/bardiz12/nuphy-audio-visualizer/internal/nuphy"
	"github.com/bardiz12/nuphy-audio-visualizer/internal/ws"
)

// Client talks to a running NuPhy WebSocket bridge (ws://127.0.0.1:6645) and
// implements nuphy.Controller so the visualizer works identically direct or via bridge.
type Client struct {
	conn *ws.Conn

	mu              sync.Mutex
	ledCount        int
	firmware        []byte
	firmwareVersion string
	productName     string
	productID       uint16

	eventCh chan bridgeEvent
	doneCh  chan struct{}
	readErr error
}

type bridgeEvent struct {
	Event           string `json:"event"`
	Op              string `json:"op,omitempty"`
	Message         string `json:"message,omitempty"`
	Connected       bool   `json:"connected,omitempty"`
	LEDCount        int    `json:"ledCount,omitempty"`
	Firmware        []int  `json:"firmware,omitempty"`
	FirmwareVersion string `json:"firmwareVersion,omitempty"`
	ProductName     string `json:"productName,omitempty"`
	ProductID       uint16 `json:"productId,omitempty"`
	RGB             []int  `json:"rgb,omitempty"`
}

// Dial connects to a running bridge server and waits for its initial hello event.
func Dial(wsURL string, timeout time.Duration) (*Client, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	conn, err := ws.Dial(wsURL, timeout)
	if err != nil {
		return nil, err
	}

	c := &Client{
		conn:    conn,
		eventCh: make(chan bridgeEvent, 16),
		doneCh:  make(chan struct{}),
	}
	go c.readLoop()

	ev, err := c.waitForEvent("hello", timeout)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("bridge hello: %w", err)
	}
	if !ev.Connected {
		_ = c.Close()
		return nil, errors.New("bridge is running, but no NuPhy keyboard is connected")
	}
	c.applyHello(ev)
	return c, nil
}

func (c *Client) readLoop() {
	defer close(c.doneCh)
	for {
		op, data, err := c.conn.ReadMessage()
		if err != nil {
			c.mu.Lock()
			c.readErr = err
			c.mu.Unlock()
			return
		}
		if op != ws.OpText {
			continue
		}
		var ev bridgeEvent
		if err := json.Unmarshal(data, &ev); err != nil {
			continue
		}
		if ev.Event == "hello" {
			c.applyHello(ev)
		}
		select {
		case c.eventCh <- ev:
		default:
		}
	}
}

func (c *Client) applyHello(ev bridgeEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ledCount = ev.LEDCount
	c.firmwareVersion = ev.FirmwareVersion
	c.productName = ev.ProductName
	c.productID = ev.ProductID
	c.firmware = make([]byte, len(ev.Firmware))
	for i, v := range ev.Firmware {
		c.firmware[i] = byte(v)
	}
	if c.firmwareVersion == "" && len(c.firmware) > 0 {
		c.firmwareVersion = nuphy.FormatFirmware(c.firmware)
	}
}

func (c *Client) waitForEvent(want string, timeout time.Duration) (bridgeEvent, error) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case ev := <-c.eventCh:
			if ev.Event == "error" {
				return ev, fmt.Errorf("bridge %s error: %s", ev.Op, ev.Message)
			}
			if ev.Event == want {
				return ev, nil
			}
		case <-c.doneCh:
			c.mu.Lock()
			err := c.readErr
			c.mu.Unlock()
			if err == nil {
				err = errors.New("bridge connection closed")
			}
			return bridgeEvent{}, err
		case <-timer.C:
			return bridgeEvent{}, fmt.Errorf("timed out waiting for %q event from bridge", want)
		}
	}
}

func (c *Client) LEDCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ledCount
}

func (c *Client) Firmware() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]byte, len(c.firmware))
	copy(out, c.firmware)
	return out
}

func (c *Client) FirmwareVersion() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.firmwareVersion
}

func (c *Client) ProductName() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.productName
}

func (c *Client) ProductID() uint16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.productID
}

func (c *Client) Arm() error {
	if err := c.conn.WriteText([]byte(`{"op":"arm"}`)); err != nil {
		return err
	}
	_, err := c.waitForEvent("armed", 5*time.Second)
	return err
}

func (c *Client) Paint(rgb []byte) error {
	return c.conn.WriteBinary(rgb)
}

func (c *Client) Restore() error {
	if err := c.conn.WriteText([]byte(`{"op":"restore"}`)); err != nil {
		return err
	}
	_, err := c.waitForEvent("restored", 5*time.Second)
	return err
}

func (c *Client) ReadColors() ([]byte, error) {
	if err := c.conn.WriteText([]byte(`{"op":"colors"}`)); err != nil {
		return nil, err
	}
	ev, err := c.waitForEvent("colors", 5*time.Second)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(ev.RGB))
	for i, v := range ev.RGB {
		out[i] = byte(v)
	}
	return out, nil
}

func (c *Client) Close() error {
	return c.conn.Close()
}
