package services

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/models"
)

// A client-sent template ID is ignored: the server always generates the ID of a new template.
func TestNotificationService_CreateTemplate_IgnoresClientSentID(t *testing.T) {
	svc := NewNotificationService(setupNotificationTestDB(t), nil)
	const clientID = "client-chosen-id"

	tmpl := &models.NotificationTemplate{ID: clientID, Name: "Mine", Config: escapedWebhookTemplate}
	require.NoError(t, svc.CreateTemplate(tmpl))

	assert.NotEqual(t, clientID, tmpl.ID)
	_, err := uuid.Parse(tmpl.ID)
	require.NoError(t, err, "the stored ID is a server-generated UUID")

	stored, err := svc.GetTemplate(tmpl.ID)
	require.NoError(t, err)
	assert.Equal(t, "Mine", stored.Name)

	_, err = svc.GetTemplate(clientID)
	assert.Error(t, err, "no row exists under the client-sent ID")
}
