package handlers

import (
	"net/http"
	"net/netip"

	"github.com/gin-gonic/gin"

	"github.com/styxworks/charon/backend/internal/api/middleware"
	"github.com/styxworks/charon/backend/internal/clientaddr"
	"github.com/styxworks/charon/backend/internal/ratelimit"
	"github.com/styxworks/charon/backend/internal/services"
	"github.com/styxworks/charon/backend/internal/util"
)

// LoginProtectionStatusSource supplies the sign-in throttle's admin status.
type LoginProtectionStatusSource interface {
	Status() middleware.AuthRateLimitStatus
}

// LoginProtectionHandler serves the admin-only login-protection status.
type LoginProtectionHandler struct {
	src LoginProtectionStatusSource
	// classifier says what a private peer is. Set with SetPeerClassifier.
	classifier peerClassifier
}

// NewLoginProtectionHandler returns a handler reading status from src.
func NewLoginProtectionHandler(src LoginProtectionStatusSource) *LoginProtectionHandler {
	return &LoginProtectionHandler{src: src}
}

// SetPeerClassifier sets the classifier that tells a proxy from a network gateway.
func (h *LoginProtectionHandler) SetPeerClassifier(classifier peerClassifier) {
	h.classifier = classifier
}

type loginProtectionResponse struct {
	middleware.AuthRateLimitStatus
	// CallerClientKey is the throttle key Charon derives for this request.
	CallerClientKey string `json:"caller_client_key"`
	// CallerClientScope is loopback, private or public.
	CallerClientScope string `json:"caller_client_scope"`
}

// Get handles GET /api/v1/security/login-protection. It also reports how
// Charon sees the caller's own address, so admins can spot deployments where
// every visitor shares one address.
func (h *LoginProtectionHandler) Get(c *gin.Context) {
	clientIP := clientaddr.AuditAddr(c)
	addr, _ := netip.ParseAddr(util.CanonicalizeIPForSecurity(clientIP))
	status := h.src.Status()
	headers := &status.UntrustedForwardedHeaders
	headers.Local.LastPeerKind = h.peerKind(headers.Local)
	headers.Public.LastPeerKind = h.peerKind(headers.Public)
	c.JSON(http.StatusOK, loginProtectionResponse{
		AuthRateLimitStatus: status,
		CallerClientKey:     clientaddr.ThrottleKey(c),
		CallerClientScope:   string(ratelimit.ClassifyAddr(addr)),
	})
}

// peerKind returns the kind of a private last peer, and "" for a loopback, public or missing one.
func (h *LoginProtectionHandler) peerKind(o middleware.ForwardedHeaderObservation) string {
	if o.LastPeerScope != string(ratelimit.ScopePrivate) {
		return ""
	}
	addr, err := netip.ParseAddr(o.LastPeer)
	if err != nil || h.classifier == nil {
		return string(services.PeerKindUnknown)
	}
	return string(h.classifier.Classify(addr).Kind)
}
