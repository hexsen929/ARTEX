// Package honeydetect classifies already collected service observations. It
// performs no network requests and never changes scope, approvals or execution.
package honeydetect

import (
	_ "embed"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
)

const Caveat = "Heuristic static-signature signals, not a calibrated probability or confirmation. Missing observations and no signature match do not establish that an asset is safe. No automatic blocking or scope changes."
const MaxFieldBytes = 64 << 10

// A nil field means unknown; a pointer to an empty string means observed empty.
// Peer certificates from a recording/MITM proxy are not origin observations.
type ServiceView struct {
	Port                                         *int
	Banner, Title, Body, CertSubject, CertIssuer *string
	OriginCertificate                            bool
}

type Rule struct {
	Port        *int   `json:"port,omitempty"`
	Banner      string `json:"banner_substr,omitempty"`
	Title       string `json:"http_title_substr,omitempty"`
	Body        string `json:"http_body_substr,omitempty"`
	CertSubject string `json:"cert_subject_substr,omitempty"`
	CertIssuer  string `json:"cert_issuer_substr,omitempty"`
}

type Signature struct {
	Name      string  `json:"name"`
	Product   string  `json:"product"`
	Score     float64 `json:"score"`
	Reference string  `json:"reference"`
	Match     Rule    `json:"match"`
}

// A match stores identifiers and provenance, never the observed body or secret.
type Match struct {
	Signature string   `json:"signature"`
	Product   string   `json:"product"`
	Score     float64  `json:"score"`
	Reference string   `json:"reference"`
	Fields    []string `json:"fields"`
}

type Assessment struct {
	Status          string            `json:"status"` // unknown | no_signature_match | suspected
	Score           float64           `json:"score"`
	Matches         []Match           `json:"matches"`
	ObservedFields  []string          `json:"observed_fields"`
	UnknownFields   []string          `json:"unknown_fields"`
	TruncatedFields []string          `json:"truncated_fields,omitempty"`
	UnknownReasons  map[string]string `json:"unknown_reasons,omitempty"`
	Caveat          string            `json:"caveat"`
}

type Engine struct{ signatures []Signature }

//go:embed signatures.json
var embedded []byte

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
var ErrSignatures = errors.New("invalid or oversized honeypot signature catalog")

func New(raw []byte) (*Engine, error) {
	if len(raw) == 0 || len(raw) > 256<<10 {
		return nil, ErrSignatures
	}
	var catalog struct {
		Signatures []Signature `json:"signatures"`
	}
	if json.Unmarshal(raw, &catalog) != nil || len(catalog.Signatures) == 0 || len(catalog.Signatures) > 256 {
		return nil, ErrSignatures
	}
	seen := map[string]bool{}
	for _, s := range catalog.Signatures {
		if !namePattern.MatchString(s.Name) || seen[s.Name] || s.Product == "" || len(s.Product) > 100 || s.Reference == "" || len(s.Reference) > 2000 || math.IsNaN(s.Score) || math.IsInf(s.Score, 0) || s.Score <= 0 || s.Score > 1 {
			return nil, ErrSignatures
		}
		seen[s.Name] = true
		m := s.Match
		if m.Port != nil && (*m.Port < 1 || *m.Port > 65535) {
			return nil, ErrSignatures
		}
		fields := []string{m.Banner, m.Title, m.Body, m.CertSubject, m.CertIssuer}
		n := 0
		for _, f := range fields {
			if len(f) > 1000 {
				return nil, ErrSignatures
			}
			if strings.TrimSpace(f) != "" {
				n++
			}
		}
		// A port alone cannot identify a honeypot.
		if n == 0 {
			return nil, ErrSignatures
		}
	}
	return &Engine{signatures: catalog.Signatures}, nil
}

var defaultEngine = func() *Engine {
	e, err := New(embedded)
	if err != nil {
		panic(err)
	}
	return e
}()

func Evaluate(v ServiceView) Assessment { return defaultEngine.Evaluate(v) }

func (e *Engine) Evaluate(v ServiceView) Assessment {
	a := Assessment{Status: "unknown", Matches: []Match{}, ObservedFields: []string{}, UnknownFields: []string{}, Caveat: Caveat}
	values := map[string]*string{"banner": v.Banner, "http_title": v.Title, "http_body": v.Body, "cert_subject": v.CertSubject, "cert_issuer": v.CertIssuer}
	if !v.OriginCertificate {
		if v.CertSubject != nil || v.CertIssuer != nil {
			a.UnknownReasons = map[string]string{"cert_subject": "connection peer certificate is not established as an origin observation", "cert_issuer": "connection peer certificate is not established as an origin observation"}
		}
		values["cert_subject"], values["cert_issuer"] = nil, nil
	}
	if v.Port != nil && *v.Port > 0 && *v.Port <= 65535 {
		a.ObservedFields = append(a.ObservedFields, "port")
	} else {
		a.UnknownFields = append(a.UnknownFields, "port")
	}
	for _, field := range []string{"banner", "http_title", "http_body", "cert_subject", "cert_issuer"} {
		value := values[field]
		if value == nil {
			a.UnknownFields = append(a.UnknownFields, field)
			continue
		}
		a.ObservedFields = append(a.ObservedFields, field)
		a.Status = "no_signature_match"
		text := *value
		if len(text) > MaxFieldBytes {
			text = text[:MaxFieldBytes]
			a.TruncatedFields = append(a.TruncatedFields, field)
			if a.UnknownReasons == nil {
				a.UnknownReasons = map[string]string{}
			}
			a.UnknownReasons[field] = "only the initial bounded excerpt was inspected; the remainder is unknown"
		}
		lower := strings.ToLower(text)
		values[field] = &lower
	}
	if e == nil {
		a.Status = "unknown"
		return a
	}
	for _, s := range e.signatures {
		m := s.Match
		if m.Port != nil && (v.Port == nil || *v.Port != *m.Port) {
			continue
		}
		conditions := []struct{ field, needle string }{{"banner", m.Banner}, {"http_title", m.Title}, {"http_body", m.Body}, {"cert_subject", m.CertSubject}, {"cert_issuer", m.CertIssuer}}
		matched := true
		fields := []string{}
		for _, condition := range conditions {
			if condition.needle == "" {
				continue
			}
			value := values[condition.field]
			if value == nil || !strings.Contains(*value, strings.ToLower(condition.needle)) {
				matched = false
				break
			}
			fields = append(fields, condition.field)
		}
		if !matched {
			continue
		}
		if m.Port != nil {
			fields = append(fields, "port")
		}
		a.Matches = append(a.Matches, Match{Signature: s.Name, Product: s.Product, Score: s.Score, Reference: s.Reference, Fields: fields})
		if s.Score > a.Score {
			a.Score = s.Score
		}
		a.Status = "suspected"
	}
	return a
}
