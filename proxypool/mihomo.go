package proxypool

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const selectorName = "OpenAI-POOL"

func randomToken() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func nodeName(id string) string { return "openai-" + id }

func nodeConfig(n Node, session string) map[string]any {
	replace := strings.NewReplacer("{country}", n.Country, "{session}", session)
	p := map[string]any{"name": nodeName(n.ID), "type": n.Type, "server": n.Server, "port": n.Port, "udp": false}
	if n.Username != "" {
		p["username"] = replace.Replace(n.Username)
	}
	if n.Password != "" {
		p["password"] = replace.Replace(n.Password)
	}
	if n.Cipher != "" {
		p["cipher"] = n.Cipher
	}
	if n.UUID != "" {
		p["uuid"] = n.UUID
	}
	if n.Type == "vless" || n.Type == "http" || n.Type == "socks5" {
		p["tls"] = n.TLS
	}
	if n.SNI != "" {
		p["sni"] = n.SNI
		p["servername"] = n.SNI
	}
	if n.Fingerprint != "" {
		p["client-fingerprint"] = n.Fingerprint
	}
	if n.Flow != "" {
		p["flow"] = n.Flow
	}
	if n.Network != "" && n.Network != "tcp" {
		p["network"] = n.Network
	}
	if n.Network == "ws" {
		path := n.WSPath
		if path == "" {
			path = "/"
		}
		opts := map[string]any{"path": path}
		if n.WSHost != "" {
			opts["headers"] = map[string]string{"Host": n.WSHost}
		}
		p["ws-opts"] = opts
	}
	if n.Network == "grpc" {
		p["grpc-opts"] = map[string]any{"grpc-service-name": n.GRPCService}
	}
	if n.PublicKey != "" {
		p["reality-opts"] = map[string]any{"public-key": n.PublicKey, "short-id": n.ShortID}
	}
	return p
}

// BuildMihomoConfig emits a closed, loopback-only configuration. No arbitrary
// config from subscriptions is copied; REJECT is the only exhaustion fallback.
func BuildMihomoConfig(c Config, mixedPort, controllerPort int, secret, user, password, session string) ([]byte, error) {
	nodes := []map[string]any{}
	names := []string{"REJECT"}
	for _, n := range c.Nodes {
		if !n.Disabled {
			nodes = append(nodes, nodeConfig(n, session))
			names = append(names, nodeName(n.ID))
		}
	}
	return json.Marshal(map[string]any{
		"mixed-port": mixedPort, "bind-address": "127.0.0.1", "allow-lan": false, "mode": "rule", "log-level": "silent",
		"external-controller": net.JoinHostPort("127.0.0.1", strconv.Itoa(controllerPort)), "secret": secret,
		"authentication": []string{user + ":" + password}, "skip-auth-prefixes": []string{}, "ipv6": true,
		"tun": map[string]any{"enable": false}, "dns": map[string]any{"enable": false},
		"profile": map[string]any{"store-selected": false, "store-fake-ip": false},
		"proxies": nodes, "proxy-groups": []map[string]any{{"name": selectorName, "type": "select", "proxies": names}}, "rules": []string{"MATCH," + selectorName},
	})
}

func availablePort() (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

type coreProcess struct {
	native         *nativePool
	cmd            *exec.Cmd
	done           chan struct{}
	dir            string
	baseURL        string
	secret         string
	endpoint       string
	session        string
	mixedPort      int
	controllerPort int
	password       string
	started        time.Time
	client         *http.Client
}

func (p *coreProcess) alive() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

func (p *coreProcess) request(ctx context.Context, method, path string, body any, out any) error {
	var input io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		input = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.baseURL+path, input)
	if err != nil {
		return errors.New("invalid controller request")
	}
	req.Header.Set("Authorization", "Bearer "+p.secret)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return errors.New("mihomo controller is unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("mihomo controller rejected operation (%d)", resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(out); err != nil {
			return errors.New("invalid mihomo controller response")
		}
	}
	return nil
}

func (p *coreProcess) selectNode(ctx context.Context, id string) error {
	if p.native != nil {
		endpoint, err := p.native.selectNode(ctx, id)
		if err == nil {
			p.endpoint = endpoint
		}
		return err
	}
	name := "REJECT"
	if id != "" {
		name = nodeName(id)
	}
	return p.request(ctx, http.MethodPut, "/proxies/"+url.PathEscape(selectorName), map[string]string{"name": name}, nil)
}

func (p *coreProcess) renewSession(ctx context.Context, c Config) error {
	if p.native != nil {
		return p.native.renewSession(ctx)
	}
	session, err := randomToken()
	if err != nil {
		return errors.New("cannot renew gateway session")
	}
	b, err := BuildMihomoConfig(c, p.mixedPort, p.controllerPort, p.secret, "openai", p.password, session)
	if err != nil {
		return err
	}
	if err = p.request(ctx, http.MethodPut, "/configs?force=true", map[string]string{"payload": string(b)}, nil); err != nil {
		return err
	}
	p.session = session
	return nil
}

func (p *coreProcess) delay(ctx context.Context, n Node, c Config) (int, error) {
	if p.native != nil {
		return p.native.delay(ctx, n, c)
	}
	v := url.Values{"url": {c.HealthURL}, "timeout": {strconv.Itoa(c.HealthTimeoutMS)}}
	var out struct {
		Delay int `json:"delay"`
	}
	if err := p.request(ctx, http.MethodGet, "/proxies/"+url.PathEscape(nodeName(n.ID))+"/delay?"+v.Encode(), nil, &out); err != nil {
		return 0, err
	}
	if out.Delay < 0 || out.Delay > c.HealthTimeoutMS {
		return 0, errors.New("node health check failed")
	}
	return out.Delay, nil
}

func (p *coreProcess) stop() {
	if p.native != nil {
		p.native.stop()
		return
	}
	if p.cmd != nil && p.cmd.Process != nil && p.alive() {
		_ = p.cmd.Process.Signal(os.Interrupt)
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
	}
	if p.client != nil {
		p.client.CloseIdleConnections()
	}
	_ = os.RemoveAll(p.dir)
}

func launchCore(ctx context.Context, root string, c Config) (_ *coreProcess, err error) {
	if UsesNative(c) {
		return launchNative(ctx, c)
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, errors.New("cannot create private proxy runtime directory")
	}
	dir, err := os.MkdirTemp(root, "mihomo-")
	if err != nil {
		return nil, errors.New("cannot create private proxy configuration")
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	port, err := availablePort()
	if err != nil {
		return nil, err
	}
	controller, err := availablePort()
	if err != nil {
		return nil, err
	}
	for controller == port {
		controller, err = availablePort()
		if err != nil {
			return nil, err
		}
	}
	secret, err := randomToken()
	if err != nil {
		return nil, err
	}
	password, err := randomToken()
	if err != nil {
		return nil, err
	}
	session, err := randomToken()
	if err != nil {
		return nil, err
	}
	const user = "openai"
	b, err := BuildMihomoConfig(c, port, controller, secret, user, password, session)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "config.json")
	if err = os.WriteFile(path, b, 0600); err != nil {
		return nil, errors.New("cannot write private proxy configuration")
	}
	coreCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(coreCtx, c.MihomoPath, "-d", dir, "-f", path)
	// The engine needs no application, database or model credentials. Even a
	// deliberately configured executable receives only a private home/cache and
	// the fixed system path, never the parent service's environment.
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LANG=C.UTF-8"}
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, errors.New("mihomo failed to start")
	}
	endpoint := url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), User: url.UserPassword(user, password)}
	p := &coreProcess{cmd: cmd, done: make(chan struct{}), dir: dir, baseURL: "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(controller)), secret: secret, endpoint: endpoint.String(), session: session, mixedPort: port, controllerPort: controller, password: password, started: time.Now(), client: &http.Client{Timeout: 35 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	go func() { _ = cmd.Wait(); cancel(); close(p.done) }()
	readyCtx, readyCancel := context.WithTimeout(ctx, 10*time.Second)
	defer readyCancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var version map[string]any
		probeCtx, probeCancel := context.WithTimeout(readyCtx, 300*time.Millisecond)
		probeErr := p.request(probeCtx, http.MethodGet, "/version", nil, &version)
		probeCancel()
		if probeErr == nil && p.alive() {
			return p, nil
		}
		select {
		case <-p.done:
			p.stop()
			return nil, errors.New("mihomo exited before becoming ready; check the executable version and node configuration")
		case <-readyCtx.Done():
			p.stop()
			return nil, errors.New("mihomo controller did not become ready")
		case <-ticker.C:
		}
	}
}
