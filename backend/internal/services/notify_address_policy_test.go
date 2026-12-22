package services

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/styxworks/charon/backend/internal/network"
	"github.com/styxworks/charon/backend/internal/security"
)

func TestResolveNotifyAddressPolicyTruthTable(t *testing.T) {
	tests := []struct {
		name       string
		envAllow   bool
		selfHosted bool
		optIn      bool
		want       notifyAddressPolicy
	}{
		{"public strict", false, false, false, notifyAddressPolicy{}},
		{"public ignores opt-in", false, false, true, notifyAddressPolicy{}},
		{"self-hosted without opt-in is strict", false, true, false, notifyAddressPolicy{}},
		{"self-hosted with opt-in allows private", false, true, true, notifyAddressPolicy{privateNetworks: true}},
		{"env path without opt-in", true, false, false, notifyAddressPolicy{envAllowHTTP: true}},
		{"env path public ignores opt-in", true, false, true, notifyAddressPolicy{envAllowHTTP: true}},
		{"env path self-hosted with opt-in", true, true, true, notifyAddressPolicy{envAllowHTTP: true, privateNetworks: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, resolveNotifyAddressPolicy(tt.envAllow, tt.selfHosted, tt.optIn))
		})
	}
}

func TestNotifyAddressPolicyRequiresPrivateForHTTP(t *testing.T) {
	assert.False(t, notifyAddressPolicy{}.requiresPrivateForHTTP())
	assert.False(t, notifyAddressPolicy{envAllowHTTP: true}.requiresPrivateForHTTP())
	assert.True(t, notifyAddressPolicy{privateNetworks: true}.requiresPrivateForHTTP())
	assert.False(t, notifyAddressPolicy{envAllowHTTP: true, privateNetworks: true}.requiresPrivateForHTTP(),
		"the env path already allows plain HTTP everywhere, so no private-only check applies")
}

func applyValidationOptions(p notifyAddressPolicy) security.ValidationConfig {
	var cfg security.ValidationConfig
	for _, opt := range p.validationOptions() {
		opt(&cfg)
	}
	return cfg
}

func applyClientOptions(p notifyAddressPolicy) network.ClientOptions {
	cfg := network.ClientOptions{}
	for _, opt := range p.clientOptions() {
		opt(&cfg)
	}
	return cfg
}

func TestNotifyAddressPolicyValidationOptions(t *testing.T) {
	strict := applyValidationOptions(notifyAddressPolicy{})
	assert.True(t, strict.AllowCGNAT, "CGNAT stays allowed under every policy")
	assert.False(t, strict.AllowHTTP)
	assert.False(t, strict.AllowLocalhost)
	assert.False(t, strict.AllowRFC1918)
	assert.False(t, strict.AllowUniqueLocal)
	assert.Nil(t, strict.AllowExact)

	env := applyValidationOptions(notifyAddressPolicy{envAllowHTTP: true})
	assert.True(t, env.AllowHTTP)
	assert.True(t, env.AllowLocalhost)
	assert.False(t, env.AllowRFC1918)

	private := applyValidationOptions(notifyAddressPolicy{privateNetworks: true})
	assert.True(t, private.AllowHTTP)
	assert.True(t, private.AllowRFC1918)
	assert.True(t, private.AllowUniqueLocal)
	assert.False(t, private.AllowLocalhost, "private policy never adds loopback")
	assert.Nil(t, private.AllowExact)
}

func TestNotifyAddressPolicyClientOptions(t *testing.T) {
	strict := applyClientOptions(notifyAddressPolicy{})
	assert.True(t, strict.AllowCGNAT)
	assert.False(t, strict.AllowLocalhost)
	assert.False(t, strict.AllowRFC1918)
	assert.False(t, strict.AllowUniqueLocal)
	assert.False(t, strict.AllowBenchmarking, "benchmarking stays blocked for notifications")

	env := applyClientOptions(notifyAddressPolicy{envAllowHTTP: true})
	assert.True(t, env.AllowLocalhost)

	private := applyClientOptions(notifyAddressPolicy{privateNetworks: true})
	assert.True(t, private.AllowRFC1918)
	assert.True(t, private.AllowUniqueLocal)
	assert.False(t, private.AllowLocalhost)
	assert.False(t, private.AllowBenchmarking)
}

func TestNotifyTestExactAllowSeamIsNilInProduction(t *testing.T) {
	assert.Nil(t, notifyTestExactAllow, "only _test.go files may assign the exact-allow seam")
}

func TestNotifyAddressPolicyUsesTestExactAllowSeamWhenSet(t *testing.T) {
	original := notifyTestExactAllow
	notifyTestExactAllow = func() []netip.Addr { return nil }
	t.Cleanup(func() { notifyTestExactAllow = original })

	require.NotNil(t, applyValidationOptions(notifyAddressPolicy{}).AllowExact)
	assert.NotNil(t, applyValidationOptions(notifyAddressPolicy{privateNetworks: true}).AllowExact)
}

func TestAddressPolicyForCarriesEnvPathForEveryType(t *testing.T) {
	s := NewNotificationService(nil, nil)
	s.envAllowHTTP = true

	assert.Equal(t, notifyAddressPolicy{envAllowHTTP: true}, s.addressPolicyFor("gotify"))
	assert.Equal(t, notifyAddressPolicy{envAllowHTTP: true}, s.addressPolicyFor("pinglet"))
	assert.Equal(t, notifyAddressPolicy{envAllowHTTP: true}, s.addressPolicyFor("discord"))
	assert.Equal(t, notifyAddressPolicy{envAllowHTTP: true}, s.addressPolicyFor("webpush"))
	assert.Equal(t, notifyAddressPolicy{envAllowHTTP: true}, s.addressPolicyFor("generic"))
}

func TestWrapperForUsesOverrideWhenSet(t *testing.T) {
	override := newNotifyTransportWrapper(notifyAddressPolicy{}, nil, defaultNotifyTransportProfile)
	s := NewNotificationService(nil, nil, WithNotifyTransportWrapper(override))

	assert.Same(t, override, s.wrapperFor("gotify"))
	assert.Same(t, override, s.wrapperFor("discord"))
}

func TestWrapperForBuildsPerDispatchWhenNoOverride(t *testing.T) {
	s := NewNotificationService(nil, nil)
	assert.Nil(t, s.notifyWrapper, "production builds no shared wrapper; the override is test-only")

	assert.NotNil(t, s.wrapperFor("discord"))
	assert.NotNil(t, s.wrapperFor("gotify"))
}

func TestProviderTypeSelfHostedServerFlag(t *testing.T) {
	for _, providerType := range []string{"gotify", "ntfy", "webhook", "pinglet", "apprise"} {
		assert.True(t, providerUsesSelfHostedServer(providerType), providerType)
	}
	for _, providerType := range []string{"discord", "slack", "telegram", "pushover", "webpush", "email", "generic", "unknown", ""} {
		assert.False(t, providerUsesSelfHostedServer(providerType), providerType)
	}
	assert.True(t, providerUsesSelfHostedServer("  Gotify "), "lookups normalise case and whitespace")
}
