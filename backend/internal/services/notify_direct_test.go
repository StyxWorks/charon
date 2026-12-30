package services

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/transport"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/network"
)

// published is one message a fakeBroker got.
type published struct {
	topic, payload string
	retain         bool
}

// fakeBroker answers MQTT 3.1.1 publishers on loopback.
type fakeBroker struct {
	address  string
	messages chan published
}

// startFakeBroker listens on loopback, over TLS when config is not nil.
func startFakeBroker(t *testing.T, config *tls.Config) *fakeBroker {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	if config != nil {
		listener = tls.NewListener(listener, config)
	}
	broker := &fakeBroker{address: listener.Addr().String(), messages: make(chan published, 8)}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go broker.serve(conn)
		}
	}()
	return broker
}

func (b *fakeBroker) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	for {
		header, err := r.ReadByte()
		if err != nil {
			return
		}
		length, err := binary.ReadUvarint(r) // MQTT's remaining length has the same encoding
		if err != nil {
			return
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(r, body); err != nil {
			return
		}
		switch header >> 4 {
		case 1: // CONNECT
			_, _ = conn.Write([]byte{0x20, 2, 0, 0})
		case 3: // PUBLISH
			topicEnd := 2 + int(binary.BigEndian.Uint16(body))
			message := published{topic: string(body[2:topicEnd]), retain: header&1 == 1}
			if header&0x06 != 0 {
				_, _ = conn.Write([]byte{0x40, 2, body[topicEnd], body[topicEnd+1]})
				topicEnd += 2
			}
			message.payload = string(body[topicEnd:])
			b.messages <- message
		default:
			return
		}
	}
}

// received returns the one message the broker got.
func (b *fakeBroker) received(t *testing.T) published {
	t.Helper()
	select {
	case message := <-b.messages:
		return message
	case <-time.After(5 * time.Second): // a QoS 0 send does not wait for the broker
		require.Fail(t, "no message reached the broker")
		return published{}
	}
}

func allowPrivateBrokers(t *testing.T, svc *NotificationService) {
	t.Helper()
	_, err := svc.UpdateNotificationNetworkSettings(NotificationNetworkSettings{AllowPrivateDestinations: true})
	require.NoError(t, err)
}

func mqttProvider(brokerURL string, extra map[string]any) models.NotificationProvider {
	settings := map[string]any{"broker_url": brokerURL, "topic": "home/charon"}
	for key, value := range extra {
		settings[key] = value
	}
	return models.NotificationProvider{Name: "broker", Type: mqttProviderType, Template: "minimal", Enabled: true, Settings: settings}
}

// newBrokerService is a service as it runs in production, for which only loopback is also reachable.
func newBrokerService(t *testing.T) *NotificationService {
	t.Helper()
	t.Setenv("CHARON_ENV", "")
	useExactAllowList(t, "127.0.0.1")
	return newSettingsService(t)
}

func storedProvider(t *testing.T, svc *NotificationService, id string) models.NotificationProvider {
	t.Helper()
	stored, err := svc.savedProvider(id)
	require.NoError(t, err)
	require.NotNil(t, stored)
	return *stored
}

func TestMQTT_SendsToAPlaintextBrokerOnAPrivateNetwork(t *testing.T) {
	svc := newBrokerService(t)
	allowPrivateBrokers(t, svc)
	broker := startFakeBroker(t, nil)
	provider := mqttProvider("mqtt://"+broker.address, map[string]any{"retain": true, "qos": "0", "password": "fake-broker-secret"}) //nolint:gosec // G101: test fixture, not a credential
	require.NoError(t, svc.CreateProvider(&provider))

	stored := storedProvider(t, svc, provider.ID)
	assert.NotContains(t, stored.ServiceConfig, "fake-broker-secret")
	require.NoError(t, svc.TestProvider(stored))

	message := broker.received(t)
	assert.Equal(t, "home/charon", message.topic)
	assert.True(t, message.retain)
	assert.JSONEq(t, renderedPreview(t, stored, sendTestMessage(mqttProviderType)), message.payload)
}

func TestMQTT_SendsOverTLSWithItsOwnCertificate(t *testing.T) {
	svc := newBrokerService(t)
	certified := httptest.NewTLSServer(nil)
	t.Cleanup(certified.Close)
	broker := startFakeBroker(t, &tls.Config{Certificates: certified.TLS.Certificates, MinVersion: tls.VersionTLS12})
	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certified.Certificate().Raw}))

	untrusted := mqttProvider("mqtts://"+broker.address, nil)
	require.NoError(t, svc.CreateProvider(&untrusted))
	require.ErrorContains(t, svc.TestProvider(storedProvider(t, svc, untrusted.ID)), "tls handshake failed")

	trusted := mqttProvider("mqtts://"+broker.address, map[string]any{"ca_cert": ca})
	require.NoError(t, svc.CreateProvider(&trusted))
	require.NoError(t, svc.TestProvider(storedProvider(t, svc, trusted.ID)))
	assert.Equal(t, "home/charon", broker.received(t).topic)
}

// TestMQTT_SwitchingPrivateNetworksOffStopsSends: the setting counts at each send, not only on save.
func TestMQTT_SwitchingPrivateNetworksOffStopsSends(t *testing.T) {
	svc := newBrokerService(t)
	allowPrivateBrokers(t, svc)
	broker := startFakeBroker(t, nil)
	provider := mqttProvider("mqtt://"+broker.address, nil)
	require.NoError(t, svc.CreateProvider(&provider))

	_, err := svc.UpdateNotificationNetworkSettings(NotificationNetworkSettings{})
	require.NoError(t, err)

	stored := storedProvider(t, svc, provider.ID)
	require.ErrorIs(t, svc.TestProvider(stored), ErrPrivateDestinationDisabled)
	svc.dispatchViaNotify(context.Background(), stored, "test", "title", "body", nil)
	assert.Empty(t, broker.messages)
}

func TestMQTT_SaveChecksTheBrokerAddress(t *testing.T) {
	tests := []struct {
		name, address, message string
		private                bool
	}{
		{"plaintext private broker, private networks off", "mqtt://192.168.1.20", privateDestinationDisabledMessage, false},
		{"TLS private broker, private networks off", "mqtts://192.168.1.20", privateDestinationDisabledMessage, false},
		{"plaintext public broker", "mqtt://8.8.8.8", brokerSchemeMessage, true},
		{"plaintext public WebSocket broker", "ws://8.8.8.8/mqtt", brokerSchemeMessage, true},
		{"loopback", "mqtts://127.0.0.2", providerDestinationRefusedMessage, true},
		{"metadata address", "mqtts://169.254.169.254", providerDestinationRefusedMessage, true},
		{"privileged port", "mqtts://192.168.1.20:22", providerDestinationRefusedMessage, true},
		{"web address", "https://broker.example.test", "mqtt broker URL must use mqtt, mqtts, ws or wss", true},
		{"private plaintext broker", "mqtt://192.168.1.20", "", true},
		{"private WebSocket broker", "ws://192.168.1.20:9001/mqtt", "", true},
		{"public TLS broker", "mqtts://8.8.8.8", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CHARON_ENV", "")
			svc := newSettingsService(t)
			if tt.private {
				allowPrivateBrokers(t, svc)
			}
			provider := mqttProvider(tt.address, nil)
			err := svc.CreateProvider(&provider)
			if tt.message == "" {
				require.NoError(t, err)
				return
			}
			var validationErr *ProviderValidationError
			require.ErrorAs(t, err, &validationErr)
			assert.Equal(t, "settings.broker_url", validationErr.Field)
			assert.Contains(t, validationErr.Message, tt.message)
		})
	}
}

// TestMQTT_PasswordStaysWithItsBroker: a saved password is never sent to another broker, but another topic keeps it.
func TestMQTT_PasswordStaysWithItsBroker(t *testing.T) {
	t.Setenv("CHARON_ENV", "")
	svc := newSettingsService(t)
	provider := mqttProvider("mqtts://8.8.8.8", map[string]any{"username": "charon", "password": "fake-broker-secret"}) //nolint:gosec // G101: test fixture, not a credential
	require.NoError(t, svc.CreateProvider(&provider))

	update := func(brokerURL, topic string) error {
		changed := mqttProvider(brokerURL, map[string]any{"username": "charon", "topic": topic})
		changed.ID = provider.ID
		return svc.UpdateProvider(&changed)
	}
	require.NoError(t, update("mqtts://8.8.8.8", "other/topic"))
	require.NoError(t, update("mqtts://8.8.8.8:8883", "other/topic"), "the default port is the same broker")

	var validationErr *ProviderValidationError
	require.ErrorAs(t, update("mqtts://8.8.4.4", "other/topic"), &validationErr)
	assert.Equal(t, "settings.password", validationErr.Field)
}

func renderedPreview(t *testing.T, p models.NotificationProvider, msg notify.Message) string {
	t.Helper()
	body, err := renderPreviewBody(previewProviderFor(p), msg)
	require.NoError(t, err)
	return body
}

// TestMQTT_PreviewMatchesTheSend keeps the preview, which the webhook sender renders, equal to what a broker gets.
func TestMQTT_PreviewMatchesTheSend(t *testing.T) {
	useExactAllowList(t, "127.0.0.1")
	broker := startFakeBroker(t, nil)
	msg := notify.Message{Title: "A title", Body: "A body", EventType: "test", Data: map[string]any{"HostName": "web"}}

	for _, template := range []string{"minimal", "detailed", "custom"} {
		t.Run(template, func(t *testing.T) {
			provider := models.NotificationProvider{Type: mqttProviderType, Template: template, OpenedSettings: map[string]any{
				"broker_url": "mqtt://" + broker.address, "topic": "a",
			}}
			if template == "custom" {
				provider.Config = `{"only": {{toJSON .Title}}}`
			}
			policy := notifyAddressPolicy{privateNetworks: true}
			dialer := newGuardedDirectDialer("http://"+broker.address, policy, nil)
			sender, err := buildNotifySender(provider, transport.NewWrapper(), withDirectConnection(dialer, true))
			require.NoError(t, err)
			require.NoError(t, sender.Send(context.Background(), msg))

			assert.JSONEq(t, renderedPreview(t, provider, msg), broker.received(t).payload)
		})
	}
}

// TestBuildNotifySender_DirectNeverConnectsByDefault: only a caller that passes the guarded dialer can send.
func TestBuildNotifySender_DirectNeverConnectsByDefault(t *testing.T) {
	provider := models.NotificationProvider{Type: mqttProviderType, OpenedSettings: map[string]any{
		"broker_url": "mqtts://broker.example.test", "topic": "a",
	}}
	sender, err := buildNotifySender(provider, transport.NewWrapper())
	require.NoError(t, err)
	require.ErrorIs(t, sender.Send(context.Background(), notify.Message{Body: "x"}), transport.ErrAddressNotAllowed)
}

func TestGuardedDirectDialer_Refusals(t *testing.T) {
	private := notifyAddressPolicy{privateNetworks: true}
	refuse := func(netip.AddrPort) error { return network.ErrBlockedAddress }
	tests := []struct {
		name, webAddress, dialled string
		policy                    notifyAddressPolicy
		reserved                  network.DialGuard
	}{
		{"address refused by the check", "https://127.0.0.1:8883", "127.0.0.1:8883", private, nil},
		// The name passed the check, and then resolved to another address.
		{"loopback at connect time", "https://8.8.8.8:8883", "127.0.0.1:8883", private, nil},
		{"plaintext to a public address at connect time", "http://192.168.1.20:1883", "8.8.8.8:1883", private, nil},
		{"private address with the setting off at connect time", "https://8.8.8.8:8883", "192.168.1.20:8883", notifyAddressPolicy{}, nil},
		{"port Charon keeps for itself", "https://8.8.8.8:8883", "8.8.8.8:8883", private, refuse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn, err := newGuardedDirectDialer(tt.webAddress, tt.policy, tt.reserved).DialContext(context.Background(), "tcp", tt.dialled)
			require.ErrorIs(t, err, transport.ErrAddressNotAllowed)
			assert.Nil(t, conn)
		})
	}
}

func TestDirectProvider_WebAddress(t *testing.T) {
	direct := directProviders[mqttProviderType]
	for raw, want := range map[string]string{
		"mqtts://broker.example.test":         "https://broker.example.test:8883",
		"mqtt://broker.example.test":          "http://broker.example.test:1883",
		"WSS://broker.example.test/mqtt":      "https://broker.example.test:443/mqtt",
		"ws://[2001:db8::1]:9001/mqtt":        "http://[2001:db8::1]:9001/mqtt",
		"https://broker.example.test":         "",
		"mqtts://":                            "",
		"mqtts://broker.example.test:not-one": "",
	} {
		got, ok := direct.webAddress(raw)
		assert.Equal(t, want, got, raw)
		assert.Equal(t, want != "", ok, raw)
	}
}

func TestDescribeProviderType_AddressSchemes(t *testing.T) {
	for providerType, want := range map[string][]string{mqttProviderType: {"mqtts", "wss", "mqtt", "ws"}, "gotify": nil} {
		spec, ok := lookupProviderType(providerType)
		require.True(t, ok)
		for _, setting := range describeProviderType(spec).Settings {
			if setting.Type == string(notify.InputURL) {
				assert.Equal(t, want, setting.Schemes, providerType)
			} else {
				assert.Empty(t, setting.Schemes, setting.Key)
			}
		}
	}
}
