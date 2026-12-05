package selfupdate

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type channelRoundTripper func(*http.Request) (*http.Response, error)

func (fn channelRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func TestUpdateChannelUsesMaintainedFork(t *testing.T) {
	c := &http.Client{Transport: channelRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.github.com/repositories/1411526087/releases/latest" {
			t.Fatalf("update request used another distribution channel: %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"tag_name":"v2.4.26","assets":[]}`))}, nil
	})}
	rel, err := FetchLatest(context.Background(), c)
	if err != nil || rel.TagName != "v2.4.26" {
		t.Fatalf("release = %#v, err = %v", rel, err)
	}
}
