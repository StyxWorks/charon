package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// changeProviderURLBeforeWriteForHandler makes the first provider update write a different server address to the
// row after the update has read and validated it.
func changeProviderURLBeforeWriteForHandler(t *testing.T, db *gorm.DB, id, url string) {
	t.Helper()
	const callbackName = "test:handler-change-provider-url-before-write"
	fired := false
	require.NoError(t, db.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
		if fired {
			return
		}
		fired = true
		if err := tx.Exec("UPDATE notification_providers SET url = ? WHERE id = ?", url, id).Error; err != nil {
			_ = tx.AddError(err)
		}
	}))
	t.Cleanup(func() { _ = db.Callback().Update().Remove(callbackName) })
}

func TestNotificationProviderHandler_UpdateAgainstChangedRowAnswersConflict(t *testing.T) {
	r, db := setupPingletProviderRouter(t)
	id := createClearTokenProvider(t, r, tokenOptionalBody("gotify"))
	changeProviderURLBeforeWriteForHandler(t, db, id, "https://93.184.216.36")

	update := tokenOptionalBody("gotify")
	update["name"] = "renamed during save"
	w := performProviderRequest(t, r, http.MethodPut, "/api/v1/notifications/providers/"+id, update)
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	body := decodeBody(t, w)
	assert.Equal(t, "PROVIDER_CHANGED", body["code"])
	assert.NotContains(t, w.Body.String(), clearTokenTestCredential)
}
