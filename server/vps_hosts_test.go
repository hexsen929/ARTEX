package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"golang.org/x/crypto/ssh"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestVPSNativeSecretDestinationAffinityAndVersionChecks(t *testing.T) {
	s, token, _ := pocTestServer(t)
	input := map[string]any{"kind": "ssh", "label": "synthetic SSH", "host": "fixture.invalid", "port": 22, "user": "fixture", "enabled": true, "ssh_password": "synthetic-vps-password"}
	w := reportPortRequest(t, s, token, "POST", "/api/vps", input)
	var saved vpsHost
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil || !saved.HasPassword {
		t.Fatal(w.Code, w.Body.String())
	}
	defer s.m.pg.Exec(`DELETE FROM vps_hosts WHERE id=$1`, saved.ID)
	if strings.Contains(w.Body.String(), "synthetic-vps-password") {
		t.Fatal("credential in API")
	}
	var raw string
	if err := s.m.pg.QueryRow(`SELECT ssh_password FROM vps_hosts WHERE id=$1`, saved.ID).Scan(&raw); err != nil || !strings.HasPrefix(raw, "enc:v1:") {
		t.Fatal("credential not sealed", err)
	}
	path := fmt.Sprintf("/api/vps/%d", saved.ID)
	delete(input, "ssh_password")
	input["version"] = saved.Version
	input["host"] = "other.fixture.invalid"
	w = reportPortRequest(t, s, token, "PUT", path, input)
	if w.Code != 400 {
		t.Fatal("credential moved to a different destination", w.Code, w.Body.String())
	}
	input["host"] = "fixture.invalid"
	input["note"] = "synthetic update"
	w = reportPortRequest(t, s, token, "PUT", path, input)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	w = reportPortRequest(t, s, token, "PUT", path, input)
	if w.Code != 409 {
		t.Fatal("stale update accepted", w.Code)
	}
}
func TestVPSAppOwnedTOFURejectsChangedSSHHostKey(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "known_hosts")
	callback := operatorVPSHostKeyCallback(path, "fixture.invalid", nil)
	remote := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2222}
	for range 2 {
		if err = callback("fixture.invalid:2222", remote, signer.PublicKey()); err != nil {
			t.Fatal(err)
		}
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := ssh.NewSignerFromKey(other)
	if err != nil {
		t.Fatal(err)
	}
	if err = callback("fixture.invalid:2222", remote, replacement.PublicKey()); err == nil {
		t.Fatal("changed SSH host key accepted")
	}
}
