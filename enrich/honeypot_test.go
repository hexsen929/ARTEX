package enrich

import (
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"net/http"
	"net/url"
	"testing"
)

func passiveFixtureResponse(t *testing.T, rawURL string) *http.Response {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Response{Request: &http.Request{URL: u}, Header: make(http.Header), TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Subject: pkix.Name{CommonName: "Nepenthes Development Team"}, Issuer: pkix.Name{Organization: []string{"dionaea.carnivore.it"}}}}}}
}

func TestPassiveHTTPAssessmentBodyAndTLSCoverage(t *testing.T) {
	const rawURL = "https://fixture.invalid/observed"
	resp := passiveFixtureResponse(t, rawURL)
	proxy := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }}
	proxied := passiveHTTPHoneypotAssessment(rawURL, resp, []byte("<title>fixture</title>My Resource/"), nil, proxy)
	if proxied.Score != 0.1 || len(proxied.UnknownReasons) == 0 {
		t.Fatalf("body missing or peer certificate misattributed: %+v", proxied)
	}
	direct := passiveHTTPHoneypotAssessment(rawURL, resp, []byte("synthetic"), nil, &http.Transport{})
	if direct.Score != 0.5 || len(direct.Matches) != 2 {
		t.Fatalf("direct observed TLS missing: %+v", direct)
	}
	unknownTransport := passiveHTTPHoneypotAssessment(rawURL, resp, []byte("synthetic"), nil, nil)
	if unknownTransport.Score != 0 {
		t.Fatalf("unknown/default proxy route treated as direct origin: %+v", unknownTransport)
	}
}

func TestPassiveHTTPAssessmentDoesNotAttributeRedirectOrIncompleteBody(t *testing.T) {
	resp := passiveFixtureResponse(t, "https://other-fixture.invalid/")
	a := passiveHTTPHoneypotAssessment("https://fixture.invalid/", resp, []byte("My Resource/"), nil, &http.Transport{})
	if a.Status != "unknown" || a.Score != 0 || len(a.UnknownReasons) == 0 {
		t.Fatalf("redirect response assigned to original asset: %+v", a)
	}
	resp = passiveFixtureResponse(t, "https://fixture.invalid/")
	resp.TLS = nil
	a = passiveHTTPHoneypotAssessment("https://fixture.invalid/", resp, []byte("My Resource/"), io.ErrUnexpectedEOF, &http.Transport{})
	if a.Score != 0 || a.UnknownReasons["http_body"] == "" {
		t.Fatalf("incomplete body treated as fully observed: %+v", a)
	}
}
