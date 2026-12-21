package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	notify "github.com/styxworks/hermes"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
)

// useTestExactLoopback makes 127.0.0.1 an exact allow for every notification policy in one test, so a real
// httptest server can receive a send through the validator, the scheme router and both dial guards. It must
// not run in parallel: the seam is process-wide.
func useTestExactLoopback(t *testing.T) {
	t.Helper()
	prev := notifyTestExactAllow
	notifyTestExactAllow = func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("127.0.0.1")} }
	t.Cleanup(func() { notifyTestExactAllow = prev })
}

// startCountingReceiver serves 200 OK on 127.0.0.1 and counts the requests it receives.
func startCountingReceiver(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return server, &hits
}

// sendWebhookThrough sends one test webhook to url through a wrapper built for policy and guard, using the
// same sender the production dispatch uses.
func sendWebhookThrough(t *testing.T, policy notifyAddressPolicy, guard network.DialGuard, url string) error {
	t.Helper()
	sender, err := buildNotifySender(models.NotificationProvider{Type: "webhook", URL: url}, newNotifyTransportWrapper(policy, guard))
	if err != nil {
		t.Fatalf("build sender: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return sender.Send(ctx, notify.Message{Title: "Test Notification", Body: "hello", EventType: "test"})
}

// TestNotifySend_PrivatePolicyDeliversToPrivateReceiver is the end-to-end send: validator, scheme router
// (http branch), private-only dial guard and reserved-port guard all run for real against an httptest server.
func TestNotifySend_PrivatePolicyDeliversToPrivateReceiver(t *testing.T) {
	useTestExactLoopback(t)
	server, hits := startCountingReceiver(t)
	private := notifyAddressPolicy{privateNetworks: true}

	guard := NewReservedListenerGuard(nil).Check
	if err := sendWebhookThrough(t, private, guard, server.URL+"/hook"); err != nil {
		t.Fatalf("private policy send to 127.0.0.1 failed: %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("receiver hits = %d, want 1", got)
	}
}

// TestNotifySend_StrictPolicyRefusesPlainHTTPReceiver: the strict policy never speaks plain HTTP, so the same
// receiver is refused before any request is sent.
func TestNotifySend_StrictPolicyRefusesPlainHTTPReceiver(t *testing.T) {
	useTestExactLoopback(t)
	server, hits := startCountingReceiver(t)

	if err := sendWebhookThrough(t, notifyAddressPolicy{}, nil, server.URL+"/hook"); err == nil {
		t.Fatal("strict policy delivered plain HTTP")
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("receiver hits = %d, want 0", got)
	}
}

// TestNotifySend_ReservedPortRefusesEvenWhenPrivatePolicyAllows stores the receiver's own port as a Charon
// listener port. The reserved-port guard refuses the send before connect, under the private policy.
func TestNotifySend_ReservedPortRefusesEvenWhenPrivatePolicyAllows(t *testing.T) {
	useTestExactLoopback(t)
	server, hits := startCountingReceiver(t)
	port := netip.MustParseAddrPort(server.Listener.Addr().String()).Port()

	db := setupNotificationTestDB(t)
	if err := db.AutoMigrate(&models.OrthrusAgent{}); err != nil {
		t.Fatalf("migrate agents: %v", err)
	}
	if err := db.Create(&models.OrthrusAgent{Name: "reserved", ExternalProxyPort: int(port)}).Error; err != nil {
		t.Fatalf("store reserved port: %v", err)
	}
	guard := NewReservedListenerGuard(db).Check

	// The wrapper reduces transport errors to a generic message, so this test uses the safe client directly
	// to check the sentinel. The wrapper path is covered by the refusal test above.
	client := notifyClientFactoryFor(notifyAddressPolicy{privateNetworks: true}, guard)(false, 0)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, server.URL+"/hook", http.NoBody)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, network.ErrBlockedAddress) {
		t.Fatalf("send to a reserved port: error %v, want ErrBlockedAddress", err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("receiver hits = %d, want 0", got)
	}
}

// TestNotifyTestExactAllowIsNilOutsideTheTest pins that the seam is cleared again after every test that sets
// it. A stray assignment in production code would leave it non-nil for every later test.
func TestNotifyTestExactAllowIsNilOutsideTheTest(t *testing.T) {
	if notifyTestExactAllow != nil {
		t.Fatal("notifyTestExactAllow leaked from an earlier test")
	}
}
