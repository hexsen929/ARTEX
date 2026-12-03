package honeydetect

import (
	"encoding/json"
	"strings"
	"testing"
)

func text(value string) *string { return &value }

func TestMissingFieldsAreUnknownAndPeerTLSIsNotOriginEvidence(t *testing.T) {
	missing := Evaluate(ServiceView{})
	if missing.Status != "unknown" || missing.Score != 0 || len(missing.UnknownFields) != 6 {
		t.Fatalf("unknown observation = %+v", missing)
	}
	empty := Evaluate(ServiceView{Body: text("")})
	if empty.Status != "no_signature_match" || len(empty.UnknownFields) != 5 {
		t.Fatalf("observed empty is not missing: %+v", empty)
	}
	view := ServiceView{CertSubject: text("CN=Nepenthes Development Team"), CertIssuer: text("O=dionaea.carnivore.it")}
	peer := Evaluate(view)
	if peer.Score != 0 || peer.Status != "unknown" || len(peer.UnknownReasons) == 0 {
		t.Fatalf("peer certificate misattributed: %+v", peer)
	}
	view.OriginCertificate = true
	origin := Evaluate(view)
	if origin.Status != "suspected" || origin.Score <= 0 || len(origin.Matches) != 2 {
		t.Fatalf("origin certificate was not classified: %+v", origin)
	}
}

func TestBodyAndANDRulesAreMatchedWithoutPersistingObservedContent(t *testing.T) {
	e, err := New([]byte(`{"signatures":[{"name":"fixture_body","product":"synthetic","score":0.4,"reference":"synthetic fixture","match":{"port":8443,"http_body_substr":"fixture-marker","cert_issuer_substr":"fixture-issuer"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	port := 8443
	v := ServiceView{Port: &port, Body: text("fixture-marker PRIVATE_BODY_FIXTURE"), CertIssuer: text("fixture-issuer PRIVATE_CERT_FIXTURE"), OriginCertificate: true}
	a := e.Evaluate(v)
	if a.Score != 0.4 || len(a.Matches) != 1 {
		t.Fatalf("complete rule not matched: %+v", a)
	}
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), "PRIVATE_") {
		t.Fatal("assessment retained raw observed content")
	}
	v.CertIssuer = nil
	if got := e.Evaluate(v); got.Score != 0 {
		t.Fatalf("missing AND field fabricated match: %+v", got)
	}
	defaultBody := Evaluate(ServiceView{Body: text("<p>My Resource/</p>")})
	if defaultBody.Score <= 0 || len(defaultBody.Matches) != 1 {
		t.Fatalf("body input not connected: %+v", defaultBody)
	}
}

func TestMalformedCatalogsAndUnboundedText(t *testing.T) {
	for _, raw := range []string{`{}`, `{"signatures":[]}`, `{"signatures":[{"name":"unconditional","product":"fixture","score":0.4,"reference":"fixture","match":{}}]}`, `{"signatures":[{"name":"port_only","product":"fixture","score":0.4,"reference":"fixture","match":{"port":22}}]}`, `{"signatures":[{"name":"bad_score","product":"fixture","score":2,"reference":"fixture","match":{"banner_substr":"fixture"}}]}`} {
		if _, err := New([]byte(raw)); err == nil {
			t.Errorf("invalid catalog accepted: %s", raw)
		}
	}
	long := strings.Repeat("x", MaxFieldBytes) + "My Resource/"
	a := Evaluate(ServiceView{Body: &long})
	if a.Score != 0 || len(a.TruncatedFields) != 1 || a.Caveat == "" {
		t.Fatalf("unbounded/misrepresented body: %+v", a)
	}
}
