package services

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateProviderDestination_PlainHTTPToPublicHostAsksForHTTPS(t *testing.T) {
	stubProviderDestinationCheck(t, errors.New("refused"))

	err := validateProviderDestination("http://93.184.216.34/hook", notifyAddressPolicy{privateNetworks: true}, providerURLField)
	require.Error(t, err)
	assert.Equal(t, providerDestinationSchemeMessage, appriseMessageFor(err))
}

func TestValidateProviderDestination_HTTPSFailureKeepsRefusedMessage(t *testing.T) {
	stubProviderDestinationCheck(t, errors.New("refused"))

	err := validateProviderDestination("https://93.184.216.34/hook", notifyAddressPolicy{privateNetworks: true}, providerURLField)
	require.Error(t, err)
	assert.Equal(t, providerDestinationRefusedMessage, appriseMessageFor(err))
}

func TestValidateProviderDestination_DevelopmentHTTPFailureKeepsRefusedMessage(t *testing.T) {
	stubProviderDestinationCheck(t, errors.New("refused"))

	err := validateProviderDestination("http://93.184.216.34/hook", notifyAddressPolicy{envAllowHTTP: true}, providerURLField)
	require.Error(t, err)
	assert.Equal(t, providerDestinationRefusedMessage, appriseMessageFor(err))
}
