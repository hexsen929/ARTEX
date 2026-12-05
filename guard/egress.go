package guard

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/url"
	"strings"
	"sync"
)

const (
	minProtectedSecret       = 8
	maxProtectedSecret       = 2048
	maxProtectedFingerprints = 256
	maxProtectedLengths      = 32
	MaxProtectedInput        = 256 << 10
	maxInspectionWork        = 16 << 20
	maxDigestWork            = 8 << 20
)

type secretFingerprint struct {
	kind    string
	sum     [sha256.Size]byte
	length  int
	rolling uint64
}

// EgressGuard retains only lengths and hashes. The keyed rolling hash is a
// bounded-work prefilter; a full SHA-256 comparison is required for every hit.
// Neither match results nor diagnostic strings contain the protected value.
type EgressGuard struct {
	mu    sync.RWMutex
	base  uint64
	fps   []secretFingerprint
	byLen map[int]map[uint64][]secretFingerprint
}

func NewEgressGuard() *EgressGuard {
	var entropy [8]byte
	_, _ = rand.Read(entropy[:])
	base := binary.LittleEndian.Uint64(entropy[:]) | 257
	return &EgressGuard{base: base, byLen: map[int]map[uint64][]secretFingerprint{}}
}
func safeFingerprintKind(kind string) bool {
	if len(kind) == 0 || len(kind) > 40 {
		return false
	}
	for _, c := range kind {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}
func (e *EgressGuard) AddFingerprint(kind, secret string) bool {
	if e == nil || !safeFingerprintKind(kind) || len(secret) < minProtectedSecret || len(secret) > maxProtectedSecret {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.addLocked(kind, secret)
}
func (e *EgressGuard) addLocked(kind, secret string) bool {
	sum := sha256.Sum256([]byte(secret))
	for _, fp := range e.fps {
		if fp.kind == kind && fp.length == len(secret) && fp.sum == sum {
			return true
		}
	}
	if len(e.fps) >= maxProtectedFingerprints {
		return false
	}
	if _, ok := e.byLen[len(secret)]; !ok && len(e.byLen) >= maxProtectedLengths {
		return false
	}
	rolling := uint64(0)
	for i := 0; i < len(secret); i++ {
		rolling = rolling*e.base + uint64(secret[i]) + 1
	}
	fp := secretFingerprint{kind: kind, sum: sum, length: len(secret), rolling: rolling}
	e.fps = append(e.fps, fp)
	if e.byLen[fp.length] == nil {
		e.byLen[fp.length] = map[uint64][]secretFingerprint{}
	}
	e.byLen[fp.length][rolling] = append(e.byLen[fp.length][rolling], fp)
	return true
}
func (e *EgressGuard) removeLocked(kind string) {
	kept := make([]secretFingerprint, 0, len(e.fps))
	for _, fp := range e.fps {
		if fp.kind != kind {
			kept = append(kept, fp)
		}
	}
	e.fps = kept
	e.byLen = map[int]map[uint64][]secretFingerprint{}
	for _, fp := range kept {
		if e.byLen[fp.length] == nil {
			e.byLen[fp.length] = map[uint64][]secretFingerprint{}
		}
		e.byLen[fp.length][fp.rolling] = append(e.byLen[fp.length][fp.rolling], fp)
	}
}
func (e *EgressGuard) RemoveKind(kind string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.removeLocked(kind)
}

// ReplaceKind atomically rotates one category. It reports how many registrations
// were rejected by entropy/size/capacity limits, without exposing their values.
func (e *EgressGuard) ReplaceKind(kind string, secrets []string) (rejected int) {
	if e == nil || !safeFingerprintKind(kind) {
		return len(secrets)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.removeLocked(kind)
	for _, secret := range secrets {
		if len(secret) < minProtectedSecret || len(secret) > maxProtectedSecret || !e.addLocked(kind, secret) {
			rejected++
		}
	}
	return rejected
}
func (e *EgressGuard) FingerprintCount() int {
	if e == nil {
		return 0
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return len(e.fps)
}

type EgressInspection struct {
	Matched bool
	Limited bool
	Kind    string
}
type inspectionBudget struct{ work, digest int }

func (e *EgressGuard) scanLocked(ctx context.Context, text string, budget *inspectionBudget) EgressInspection {
	if len(text) > MaxProtectedInput {
		return EgressInspection{Limited: true}
	}
	for length, index := range e.byLen {
		if length > len(text) {
			continue
		}
		work := len(text) - length + 1
		if work > budget.work {
			return EgressInspection{Limited: true}
		}
		budget.work -= work
		rolling, power := uint64(0), uint64(1)
		for i := 0; i < length; i++ {
			rolling = rolling*e.base + uint64(text[i]) + 1
			if i < length-1 {
				power *= e.base
			}
		}
		for i := 0; i+length <= len(text); i++ {
			if i&4095 == 0 && ctx.Err() != nil {
				return EgressInspection{Limited: true}
			}
			if candidates := index[rolling]; len(candidates) > 0 {
				if length > budget.digest {
					return EgressInspection{Limited: true}
				}
				budget.digest -= length
				sum := sha256.Sum256([]byte(text[i : i+length]))
				for _, fp := range candidates {
					if subtle.ConstantTimeCompare(sum[:], fp.sum[:]) == 1 {
						return EgressInspection{Matched: true, Kind: fp.kind}
					}
				}
			}
			if i+length < len(text) {
				rolling = (rolling-(uint64(text[i])+1)*power)*e.base + uint64(text[i+length]) + 1
			}
		}
	}
	return EgressInspection{}
}
func (e *EgressGuard) InspectText(ctx context.Context, text string) EgressInspection {
	if e == nil {
		return EgressInspection{}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.fps) == 0 {
		return EgressInspection{}
	}
	return e.scanLocked(ctx, text, &inspectionBudget{maxInspectionWork, maxDigestWork})
}

// InspectJSON checks both wire text and decoded JSON strings, then percent-
// decoded text. Work, input bytes and SHA-256 bytes all have independent caps.
func (e *EgressGuard) InspectJSON(ctx context.Context, raw []byte) EgressInspection {
	if e == nil {
		return EgressInspection{}
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	if len(e.fps) == 0 {
		return EgressInspection{}
	}
	budget := inspectionBudget{maxInspectionWork, maxDigestWork}
	scan := func(text string) EgressInspection {
		r := e.scanLocked(ctx, text, &budget)
		if r.Matched || r.Limited {
			return r
		}
		if strings.Contains(text, "%") {
			if decoded, err := url.QueryUnescape(text); err == nil && decoded != text {
				return e.scanLocked(ctx, decoded, &budget)
			}
		}
		return r
	}
	if len(raw) > MaxProtectedInput {
		return EgressInspection{Limited: true}
	}
	if result := scan(string(raw)); result.Matched || result.Limited {
		return result
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	for tokens := 0; ; tokens++ {
		if tokens > 32768 {
			return EgressInspection{Limited: true}
		}
		token, err := decoder.Token()
		if err == io.EOF {
			return EgressInspection{}
		}
		if err != nil {
			return EgressInspection{Limited: true}
		}
		if text, ok := token.(string); ok {
			if result := scan(text); result.Matched || result.Limited {
				return result
			}
		}
	}
}

type egressContextKey struct{}

func WithEgressProtection(ctx context.Context, eg *EgressGuard) context.Context {
	return context.WithValue(ctx, egressContextKey{}, eg)
}
func EgressProtectionFromContext(ctx context.Context) *EgressGuard {
	eg, _ := ctx.Value(egressContextKey{}).(*EgressGuard)
	return eg
}

const protectedText = "[OpenAI protected content omitted: platform secret or inspection limit]"

var protectedInput = json.RawMessage(`{"platform_input_redacted":true,"reason":"platform secret or inspection limit"}`)

func SafeToolInput(ctx context.Context, raw json.RawMessage) json.RawMessage {
	if eg := EgressProtectionFromContext(ctx); eg != nil {
		r := eg.InspectJSON(ctx, raw)
		if r.Matched || r.Limited {
			return append(json.RawMessage(nil), protectedInput...)
		}
	}
	return raw
}
func SafeText(ctx context.Context, text string) string {
	if eg := EgressProtectionFromContext(ctx); eg != nil {
		r := eg.InspectText(ctx, text)
		if r.Matched || r.Limited {
			return protectedText
		}
	}
	return text
}

type protectedError struct{ cause error }

func (e protectedError) Error() string { return protectedText }
func (e protectedError) Unwrap() error { return e.cause }
func SafeError(ctx context.Context, err error) error {
	if err != nil && SafeText(ctx, err.Error()) != err.Error() {
		return protectedError{err}
	}
	return err
}
func (g *Guard) SetEgress(eg *EgressGuard) { g.mu.Lock(); g.egress = eg; g.mu.Unlock() }
func (g *Guard) checkEgress(ctx context.Context, evInput []byte) bool {
	g.mu.Lock()
	eg := g.egress
	g.mu.Unlock()
	if eg == nil {
		eg = EgressProtectionFromContext(ctx)
	}
	if eg == nil {
		return false
	}
	r := eg.InspectJSON(ctx, evInput)
	return r.Matched || r.Limited
}
