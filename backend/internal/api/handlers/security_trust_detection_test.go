package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/alerts"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/services"
)

var (
	attachedProxy = services.PeerClass{Kind: services.PeerKindProxy, Attached: true}
	distantProxy  = services.PeerClass{Kind: services.PeerKindProxy}
	gatewayPeer   = services.PeerClass{Kind: services.PeerKindGateway, Attached: true}
	unknownPeer   = services.PeerClass{Kind: services.PeerKindUnknown, Attached: true}
)

// fakePeerClassifier answers from a table. Addresses that are not in it are unknown.
type fakePeerClassifier struct {
	classes  map[string]services.PeerClass
	gateways []netip.Addr
}

func (f fakePeerClassifier) Classify(addr netip.Addr) services.PeerClass {
	if class, ok := f.classes[addr.String()]; ok {
		return class
	}
	return services.PeerClass{Kind: services.PeerKindUnknown}
}

func (f fakePeerClassifier) NetworkGateways() []netip.Addr { return f.gateways }

// detectionFixture is a trusted-proxy handler with an observer whose clock stands still.
type detectionFixture struct {
	*TrustedProxyHandler
	db       *gorm.DB
	observer *services.ProxyObserver
	now      time.Time
}

func newDetectionFixture(t *testing.T, classifier fakePeerClassifier, apiLayer ...string) *detectionFixture {
	t.Helper()
	now := time.Date(2026, 12, 26, 10, 0, 0, 250_000_000, time.UTC)
	db := trustTestDB(t)
	f := &detectionFixture{
		TrustedProxyHandler: NewTrustedProxyHandler(db, nil, apiLayer, ""),
		db:                  db,
		observer:            services.NewProxyObserver(func() time.Time { return now }),
		now:                 now,
	}
	f.SetProxyDetection(f.observer, classifier)
	return f
}

func (f *detectionFixture) send(ip string, n int) {
	for range n {
		f.observer.Observe(services.PeerObservation{RemoteIP: ip, Forwarded: true, Time: f.now})
	}
}

func (f *detectionFixture) doAsAdmin(t *testing.T, method, body string) map[string]any {
	t.Helper()
	w := doTrust(t, trustRouter(t, f.TrustedProxyHandler, string(models.RoleAdmin)), method, body)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	return decodeTrustBody(t, w)
}

func (f *detectionFixture) detected(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, entry := range f.doAsAdmin(t, http.MethodGet, "")["detected_proxies"].([]any) {
		out = append(out, entry.(map[string]any)["address"].(string))
	}
	return out
}

func TestTrustedProxyDetection_JSONShape(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{
		classes:  map[string]services.PeerClass{"172.18.0.5": attachedProxy},
		gateways: []netip.Addr{netip.MustParseAddr("172.19.0.1"), netip.MustParseAddr("10.0.0.1")},
	}, "172.19.0.0/16")
	f.send("172.18.0.5", 20)
	f.observer.Observe(services.PeerObservation{RemoteIP: "172.18.0.5", Time: f.now})

	body := f.doAsAdmin(t, http.MethodGet, "")
	raw, err := json.Marshal(map[string]any{
		"detected_proxies": body["detected_proxies"], "trusted_gateways": body["trusted_gateways"],
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"detected_proxies": [{"address": "172.18.0.5", "kind": "proxy", "attached": true, "requests": 21,
			"forwarded_requests": 20, "last_seen": "2026-12-26T10:00:00Z"}],
		"trusted_gateways": ["172.19.0.1"]
	}`, string(raw))
}

func TestTrustedProxyDetection_EmptyIsAnArray(t *testing.T) {
	for name, h := range map[string]*TrustedProxyHandler{
		"nothing detected":  newDetectionFixture(t, fakePeerClassifier{}).TrustedProxyHandler,
		"without detection": NewTrustedProxyHandler(trustTestDB(t), nil, nil, ""),
	} {
		t.Run(name, func(t *testing.T) {
			body := decodeTrustBody(t, doTrust(t, trustRouter(t, h, string(models.RoleAdmin)), http.MethodGet, ""))
			assert.Equal(t, []any{}, body["detected_proxies"])
			assert.Equal(t, []any{}, body["trusted_gateways"])
		})
	}
}

func TestTrustedProxyDetection_OnlyAdministratorsSeeAddresses(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{
		classes:  map[string]services.PeerClass{"172.18.0.5": attachedProxy},
		gateways: []netip.Addr{netip.MustParseAddr("172.19.0.1")},
	}, "172.19.0.1")
	f.send("172.18.0.5", 20)

	for _, tc := range []struct {
		role    models.UserRole
		visible bool
	}{
		{models.RoleAdmin, true},
		{models.RoleUser, false},
		{models.RolePassthrough, false},
		{"", false},
	} {
		t.Run(fmt.Sprintf("role %q", tc.role), func(t *testing.T) {
			w := doTrust(t, trustRouter(t, f.TrustedProxyHandler, string(tc.role)), http.MethodGet, "")
			require.Equal(t, http.StatusOK, w.Code)
			body := decodeTrustBody(t, w)
			if tc.visible {
				assert.Len(t, body["detected_proxies"], 1)
				assert.Equal(t, []any{"172.19.0.1"}, body["trusted_gateways"])
				return
			}
			assert.NotContains(t, body, "detected_proxies")
			assert.NotContains(t, body, "trusted_gateways")
			assert.NotContains(t, w.Body.String(), "172.")
		})
	}
}

func TestTrustedProxyDetection_OrderAndCap(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{classes: map[string]services.PeerClass{
		"10.0.0.1": unknownPeer,
		"10.0.0.2": gatewayPeer,
		"10.0.0.3": distantProxy,
		"10.0.0.4": attachedProxy,
		"10.0.0.5": attachedProxy,
		"10.0.0.6": attachedProxy,
	}})
	f.send("10.0.0.1", 100)
	f.send("10.0.0.2", 90)
	f.send("10.0.0.3", 80)
	f.send("10.0.0.6", 20)
	f.send("10.0.0.5", 20)
	f.send("10.0.0.4", 30)

	assert.Equal(t, []string{"10.0.0.4", "10.0.0.5", "10.0.0.6", "10.0.0.3", "10.0.0.2"}, f.detected(t))
}

func TestTrustedProxyDetection_SavingClearsTheNotice(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{classes: map[string]services.PeerClass{"172.18.0.5": attachedProxy}})
	f.send("172.18.0.5", 20)
	require.Equal(t, []string{"172.18.0.5"}, f.detected(t))

	body := f.doAsAdmin(t, http.MethodPut, `{"proxies":["172.18.0.5"]}`)
	assert.Equal(t, []any{}, body["detected_proxies"])

	body = f.doAsAdmin(t, http.MethodDelete, "")
	assert.Equal(t, []any{}, body["detected_proxies"], "counted afresh once it is no longer trusted")
	f.send("172.18.0.5", 20)
	assert.Equal(t, []string{"172.18.0.5"}, f.detected(t))
}

func TestTrustedProxyDetection_StartsWithTheListInForce(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{}, "172.18.0.0/16")
	f.send("172.18.0.5", 20)
	assert.Empty(t, f.observer.Established(nil), "a peer trusted from the start is never counted")
}

func TestTrustedProxyDetection_UnreadableListAtStart(t *testing.T) {
	db := trustTestDB(t)
	require.NoError(t, db.Migrator().DropTable(&models.Setting{}))
	h := NewTrustedProxyHandler(db, nil, nil, "")
	assert.NotPanics(t, func() {
		h.SetProxyDetection(services.NewProxyObserver(time.Now), fakePeerClassifier{})
	})
}

func TestTrustedProxyDetection_TrustedGateways(t *testing.T) {
	gateways := []netip.Addr{netip.MustParseAddr("172.18.0.1"), netip.MustParseAddr("fd00::1"), netip.MustParseAddr("10.0.0.1")}
	for _, tc := range []struct {
		name string
		list []string
		want []any
	}{
		{"exact entry", []string{"172.18.0.1"}, []any{"172.18.0.1"}},
		{"range", []string{"172.16.0.0/12", "fd00::/64"}, []any{"172.18.0.1", "fd00::1"}},
		{"only the proxy", []string{"172.18.0.5"}, []any{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDetectionFixture(t, fakePeerClassifier{gateways: gateways}, tc.list...)
			assert.Equal(t, tc.want, f.doAsAdmin(t, http.MethodGet, "")["trusted_gateways"])
		})
	}
}

func TestUntrustedProxyAlert_OnlyForAnAttachedProxy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		class services.PeerClass
		want  bool
	}{
		{"attached proxy", attachedProxy, true},
		{"proxy that is not attached", distantProxy, false},
		{"attached gateway", gatewayPeer, false},
		{"attached but unknown", unknownPeer, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDetectionFixture(t, fakePeerClassifier{classes: map[string]services.PeerClass{"172.18.0.5": tc.class}})
			f.send("172.18.0.5", 20)
			_, ok, err := f.UntrustedProxyAlertSource()(context.Background())
			require.NoError(t, err)
			assert.Equal(t, tc.want, ok)
		})
	}
}

func TestUntrustedProxyAlert_OneAlertWithoutDetails(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{classes: map[string]services.PeerClass{
		"172.18.0.5": attachedProxy, "172.18.0.6": attachedProxy,
	}})
	f.send("172.18.0.5", 20)
	f.send("172.18.0.6", 20)

	raw, err := json.Marshal(alerts.NewService(f.UntrustedProxyAlertSource()).Active(context.Background()))
	require.NoError(t, err)
	assert.JSONEq(t, `[{"key":"untrusted_proxy","severity":"warning"}]`, string(raw))
}

func TestUntrustedProxyAlert_ClearsWhenTheProxyIsTrusted(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{classes: map[string]services.PeerClass{"172.18.0.5": attachedProxy}})
	f.send("172.18.0.5", 20)
	value := "172.18.0.0/16"
	require.NoError(t, models.WriteTrustedProxiesSetting(f.db, &value))

	_, ok, err := f.UntrustedProxyAlertSource()(context.Background())
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, f.observer.Established(nil), "reading the list for the alert also updates the observer")
}

func TestUntrustedProxyAlert_UnreadableListIsAnError(t *testing.T) {
	f := newDetectionFixture(t, fakePeerClassifier{})
	require.NoError(t, f.db.Migrator().DropTable(&models.Setting{}))
	_, ok, err := f.UntrustedProxyAlertSource()(context.Background())
	require.Error(t, err)
	assert.False(t, ok)
}

func TestUntrustedProxyAlert_WithoutDetection(t *testing.T) {
	_, ok, err := NewTrustedProxyHandler(trustTestDB(t), nil, nil, "").UntrustedProxyAlertSource()(context.Background())
	require.NoError(t, err)
	assert.False(t, ok)
}
