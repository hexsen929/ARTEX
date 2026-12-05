package enrich

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/hexsen929/openai/honeydetect"
)

func observedServicePort(u *url.URL) int {
	if raw := u.Port(); raw != "" {
		port, _ := strconv.Atoi(raw)
		return port
	}
	if u.Scheme == "https" {
		return 443
	}
	if u.Scheme == "http" {
		return 80
	}
	return 0
}

// Reuses the existing probe's response only. A redirected response from another
// origin cannot be attributed to the asset originally queued for enrichment.
func passiveHTTPHoneypotAssessment(rawURL string, resp *http.Response, body []byte, bodyErr error, transport http.RoundTripper) honeydetect.Assessment {
	unknown := honeydetect.Evaluate(honeydetect.ServiceView{})
	u, err := url.Parse(rawURL)
	if err != nil || resp == nil || resp.Request == nil || resp.Request.URL == nil {
		return unknown
	}
	actual := resp.Request.URL
	if !strings.EqualFold(u.Hostname(), actual.Hostname()) || u.Scheme != actual.Scheme || observedServicePort(u) != observedServicePort(actual) {
		unknown.UnknownReasons = map[string]string{"response": "probe redirected to another origin; not attributed to this asset"}
		return unknown
	}
	port := observedServicePort(u)
	banner := resp.Header.Get("Server")
	v := honeydetect.ServiceView{Port: &port, Banner: &banner}
	if bodyErr == nil {
		title := extractTitle(body)
		text := string(body)
		v.Title = &title
		v.Body = &text
	}
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		peer := resp.TLS.PeerCertificates[0]
		subject, issuer := peer.Subject.String(), peer.Issuer.String()
		v.CertSubject = &subject
		v.CertIssuer = &issuer
		// Only a transport with no proxy function establishes a direct peer. The
		// application's dynamic recording-proxy transport stays unknown here.
		if direct, ok := transport.(*http.Transport); ok && direct.Proxy == nil {
			v.OriginCertificate = true
		}
	}
	a := honeydetect.Evaluate(v)
	if bodyErr != nil {
		if a.UnknownReasons == nil {
			a.UnknownReasons = map[string]string{}
		}
		a.UnknownReasons["http_body"] = "response read was incomplete"
	}
	return a
}
