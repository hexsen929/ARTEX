package server

import (
	"bytes"
	"context"

	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// The original VPS client uses its own TOFU file, never ~/.ssh/known_hosts.
// Serialize check+append so concurrent first connections cannot trust two keys.
var operatorKnownHostsMu sync.Mutex

func operatorVPSHostKeyCallback(path, configuredHost string, pin map[string]string) ssh.HostKeyCallback {
	return func(host string, remote net.Addr, key ssh.PublicKey) error {
		if pin["key"] != "" {
			if pin["host"] != configuredHost || pin["key"] != ssh.FingerprintSHA256(key) {
				return fmt.Errorf("SSH host key differs from explicit pin: %s", ssh.FingerprintSHA256(key))
			}
			return nil
		}
		operatorKnownHostsMu.Lock()
		defer operatorKnownHostsMu.Unlock()
		check, err := knownhosts.New(path)
		if err == nil {
			err = check(host, remote, key)
			if err == nil {
				return nil
			}
			var unknown *knownhosts.KeyError
			if !errors.As(err, &unknown) || len(unknown.Want) != 0 {
				return fmt.Errorf("SSH host key mismatch for %s in %s: %w", host, path, err)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(f, knownhosts.Line([]string{knownhosts.Normalize(host)}, key))
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
}

type vpsHost struct {
	ID                           int64  `json:"id"`
	Version                      int64  `json:"version"`
	Kind                         string `json:"kind"`
	Label                        string `json:"label"`
	Host                         string `json:"host"`
	Port                         int    `json:"port"`
	User                         string `json:"user"`
	Note                         string `json:"note"`
	Enabled                      bool   `json:"enabled"`
	PreferCallback               bool   `json:"prefer_callback"`
	PreferEgress                 bool   `json:"prefer_egress"`
	SocksUser                    string `json:"socks_user"`
	HostKey                      string `json:"host_key_sha256"`
	HasKey                       bool   `json:"has_key"`
	HasPassword                  bool   `json:"has_password"`
	HasSocksPassword             bool   `json:"has_socks_password"`
	key, password, socksPassword string
}

const vpsColumns = `id,version,kind,label,host,port,user_name,note,enabled,prefer_callback,prefer_egress,socks_user,host_key_sha256,ssh_key,ssh_password,socks_password`

func scanVPS(row interface{ Scan(...any) error }) (*vpsHost, error) {
	v := new(vpsHost)
	err := row.Scan(&v.ID, &v.Version, &v.Kind, &v.Label, &v.Host, &v.Port, &v.User, &v.Note, &v.Enabled, &v.PreferCallback, &v.PreferEgress, &v.SocksUser, &v.HostKey, &v.key, &v.password, &v.socksPassword)
	v.HasKey = v.key != ""
	v.HasPassword = v.password != ""
	v.HasSocksPassword = v.socksPassword != ""
	return v, err
}
func (s *Server) registerVPSRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/vps", s.listVPSHosts)
	mux.HandleFunc("POST /api/vps", s.saveVPSHost)
	mux.HandleFunc("PUT /api/vps/{id}", s.saveVPSHost)
	mux.HandleFunc("DELETE /api/vps/{id}", s.deleteVPSHost)
	mux.HandleFunc("POST /api/vps/{id}/check", s.checkVPSHost)
	mux.HandleFunc("POST /api/vps/{id}/exec", s.execVPSHost)
	mux.HandleFunc("POST /api/vps/{id}/use-egress", s.useVPSEgress)
}
func (s *Server) listVPSHosts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.m.pg.QueryContext(r.Context(), `SELECT `+vpsColumns+` FROM vps_hosts ORDER BY id LIMIT 128`)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer rows.Close()
	items := []*vpsHost{}
	for rows.Next() {
		row, err := scanVPS(rows)
		if err != nil {
			extensionError(w, err)
			return
		}
		items = append(items, row)
	}
	if err = rows.Err(); err != nil {
		extensionError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (s *Server) saveVPSHost(w http.ResponseWriter, r *http.Request) {
	var input struct {
		vpsHost
		Key           *string `json:"ssh_key"`
		Password      *string `json:"ssh_password"`
		SocksPassword *string `json:"socks_password"`
	}
	if !reportDecode(w, r, &input) {
		return
	}
	input.Host = strings.TrimSpace(input.Host)
	if input.Host == "" || len(input.Host) > 253 || strings.ContainsAny(input.Host, "/\\@\r\n\t ") || input.Port < 1 || input.Port > 65535 || len(input.Label) > 200 || len(input.Note) > 8000 || len(input.User) > 200 || (input.Kind != "ssh" && input.Kind != "socks5") {
		writeErr(w, 400, "Invalid registered host fields")
		return
	}
	if input.HostKey != "" && (!strings.HasPrefix(input.HostKey, "SHA256:") || len(input.HostKey) > 100) {
		writeErr(w, 400, "Invalid SSH host key fingerprint")
		return
	}
	tx, err := s.m.pg.BeginTx(r.Context(), nil)
	if err != nil {
		extensionError(w, err)
		return
	}
	defer tx.Rollback()
	var old *vpsHost
	if r.PathValue("id") != "" {
		id, e := pathID(r, "id")
		if e != nil || (input.ID != 0 && input.ID != id) {
			writeErr(w, 400, "Invalid host ID")
			return
		}
		old, err = scanVPS(tx.QueryRow(`SELECT `+vpsColumns+` FROM vps_hosts WHERE id=$1 FOR UPDATE`, id))
		if err != nil {
			extensionError(w, err)
			return
		}
		if input.Version != old.Version {
			extensionError(w, sql.ErrNoRows)
			return
		}
		input.ID = id
	} else {
		if input.ID != 0 || input.Version != 0 {
			writeErr(w, 400, "New host cannot specify a version")
			return
		}
		if _, err = tx.Exec(`SELECT pg_advisory_xact_lock(7337741061)`); err != nil {
			extensionError(w, err)
			return
		}
		var count int
		if err = tx.QueryRow(`SELECT count(*) FROM vps_hosts`).Scan(&count); err != nil {
			extensionError(w, err)
			return
		}
		if count >= 128 {
			writeErr(w, 413, "At most 128 registered hosts are allowed")
			return
		}
		old = &vpsHost{}
	}
	changed := input.ID > 0 && (input.Host != old.Host || input.Port != old.Port || input.User != old.User || input.Kind != old.Kind)
	if changed && ((old.HasKey && input.Key == nil) || (old.HasPassword && input.Password == nil) || (old.HasSocksPassword && input.SocksPassword == nil)) {
		writeErr(w, 400, "Changing the destination requires new credentials or explicit clearing")
		return
	}
	enc := func(kind string, value *string, previous string) (string, error) {
		if value == nil {
			return previous, nil
		}
		if len(*value) > 64<<10 {
			return "", errors.New("secret too large")
		}
		return s.m.pg.SealControlSecret(kind, *value)
	}
	key, err := enc("vps_key", input.Key, old.key)
	if err != nil {
		extensionError(w, err)
		return
	}
	password, err := enc("vps_password", input.Password, old.password)
	if err != nil {
		extensionError(w, err)
		return
	}
	socks, err := enc("vps_socks", input.SocksPassword, old.socksPassword)
	if err != nil {
		extensionError(w, err)
		return
	}
	if input.ID == 0 {
		err = tx.QueryRow(`INSERT INTO vps_hosts(kind,label,host,port,user_name,note,enabled,prefer_callback,prefer_egress,socks_user,host_key_sha256,ssh_key,ssh_password,socks_password)VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)RETURNING id,version`, input.Kind, input.Label, input.Host, input.Port, input.User, input.Note, input.Enabled, input.PreferCallback, input.PreferEgress, input.SocksUser, input.HostKey, key, password, socks).Scan(&input.ID, &input.Version)
	} else {
		err = tx.QueryRow(`UPDATE vps_hosts SET version=version+1,kind=$2,label=$3,host=$4,port=$5,user_name=$6,note=$7,enabled=$8,prefer_callback=$9,prefer_egress=$10,socks_user=$11,host_key_sha256=$12,ssh_key=$13,ssh_password=$14,socks_password=$15,updated_at=now()WHERE id=$1 RETURNING version`, input.ID, input.Kind, input.Label, input.Host, input.Port, input.User, input.Note, input.Enabled, input.PreferCallback, input.PreferEgress, input.SocksUser, input.HostKey, key, password, socks).Scan(&input.Version)
	}
	if err != nil {
		extensionError(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		extensionError(w, err)
		return
	}
	input.HasKey = key != ""
	input.HasPassword = password != ""
	input.HasSocksPassword = socks != ""
	writeJSON(w, 200, input.vpsHost)
}
func (s *Server) deleteVPSHost(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	version, e := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil || e != nil || version < 1 {
		writeErr(w, 400, "Invalid host ID or version")
		return
	}
	res, err := s.m.pg.ExecContext(r.Context(), `DELETE FROM vps_hosts WHERE id=$1 AND version=$2`, id, version)
	if err != nil {
		extensionError(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		extensionError(w, sql.ErrNoRows)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

type boundedOperatorOutput struct {
	b         bytes.Buffer
	remaining int
	truncated bool
}

func (w *boundedOperatorOutput) Write(b []byte) (int, error) {
	n := len(b)
	if len(b) > w.remaining {
		b = b[:w.remaining]
		w.truncated = true
	}
	w.b.Write(b)
	w.remaining -= len(b)
	return n, nil
}
func (s *Server) runVPSCommand(ctx context.Context, id int64, command string) (map[string]any, error) {
	v, err := scanVPS(s.m.pg.QueryRowContext(ctx, `SELECT `+vpsColumns+` FROM vps_hosts WHERE id=$1`, id))
	if err != nil {
		return nil, err
	}
	if !v.Enabled || v.Kind != "ssh" {
		return nil, errors.New("enabled SSH host required")
	}
	auth := []ssh.AuthMethod{}
	if v.key != "" {
		key, e := s.m.pg.OpenControlSecret("vps_key", v.key)
		if e != nil {
			return nil, e
		}
		signer, e := ssh.ParsePrivateKey([]byte(key))
		if e != nil {
			return nil, errors.New("invalid stored private key")
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if v.password != "" {
		password, e := s.m.pg.OpenControlSecret("vps_password", v.password)
		if e != nil {
			return nil, e
		}
		auth = append(auth, ssh.Password(password))
	}
	if len(auth) == 0 {
		return nil, errors.New("SSH credentials not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	address := net.JoinHostPort(v.Host, strconv.Itoa(v.Port))
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(120 * time.Second))
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	config := &ssh.ClientConfig{User: v.User, Auth: auth, HostKeyCallback: operatorVPSHostKeyCallback(filepath.Join(s.m.dir, "vps_known_hosts"), v.Host, map[string]string{"host": v.Host, "key": v.HostKey}), Timeout: 10 * time.Second}
	cc, ch, rq, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		return nil, err
	}
	client := ssh.NewClient(cc, ch, rq)
	defer client.Close()
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	stdout, stderr := &boundedOperatorOutput{remaining: 1 << 20}, &boundedOperatorOutput{remaining: 1 << 20}
	session.Stdout = stdout
	session.Stderr = stderr
	start := time.Now()
	err = session.Run(command)
	out := map[string]any{"stdout": stdout.b.String(), "stderr": stderr.b.String(), "truncated": stdout.truncated || stderr.truncated, "duration_ms": time.Since(start).Milliseconds()}
	if err != nil {
		out["error"] = "Remote command failed"
	}
	return out, err
}
func (s *Server) checkVPSHost(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	out, err := s.runVPSCommand(r.Context(), id, "printf 'OPENAI_VPS_CHECK\\n'")
	if err != nil {
		writeErr(w, 502, "Registered host check failed")
		return
	}
	writeJSON(w, 200, out)
}
func (s *Server) execVPSHost(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var input struct {
		Command string `json:"command"`
	}
	if !reportDecode(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.Command) == "" || len(input.Command) > 32<<10 {
		writeErr(w, 400, "Command required, at most 32 KiB")
		return
	}
	out, err := s.runVPSCommand(r.Context(), id, input.Command)
	if err != nil && out == nil {
		writeErr(w, 502, "Registered host command failed")
		return
	}
	writeJSON(w, 200, out)
}

// useVPSEgress selects a registered SOCKS endpoint without exposing its saved
// password to the browser. The explicit version prevents a stale row from
// selecting an edited destination. A managed pool must be disabled first.
func (s *Server) useVPSEgress(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeErr(w, 400, "Invalid host ID")
		return
	}
	var input struct {
		Version int64 `json:"version"`
	}
	if !reportDecode(w, r, &input) {
		return
	}
	if input.Version < 1 {
		writeErr(w, 400, "A current host version is required")
		return
	}
	if s.proxyPool != nil && s.proxyPool.Config().Enabled {
		writeErr(w, 409, "Disable the managed proxy pool before selecting a registered SOCKS egress")
		return
	}
	v, err := scanVPS(s.m.pg.QueryRowContext(r.Context(), `SELECT `+vpsColumns+` FROM vps_hosts WHERE id=$1`, id))
	if err != nil {
		extensionError(w, err)
		return
	}
	if v.Version != input.Version {
		extensionError(w, sql.ErrNoRows)
		return
	}
	if !v.Enabled || v.Kind != "socks5" {
		writeErr(w, 400, "An enabled SOCKS5 host is required")
		return
	}
	password, err := s.m.pg.OpenControlSecret("vps_socks", v.socksPassword)
	if err != nil {
		writeErr(w, 500, "Cannot read the registered SOCKS credentials")
		return
	}
	u := &url.URL{Scheme: "socks5", Host: net.JoinHostPort(v.Host, strconv.Itoa(v.Port))}
	if v.SocksUser != "" || password != "" {
		u.User = url.UserPassword(v.SocksUser, password)
	}
	before := s.m.GlobalProxy()
	if err = s.m.SetGlobalProxy(u.String()); err != nil {
		writeErr(w, 500, "Cannot apply the registered SOCKS egress")
		return
	}
	if s.browser != nil {
		s.browser.InvalidateProxy()
	}
	s.cfgMu.Lock()
	cfg, on := s.llmCfg, s.llmOn
	s.cfgMu.Unlock()
	if on {
		if err = s.applyLLM(cfg); err != nil {
			_ = s.m.SetGlobalProxy(before)
			_ = s.applyLLM(cfg)
			writeErr(w, 500, "Cannot rebuild the task egress; previous global proxy restored")
			return
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "id": v.ID, "global_proxy_set": true})
}
