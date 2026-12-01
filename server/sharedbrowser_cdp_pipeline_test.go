package server

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestCDPProxyAllowsContinueRequestWhileNavigationIsPending(t *testing.T) {
	c2pR, c2pW := io.Pipe()
	p2cR, p2cW := io.Pipe()
	go func() {
		defer c2pW.Close()
		defer p2cR.Close()
		transport := newPipeCDPTransport(c2pW, p2cR)
		var navigation int64
		for {
			raw, err := transport.ReadMessage()
			if err != nil {
				return
			}
			var request struct {
				ID     int64  `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(raw, &request) != nil {
				return
			}
			result := map[string]any{}
			switch request.Method {
			case "Target.attachToBrowserTarget":
				result["sessionId"] = "synthetic-browser-session"
			case "Page.navigate":
				navigation = request.ID
				continue // Chromium cannot commit until the intercepted request resumes.
			}
			reply, _ := json.Marshal(map[string]any{"id": request.ID, "result": result})
			if transport.WriteMessage(reply) != nil {
				return
			}
			if request.Method == "Fetch.continueRequest" && navigation != 0 {
				reply, _ = json.Marshal(map[string]any{"id": navigation, "result": map[string]any{}})
				if transport.WriteMessage(reply) != nil {
					return
				}
				navigation = 0
			}
		}
	}()
	b := newSharedBrowser(context.Background(), sharedBrowserConfig{})
	b.conn = newPipeCDP(p2cW, c2pR, nil)
	defer b.conn.Close()
	endpoint, revoke, err := b.IssueMCPEndpoint("synthetic-run")
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	defer b.cdpProxy.Close()
	ws, _, err := websocket.DefaultDialer.Dial(endpoint, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	_ = ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	for _, message := range []map[string]any{{"id": 1, "method": "Page.navigate"}, {"id": 2, "method": "Fetch.continueRequest"}} {
		if err := ws.WriteJSON(message); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[int]bool{}
	for range 2 {
		var reply struct {
			ID int `json:"id"`
		}
		if err := ws.ReadJSON(&reply); err != nil {
			t.Fatalf("navigation blocked its own continueRequest: %v", err)
		}
		seen[reply.ID] = true
	}
	if !seen[1] || !seen[2] {
		t.Fatalf("lost or mismatched concurrent CDP replies: %v", seen)
	}
}
