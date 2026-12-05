package server

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/traffic"
	"github.com/hexsen929/openai/tunnel"
)

func taskTunnelRecord(id int64, kind, adapter, state string, plan tunnel.Plan) *db.TunnelRecord {
	plan.Kind, plan.Adapter = kind, adapter
	raw, _ := json.Marshal(plan)
	return &db.TunnelRecord{ID: id, Kind: kind, Adapter: adapter, State: state, DeployParams: raw}
}

func TestSelectedTaskTunnelUsesNewestNonStoppedSOCKS(t *testing.T) {
	older := taskTunnelRecord(3, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelAlive, tunnel.Plan{SocksPort: 21003})
	newer := taskTunnelRecord(9, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelError, tunnel.Plan{SocksPort: 21009})
	selected := selectedTaskTunnel([]*db.TunnelRecord{
		nil,
		taskTunnelRecord(10, tunnel.KindPortfwd, tunnel.AdapterChisel, db.TunnelAlive, tunnel.Plan{}),
		taskTunnelRecord(8, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelStopped, tunnel.Plan{}),
		older,
		newer,
	})
	if selected == nil || selected.ID != newer.ID {
		t.Fatalf("selected tunnel = %#v, want newest non-stopped SOCKS tunnel %d", selected, newer.ID)
	}
}

func TestTaskTunnelUpstreamFallsBackOnlyWhenNoLiveBinding(t *testing.T) {
	const global = "http://global.example:8080"
	if got, id, err := taskTunnelUpstream(nil, global); err != nil || got != global || id != 0 {
		t.Fatalf("no binding = (%q, %d, %v), want global route", got, id, err)
	}

	stopped := taskTunnelRecord(2, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelStopped, tunnel.Plan{SocksPort: 20002})
	if got, id, err := taskTunnelUpstream([]*db.TunnelRecord{stopped}, global); err != nil || got != global || id != 0 {
		t.Fatalf("stopped binding = (%q, %d, %v), want global route", got, id, err)
	}

	chisel := taskTunnelRecord(4, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelAlive, tunnel.Plan{SocksPort: 20004})
	got, id, err := taskTunnelUpstream([]*db.TunnelRecord{chisel}, global)
	if err != nil || id != chisel.ID || got != "socks5://127.0.0.1:20004" {
		t.Fatalf("chisel route = (%q, %d, %v)", got, id, err)
	}

	suo5 := taskTunnelRecord(5, tunnel.KindSocks, tunnel.AdapterSuo5, db.TunnelAlive,
		tunnel.Plan{SocksPort: 20005, AuthUser: "fixture-user", AuthPass: "fixture-pass"})
	got, id, err = taskTunnelUpstream([]*db.TunnelRecord{suo5}, global)
	if err != nil || id != suo5.ID {
		t.Fatalf("suo5 route = (%q, %d, %v)", got, id, err)
	}
	u, parseErr := url.Parse(got)
	if parseErr != nil || u.Scheme != "socks5" || u.Host != "127.0.0.1:20005" || u.User == nil {
		t.Fatalf("invalid suo5 route %q (%v)", got, parseErr)
	}
	password, _ := u.User.Password()
	if u.User.Username() != "fixture-user" || password != "fixture-pass" {
		t.Fatalf("suo5 route lost auth: %q", got)
	}
}

func TestTaskTunnelUpstreamFailsClosedForSelectedUnreadyOrInvalidBinding(t *testing.T) {
	const global = "http://global.example:8080"
	readyOlder := taskTunnelRecord(2, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelAlive, tunnel.Plan{SocksPort: 20002})
	newerFailed := taskTunnelRecord(3, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelError, tunnel.Plan{SocksPort: 20003})
	if got, id, err := taskTunnelUpstream([]*db.TunnelRecord{readyOlder, newerFailed}, global); err == nil || got != "" || id != newerFailed.ID {
		t.Fatalf("failed newest binding = (%q, %d, %v), want blocked with no fallback", got, id, err)
	}

	invalid := taskTunnelRecord(7, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelAlive, tunnel.Plan{SocksPort: 0})
	if got, id, err := taskTunnelUpstream([]*db.TunnelRecord{invalid}, global); err == nil || got != "" || id != invalid.ID {
		t.Fatalf("invalid binding = (%q, %d, %v), want blocked with no fallback", got, id, err)
	}

	missingAuth := taskTunnelRecord(8, tunnel.KindSocks, tunnel.AdapterSuo5, db.TunnelAlive, tunnel.Plan{SocksPort: 20008})
	if got, id, err := taskTunnelUpstream([]*db.TunnelRecord{missingAuth}, global); err == nil || got != "" || id != missingAuth.ID {
		t.Fatalf("suo5 without auth = (%q, %d, %v), want blocked", got, id, err)
	}

	malformed := &db.TunnelRecord{ID: 11, Kind: tunnel.KindSocks, Adapter: tunnel.AdapterChisel, State: db.TunnelAlive, DeployParams: json.RawMessage("{")}
	if got, id, err := taskTunnelUpstream([]*db.TunnelRecord{malformed}, global); err == nil || got != "" || id != malformed.ID {
		t.Fatalf("malformed binding = (%q, %d, %v), want blocked", got, id, err)
	}

	unknownAdapter := taskTunnelRecord(12, tunnel.KindSocks, "unknown", db.TunnelAlive, tunnel.Plan{SocksPort: 20012})
	if got, id, err := taskTunnelUpstream([]*db.TunnelRecord{unknownAdapter}, global); err == nil || got != "" || id != unknownAdapter.ID {
		t.Fatalf("unknown adapter = (%q, %d, %v), want blocked", got, id, err)
	}

	mismatched := taskTunnelRecord(13, tunnel.KindSocks, tunnel.AdapterChisel, db.TunnelAlive, tunnel.Plan{SocksPort: 20013})
	var plan tunnel.Plan
	if err := json.Unmarshal(mismatched.DeployParams, &plan); err != nil {
		t.Fatal(err)
	}
	plan.TaskID = 99
	mismatched.DeployParams, _ = json.Marshal(plan)
	if got, id, err := taskTunnelUpstream([]*db.TunnelRecord{mismatched}, global); err == nil || got != "" || id != mismatched.ID {
		t.Fatalf("mismatched task binding = (%q, %d, %v), want blocked", got, id, err)
	}
}

func TestTaskProxyDisplayRedactsCredentials(t *testing.T) {
	got := proxyWithoutCredentials("socks5://fixture-user:fixture-pass@127.0.0.1:1080?token=fixture-query#fragment")
	if got != "socks5://127.0.0.1:1080?token=fixture-query#fragment" || strings.Contains(got, "fixture-user") || strings.Contains(got, "fixture-pass") {
		t.Fatalf("runtime route lost settings or exposed userinfo = %q", got)
	}
	if got := proxyDisplayAddress("socks5://fixture-user:fixture-pass@127.0.0.1:1080?token=fixture-query#fragment"); got != "socks5://127.0.0.1:1080" || strings.Contains(got, "fixture") {
		t.Fatalf("display route leaked secrets = %q", got)
	}
	if got := proxyDisplayAddress("not a proxy"); got != "" {
		t.Fatalf("invalid route label = %q, want empty", got)
	}
}

func TestSuo5TunnelProjectionKeepsCredentialsAndPayloadURLPrivate(t *testing.T) {
	plan := &tunnel.Plan{
		Adapter: tunnel.AdapterSuo5, SocksPort: 21080,
		AuthUser: "fixture-user", AuthPass: "fixture-secret",
		PayloadURL: "https://shell.invalid/.openai-fixture.php",
	}
	projection := tunnelSocksProjection(plan)
	raw, err := json.Marshal(projection)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{"fixture-user", "fixture-secret", "shell.invalid", "payload_url", "socks_url"} {
		if strings.Contains(text, secret) {
			t.Fatalf("Suo5 tool projection exposed %q: %s", secret, text)
		}
	}
	if projection["socks_addr"] != "127.0.0.1:21080" || projection["credentials_required"] != true {
		t.Fatalf("Suo5 projection lost safe route state: %#v", projection)
	}
}

func TestTaskProxyUnavailableDoesNotFallBackToGlobalProxy(t *testing.T) {
	m := &Manager{globalProxy: "http://global.example:8080"}
	addr, ca, err := m.TaskProxyForTaskChecked(context.Background(), 7)
	if err == nil || addr != "" || ca != "" {
		t.Fatalf("unavailable task proxy = (%q, %q, %v), want blocked without global fallback", addr, ca, err)
	}
}

func TestTaskProxyCaptureFailureClosesNewForwarder(t *testing.T) {
	m := newTaskProxyManager(t.TempDir(), emptyTaskTunnelLister{}, func() string { return "" }, func() *traffic.Traffic { return nil })
	if _, _, err := m.ForTask(context.Background(), 17, true); err == nil {
		t.Fatal("capture creation unexpectedly succeeded without a recorder")
	}
	if len(m.instances) != 0 {
		t.Fatalf("failed construction left %d task proxy instances", len(m.instances))
	}
	if _, _, err := m.ForTask(context.Background(), 17, false); err != nil {
		t.Fatalf("task proxy should be reusable after capture failure: %v", err)
	}
	defer m.Close()
}

func newTestTaskRouteClient(t *testing.T, forwarder *taskRouteForwarder) *http.Client {
	t.Helper()
	proxyURL, err := url.Parse(forwarder.Addr())
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
}

func TestTaskRouteForwarderDirectAndFailClosed(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "direct-target")
	}))
	defer target.Close()

	direct, err := newTaskRouteForwarder(func(context.Context) (string, error) { return "", nil })
	if err != nil {
		t.Fatal(err)
	}
	defer direct.Close()
	resp, err := newTestTaskRouteClient(t, direct).Get(target.URL)
	if err != nil {
		t.Fatalf("direct proxy request failed: %v", err)
	}
	body, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil || resp.StatusCode != http.StatusOK || string(body) != "direct-target" {
		t.Fatalf("direct result = (%d, %q, %v)", resp.StatusCode, body, readErr)
	}

	blocked, err := newTaskRouteForwarder(func(context.Context) (string, error) {
		return "", errors.New("bound tunnel unavailable")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	resp, err = newTestTaskRouteClient(t, blocked).Get("http://route.invalid/resource")
	if err != nil {
		t.Fatalf("blocked route should return an HTTP failure: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("blocked route status = %d, want 502", resp.StatusCode)
	}
}

func TestTaskRouteForwarderKeepsTaskUpstreamsIsolated(t *testing.T) {
	newUpstream := func(label string) *httptest.Server {
		t.Helper()
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.RequestURI, "http://") {
				t.Errorf("proxy upstream did not receive an absolute request URI: %q", r.RequestURI)
			}
			_, _ = io.WriteString(w, label)
		}))
	}
	upstreamA := newUpstream("task-A")
	defer upstreamA.Close()
	upstreamB := newUpstream("task-B")
	defer upstreamB.Close()

	forwardA, err := newTaskRouteForwarder(func(context.Context) (string, error) { return upstreamA.URL, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer forwardA.Close()
	forwardB, err := newTaskRouteForwarder(func(context.Context) (string, error) { return upstreamB.URL, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer forwardB.Close()

	for _, tc := range []struct {
		name      string
		forwarder *taskRouteForwarder
		want      string
	}{
		{name: "task A", forwarder: forwardA, want: "task-A"},
		{name: "task B", forwarder: forwardB, want: "task-B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := newTestTaskRouteClient(t, tc.forwarder).Get("http://target.invalid/resource")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK || string(body) != tc.want {
				t.Fatalf("task route result = (%d, %q), want %q", resp.StatusCode, body, tc.want)
			}
		})
	}
}

func socksFixture(t *testing.T) string {
	t.Helper()
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = target.Close() })
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(conn, conn); _ = conn.Close() }()
		}
	}()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			go func(client net.Conn) {
				defer client.Close()
				buf := make([]byte, 2)
				if _, err := io.ReadFull(client, buf); err != nil {
					return
				}
				methods := make([]byte, int(buf[1]))
				if _, err := io.ReadFull(client, methods); err != nil {
					return
				}
				if _, err := client.Write([]byte{5, 0}); err != nil {
					return
				}
				req := make([]byte, 4)
				if _, err := io.ReadFull(client, req); err != nil || req[0] != 5 || req[1] != 1 {
					return
				}
				var host string
				switch req[3] {
				case 1:
					ip := make([]byte, net.IPv4len)
					if _, err := io.ReadFull(client, ip); err != nil {
						return
					}
					host = net.IP(ip).String()
				case 3:
					length := []byte{0}
					if _, err := io.ReadFull(client, length); err != nil {
						return
					}
					name := make([]byte, int(length[0]))
					if _, err := io.ReadFull(client, name); err != nil {
						return
					}
					host = string(name)
				case 4:
					ip := make([]byte, net.IPv6len)
					if _, err := io.ReadFull(client, ip); err != nil {
						return
					}
					host = net.IP(ip).String()
				default:
					return
				}
				portBytes := make([]byte, 2)
				if _, err := io.ReadFull(client, portBytes); err != nil {
					return
				}
				remote, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(binary.BigEndian.Uint16(portBytes))), time.Second)
				if err != nil {
					_, _ = client.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer remote.Close()
				if _, err := client.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
					return
				}
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(remote, client); _ = remote.Close(); done <- struct{}{} }()
				go func() { _, _ = io.Copy(client, remote); _ = client.Close(); done <- struct{}{} }()
				<-done
			}(client)
		}
	}()
	return "socks5://" + ln.Addr().String()
}

func TestTaskRouteForwarderUsesSOCKSUpstream(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "through-socks")
	}))
	defer target.Close()

	upstream := socksFixture(t)
	forwarder, err := newTaskRouteForwarder(func(context.Context) (string, error) { return upstream, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer forwarder.Close()
	resp, err := newTestTaskRouteClient(t, forwarder).Get(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != "through-socks" {
		t.Fatalf("SOCKS route result = (%d, %q, %v)", resp.StatusCode, body, err)
	}
}

func TestTaskRouteForwarderConnectDirect(t *testing.T) {
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		conn, err := target.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = io.Copy(conn, conn)
	}()

	forwarder, err := newTaskRouteForwarder(func(context.Context) (string, error) { return "", nil })
	if err != nil {
		t.Fatal(err)
	}
	defer forwarder.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(forwarder.Addr(), "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target.Addr(), target.Addr()); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	status, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(status, "200 Connection Established") {
		t.Fatalf("CONNECT response = %q (%v)", status, err)
	}
	for {
		line, readErr := reader.ReadString('\n')
		if readErr != nil {
			t.Fatal(readErr)
		}
		if line == "\r\n" {
			break
		}
	}
	if _, err := io.WriteString(conn, "probe"); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len("probe"))
	if _, err := io.ReadFull(reader, got); err != nil || string(got) != "probe" {
		t.Fatalf("CONNECT tunnel echo = %q (%v)", got, err)
	}
}
