package server

import (
	"encoding/json"
	"errors"
	"sync"
)

// Each MCP needs an independent browser-level CDP session. Sharing the pipe's
// root session also shares Target.setAutoAttach state: later clients miss the
// initial attachedToTarget events and can see an empty browser, while page
// sessions and events from earlier clients leak into their protocol state.
type cdpClientSession struct {
	root string
	mu   sync.Mutex
	owns map[string]bool
}

func newCDPClientSession(root string) *cdpClientSession {
	return &cdpClientSession{root: root, owns: map[string]bool{root: true}}
}

func (s *cdpClientSession) command(raw []byte) ([]byte, bool, string, error) {
	var message map[string]json.RawMessage
	if err := json.Unmarshal(raw, &message); err != nil || message == nil {
		return nil, false, "", errors.New("invalid CDP message")
	}
	var session, method string
	if value := message["sessionId"]; len(value) > 0 {
		if err := json.Unmarshal(value, &session); err != nil {
			return nil, false, "", errors.New("invalid CDP session")
		}
	}
	_ = json.Unmarshal(message["method"], &method)
	root := session == ""
	if root {
		message["sessionId"], _ = json.Marshal(s.root)
	} else {
		s.mu.Lock()
		owned := s.owns[session]
		s.mu.Unlock()
		if !owned {
			return nil, false, "", errors.New("CDP session belongs to another client")
		}
	}
	out, err := json.Marshal(message)
	return out, root, method, err
}

func (s *cdpClientSession) reply(raw []byte, root bool, method string) []byte {
	var message map[string]json.RawMessage
	if json.Unmarshal(raw, &message) != nil || message == nil {
		return raw
	}
	if method == "Target.attachToTarget" || method == "Target.attachToBrowserTarget" {
		var result struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(message["result"], &result) == nil && result.SessionID != "" {
			s.mu.Lock()
			s.owns[result.SessionID] = true
			s.mu.Unlock()
		}
	}
	if !root {
		return raw
	}
	delete(message, "sessionId")
	out, _ := json.Marshal(message)
	return out
}

func (s *cdpClientSession) event(raw []byte) []byte {
	var event struct {
		Method    string `json:"method"`
		SessionID string `json:"sessionId"`
		Params    struct {
			SessionID string `json:"sessionId"`
		} `json:"params"`
	}
	if json.Unmarshal(raw, &event) != nil || event.SessionID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.owns[event.SessionID] {
		return nil
	}
	if event.Params.SessionID != "" {
		switch event.Method {
		case "Target.attachedToTarget":
			s.owns[event.Params.SessionID] = true
		case "Target.detachedFromTarget":
			delete(s.owns, event.Params.SessionID)
		}
	}
	if event.SessionID != s.root {
		return raw
	}
	var message map[string]json.RawMessage
	_ = json.Unmarshal(raw, &message)
	delete(message, "sessionId")
	out, _ := json.Marshal(message)
	return out
}
