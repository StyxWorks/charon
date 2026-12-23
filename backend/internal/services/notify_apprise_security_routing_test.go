package services

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
)

// appriseReceiver records the requests an Apprise test server receives.
type appriseReceiver struct {
	mu   sync.Mutex
	hits int
	auth string
	path string
	body []byte
}

func (r *appriseReceiver) record(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits++
	r.auth = req.Header.Get("Authorization")
	r.path = req.URL.Path
	r.body, _ = io.ReadAll(req.Body)
}

func (r *appriseReceiver) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hits
}

func (r *appriseReceiver) parsedBody(t *testing.T) map[string]any {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	var body map[string]any
	require.NoError(t, json.Unmarshal(r.body, &body))
	return body
}

// newAppriseReceiver starts a server that answers status and records every request.
func newAppriseReceiver(t *testing.T, status int) (*httptest.Server, *appriseReceiver) {
	t.Helper()
	rec := &appriseReceiver{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.record(r)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

// The security-event routing for Apprise: a subscribed WAF event reaches the server, the Apprise feature flag
// switches it off, and a custom template that injects a disallowed key is refused while the flag is on.
func TestAppriseSecurityEvents_WAFReachesAppriseAndTheFlagGatesIt(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	t.Setenv("CHARON_ENV", "test")
	srv, rec := newAppriseReceiver(t, http.StatusOK)

	db := setupNotificationTestDB(t)
	require.NoError(t, db.AutoMigrate(&models.Setting{}))
	svc := NewNotificationService(db, nil,
		WithSecretCipher(storedSecretCipher(t)),
		WithNotifyTransportWrapper(newPingletTestWrapper(srv.Client())),
	)

	provider := appriseProviderInput()
	provider.Apprise.BaseURL = srv.URL
	provider.NotifySecurityWAFBlocks = true
	require.NoError(t, svc.CreateProvider(&provider))

	subs, err := svc.SecurityEventSubscriptions()
	require.NoError(t, err)
	assert.True(t, subs.WAF)

	svc.SendExternal(context.Background(), NotificationEventSecurityWAF, "WAF", "blocked a request", nil)
	require.Eventually(t, func() bool { return rec.count() == 1 }, 5*time.Second, 10*time.Millisecond)
	assert.Equal(t, "blocked a request", rec.parsedBody(t)["body"])

	require.NoError(t, db.Create(&models.Setting{Key: FlagAppriseServiceEnabled, Value: "false", Type: "bool", Category: "notifications"}).Error)

	subs, err = svc.SecurityEventSubscriptions()
	require.NoError(t, err)
	assert.False(t, subs.WAF, "the flag switches Apprise off for the subscription summary")

	svc.SendExternal(context.Background(), NotificationEventSecurityWAF, "WAF", "second block", nil)
	require.Never(t, func() bool { return rec.count() > 1 }, 300*time.Millisecond, 20*time.Millisecond)
}

// The template injects a disallowed key only for real events. The save check refuses it too, so the row is stored
// past the check. The flag is on, and the guard refuses the send, so the server receives nothing. A template that does
// not inject still reaches the server, which shows that the refusal comes from the guard.
func TestAppriseSecurityEvents_InjectionIsRefusedWhileTheFlagIsOn(t *testing.T) {
	stubAppriseBaseURLValidator(t, nil)
	t.Setenv("CHARON_ENV", "test")

	tests := []struct {
		name      string
		config    string
		wantCount int
	}{
		{"injecting template is refused", injectingTemplate, 0},
		{"plain template reaches the server", `{"body": {{toJSON .Message}}}`, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, rec := newAppriseReceiver(t, http.StatusOK)
			db := setupNotificationTestDB(t)
			svc := NewNotificationService(db, nil,
				WithSecretCipher(storedSecretCipher(t)),
				WithNotifyTransportWrapper(newPingletTestWrapper(srv.Client())),
			)

			provider := appriseProviderInput()
			provider.Apprise.BaseURL = srv.URL
			provider.Template = "custom"
			provider.Config = `{"body": {{toJSON .Message}}}`
			provider.NotifySecurityWAFBlocks = true
			require.NoError(t, svc.CreateProvider(&provider))
			// The save check refuses a template that injects on real events, so the row is stored as it would be
			// before the check existed.
			storeConfigBypassingCheck(t, db, provider.ID, tt.config)

			svc.SendExternal(context.Background(), NotificationEventSecurityWAF, "WAF", "blocked a request", nil)
			if tt.wantCount == 0 {
				require.Never(t, func() bool { return rec.count() > 0 }, 300*time.Millisecond, 20*time.Millisecond)
				return
			}
			require.Eventually(t, func() bool { return rec.count() == tt.wantCount }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

// TestAppriseRedirect_ToAnotherHostIsRefused sends Basic Auth to a 307 that points at a different hostname. The
// limit is 2, so the origin rule refuses the hop. The first server sees the credential once; the target sees
// nothing, and the error carries neither the credential nor the target.
func TestAppriseRedirect_ToAnotherHostIsRefused(t *testing.T) {
	t.Setenv("CHARON_ENV", "test")
	t.Setenv("CHARON_NOTIFY_MAX_REDIRECTS", "2")

	target, targetRec := newAppriseReceiver(t, http.StatusOK)
	targetPort := strings.TrimPrefix(target.URL, "http://127.0.0.1:")
	targetURL := "http://localhost:" + targetPort + "/notify/charon"

	firstHop := &appriseReceiver{}
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		firstHop.record(r)
		http.Redirect(w, r, targetURL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)

	provider := appriseProviderInput()
	provider.Token = testAppriseCredential
	provider.Apprise.BaseURL = redirector.URL
	raw, err := json.Marshal(appriseServiceConfig{BaseURL: redirector.URL, ConfigKey: "charon"})
	require.NoError(t, err)
	provider.ServiceConfig = string(raw)
	provider.Template = "minimal"

	sender, err := buildNotifySender(provider, newNotifyTransportWrapper(resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), false, false), nil, appriseTransportProfile))
	require.NoError(t, err)
	sendErr := sender.Send(context.Background(), notify.Message{Body: "hi", EventType: "test"})

	require.Error(t, sendErr)
	assert.Contains(t, sendErr.Error(), "provider returned status 307")
	assert.Contains(t, sendErr.Error(), "redirect to another host")
	assert.NotContains(t, sendErr.Error(), testAppriseCredential, "the error must not carry the credential")
	assert.NotContains(t, sendErr.Error(), targetURL, "the error must not carry the redirect target")

	assert.Equal(t, 1, firstHop.count(), "the first server receives exactly one request")
	assert.NotEmpty(t, firstHop.auth, "the first hop carries the Basic Auth header")
	assert.Equal(t, 0, targetRec.count(), "the redirect target must receive nothing")
}
