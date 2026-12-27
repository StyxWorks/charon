package handlers

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"time"

	"github.com/styxworks/charon/backend/internal/alerts"
	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/security"
	"github.com/styxworks/charon/backend/internal/services"
)

// maxDetectedProxies is the most detected peers one response carries.
const maxDetectedProxies = 5

// peerClassifier says what a private peer most likely is. *services.ProxyPeerClassifier satisfies it.
type peerClassifier interface {
	Classify(addr netip.Addr) services.PeerClass
}

// proxyPeerClassifier also names Charon's network gateways. *services.ProxyPeerClassifier satisfies it.
type proxyPeerClassifier interface {
	peerClassifier
	NetworkGateways() []netip.Addr
}

// detectedProxy is an untrusted private address that sends forwarded requests.
type detectedProxy struct {
	Address           string            `json:"address"`
	Kind              services.PeerKind `json:"kind"`
	Attached          bool              `json:"attached"`
	Requests          int               `json:"requests"`
	ForwardedRequests int               `json:"forwarded_requests"`
	LastSeen          time.Time         `json:"last_seen"`
}

// isAttachedProxy reports whether the peer is likely enough to be the user's proxy to raise the bell alert.
func (p detectedProxy) isAttachedProxy() bool {
	return p.Kind == services.PeerKindProxy && p.Attached
}

// rank orders the kinds in the response: attached proxies, other proxies, gateways, unknown peers.
func (p detectedProxy) rank() int {
	switch {
	case p.isAttachedProxy():
		return 0
	case p.Kind == services.PeerKindProxy:
		return 1
	case p.Kind == services.PeerKindGateway:
		return 2
	default:
		return 3
	}
}

// SetProxyDetection sets the sources for detected proxies and trusted gateways, and gives the observer the trust list
// in force. Without it the handler reports neither.
func (h *TrustedProxyHandler) SetProxyDetection(observer *services.ProxyObserver, classifier proxyPeerClassifier) {
	h.observer, h.classifier = observer, classifier
	if _, _, err := h.currentTrust(); err != nil {
		logger.Log().WithError(err).Warn("Failed to read the trusted proxy list for proxy detection")
	}
}

// syncObserver gives the observer the trust list that was just read.
func (h *TrustedProxyHandler) syncObserver(trust security.EffectiveTrust) {
	if h.observer != nil {
		h.observer.SetTrusted(parseTrustedRanges(trust.Ranges))
	}
}

// detectedProxies returns every established peer that trust does not cover, most relevant first. It is never nil.
func (h *TrustedProxyHandler) detectedProxies(trust security.EffectiveTrust) []detectedProxy {
	out := []detectedProxy{}
	if h.observer == nil {
		return out
	}
	for _, peer := range h.observer.Established(parseTrustedRanges(trust.Ranges)) {
		class := h.classifier.Classify(peer.Address)
		out = append(out, detectedProxy{
			Address:           peer.Address.String(),
			Kind:              class.Kind,
			Attached:          class.Attached,
			Requests:          peer.Requests,
			ForwardedRequests: peer.ForwardedRequests,
			LastSeen:          peer.LastSeen.UTC().Truncate(time.Second),
		})
	}
	// Established returns the busiest peer first, and the stable sort keeps that order within a rank.
	slices.SortStableFunc(out, func(a, b detectedProxy) int { return cmp.Compare(a.rank(), b.rank()) })
	return out
}

// trustedGateways returns the network gateways of Charon that trust covers. It is never nil.
func (h *TrustedProxyHandler) trustedGateways(trust security.EffectiveTrust) []string {
	out := []string{}
	if h.classifier == nil {
		return out
	}
	trusted := parseTrustedRanges(trust.Ranges)
	for _, gateway := range h.classifier.NetworkGateways() {
		if slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(gateway) }) {
			out = append(out, gateway.String())
		}
	}
	return out
}

// UntrustedProxyAlertSource returns the bell alert for requests that arrive through a proxy that is not trusted. It is
// one alert however many proxies there are, and it names none of them.
func (h *TrustedProxyHandler) UntrustedProxyAlertSource() alerts.Source {
	return func(context.Context) (alerts.Alert, bool, error) {
		if h.observer == nil {
			return alerts.Alert{}, false, nil
		}
		trust, _, err := h.currentTrust()
		if err != nil {
			return alerts.Alert{}, false, err
		}
		if !slices.ContainsFunc(h.detectedProxies(trust), detectedProxy.isAttachedProxy) {
			return alerts.Alert{}, false, nil
		}
		return alerts.Alert{Key: alerts.KeyUntrustedProxy, Severity: models.NotificationTypeWarning}, true, nil
	}
}
