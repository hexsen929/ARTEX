package agent

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hexsen929/openai/db"
	"github.com/hexsen929/openai/honeydetect"
)

func observationStringSchema(description string, limit int) map[string]any {
	return map[string]any{"type": "string", "description": description, "maxLength": limit}
}

func validateHoneypotInput(item assetInputItem) error {
	for _, field := range []struct {
		name  string
		value *string
		max   int
	}{{"banner", item.Banner, 8192}, {"http_body", item.HTTPBody, 65536}, {"tls_cert_subject", item.TLSCertSubject, 8192}, {"tls_cert_issuer", item.TLSCertIssuer, 8192}} {
		if field.value != nil && len(*field.value) > field.max {
			return fmt.Errorf("%s observation too large", field.name)
		}
	}
	switch item.TLSCertificateSource {
	case "", "unknown", "origin_observed", "connection_peer":
		return nil
	default:
		return fmt.Errorf("invalid tls_certificate_source")
	}
}

func serviceObservationPort(rawURL string, port int) *int {
	if port > 0 && port <= 65535 {
		return &port
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	if u.Port() != "" {
		n, err := strconv.Atoi(u.Port())
		if err != nil || n < 1 || n > 65535 {
			return nil
		}
		return &n
	}
	n := 0
	switch u.Scheme {
	case "http":
		n = 80
	case "https":
		n = 443
	}
	if n == 0 {
		return nil
	}
	return &n
}

func (item assetInputItem) honeypotObservation() honeydetect.ServiceView {
	var title *string
	if item.PageTitle != "" {
		title = &item.PageTitle
	}
	return honeydetect.ServiceView{Port: serviceObservationPort(item.URL, item.Port), Banner: item.Banner, Title: title, Body: item.HTTPBody, CertSubject: item.TLSCertSubject, CertIssuer: item.TLSCertIssuer, OriginCertificate: item.TLSCertificateSource == "origin_observed"}
}

func (t *ToolSet) recordHoneypotObservation(ctx context.Context, assetID int64, item assetInputItem) {
	if t.as == nil || assetID <= 0 || strings.TrimSpace(item.Type) != "service" {
		return
	}
	a := honeydetect.Evaluate(item.honeypotObservation())
	// A metadata-only re-registration is not a new observation and must not
	// erase an earlier reported signal. The task summary counts it unassessed.
	if a.Status == "unknown" {
		return
	}
	if err := t.as.SaveHoneypotAssessment(ctx, assetID, "agent_reported", a); err != nil {
		slog.Warn("[honeypot] could not store agent-reported static assessment", "asset_id", assetID, "err", err)
	}
}

// HoneypotPlannerContext is read-only situational data for graph_overview. The
// data can prompt independent review; it is never an approval or routing gate.
func HoneypotPlannerContext(ctx context.Context, as *db.AssetStore, taskID int64) map[string]any {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out := map[string]any{"status": "unknown", "caveat": honeydetect.Caveat, "assets": []db.HoneypotAsset{}}
	if as == nil || taskID <= 0 {
		return out
	}
	items, err := as.HoneypotSignalsByTask(ctx, taskID, 20)
	if err != nil {
		return out
	}
	unknown, err := as.UnassessedHoneypotServicesByTask(ctx, taskID)
	if err != nil {
		return out
	}
	out["status"] = "available"
	out["assets"] = items
	out["unassessed_services"] = unknown
	return out
}
