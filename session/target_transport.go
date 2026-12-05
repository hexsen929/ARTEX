package session

import (
	"fmt"
	"net/http"

	"github.com/hexsen929/openai/intercept"
)

// A managed HTTP session is shared between tasks. Decide on the requesting
// task's scope for every HTTP exchange, including chunked file transfers and
// redirects; a registration-time approval must never become a permanent grant.
type targetHTTPTransport struct {
	direct  *http.Transport
	guarded *http.Transport
}

func newTargetHTTPTransport() *targetHTTPTransport {
	return &targetHTTPTransport{
		direct: &http.Transport{Proxy: nil},
		// Do not borrow another task's persistent connection or reuse a dial
		// whose DNS answer/pin may have changed since the preceding request.
		guarded: &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: intercept.PinnedDialer("session_http", true)},
	}
}

func (t *targetHTTPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if res := intercept.GateRenderedURL(req.Context(), "session_http", req.URL.String()); res.Code != "" {
		return nil, fmt.Errorf("%s: %s", res.Code, res.Reason)
	}
	if intercept.GateOn(req.Context()) {
		return t.guarded.RoundTrip(req)
	}
	return t.direct.RoundTrip(req)
}

func (t *targetHTTPTransport) CloseIdleConnections() {
	t.direct.CloseIdleConnections()
	t.guarded.CloseIdleConnections()
}

var sessionRedirectCheck = intercept.RedirectCheck("session_http")
