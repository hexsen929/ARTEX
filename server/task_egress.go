package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const taskEgressEchoURL = "https://api.ipify.org?format=json"

type taskEgressRoute struct {
	TaskProxyRoute
	PoolNodeID string `json:"pool_node_id,omitempty"`
}

type taskEgressIPResult struct {
	OK        bool   `json:"ok"`
	IP        string `json:"ip,omitempty"`
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
}

type taskEgressReport struct {
	TaskID    int64               `json:"task_id"`
	Route     taskEgressRoute     `json:"route"`
	ProbeURL  string              `json:"probe_url"`
	CheckedAt *time.Time          `json:"checked_at,omitempty"`
	Task      *taskEgressIPResult `json:"task,omitempty"`
	Direct    *taskEgressIPResult `json:"direct,omitempty"`
	SameIP    *bool               `json:"same_ip,omitempty"`
}

func (s *Server) taskEgressRoute(ctx context.Context, taskID int64) taskEgressRoute {
	route := taskEgressRoute{TaskProxyRoute: s.m.TaskProxyRouteStatus(ctx, taskID)}
	if route.Mode == "global" && s.proxyPool != nil {
		route.PoolNodeID = s.proxyPool.Snapshot().CurrentID
	}
	return route
}

// GET reads local routing metadata only. POST explicitly measures the same
// task resolver used by workers; a failed task route never falls back to direct.
func (s *Server) intranetTaskEgress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	taskID, err := s.intranetWorkspaceScope(r, true)
	if err != nil {
		writeIntranetScopeError(w, err)
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, taskEgressReport{TaskID: taskID, Route: s.taskEgressRoute(r.Context(), taskID), ProbeURL: taskEgressEchoURL})
		return
	}
	var input struct {
		CompareDirect bool `json:"compare_direct"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		writeErr(w, 400, "invalid egress probe request")
		return
	}
	done, err := s.beginIntranetTaskOperation(taskID)
	if err != nil {
		writeErr(w, 409, "任务正在删除或归档，暂不能检测出口")
		return
	}
	defer done()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	writeJSON(w, 200, s.measureTaskEgress(ctx, taskID, taskEgressEchoURL, input.CompareDirect))
}

func (s *Server) measureTaskEgress(ctx context.Context, taskID int64, echoURL string, compareDirect bool) taskEgressReport {
	report := taskEgressReport{TaskID: taskID, Route: s.taskEgressRoute(ctx, taskID), ProbeURL: echoURL}
	now := time.Now().UTC()
	report.CheckedAt = &now
	if report.Route.Mode == "blocked" {
		report.Task = &taskEgressIPResult{Error: "任务出口已阻断，未发起检测", ErrorCode: "route_unavailable"}
		return report
	}
	proxyAddr, caPath, err := s.m.TaskProxyForTaskChecked(ctx, taskID)
	if err != nil || proxyAddr == "" && report.Route.Mode != "direct" {
		report.Task = &taskEgressIPResult{Error: "任务代理不可用，未回落直连", ErrorCode: "route_unavailable"}
		return report
	}
	var task, direct taskEgressIPResult
	var requests sync.WaitGroup
	requests.Add(1)
	go func() {
		defer requests.Done()
		task = probeTaskEgressIP(ctx, echoURL, proxyAddr, caPath)
	}()
	if compareDirect {
		requests.Add(1)
		go func() {
			defer requests.Done()
			direct = probeTaskEgressIP(ctx, echoURL, "", "")
		}()
	}
	requests.Wait()
	current := s.taskEgressRoute(ctx, taskID)
	if current != report.Route {
		task = taskEgressIPResult{Error: "检测期间出口配置已变化，请重新检测", ErrorCode: "route_changed"}
		report.Route = current
	}
	report.Task = &task
	if compareDirect {
		report.Direct = &direct
		if task.OK && direct.OK {
			same := task.IP == direct.IP
			report.SameIP = &same
		}
	}
	now = time.Now().UTC()
	return report
}

// The echo URL is fixed by the handler. Never forward UI auth, target cookies,
// proxy credentials or raw transport errors into a request/result body.
func probeTaskEgressIP(ctx context.Context, echoURL, proxyAddr, caPath string) taskEgressIPResult {
	failed := func(code, message string) taskEgressIPResult {
		return taskEgressIPResult{ErrorCode: code, Error: message}
	}
	transport := &http.Transport{
		Proxy: nil, DisableKeepAlives: true,
		DialContext:           (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
	}
	defer transport.CloseIdleConnections()
	if proxyAddr != "" {
		u, err := url.Parse(proxyAddr)
		if err != nil || u.Host == "" || u.Scheme != "http" {
			return failed("route_unavailable", "任务代理地址无效")
		}
		transport.Proxy = http.ProxyURL(u)
	}
	if caPath != "" {
		pem, err := os.ReadFile(caPath)
		pool, poolErr := x509.SystemCertPool()
		if poolErr != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			return failed("tls_setup", "任务录制代理证书不可用")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	client := &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, echoURL, nil)
	if err != nil {
		return failed("invalid_request", "出口回显服务地址无效")
	}
	req.Header.Set("Accept", "application/json, text/plain")
	req.Header.Set("Cache-Control", "no-cache")
	response, err := client.Do(req)
	if err != nil {
		return failed("network", "出口 IP 检测失败，请检查代理或回显服务")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return failed("http_status", "出口回显服务未返回成功响应")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil || len(body) > 4096 {
		return failed("invalid_response", "出口回显响应无效")
	}
	raw := strings.TrimSpace(string(body))
	var object struct {
		IP string `json:"ip"`
	}
	if json.Unmarshal(body, &object) == nil && object.IP != "" {
		raw = strings.TrimSpace(object.IP)
	}
	ip := net.ParseIP(raw)
	if ip == nil {
		return failed("invalid_response", "出口回显响应未包含有效 IP")
	}
	return taskEgressIPResult{OK: true, IP: ip.String()}
}
