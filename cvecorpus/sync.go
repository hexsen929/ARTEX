package cvecorpus

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const nvdEndpoint = "https://services.nvd.nist.gov/rest/json/cves/2.0"

var validID = regexp.MustCompile(`^CVE-[0-9]{4}-[0-9]{4,}$`)

type SyncResult struct {
	Days      int    `json:"days"`
	Fetched   int    `json:"fetched"`
	Written   int    `json:"written"`
	Skipped   int    `json:"skipped"`
	Pages     int    `json:"pages"`
	From      string `json:"from"`
	To        string `json:"to"`
	ElapsedMS int64  `json:"elapsed_ms"`
}
type SyncOptions struct {
	Days     int
	APIKey   string
	Progress func(SyncResult)
}
type nvdDescription struct{ Lang, Value string }
type nvdReference struct {
	URL string `json:"url"`
}
type nvdMatch struct {
	Criteria   string `json:"criteria"`
	Vulnerable *bool  `json:"vulnerable"`
}
type nvdNode struct {
	Matches  []nvdMatch `json:"cpeMatch"`
	Nodes    []nvdNode  `json:"nodes"`
	Children []nvdNode  `json:"children"`
}
type nvdCVE struct {
	ID             string           `json:"id"`
	Published      string           `json:"published"`
	LastModified   string           `json:"lastModified"`
	Descriptions   []nvdDescription `json:"descriptions"`
	References     []nvdReference   `json:"references"`
	Configurations []struct {
		Nodes []nvdNode `json:"nodes"`
	} `json:"configurations"`
}
type nvdResponse struct {
	Total           int `json:"totalResults"`
	Start           int `json:"startIndex"`
	PerPage         int `json:"resultsPerPage"`
	Vulnerabilities []struct {
		CVE nvdCVE `json:"cve"`
	} `json:"vulnerabilities"`
}
type syncConfig struct {
	endpoint string
	client   *http.Client
	now      func() time.Time
	delay    time.Duration
}

// Sync pages through an official NVD last-modified window. Page transactions are
// durable and idempotent; the checkpoint advances only after every page succeeds.
// The caller prepares the managed copy and serializes sync admission.
func Sync(ctx context.Context, path string, o SyncOptions) (SyncResult, error) {
	delay := 7 * time.Second
	if o.APIKey != "" {
		delay = time.Second
	}
	return syncWith(ctx, path, o, syncConfig{nvdEndpoint, &http.Client{Timeout: 60 * time.Second}, time.Now, delay})
}
func syncWith(ctx context.Context, path string, o SyncOptions, cfg syncConfig) (result SyncResult, err error) {
	started := time.Now()
	defer func() {
		result.ElapsedMS = time.Since(started).Milliseconds()
		if o.Progress != nil {
			o.Progress(result)
		}
	}()
	if o.Days < 0 || o.Days > 120 {
		return result, fmt.Errorf("days must be between 0 (checkpoint) and 120")
	}
	d, err := open(path, true)
	if err != nil {
		return result, err
	}
	defer d.Close()
	to := cfg.now().UTC()
	days := o.Days
	from := to.AddDate(0, 0, -days)
	if days == 0 {
		var checkpoint string
		e := d.QueryRowContext(ctx, `SELECT value FROM openai_cve_sync WHERE key='last_success'`).Scan(&checkpoint)
		if e != nil && e != sql.ErrNoRows {
			return result, e
		}
		if checkpoint != "" {
			last, e := time.Parse(time.RFC3339Nano, checkpoint)
			if e != nil {
				return result, fmt.Errorf("invalid CVE synchronization checkpoint")
			}
			from = last.Add(-10 * time.Minute)
			if from.Before(to.AddDate(0, 0, -120)) {
				return result, fmt.Errorf("CVE checkpoint is more than 120 days old; explicit backfill is required")
			}
			if from.After(to) {
				return result, fmt.Errorf("CVE checkpoint is in the future")
			}
		} else {
			days = 7
			from = to.AddDate(0, 0, -days)
		}
	}
	result.Days = days
	result.From = from.Format(time.RFC3339Nano)
	result.To = to.Format(time.RFC3339Nano)
	index := 0
	nextRequest := time.Time{}
	for {
		q := url.Values{}
		q.Set("lastModStartDate", from.Format("2006-01-02T15:04:05.000Z"))
		q.Set("lastModEndDate", to.Format("2006-01-02T15:04:05.000Z"))
		q.Set("resultsPerPage", "2000")
		q.Set("startIndex", strconv.Itoa(index))
		var page nvdResponse
		for attempt := 0; ; attempt++ {
			if err = waitFor(ctx, time.Until(nextRequest)); err != nil {
				return result, err
			}
			req, e := http.NewRequestWithContext(ctx, http.MethodGet, cfg.endpoint+"?"+q.Encode(), nil)
			if e != nil {
				return result, e
			}
			req.Header.Set("User-Agent", "OpenAI-cve-sync/2")
			if o.APIKey != "" {
				req.Header.Set("apiKey", o.APIKey)
			}
			nextRequest = time.Now().Add(cfg.delay)
			resp, e := cfg.client.Do(req)
			if e != nil {
				return result, fmt.Errorf("NVD request failed: %w", e)
			}
			body, e := io.ReadAll(io.LimitReader(resp.Body, (64<<20)+1))
			resp.Body.Close()
			if e != nil {
				return result, e
			}
			if len(body) > 64<<20 {
				return result, fmt.Errorf("NVD page exceeds 64 MiB")
			}
			if resp.StatusCode != http.StatusOK {
				if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt < 3 {
					backoff := time.Duration(attempt+1) * 7 * time.Second
					if secs, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && secs > 0 {
						backoff = time.Duration(min(secs, 120)) * time.Second
					}
					if err = waitFor(ctx, backoff); err != nil {
						return result, err
					}
					continue
				}
				return result, fmt.Errorf("NVD returned HTTP %d", resp.StatusCode)
			}
			if err = json.Unmarshal(body, &page); err != nil {
				return result, fmt.Errorf("invalid NVD response: %w", err)
			}
			break
		}
		if page.Start != index || page.Total < 0 || page.Total > 2000000 || len(page.Vulnerabilities) > 2000 {
			return result, fmt.Errorf("inconsistent NVD pagination")
		}
		if len(page.Vulnerabilities) == 0 && index < page.Total {
			return result, fmt.Errorf("NVD returned an empty intermediate page")
		}
		tx, e := d.BeginTx(ctx, nil)
		if e != nil {
			return result, e
		}
		written, skipped := 0, 0
		for _, item := range page.Vulnerabilities {
			entry, ok := convertNVD(item.CVE)
			if !ok {
				skipped++
				continue
			}
			refs, _ := json.Marshal(entry.Refs)
			_, e = tx.ExecContext(ctx, `INSERT INTO cve(id,year,vendor,products,published,desc,refs) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET year=excluded.year,vendor=excluded.vendor,products=excluded.products,published=excluded.published,desc=excluded.desc,refs=excluded.refs`, entry.ID, entry.Year, entry.Vendor, entry.Products, entry.Published, entry.Description, string(refs))
			if e != nil {
				_ = tx.Rollback()
				return result, fmt.Errorf("write CVE page: %w", e)
			}
			written++
		}
		if e = tx.Commit(); e != nil {
			return result, e
		}
		result.Fetched += len(page.Vulnerabilities)
		result.Written += written
		result.Skipped += skipped
		result.Pages++
		if o.Progress != nil {
			o.Progress(result)
		}
		index += len(page.Vulnerabilities)
		if index >= page.Total {
			break
		}
	}
	_, err = d.ExecContext(ctx, `INSERT INTO openai_cve_sync(key,value) VALUES('last_success',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, to.Format(time.RFC3339Nano))
	return result, err
}
func waitFor(ctx context.Context, d time.Duration) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func convertNVD(c nvdCVE) (Entry, bool) {
	e := Entry{ID: c.ID, Refs: []string{}}
	if !validID.MatchString(c.ID) {
		return e, false
	}
	e.Year, _ = strconv.Atoi(strings.Split(c.ID, "-")[1])
	for _, d := range c.Descriptions {
		if e.Description == "" || d.Lang == "en" {
			e.Description = d.Value
		}
		if d.Lang == "en" {
			break
		}
	}
	if strings.TrimSpace(e.Description) == "" {
		return e, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02", "01/02/2006 15:04:05"} {
		if t, err := time.Parse(layout, c.Published); err == nil {
			e.Published = t.UTC().Format("2006-01-02")
			break
		}
	}
	vendors, products := map[string]bool{}, map[string]bool{}
	var visit func(nvdNode)
	visit = func(n nvdNode) {
		for _, m := range n.Matches {
			if m.Vulnerable != nil && !*m.Vulnerable {
				continue
			}
			parts := splitCPE(m.Criteria)
			if len(parts) >= 5 && parts[0] == "cpe" && parts[1] == "2.3" {
				if parts[3] != "" && parts[3] != "*" {
					vendors[parts[3]] = true
				}
				if parts[4] != "" && parts[4] != "*" {
					products[parts[4]] = true
				}
			}
		}
		for _, child := range append(n.Nodes, n.Children...) {
			visit(child)
		}
	}
	for _, cfg := range c.Configurations {
		for _, n := range cfg.Nodes {
			visit(n)
		}
	}
	flatten := func(m map[string]bool) string {
		values := []string{}
		for value := range m {
			values = append(values, value)
		}
		sort.Strings(values)
		return strings.Join(values, ", ")
	}
	e.Vendor = flatten(vendors)
	e.Products = flatten(products)
	seen := map[string]bool{}
	for _, r := range c.References {
		u, err := url.Parse(r.URL)
		if err == nil && (u.Scheme == "http" || u.Scheme == "https") && !seen[r.URL] && len(e.Refs) < 30 {
			e.Refs = append(e.Refs, r.URL)
			seen[r.URL] = true
		}
	}
	return e, true
}
func splitCPE(s string) []string {
	parts := []string{}
	var b strings.Builder
	escaped := false
	for _, r := range s {
		if escaped {
			b.WriteRune(r)
			escaped = false
		} else if r == '\\' {
			escaped = true
		} else if r == ':' {
			parts = append(parts, b.String())
			b.Reset()
		} else {
			b.WriteRune(r)
		}
	}
	parts = append(parts, b.String())
	return parts
}
