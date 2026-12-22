package db

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type TargetRisk struct {
	ID             int64     `json:"id"`
	TaskID         int64     `json:"task_id"`
	Host           string    `json:"host"`
	ResponseLevel  int       `json:"response_level"`
	BusinessImpact int       `json:"business_impact"`
	DiscoveryRisk  int       `json:"discovery_risk"`
	Signals        string    `json:"signals"`
	SignalCount    int       `json:"signal_count"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func normalizeRiskHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
		raw = u.Hostname()
	} else if host, _, err := net.SplitHostPort(raw); err == nil {
		raw = host
	}
	raw = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), ".")
	return raw
}

// RecordTargetRiskResponse adjusts a task's host profile only for a clear
// defense signal or an ordinary successful response. Other statuses remain
// available to the caller and do not change the risk estimate.
func (d *DB) RecordTargetRiskResponse(ctx context.Context, taskID int64, rawHost string, status int) (bool, error) {
	return d.RecordTargetRiskObservation(ctx, taskID, rawHost, status, "")
}

// Only structured defense signals are stored. Response bodies and credentials
// never enter the risk table. Quiet successes must be consecutive to lower risk.
func (d *DB) RecordTargetRiskObservation(ctx context.Context, taskID int64, rawHost string, status int, body string) (bool, error) {
	host := normalizeRiskHost(rawHost)
	if taskID <= 0 || host == "" || len(host) > 253 {
		return false, errors.New("task id and a valid target host are required")
	}
	signal := "HTTP " + strconv.Itoa(status)
	snippet := strings.ToLower(body[:min(len(body), 32768)])
	defense := status == 403 || status == 429
	for _, marker := range []string{"g-recaptcha", "hcaptcha", "cf-chl-", "cf-turnstile", "captcha required", "verify you are human", "unusual traffic", "ip has been blocked", "ip address is blocked", "访问过于频繁", "请输入验证码", "人机验证", "访问已被拦截", "ip已封禁"} {
		if strings.Contains(snippet, marker) {
			defense = true
			signal = "CAPTCHA or access restriction"
			break
		}
	}
	quiet := status >= 200 && status < 400 && !defense
	if !defense && !quiet {
		_, err := d.ExecContext(ctx, `UPDATE target_risk SET quiet_success_count=0 WHERE task_id=$1 AND host=$2`, taskID, host)
		return false, err
	}
	_, err := d.ExecContext(ctx, `INSERT INTO target_risk(task_id,host,response_level,business_impact,discovery_risk,signals,signal_count,quiet_success_count)
 VALUES($1,$2,CASE WHEN $3 THEN 4 ELSE 3 END,3,CASE WHEN $3 THEN 40 ELSE 20 END,$4,1,CASE WHEN $3 THEN 0 ELSE 1 END)
 ON CONFLICT(task_id,host) DO UPDATE SET
 response_level=CASE WHEN $3 THEN LEAST(5,target_risk.response_level+1) WHEN target_risk.quiet_success_count+1>=10 THEN GREATEST(1,target_risk.response_level-1) ELSE target_risk.response_level END,
 discovery_risk=CASE WHEN $3 THEN LEAST(100,target_risk.discovery_risk+20) WHEN target_risk.quiet_success_count+1>=10 THEN GREATEST(0,target_risk.discovery_risk-5) ELSE target_risk.discovery_risk END,
 quiet_success_count=CASE WHEN $3 OR target_risk.quiet_success_count+1>=10 THEN 0 ELSE target_risk.quiet_success_count+1 END,
 signals=right(concat_ws(', ',NULLIF(target_risk.signals,''),$4),512),signal_count=target_risk.signal_count+1,updated_at=now()`, taskID, host, defense, signal)
	return err == nil, err
}

func (d *DB) ListTaskTargetRisks(ctx context.Context, taskID int64) ([]TargetRisk, error) {
	rows, err := d.QueryContext(ctx, `SELECT id,task_id,host,response_level,business_impact,discovery_risk,signals,signal_count,created_at,updated_at
FROM target_risk WHERE task_id=$1 ORDER BY discovery_risk DESC,response_level DESC,host`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TargetRisk{}
	for rows.Next() {
		var risk TargetRisk
		if err := rows.Scan(&risk.ID, &risk.TaskID, &risk.Host, &risk.ResponseLevel, &risk.BusinessImpact, &risk.DiscoveryRisk, &risk.Signals, &risk.SignalCount, &risk.CreatedAt, &risk.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, risk)
	}
	return out, rows.Err()
}

func (d *DB) SetTaskTargetBusinessImpact(ctx context.Context, taskID int64, rawHost string, level int) (*TargetRisk, error) {
	host := normalizeRiskHost(rawHost)
	if taskID <= 0 || host == "" || level < 1 || level > 5 {
		return nil, errors.New("task, host, and business impact 1-5 are required")
	}
	var out TargetRisk
	err := d.QueryRowContext(ctx, `UPDATE target_risk SET business_impact=$3,updated_at=now() WHERE task_id=$1 AND host=$2
 RETURNING id,task_id,host,response_level,business_impact,discovery_risk,signals,signal_count,created_at,updated_at`, taskID, host, level).Scan(&out.ID, &out.TaskID, &out.Host, &out.ResponseLevel, &out.BusinessImpact, &out.DiscoveryRisk, &out.Signals, &out.SignalCount, &out.CreatedAt, &out.UpdatedAt)
	return &out, err
}
