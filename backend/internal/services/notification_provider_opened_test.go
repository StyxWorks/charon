package services

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// openedSetting returns one setting of a stored generated provider, as a send reads it.
func openedSetting(t *testing.T, svc *NotificationService, id, key string) string {
	t.Helper()
	opened, err := svc.providerWithCredential(reloadProvider(t, svc, id))
	require.NoError(t, err)
	return settingText(opened.OpenedSettings, key)
}
