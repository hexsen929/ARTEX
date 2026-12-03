package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

// KBIntentContext returns bounded retrieval hints for this task's exact current
// intent. Only asset identity/product fields are selected; authentication,
// arbitrary extra data and response bodies never become an implicit KB query.
func (d *DB) KBIntentContext(ctx context.Context, taskID, intentID int64) (string, error) {
	if taskID <= 0 || intentID <= 0 {
		return "", nil
	}
	var raw []byte
	err := d.QueryRowContext(ctx, `SELECT n.payload FROM tasks t JOIN exploration_nodes n ON n.exploration_id=t.exploration_id WHERE t.id=$1 AND t.deleted_at IS NULL AND n.id=$2 AND n.kind='intent' AND n.state<>'deleted'`, taskID, intentID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var payload struct {
		Summary     string  `json:"summary"`
		Description string  `json:"description"`
		AssetIDs    []int64 `json:"asset_ids"`
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		return "", err
	}
	if len(payload.AssetIDs) > 16 {
		payload.AssetIDs = payload.AssetIDs[:16]
	}
	if payload.AssetIDs == nil {
		payload.AssetIDs = []int64{}
	}
	parts := []string{kbQueryClip(payload.Summary, 800), kbQueryClip(payload.Description, 300)}
	rows, err := d.QueryContext(ctx, `SELECT COALESCE(a.domain,''),COALESCE(a.ip,''),COALESCE(a.url,''),COALESCE(a.service_name,''),COALESCE(a.page_title,''),COALESCE(array_to_string(a.technologies,' '),'')
FROM assets a JOIN exploration_nodes n ON n.id=$2 JOIN tasks t ON t.id=$1 AND t.exploration_id=n.exploration_id AND t.deleted_at IS NULL
WHERE n.kind='intent' AND n.state<>'deleted' AND (a.id=ANY($3::bigint[]) OR EXISTS(SELECT 1 FROM exploration_anchors ea WHERE ea.node_id=n.id AND ea.asset_id=a.id)) ORDER BY a.id LIMIT 16`, taskID, intentID, payload.AssetIDs)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var domain, ip, rawURL, service, title, technologies string
		if err = rows.Scan(&domain, &ip, &rawURL, &service, &title, &technologies); err != nil {
			return "", err
		}
		if u, parseErr := url.Parse(rawURL); parseErr == nil && u.Hostname() != "" {
			// Query parameters, userinfo and fragments can contain credentials.
			rawURL = u.Hostname()
		} else {
			rawURL = ""
		}
		parts = append(parts, kbQueryClip(strings.Join([]string{domain, ip, rawURL, service, title, technologies}, " "), 300))
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return kbQueryClip(strings.Join(parts, " "), 1600), nil
}

func kbQueryClip(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	return string(runes[:min(len(runes), limit)])
}
