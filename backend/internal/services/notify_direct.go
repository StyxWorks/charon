package services

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
)

// A direct provider opens its own connection instead of posting through the shared HTTP transport. Its address is
// held to the same policy: it is checked as the web address with the same host, port and security, and every
// connection goes through the guarded dialer.

const (
	mqttProviderType         = "mqtt"
	dialerSettingKey         = "dialer"
	allowPlaintextSettingKey = "allow_plaintext"

	brokerSchemeMessage = "Broker URL must start with mqtts:// or wss://. Plain mqtt:// and ws:// work only for a broker on your private network, with private network servers allowed" //nolint:gosec // G101: false positive; a user-facing message, not a credential
)

// directScheme is one URL scheme of a direct provider. web is the web scheme with the same security.
type directScheme struct {
	name, web, port string
}

// directProvider is what Charon knows about a direct provider type.
type directProvider struct {
	addressKey string
	schemes    []directScheme // the secure ones first
}

// directProviders lists the direct types a person has reviewed. Every other one is refused by the catalogue,
// because Charon could not check where it connects to.
var directProviders = map[string]directProvider{
	mqttProviderType: {
		addressKey: "broker_url",
		schemes: []directScheme{
			{name: "mqtts", web: "https", port: "8883"},
			{name: "wss", web: "https", port: "443"},
			{name: "mqtt", web: "http", port: "1883"},
			{name: "ws", web: "http", port: "80"},
		},
	},
}

func directProviderFor(providerType string) (directProvider, bool) {
	direct, ok := directProviders[normalizeProviderType(providerType)]
	return direct, ok
}

// schemeNames returns the URL schemes the type accepts.
func (d directProvider) schemeNames() []string {
	names := make([]string, 0, len(d.schemes))
	for _, scheme := range d.schemes {
		names = append(names, scheme.name)
	}
	return names
}

// webAddress returns the http or https URL that the address policy checks in place of raw. The port is always
// written out. It returns false for an address that is not one of the type's.
func (d directProvider) webAddress(raw string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return "", false
	}
	i := slices.IndexFunc(d.schemes, func(s directScheme) bool { return s.name == parsed.Scheme })
	if i < 0 {
		return "", false
	}
	port := parsed.Port()
	if port == "" {
		port = d.schemes[i].port
	}
	parsed.Scheme, parsed.Host = d.schemes[i].web, net.JoinHostPort(parsed.Hostname(), port)
	return parsed.String(), true
}

// validateDirectDestination is validateProviderDestination for the address of a direct provider.
func validateDirectDestination(direct directProvider, raw string, policy notifyAddressPolicy, field string) error {
	address, ok := direct.webAddress(raw)
	if !ok {
		return &ProviderValidationError{Field: field, Message: brokerSchemeMessage}
	}
	err := validateProviderDestination(address, policy, field)
	var validationErr *ProviderValidationError
	if errors.As(err, &validationErr) && validationErr.Message == providerDestinationSchemeMessage {
		return &ProviderValidationError{Field: field, Message: brokerSchemeMessage, Err: validationErr.Err}
	}
	return err
}

// allowsPlaintext reports whether a connection without TLS is possible at all. Where it may go is decided for
// each address: see guardedDirectDialer.
func (p notifyAddressPolicy) allowsPlaintext() bool {
	return p.envAllowHTTP || p.privateNetworks
}

// dialPolicy is clientOptions for a connection that is not HTTP.
func (p notifyAddressPolicy) dialPolicy() network.AddressPolicy {
	policy := network.AddressPolicy{
		AllowCGNAT:       true,
		AllowLocalhost:   p.envAllowHTTP,
		AllowRFC1918:     p.privateNetworks,
		AllowUniqueLocal: p.privateNetworks,
	}
	if notifyTestExactAllow != nil {
		policy.AllowExact = notifyTestExactAllow()
	}
	return policy
}

// directDialer opens the connection of a direct provider.
type directDialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// guardedDirectDialer applies the notification address policy to a direct connection. The address is checked
// before each dial, as the HTTP transport does, and again on the literal address that is connected to, so a DNS
// answer that changes in between gains nothing.
type guardedDirectDialer struct {
	webAddress string
	policy     notifyAddressPolicy
	dialer     *net.Dialer
}

func newGuardedDirectDialer(webAddress string, policy notifyAddressPolicy, reserved network.DialGuard) *guardedDirectDialer {
	guards := []network.DialGuard{reserved}
	if strings.HasPrefix(webAddress, "http://") && policy.requiresPrivateForHTTP() {
		guards = append(guards, network.RequirePrivateNetwork(notifyTestExactAllow))
	}
	return &guardedDirectDialer{
		webAddress: webAddress,
		policy:     policy,
		dialer:     network.NewGuardedDialer(notifyClientTimeout, policy.dialPolicy, guards...),
	}
}

// DialContext returns transport.ErrAddressNotAllowed for a refused address, which Hermes does not retry.
func (d *guardedDirectDialer) DialContext(ctx context.Context, protocol, address string) (net.Conn, error) {
	if _, err := validateNotifyDestination(d.webAddress, d.policy); err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return nil, fmt.Errorf("resolve destination: %w", dnsErr)
		}
		return nil, transport.ErrAddressNotAllowed
	}
	conn, err := d.dialer.DialContext(ctx, protocol, address)
	if errors.Is(err, network.ErrBlockedAddress) {
		return nil, transport.ErrAddressNotAllowed
	}
	return conn, err
}

// refusingDirectDialer never connects. A sender built only to check its settings gets it.
type refusingDirectDialer struct{}

func (refusingDirectDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, transport.ErrAddressNotAllowed
}

// withDirectConnection gives the sender of a direct provider what opens its connection.
func withDirectConnection(dialer directDialer, allowPlaintext bool) notifySenderOption {
	return func(s *notifySenderSettings) { s.dialer, s.allowPlaintext = dialer, allowPlaintext }
}

// directConnectionFor returns the options that let the sender of an opened provider connect under the address
// policy of its type. Types that use the HTTP transport need none.
func (s *NotificationService) directConnectionFor(p models.NotificationProvider) ([]notifySenderOption, error) {
	direct, ok := directProviderFor(p.Type)
	if !ok {
		return nil, nil
	}
	settings, err := providerSettings(p)
	if err != nil {
		return nil, fmt.Errorf("provider settings: %w", err)
	}
	// An address that is not one of the type's is left empty here. The module refuses it by name.
	address, _ := direct.webAddress(settingText(settings, direct.addressKey))
	policy := s.addressPolicyFor(p.Type)
	dialer := newGuardedDirectDialer(address, policy, s.reservedGuard.Check)
	return []notifySenderOption{withDirectConnection(dialer, policy.allowsPlaintext())}, nil
}

// connectDirectly adds what a direct provider needs to config. Without withDirectConnection the sender can be
// built, which checks its settings, but never connects.
func connectDirectly(provider models.NotificationProvider, config map[string]any, opts []notifySenderOption) {
	if _, ok := directProviderFor(provider.Type); !ok {
		return
	}
	settings := notifySenderSettings{dialer: refusingDirectDialer{}, allowPlaintext: true}
	for _, opt := range opts {
		opt(&settings)
	}
	config[dialerSettingKey] = settings.dialer
	config[allowPlaintextSettingKey] = settings.allowPlaintext
}

// newPreviewSender builds the sender of a preview, whose post w captures. A direct provider posts nothing, so its
// body is rendered by the webhook sender, which builds the same JSON from the same template.
func newPreviewSender(p models.NotificationProvider, w *transport.Wrapper) (notify.Sender, error) {
	if _, ok := directProviderFor(p.Type); !ok {
		return buildNotifySender(p, w)
	}
	template, customTemplate := resolveTemplateFields(p)
	sender, err := notify.New(previewWebhookType, map[string]any{
		transportSettingKey:      w,
		"url":                    "https://example.invalid/preview",
		templateSettingKey:       template,
		customTemplateSettingKey: customTemplate,
	})
	if err != nil {
		return nil, fmt.Errorf("build preview sender: %w", err)
	}
	return sender, nil
}
