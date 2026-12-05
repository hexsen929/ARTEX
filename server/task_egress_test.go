package server

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/traffic"
)

type egressTunnelFixture func(context.Context, int64) ([]*db.TunnelRecord, error)

func (f egressTunnelFixture) ListByTask(ctx context.Context, id int64) ([]*db.TunnelRecord, error) {
	return f(ctx, id)
}

func taskEgressFixture(t *testing.T, global func() string, capture bool) *Server {
	t.Helper()
	m := &Manager{trafficOn: capture}
	if capture {
		var err error
		m.traffic, err = traffic.Open(t.TempDir(), "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = m.traffic.Close() })
	}
	m.taskProxy = newTaskProxyManager(t.TempDir(), egressTunnelFixture(func(context.Context, int64) ([]*db.TunnelRecord, error) { return nil, nil }), global, func() *traffic.Traffic { return m.traffic })
	t.Cleanup(m.taskProxy.Close)
	return &Server{m: m}
}

func TestTaskEgressUsesWorkerChainWithCaptureOnAndOff(t *testing.T) {
	for _, capture := range []bool{false, true} {
		t.Run(strconv.FormatBool(capture), func(t *testing.T) {
			var directHits, proxyHits atomic.Int32
			direct := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				directHits.Add(1)
				_, _ = io.WriteString(w, `{"ip":"192.0.2.10"}`)
			}))
			defer direct.Close()
			proxyResponse := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				proxyHits.Add(1)
				w.Header().Set("Connection", "close")
				if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
					t.Error("echo request carried application authentication")
				}
				_, _ = io.WriteString(w, `{"ip":"198.51.100.20"}`)
			})
			// The recording proxy also uses CONNECT for plain HTTP upstream
			// connections. Model a real proxy tunnel, not a JSON-only endpoint.
			proxyTarget := httptest.NewServer(proxyResponse)
			defer proxyTarget.Close()
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodConnect {
					proxyResponse.ServeHTTP(w, r)
					return
				}
				upstream, err := net.Dial("tcp", proxyTarget.Listener.Addr().String())
				if err != nil {
					http.Error(w, "fixture tunnel unavailable", 502)
					return
				}
				defer upstream.Close()
				client, buffered, err := w.(http.Hijacker).Hijack()
				if err != nil {
					return
				}
				defer client.Close()
				_, _ = buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
				_ = buffered.Flush()
				copied := make(chan struct{})
				go func() { _, _ = io.Copy(upstream, buffered); close(copied) }()
				_, _ = io.Copy(client, upstream)
				_ = client.Close()
				<-copied
			}))
			defer proxy.Close()
			u, _ := url.Parse(proxy.URL)
			u.User = url.UserPassword("fixture-user", "fixture-password")
			s := taskEgressFixture(t, func() string { return u.String() }, capture)
			report := s.measureTaskEgress(t.Context(), 7, direct.URL, false)
			if report.Task == nil || !report.Task.OK || report.Task.IP != "198.51.100.20" || report.Route.Mode != "global" || report.Route.Capture != capture || report.Direct != nil {
				t.Fatalf("wrong task chain result: %+v, task: %+v", report, report.Task)
			}
			if directHits.Load() != 0 || proxyHits.Load() != 1 {
				t.Fatal("task-only measurement unexpectedly contacted the direct echo")
			}
			encoded, _ := json.Marshal(report)
			if strings.Contains(string(encoded), "fixture-password") || strings.Contains(string(encoded), "fixture-user") {
				t.Fatal("egress report exposed proxy credentials")
			}
			if got := s.m.taskProxy.instances[7].capture != nil; got != capture {
				t.Fatal("measurement did not use the configured recording chain")
			}
			report = s.measureTaskEgress(t.Context(), 7, direct.URL, true)
			if report.Direct == nil || !report.Direct.OK || report.Direct.IP != "192.0.2.10" || report.SameIP == nil || *report.SameIP || directHits.Load() != 1 {
				t.Fatalf("explicit direct comparison failed: %+v", report)
			}
		})
	}
}

func TestTaskEgressDoesNotReplaceFailedProxyWithDirectIP(t *testing.T) {
	var hits atomic.Int32
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, _ = io.WriteString(w, "192.0.2.3")
	}))
	defer echo.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	proxy.Close()
	s := taskEgressFixture(t, func() string { return proxy.URL }, false)
	report := s.measureTaskEgress(t.Context(), 7, echo.URL, true)
	if report.Task == nil || report.Task.OK || report.Task.IP != "" || report.Direct == nil || !report.Direct.OK || report.SameIP != nil || hits.Load() != 1 {
		t.Fatalf("failed task route used the direct comparison: %+v", report)
	}
	s.m.taskProxy.store = egressTunnelFixture(func(context.Context, int64) ([]*db.TunnelRecord, error) {
		return nil, errors.New("fixture database unavailable")
	})
	report = s.measureTaskEgress(t.Context(), 7, echo.URL, true)
	if report.Route.Mode != "blocked" || report.Task.OK || report.Direct != nil || hits.Load() != 1 {
		t.Fatal("unresolved task binding initiated a network probe")
	}
}

func TestTaskEgressDiscardsResultWhenRouteChanges(t *testing.T) {
	var selected atomic.Int32
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "198.51.100.2") }))
	defer second.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		selected.Store(1)
		_, _ = io.WriteString(w, "198.51.100.1")
	}))
	defer first.Close()
	s := taskEgressFixture(t, func() string {
		if selected.Load() == 1 {
			return second.URL
		}
		return first.URL
	}, false)
	report := s.measureTaskEgress(t.Context(), 7, "http://echo.invalid/ip", false)
	if report.Task.OK || report.Task.IP != "" || report.Task.ErrorCode != "route_changed" || report.Route.Address != second.URL {
		t.Fatalf("changed route retained old evidence: %+v", report)
	}
}

func TestTaskEgressEchoValidationAndTLS(t *testing.T) {
	for _, value := range []string{"203.0.113.4", `{"ip":"2001:db8::1"}`, "<html>203.0.113.4</html>", strings.Repeat("x", 4097), `{"ip":"not-an-ip"}`} {
		t.Run(value[:min(len(value), 25)], func(t *testing.T) {
			echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, value) }))
			defer echo.Close()
			got := probeTaskEgressIP(t.Context(), echo.URL, "", "")
			want := value == "203.0.113.4" || strings.Contains(value, "2001:db8")
			if got.OK != want || (!want && got.IP != "") {
				t.Fatalf("untrusted response became an IP: %+v", got)
			}
		})
	}
	echo := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "203.0.113.4") }))
	defer echo.Close()
	if got := probeTaskEgressIP(t.Context(), echo.URL, "", ""); got.OK {
		t.Fatal("untrusted TLS certificate was accepted")
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: echo.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	if got := probeTaskEgressIP(t.Context(), echo.URL, "", ca); !got.OK {
		t.Fatalf("configured recording CA was not trusted: %+v", got)
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, echo.URL, 302) }))
	defer redirect.Close()
	if got := probeTaskEgressIP(t.Context(), redirect.URL, "", ""); got.OK || got.ErrorCode != "http_status" {
		t.Fatal("redirecting echo was followed")
	}
}

func TestTaskEgressHTTPRequiresTaskScopeAndDoesNotProbeOnRead(t *testing.T) {
	s, finding, request := trafficEvidenceServer(t)
	var taskID int64
	if err := s.m.pg.QueryRow(`SELECT task_id FROM findings WHERE id=$1`, finding.FindingID).Scan(&taskID); err != nil {
		t.Fatal(err)
	}
	path := "/api/intranet/egress?task_id=" + strconv.FormatInt(taskID, 10)
	response := request("GET", path, "")
	if response.Code != 200 || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("metadata request failed: %d", response.Code)
	}
	var report taskEgressReport
	if json.Unmarshal(response.Body.Bytes(), &report) != nil || report.Task != nil || report.Direct != nil || len(s.m.taskProxy.instances) != 0 {
		t.Fatal("reading route metadata initiated an external probe or created a listener")
	}
	for _, path := range []string{"/api/intranet/egress", "/api/intranet/egress?task_id=0", "/api/intranet/egress?task_id=1&task_id=2", "/api/intranet/egress?task_id=9223372036854775807"} {
		if got := request("GET", path, ""); got.Code == 200 {
			t.Fatalf("invalid task scope accepted: %s", path)
		}
	}
	if got := request("POST", path, `{"probe_url":"http://127.0.0.1"}`); got.Code != 400 {
		t.Fatal("request-supplied echo URL was accepted")
	}
}
