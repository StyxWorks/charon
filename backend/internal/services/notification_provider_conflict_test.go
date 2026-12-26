package services

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// changeProviderURLBeforeWrite makes the first provider update in the test write a different server address to
// the row, after the update has read and validated it. The change runs once, through a raw statement that does not
// trigger the update callbacks again.
func changeProviderURLBeforeWrite(t *testing.T, db *gorm.DB, id, url string) {
	t.Helper()
	changeProviderBeforeWrite(t, db, "UPDATE notification_providers SET url = ? WHERE id = ?", url, id)
}

// changeProviderBeforeWrite runs statement once, just before the first provider update in the test is written.
func changeProviderBeforeWrite(t *testing.T, db *gorm.DB, statement string, args ...any) {
	t.Helper()
	const callbackName = "test:change-provider-before-write"
	fired := false
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if fired {
			return
		}
		fired = true
		if err := tx.Exec(statement, args...).Error; err != nil {
			_ = tx.AddError(err)
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Update().Remove(callbackName) })
}

func TestUpdateProvider_RowChangedDuringUpdateIsReportedAsConflict(t *testing.T) {
	const movedURL = "https://moved.lan/"

	tokenCases := []string{"gotify", "ntfy"}
	for _, providerType := range tokenCases {
		t.Run(providerType, func(t *testing.T) {
			svc, created := createdTokenProvider(t, providerType)
			changeProviderURLBeforeWrite(t, svc.DB, created.ID, movedURL)

			update := updateProviderURL(created, created.URL)
			update.Name = "renamed during save"
			err := svc.UpdateProvider(&update)
			require.ErrorIs(t, err, ErrProviderChanged)

			stored := reloadProvider(t, svc, created.ID)
			assert.Equal(t, movedURL, stored.URL, "the other request's change is kept")
			assert.Equal(t, created.Name, stored.Name, "the refused update writes nothing")
		})
	}

	t.Run("apprise", func(t *testing.T) {
		svc, created := createdTokenProvider(t, "apprise")
		changeProviderURLBeforeWrite(t, svc.DB, created.ID, movedURL)

		update := appriseProviderInput()
		update.ID = created.ID
		update.Name = "renamed during save"
		require.ErrorIs(t, svc.UpdateProvider(&update), ErrProviderChanged)
		assert.Equal(t, created.Name, reloadProvider(t, svc, created.ID).Name)
	})

	t.Run("pinglet", func(t *testing.T) {
		svc, created := createdPingletProvider(t)
		changeProviderURLBeforeWrite(t, svc.DB, created.ID, movedURL)

		update := pingletProviderInput("alerts")
		update.ID = created.ID
		update.Name = "renamed during save"
		update.Token = ""
		require.ErrorIs(t, svc.UpdateProvider(&update), ErrProviderChanged)
		assert.Equal(t, created.Name, reloadProvider(t, svc, created.ID).Name)
	})
}

func TestUpdateProvider_UnchangedRowIsWrittenWithoutConflict(t *testing.T) {
	svc, created := createdTokenProvider(t, "gotify")

	update := updateProviderURL(created, created.URL)
	update.Name = "renamed"
	require.NoError(t, svc.UpdateProvider(&update))
	assert.Equal(t, "renamed", reloadProvider(t, svc, created.ID).Name)
}

// Only the storage form changes here, so no other compared column can report the conflict.
func TestUpdateProvider_ChangedSettingsVersionAloneIsAConflict(t *testing.T) {
	svc, created := createdTokenProvider(t, "gotify")
	changeProviderBeforeWrite(t, svc.DB, "UPDATE notification_providers SET settings_version = ? WHERE id = ?", columnSettingsVersion, created.ID)

	update := updateProviderURL(created, "")
	update.Name = "renamed during save"
	require.ErrorIs(t, svc.UpdateProvider(&update), ErrProviderChanged)
	assert.Equal(t, created.Name, reloadProvider(t, svc, created.ID).Name)
}
