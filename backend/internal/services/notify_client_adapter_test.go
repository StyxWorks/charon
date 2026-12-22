package services

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/styxworks/hermes/transport"
)

func TestResolveNotifyAllowHTTP(t *testing.T) {
	tests := []struct {
		name       string
		charonEnv  string
		allowHTTP  string
		wantResult bool
	}{
		{"test env auto-allows regardless of flag", "test", "", true},
		{"test env auto-allows even when flag explicitly false", "test", "false", true},
		{"development env requires explicit flag true", "development", "true", true},
		{"development env without flag stays false", "development", "", false},
		{"development env with flag false stays false", "development", "false", false},
		{"production env ignores flag", "production", "true", false},
		{"unset env ignores flag", "", "true", false},
		{"case-insensitive test env", "TEST", "", true},
		{"case-insensitive flag value", "development", "TRUE", true},
		{"whitespace padded env", "  test  ", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CHARON_ENV", tt.charonEnv)
			t.Setenv("CHARON_NOTIFY_ALLOW_HTTP", tt.allowHTTP)

			if got := resolveNotifyAllowHTTP(); got != tt.wantResult {
				t.Fatalf("resolveNotifyAllowHTTP() = %v, want %v", got, tt.wantResult)
			}
		})
	}
}

func TestResolveNotifyMaxRedirects(t *testing.T) {
	tests := []struct {
		name     string
		envValue string
		expected int
	}{
		{"empty", "", 0},
		{"valid 3", "3", 3},
		{"zero", "0", 0},
		{"negative", "-1", 0},
		{"above max", "10", 5},
		{"exactly 5", "5", 5},
		{"invalid", "abc", 0},
		{"whitespace", " 2 ", 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CHARON_NOTIFY_MAX_REDIRECTS", tt.envValue)
			if got := resolveNotifyMaxRedirects(); got != tt.expected {
				t.Fatalf("resolveNotifyMaxRedirects() = %d, want %d", got, tt.expected)
			}
		})
	}
}

func TestNotifyClientFactoryAllowsLocalhostWhenAllowHTTPTrue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := notifyClientFactoryFor(notifyAddressPolicy{envAllowHTTP: true}, nil, notifyClientTimeout)(true, 0)
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("expected localhost request to succeed with allowHTTP=true, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
}

func TestNotifyClientFactoryBlocksLocalhostWhenAllowHTTPFalse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := notifyClientFactoryFor(notifyAddressPolicy{}, nil, notifyClientTimeout)(false, 0)
	resp, err := client.Get(server.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil {
		t.Fatal("expected localhost request to fail with allowHTTP=false")
	}
}

func TestNotifyURLValidatorAllowsLocalhostHTTPWhenAllowed(t *testing.T) {
	validated, err := validateNotifyDestination("http://127.0.0.1:8080/webhook", notifyAddressPolicy{envAllowHTTP: true})
	if err != nil {
		t.Fatalf("expected localhost http URL to validate with allowHTTP=true, got error: %v", err)
	}
	if validated == "" {
		t.Fatal("expected a non-empty normalized URL")
	}
}

func TestNotifyURLValidatorRejectsHTTPWhenNotAllowed(t *testing.T) {
	_, err := validateNotifyDestination("http://example.com/webhook", notifyAddressPolicy{})
	if err == nil {
		t.Fatal("expected http URL to be rejected when allowHTTP=false")
	}
}

func TestNotifyURLValidatorRejectsPrivateIPWithoutOverride(t *testing.T) {
	_, err := validateNotifyDestination("https://192.168.1.5/webhook", notifyAddressPolicy{})
	if err == nil {
		t.Fatal("expected private IP destination to be rejected")
	}
}

func TestNewNotifyTransportWrapperEndToEnd(t *testing.T) {
	t.Setenv("CHARON_ENV", "test")
	t.Setenv("CHARON_NOTIFY_ALLOW_HTTP", "")
	t.Setenv("CHARON_NOTIFY_MAX_REDIRECTS", "")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	wrapper := newNotifyTransportWrapper(resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), false, false), nil, defaultNotifyTransportProfile)
	if wrapper == nil {
		t.Fatal("expected a non-nil transport.Wrapper")
	}

	result, err := wrapper.Send(context.Background(), transport.Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hi"}`),
	})
	if err != nil {
		t.Fatalf("expected Send to succeed against local test server, got error: %v", err)
	}
	if result.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", result.StatusCode)
	}
}

func TestNewNotifyTransportWrapperBlocksExternalHTTPOutsideTestEnv(t *testing.T) {
	t.Setenv("CHARON_ENV", "production")
	t.Setenv("CHARON_NOTIFY_ALLOW_HTTP", "")
	t.Setenv("CHARON_NOTIFY_MAX_REDIRECTS", "")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	wrapper := newNotifyTransportWrapper(resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), false, false), nil, defaultNotifyTransportProfile)

	_, err := wrapper.Send(context.Background(), transport.Request{
		URL:  server.URL,
		Body: []byte(`{"message":"hi"}`),
	})
	if err == nil {
		t.Fatal("expected Send to a local httptest server to fail outside test/dev env")
	}
}

// recordedRedirectRequest is what a redirect test server saw for one inbound request.
type recordedRedirectRequest struct {
	method        string
	body          string
	authorization string
}

// redirectRequestLog collects the requests one test server received.
type redirectRequestLog struct {
	mu   sync.Mutex
	reqs []recordedRedirectRequest
}

func (l *redirectRequestLog) add(r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reqs = append(l.reqs, recordedRedirectRequest{
		method:        r.Method,
		body:          string(body),
		authorization: r.Header.Get("Authorization"),
	})
}

func (l *redirectRequestLog) snapshot() []recordedRedirectRequest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]recordedRedirectRequest(nil), l.reqs...)
}

// TestNotifyTransportWrapper_RedirectPolicy pins the redirect rules the notify wrapper applies at the
// default limit (0) and at a raised limit. A 3xx that is not followed is a failed send and is never
// retried, so the first server must see exactly one request in every row.
func TestNotifyTransportWrapper_RedirectPolicy(t *testing.T) {
	const payload = `{"message":"hi"}`
	const authorization = "Bearer redirect-test-token"

	tests := []struct {
		name          string
		maxRedirects  string // CHARON_NOTIFY_MAX_REDIRECTS; "" leaves it unset (default limit 0)
		status        int    // status the first server answers with
		crossPort     bool   // redirect to a second server on another port instead of the same server
		wantDelivered bool
	}{
		{name: "unset limit fails on 301", maxRedirects: "", status: http.StatusMovedPermanently},
		{name: "unset limit fails on 302", maxRedirects: "", status: http.StatusFound},
		{name: "unset limit fails on 307", maxRedirects: "", status: http.StatusTemporaryRedirect},
		{name: "limit 2 delivers same-server 307", maxRedirects: "2", status: http.StatusTemporaryRedirect, wantDelivered: true},
		{name: "limit 2 delivers same-server 308", maxRedirects: "2", status: http.StatusPermanentRedirect, wantDelivered: true},
		{name: "limit 2 fails on 302", maxRedirects: "2", status: http.StatusFound},
		{name: "limit 2 fails on 307 to another port", maxRedirects: "2", status: http.StatusTemporaryRedirect, crossPort: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CHARON_ENV", "test")
			t.Setenv("CHARON_NOTIFY_ALLOW_HTTP", "")
			t.Setenv("CHARON_NOTIFY_MAX_REDIRECTS", tt.maxRedirects)

			first := &redirectRequestLog{}
			target := &redirectRequestLog{}
			targetHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				target.add(r)
				w.WriteHeader(http.StatusOK)
			})

			location := "/target"
			if tt.crossPort {
				otherServer := httptest.NewServer(targetHandler)
				defer otherServer.Close()
				location = otherServer.URL + "/target"
			}

			firstServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/target" {
					targetHandler(w, r)
					return
				}
				first.add(r)
				w.Header().Set("Location", location)
				w.WriteHeader(tt.status)
			}))
			defer firstServer.Close()

			wrapper := newNotifyTransportWrapper(resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), false, false), nil, defaultNotifyTransportProfile)
			_, err := wrapper.Send(context.Background(), transport.Request{
				URL:     firstServer.URL + "/start",
				Headers: map[string]string{"Authorization": authorization},
				Body:    []byte(payload),
			})

			if got := len(first.snapshot()); got != 1 {
				t.Fatalf("first server received %d requests, want exactly 1 (a final 3xx must not be retried)", got)
			}

			targets := target.snapshot()
			if !tt.wantDelivered {
				if err == nil {
					t.Fatal("expected Send to fail when the redirect is not followed")
				}
				if len(targets) != 0 {
					t.Fatalf("redirect target received %d requests, want 0", len(targets))
				}
				return
			}

			if err != nil {
				t.Fatalf("expected Send to deliver through the redirect, got error: %v", err)
			}
			if len(targets) != 1 {
				t.Fatalf("redirect target received %d requests, want exactly 1", len(targets))
			}
			got := targets[0]
			if got.method != http.MethodPost {
				t.Fatalf("redirect target method = %q, want POST", got.method)
			}
			if got.body != payload {
				t.Fatalf("redirect target body = %q, want %q", got.body, payload)
			}
			if got.authorization != authorization {
				t.Fatalf("redirect target Authorization = %q, want %q", got.authorization, authorization)
			}
		})
	}
}
