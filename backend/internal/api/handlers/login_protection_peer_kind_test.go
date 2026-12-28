package handlers

import (
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/services"
)

type fixedLoginStatus middleware.AuthRateLimitStatus

func (s fixedLoginStatus) Status() middleware.AuthRateLimitStatus {
	return middleware.AuthRateLimitStatus(s)
}

func peerKinds(t *testing.T, local middleware.ForwardedHeaderObservation, classifier peerClassifier) (localKind, publicKind any) {
	t.Helper()
	seen := time.Now()
	h := NewLoginProtectionHandler(fixedLoginStatus{UntrustedForwardedHeaders: middleware.ForwardedHeaderObservations{
		Local:  local,
		Public: middleware.ForwardedHeaderObservation{Count: 1, LastSeen: &seen, LastPeer: "203.0.113.9", LastPeerScope: "public"},
	}})
	if classifier != nil {
		h.SetPeerClassifier(classifier)
	}
	r := gin.New()
	r.GET("/api/v1/security/login-protection", h.Get)
	obs := getLoginProtection(t, r, "10.0.0.2:1", nil)["untrusted_forwarded_headers"].(map[string]any)
	return obs["local"].(map[string]any)["last_peer_kind"], obs["public"].(map[string]any)["last_peer_kind"]
}

func TestLoginProtectionHandler_LastPeerKind(t *testing.T) {
	classifier := fakePeerClassifier{classes: map[string]services.PeerClass{
		"172.18.0.5":  distantProxy,
		"172.18.0.1":  gatewayPeer,
		"127.0.0.1":   distantProxy, // never asked: only private peers have a kind
		"203.0.113.9": distantProxy,
	}}
	for _, tc := range []struct{ peer, scope, want string }{
		{"172.18.0.5", "private", "proxy"},
		{"172.18.0.1", "private", "gateway"},
		{"172.18.0.4", "private", "unknown"},
		{"127.0.0.1", "loopback", ""},
		{"", "", ""},
	} {
		t.Run(tc.peer, func(t *testing.T) {
			local, public := peerKinds(t, middleware.ForwardedHeaderObservation{LastPeer: tc.peer, LastPeerScope: tc.scope}, classifier)
			assert.Equal(t, tc.want, local)
			assert.Equal(t, "", public)
		})
	}

	local, _ := peerKinds(t, middleware.ForwardedHeaderObservation{LastPeer: "172.18.0.5", LastPeerScope: "private"}, nil)
	assert.Equal(t, "unknown", local, "without a classifier")
}
