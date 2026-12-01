package server

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCDPClientsHaveIndependentBrowserAndPageSessions(t *testing.T) {
	a, b := newCDPClientSession("browser-a"), newCDPClientSession("browser-b")
	command, root, method, err := a.command([]byte(`{"id":42,"method":"Target.setAutoAttach","params":{"autoAttach":true,"flatten":true}}`))
	if err != nil || !root || method != "Target.setAutoAttach" || !strings.Contains(string(command), `"sessionId":"browser-a"`) {
		t.Fatalf("root command did not use its private browser session: %s %v", command, err)
	}
	reply := a.reply([]byte(`{"id":42,"sessionId":"browser-a","result":{}}`), true, method)
	if strings.Contains(string(reply), "sessionId") {
		t.Fatalf("proxy browser session leaked into the client's root reply: %s", reply)
	}
	event := []byte(`{"method":"Target.attachedToTarget","sessionId":"browser-a","params":{"sessionId":"page-a","targetInfo":{"targetId":"target-1","type":"page"}}}`)
	if b.event(event) != nil {
		t.Fatal("another client received an attachedToTarget event")
	}
	routed := a.event(event)
	var envelope struct {
		SessionID string `json:"sessionId"`
		Params    struct {
			SessionID string `json:"sessionId"`
		} `json:"params"`
	}
	if json.Unmarshal(routed, &envelope) != nil || envelope.SessionID != "" || envelope.Params.SessionID != "page-a" {
		t.Fatalf("root event was not translated: %s", routed)
	}
	pageEvent := []byte(`{"method":"Page.loadEventFired","sessionId":"page-a","params":{}}`)
	if string(a.event(pageEvent)) != string(pageEvent) || b.event(pageEvent) != nil {
		t.Fatal("page events are not scoped to the owning client")
	}
	pageCommand := []byte(`{"id":43,"method":"Runtime.evaluate","sessionId":"page-a","params":{"expression":"1"}}`)
	if _, root, _, err := a.command(pageCommand); err != nil || root {
		t.Fatal("the owner cannot address its page session")
	}
	if _, _, _, err := b.command(pageCommand); err == nil {
		t.Fatal("another client can address someone else's page session")
	}
	a.event([]byte(`{"method":"Target.detachedFromTarget","sessionId":"browser-a","params":{"sessionId":"page-a"}}`))
	if _, _, _, err := a.command(pageCommand); err == nil {
		t.Fatal("a detached page session remained usable")
	}
	if a.event([]byte(`{"method":"Target.targetCreated","params":{}}`)) != nil {
		t.Fatal("the server's pipe-root events leaked into an MCP client")
	}
}

func TestCDPExplicitAttachReplyRegistersItsPageSession(t *testing.T) {
	client := newCDPClientSession("browser-a")
	client.reply([]byte(`{"id":1,"sessionId":"browser-a","result":{"sessionId":"page-a"}}`), true, "Target.attachToTarget")
	if _, _, _, err := client.command([]byte(`{"id":2,"sessionId":"page-a","method":"Runtime.enable"}`)); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`null`, `[]`, `{"sessionId":123}`, `{"sessionId":"foreign"}`} {
		if _, _, _, err := client.command([]byte(raw)); err == nil {
			t.Errorf("accepted invalid or foreign session: %s", raw)
		}
	}
}
