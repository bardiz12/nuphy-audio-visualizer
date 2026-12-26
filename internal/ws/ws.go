package ws

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	OpContinuation byte = 0x0
	OpText         byte = 0x1
	OpBinary       byte = 0x2
	OpClose        byte = 0x8
	OpPing         byte = 0x9
	OpPong         byte = 0xA

	wsGUID         = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	maxMessageSize = 1 << 20 // 1 MiB
)

// Conn is a minimal RFC 6455 WebSocket connection supporting text, binary,
// ping/pong, and close frames with zero external dependencies.
type Conn struct {
	netConn  net.Conn
	br       *bufio.Reader
	writeMu  sync.Mutex
	isClient bool
}

// Upgrade upgrades an incoming HTTP request to a WebSocket server connection.
func Upgrade(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, errors.New("websocket upgrade requires GET")
	}
	if !headerContains(r.Header, "Connection", "upgrade") || !headerContains(r.Header, "Upgrade", "websocket") {
		http.Error(w, "upgrade required", http.StatusUpgradeRequired)
		return nil, errors.New("missing websocket upgrade headers")
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		http.Error(w, "bad request", http.StatusBadRequest)
		return nil, errors.New("missing Sec-WebSocket-Key")
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "hijacking unsupported", http.StatusInternalServerError)
		return nil, errors.New("response writer does not support hijacking")
	}
	netConn, rw, err := hj.Hijack()
	if err != nil {
		return nil, fmt.Errorf("hijack connection: %w", err)
	}

	accept := computeAcceptKey(key)
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + accept + "\r\n\r\n"
	if _, err := rw.WriteString(resp); err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("write handshake: %w", err)
	}
	if err := rw.Flush(); err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("flush handshake: %w", err)
	}

	return &Conn{
		netConn:  netConn,
		br:       rw.Reader,
		isClient: false,
	}, nil
}

// Dial connects as a WebSocket client to a ws:// URL.
func Dial(rawURL string, timeout time.Duration) (*Conn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse ws url: %w", err)
	}
	if u.Scheme != "ws" {
		return nil, fmt.Errorf("unsupported scheme %q (expected ws://)", u.Scheme)
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}
	path := u.RequestURI()
	if path == "" {
		path = "/"
	}

	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	netConn, err := net.DialTimeout("tcp", host, timeout)
	if err != nil {
		return nil, fmt.Errorf("dial %s: %w", host, err)
	}

	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		_ = netConn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce[:])

	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		path, u.Host, key)
	_ = netConn.SetDeadline(time.Now().Add(timeout))
	if _, err := io.WriteString(netConn, req); err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("write upgrade request: %w", err)
	}

	br := bufio.NewReader(netConn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		_ = netConn.Close()
		return nil, fmt.Errorf("read upgrade response: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = netConn.Close()
		return nil, fmt.Errorf("websocket handshake rejected: HTTP %d", resp.StatusCode)
	}
	if resp.Header.Get("Sec-WebSocket-Accept") != computeAcceptKey(key) {
		_ = netConn.Close()
		return nil, errors.New("invalid Sec-WebSocket-Accept from server")
	}
	_ = netConn.SetDeadline(time.Time{})

	return &Conn{
		netConn:  netConn,
		br:       br,
		isClient: true,
	}, nil
}

// ReadMessage reads the next complete text or binary WebSocket message.
// Ping frames are answered automatically with Pong; Close frames return io.EOF.
func (c *Conn) ReadMessage() (opcode byte, payload []byte, err error) {
	var msgOp byte
	var assembled []byte

	for {
		fin, op, data, err := c.readFrame()
		if err != nil {
			return 0, nil, err
		}
		switch op {
		case OpPing:
			_ = c.WriteFrame(OpPong, data)
			continue
		case OpPong:
			continue
		case OpClose:
			_ = c.WriteFrame(OpClose, nil)
			return 0, nil, io.EOF
		case OpText, OpBinary:
			if msgOp != 0 {
				return 0, nil, errors.New("unexpected new data frame before previous fragmented message finished")
			}
			msgOp = op
			assembled = append(assembled, data...)
		case OpContinuation:
			if msgOp == 0 {
				return 0, nil, errors.New("unexpected continuation frame")
			}
			assembled = append(assembled, data...)
		default:
			return 0, nil, fmt.Errorf("unsupported websocket opcode 0x%X", op)
		}

		if len(assembled) > maxMessageSize {
			return 0, nil, errors.New("websocket message exceeds limit")
		}
		if fin {
			return msgOp, assembled, nil
		}
	}
}

func (c *Conn) readFrame() (fin bool, opcode byte, payload []byte, err error) {
	var hdr [2]byte
	if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
		return false, 0, nil, err
	}
	fin = hdr[0]&0x80 != 0
	opcode = hdr[0] & 0x0F
	masked := hdr[1]&0x80 != 0
	length := uint64(hdr[1] & 0x7F)

	switch length {
	case 126:
		var ext [2]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
	case 127:
		var ext [8]byte
		if _, err := io.ReadFull(c.br, ext[:]); err != nil {
			return false, 0, nil, err
		}
		length = binary.BigEndian.Uint64(ext[:])
	}

	if length > maxMessageSize {
		return false, 0, nil, fmt.Errorf("frame payload too large (%d bytes)", length)
	}

	var maskKey [4]byte
	if masked {
		if _, err := io.ReadFull(c.br, maskKey[:]); err != nil {
			return false, 0, nil, err
		}
	}

	payload = make([]byte, length)
	if _, err := io.ReadFull(c.br, payload); err != nil {
		return false, 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= maskKey[i%4]
		}
	}
	return fin, opcode, payload, nil
}

// WriteText writes a complete UTF-8 text message.
func (c *Conn) WriteText(data []byte) error {
	return c.WriteFrame(OpText, data)
}

// WriteBinary writes a complete binary message.
func (c *Conn) WriteBinary(data []byte) error {
	return c.WriteFrame(OpBinary, data)
}

// WriteFrame writes a single FIN WebSocket frame (masked when client).
func (c *Conn) WriteFrame(opcode byte, payload []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var hdr [14]byte
	hdr[0] = 0x80 | (opcode & 0x0F)
	n := 2
	length := len(payload)
	var maskBit byte
	if c.isClient {
		maskBit = 0x80
	}

	switch {
	case length < 126:
		hdr[1] = maskBit | byte(length)
	case length <= 0xFFFF:
		hdr[1] = maskBit | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(length))
		n = 4
	default:
		hdr[1] = maskBit | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(length))
		n = 10
	}

	var out []byte
	if c.isClient {
		var mask [4]byte
		if _, err := rand.Read(mask[:]); err != nil {
			return err
		}
		copy(hdr[n:n+4], mask[:])
		n += 4
		out = make([]byte, n+length)
		copy(out[:n], hdr[:n])
		for i, b := range payload {
			out[n+i] = b ^ mask[i%4]
		}
	} else {
		out = make([]byte, n+length)
		copy(out[:n], hdr[:n])
		copy(out[n:], payload)
	}

	_, err := c.netConn.Write(out)
	return err
}

// SetReadDeadline sets the read deadline on the underlying network connection.
func (c *Conn) SetReadDeadline(t time.Time) error {
	return c.netConn.SetReadDeadline(t)
}

// Close sends a best-effort Close frame and closes the underlying socket.
func (c *Conn) Close() error {
	_ = c.WriteFrame(OpClose, nil)
	return c.netConn.Close()
}

func computeAcceptKey(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

func headerContains(h http.Header, name, token string) bool {
	token = strings.ToLower(token)
	for _, v := range h.Values(name) {
		for _, part := range strings.Split(v, ",") {
			if strings.ToLower(strings.TrimSpace(part)) == token {
				return true
			}
		}
	}
	return false
}
