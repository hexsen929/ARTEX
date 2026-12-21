package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hexsen929/openai/traffic"
)

func TestTaskProxyUsesManagedHTTPAndSOCKS5PoolWithCaptureOnAndOff(t *testing.T) {
	for _, scheme := range []string{"http", "socks5"} {
		for _, capture := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/capture-%t", scheme, capture), func(t *testing.T) {
				target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = io.WriteString(w, "target-response")
				}))
				defer target.Close()

				var connects atomic.Int64
				var upstream string
				if scheme == "http" {
					upstream = startTaskHTTPProxyFixture(t, &connects)
				} else {
					upstream = startTaskSOCKS5Fixture(t, &connects)
				}

				m := &Manager{}
				if capture {
					parent, err := traffic.Open(t.TempDir(), "127.0.0.1:0")
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = parent.Close() })
					m.traffic = parent
					m.trafficOn = true
				}
				if err := m.SetPoolProxy(upstream); err != nil {
					t.Fatal(err)
				}
				m.taskProxy = newTaskProxyManager(t.TempDir(), emptyTaskTunnelLister{}, m.EffectiveProxy, func() *traffic.Traffic { return m.traffic })
				t.Cleanup(m.closeTaskProxies)

				proxyAddr, caPath, err := m.taskProxy.ForTask(context.Background(), 41, m.TrafficEnabled())
				if err != nil {
					t.Fatalf("resolve task proxy: %v", err)
				}
				client := taskProxyE2EClient(t, proxyAddr, caPath)
				resp, err := client.Get(target.URL)
				if err != nil {
					t.Fatalf("request through task proxy: %v", err)
				}
				body, readErr := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if readErr != nil || resp.StatusCode != http.StatusOK || string(body) != "target-response" {
					t.Fatalf("task proxy response = (%d, %q, %v)", resp.StatusCode, body, readErr)
				}
				if got := connects.Load(); got == 0 {
					t.Fatal("configured pool proxy received no connection; task traffic bypassed the pool")
				}
			})
		}
	}
}

func taskProxyE2EClient(t *testing.T, proxyAddr, caPath string) *http.Client {
	t.Helper()
	u, err := url.Parse(proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(u), DisableKeepAlives: true}
	if caPath != "" {
		pem, err := os.ReadFile(caPath)
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			t.Fatal("task proxy CA could not be loaded")
		}
		tr.TLSClientConfig = &tls.Config{RootCAs: roots}
	}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

func startTaskHTTPProxyFixture(t *testing.T, requests *atomic.Int64) string {
	t.Helper()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == http.MethodConnect {
			client, rw, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			upstream, err := net.DialTimeout("tcp", r.Host, time.Second)
			if err != nil {
				_ = client.Close()
				return
			}
			_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
			_ = rw.Flush()
			taskProxyPipe(client, upstream)
			return
		}
		rr := r.Clone(r.Context())
		rr.RequestURI = ""
		tr := &http.Transport{Proxy: nil, DisableKeepAlives: true}
		defer tr.CloseIdleConnections()
		resp, err := tr.RoundTrip(rr)
		if err != nil {
			http.Error(w, "fixture upstream failed", http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		for name, values := range resp.Header {
			for _, value := range values {
				w.Header().Add(name, value)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	t.Cleanup(proxy.Close)
	return proxy.URL
}

func startTaskSOCKS5Fixture(t *testing.T, connects *atomic.Int64) string {
	t.Helper()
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
			go handleTaskSOCKS5Fixture(client, connects)
		}
	}()
	return "socks5://" + ln.Addr().String()
}

func handleTaskSOCKS5Fixture(client net.Conn, connects *atomic.Int64) {
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(client)
	header := make([]byte, 2)
	if _, err := io.ReadFull(reader, header); err != nil || header[0] != 5 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(reader, methods); err != nil {
		return
	}
	if _, err := client.Write([]byte{5, 0}); err != nil {
		return
	}
	request := make([]byte, 4)
	if _, err := io.ReadFull(reader, request); err != nil || request[0] != 5 || request[1] != 1 || request[2] != 0 {
		return
	}
	var host string
	switch request[3] {
	case 1:
		b := make([]byte, net.IPv4len)
		if _, err := io.ReadFull(reader, b); err != nil {
			return
		}
		host = net.IP(b).String()
	case 3:
		b := []byte{0}
		if _, err := io.ReadFull(reader, b); err != nil {
			return
		}
		name := make([]byte, int(b[0]))
		if _, err := io.ReadFull(reader, name); err != nil {
			return
		}
		host = string(name)
	case 4:
		b := make([]byte, net.IPv6len)
		if _, err := io.ReadFull(reader, b); err != nil {
			return
		}
		host = net.IP(b).String()
	default:
		return
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(reader, port); err != nil {
		return
	}
	connects.Add(1)
	remote, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port)))), time.Second)
	if err != nil {
		_, _ = client.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()
	if _, err := client.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
		return
	}
	_ = client.SetDeadline(time.Time{})
	_ = remote.SetDeadline(time.Time{})
	taskProxyPipe(client, remote)
}

func taskProxyPipe(a, b net.Conn) {
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(a, b); _ = a.Close(); done <- struct{}{} }()
	go func() { _, _ = io.Copy(b, a); _ = b.Close(); done <- struct{}{} }()
	<-done
}
