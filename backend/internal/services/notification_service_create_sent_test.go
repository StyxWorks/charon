package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// TestCreateProvider_SentColumnsKeepFalseEventBoxes describes E2.1 at the service level: a defaulted column named in
// sentColumns is stored as the value the provider carries (false), not the column default (true).
func TestCreateProvider_SentColumnsKeepFalseEventBoxes(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)

	provider := models.NotificationProvider{
		Name:                "Unticked",
		Type:                "webhook",
		URL:                 "https://93.184.216.34/hooks/charon",
		Template:            "minimal",
		Enabled:             true,
		NotifyProxyHosts:    false,
		NotifyRemoteServers: false,
	}
	require.NoError(t, svc.CreateProvider(&provider, "notify_proxy_hosts", "notify_remote_servers"))

	var stored models.NotificationProvider
	require.NoError(t, db.Where("id = ?", provider.ID).First(&stored).Error)
	assert.False(t, stored.NotifyProxyHosts)
	assert.False(t, stored.NotifyRemoteServers)
	assert.True(t, stored.NotifyDomains, "a box not named in sentColumns keeps its default")
}

// TestCreateProvider_WithoutSentColumnsKeepsPlainCreate describes the unchanged call: with no sentColumns the create
// still succeeds and the defaults apply.
func TestCreateProvider_WithoutSentColumnsKeepsPlainCreate(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)

	provider := models.NotificationProvider{
		Name:     "Default Boxes",
		Type:     "webhook",
		URL:      "https://93.184.216.34/hooks/charon",
		Template: "minimal",
		Enabled:  true,
	}
	require.NoError(t, svc.CreateProvider(&provider))

	var stored models.NotificationProvider
	require.NoError(t, db.Where("id = ?", provider.ID).First(&stored).Error)
	assert.True(t, stored.NotifyProxyHosts)
}
