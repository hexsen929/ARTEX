package agent

import (
	"context"
	"errors"
	"testing"
)

func TestResolveTaskProxyDoesNotFallBackAfterResolverFailure(t *testing.T) {
	wantErr := errors.New("selected tunnel is unavailable")
	gotAddr, gotCA, err := resolveTaskProxy(context.Background(), 42, func(context.Context, int64) (string, string, error) {
		return "", "", wantErr
	}, "http://global.example:8080", "/tmp/global-ca.pem")
	if !errors.Is(err, wantErr) || gotAddr != "" || gotCA != "" {
		t.Fatalf("resolved route = (%q, %q, %v), want fail-closed result", gotAddr, gotCA, err)
	}
}

func TestResolveTaskProxyUsesIntentionalDirectRoute(t *testing.T) {
	addr, ca, err := resolveTaskProxy(context.Background(), 42, func(context.Context, int64) (string, string, error) {
		return "", "", nil
	}, "http://global.example:8080", "/tmp/global-ca.pem")
	if err != nil || addr != "" || ca != "" {
		t.Fatalf("intentional direct route = (%q, %q, %v)", addr, ca, err)
	}
}
