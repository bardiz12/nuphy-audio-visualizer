package ws

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWebSocketRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			t.Errorf("Upgrade failed: %v", err)
			return
		}
		defer c.Close()

		for {
			op, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteFrame(op, data); err != nil {
				return
			}
		}
	}))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http")
	client, err := Dial(wsURL, 2*time.Second)
	if err != nil {
		t.Fatalf("Dial failed: %v", err)
	}
	defer client.Close()

	// Text message
	if err := client.WriteText([]byte(`{"op":"arm"}`)); err != nil {
		t.Fatalf("WriteText failed: %v", err)
	}
	op, got, err := client.ReadMessage()
	if err != nil || op != OpText || string(got) != `{"op":"arm"}` {
		t.Fatalf("text echo failed: op=%d data=%q err=%v", op, got, err)
	}

	// Binary message > 125 bytes (tests 16-bit extended payload length + masking)
	rgb := make([]byte, 89*3)
	for i := range rgb {
		rgb[i] = byte(i % 251)
	}
	if err := client.WriteBinary(rgb); err != nil {
		t.Fatalf("WriteBinary failed: %v", err)
	}
	op, got, err = client.ReadMessage()
	if err != nil || op != OpBinary || !bytes.Equal(got, rgb) {
		t.Fatalf("binary echo failed: op=%d len=%d err=%v", op, len(got), err)
	}
}
