package services

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/webhook"

	"github.com/styxworks/charon/backend/internal/models"
)

// shrinkTemplateBudget sets the shared template check budget for one test and restores it afterwards.
func shrinkTemplateBudget(t *testing.T, budget time.Duration) {
	t.Helper()
	previous := templateCheckBudget
	templateCheckBudget = budget
	t.Cleanup(func() { templateCheckBudget = previous })
}

// slowValidTemplate is valid JSON whose render takes about 0.3 seconds, far longer than the shrunk test budget.
// Its message is always the same, so it never fails for a reason other than time.
var slowValidTemplate = `{"m":"{{range $i := 99000}}` + strings.Repeat("{{if eq 1 2}}{{end}}", 3) + `{{end}}"}`

// limitForOneEventTypeTemplate renders a small payload for every event type except "uptime", and a payload over the
// output limit for "uptime" only. The preview event type is not "uptime", so only a realistic probe reaches the limit.
const limitForOneEventTypeTemplate = `{{if eq .EventType "uptime"}}{"m":"{{range $i := 99000}}xxxxxxxxxxxx{{end}}"}{{else}}{"m":"ok"}{{end}}`

// TestCustomTemplateCheck_SharedBudgetStopsSlowRenders checks that the check gives up on a template whose renders take
// longer than the shared budget, even though every render succeeds. The budget is shrunk so the test stays fast.
func TestCustomTemplateCheck_SharedBudgetStopsSlowRenders(t *testing.T) {
	shrinkTemplateBudget(t, 50*time.Millisecond)
	err := checkCustomTemplateText(context.Background(), models.NotificationProvider{Type: "webhook"}, slowValidTemplate, nil)

	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr, "a slow template passed the check")
	assert.Equal(t, CustomTemplateLimitMessage, validationErr.Message)
}

// TestCustomTemplateCheck_LimitForOneEventTypeIsRefusedWithLimitMessage checks that a template which goes over the
// limit for a single event type is refused with the limit message, not the payload refusal.
func TestCustomTemplateCheck_LimitForOneEventTypeIsRefusedWithLimitMessage(t *testing.T) {
	err := checkCustomTemplateText(context.Background(), models.NotificationProvider{Type: "webhook"}, limitForOneEventTypeTemplate, nil)

	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr, "a template over the limit for one event type passed the check")
	assert.Equal(t, CustomTemplateLimitMessage, validationErr.Message)
}

// TestCustomTemplateCheck_OrdinaryTemplatePassesUnderSharedBudget checks that a small template passes every probe under
// the default budget, so the shared deadline does not refuse a normal template.
func TestCustomTemplateCheck_OrdinaryTemplatePassesUnderSharedBudget(t *testing.T) {
	require.NoError(t, checkCustomTemplateText(context.Background(), models.NotificationProvider{Type: "webhook"}, webhook.MinimalTemplate, nil))
}

// setupSaveBudgetDB returns a notification database with one template and the given number of webhook providers linked to it.
func setupSaveBudgetDB(t *testing.T, linked int) (*NotificationService, *gorm.DB, string) {
	t.Helper()
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := models.NotificationTemplate{ID: "11111111-2222-3333-4444-555555555555", Name: "linked", Config: `{"m": "old"}`}
	require.NoError(t, db.Create(&tmpl).Error)
	for i := 0; i < linked; i++ {
		p := models.NotificationProvider{ID: string(rune('a' + i)), Name: "p" + string(rune('a'+i)), Type: "webhook", URL: "https://hooks.example/x", Template: tmpl.ID, Enabled: true}
		require.NoError(t, db.Create(&p).Error)
	}
	return svc, db, tmpl.ID
}

// TestSavedTemplate_UpdateRefusedUnderSharedBudgetSavesNothing checks that an edit whose check runs out of the shared
// budget is refused on the template field and leaves the stored text unchanged.
func TestSavedTemplate_UpdateRefusedUnderSharedBudgetSavesNothing(t *testing.T) {
	shrinkTemplateBudget(t, 50*time.Millisecond)
	svc, db, id := setupSaveBudgetDB(t, 3)

	err := svc.UpdateTemplateContext(context.Background(), &models.NotificationTemplate{ID: id, Name: "linked", Config: slowValidTemplate})

	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, "template", validationErr.Field)
	assert.Equal(t, CustomTemplateLimitMessage, validationErr.Message)
	var stored models.NotificationTemplate
	require.NoError(t, db.First(&stored, "id = ?", id).Error)
	assert.Equal(t, `{"m": "old"}`, stored.Config, "a template refused for its budget was stored")
}

// TestSavedTemplate_EndedContextSavesNothing checks that a save whose context has ended is not stored, whether the
// template is new or an edit, and whether or not it is linked to providers.
func TestSavedTemplate_EndedContextSavesNothing(t *testing.T) {
	svc, db, id := setupSaveBudgetDB(t, 2)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()

	created := &models.NotificationTemplate{Name: "new", Config: `{"m": "new"}`}
	err := svc.CreateTemplateContext(cancelled, created)
	assert.ErrorIs(t, err, context.Canceled)
	var count int64
	require.NoError(t, db.Model(&models.NotificationTemplate{}).Where("name = ?", "new").Count(&count).Error)
	assert.Zero(t, count, "a new template was stored after its context ended")

	err = svc.UpdateTemplateContext(cancelled, &models.NotificationTemplate{ID: id, Name: "linked", Config: `{"m": "changed"}`})
	assert.ErrorIs(t, err, context.Canceled)
	var stored models.NotificationTemplate
	require.NoError(t, db.First(&stored, "id = ?", id).Error)
	assert.Equal(t, `{"m": "old"}`, stored.Config, "an edit was stored after its context ended")
}

// TestSavedTemplate_ExpiredBudgetSavesNothingOnUnlinkedTemplate checks the same guarantee for a template no provider
// uses, where the check has a single render path.
func TestSavedTemplate_ExpiredBudgetSavesNothingOnUnlinkedTemplate(t *testing.T) {
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()

	err := svc.CreateTemplateContext(expired, &models.NotificationTemplate{Name: "late", Config: `{"m": "late"}`})
	var validationErr *ProviderValidationError
	require.ErrorAs(t, err, &validationErr)
	assert.Equal(t, CustomTemplateLimitMessage, validationErr.Message)
	var count int64
	require.NoError(t, db.Model(&models.NotificationTemplate{}).Where("name = ?", "late").Count(&count).Error)
	assert.Zero(t, count)
}

// TestCustomTemplateCheck_EndedRequestIsNotTheLimitMessage checks that a cancelled request is answered with its own
// error, not with the limit text, so a client that went away is not told its template is too large.
func TestCustomTemplateCheck_EndedRequestIsNotTheLimitMessage(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	err := checkCustomTemplateText(cancelled, models.NotificationProvider{Type: "webhook"}, webhook.MinimalTemplate, nil)
	assert.True(t, errors.Is(err, context.Canceled))
	var validationErr *ProviderValidationError
	assert.False(t, errors.As(err, &validationErr))
}

// TestSavedTemplate_MultiTypeBudgetIsSharedAcrossTypes measures one save linked to providers of several types against
// a single budget: the check must stop at the first type that runs out, not give every type its own budget.
func TestSavedTemplate_MultiTypeBudgetIsSharedAcrossTypes(t *testing.T) {
	shrinkTemplateBudget(t, 50*time.Millisecond)
	db := setupNotificationTestDB(t)
	svc := NewNotificationService(db, nil)
	tmpl := models.NotificationTemplate{ID: "22222222-2222-3333-4444-555555555555", Name: "multi", Config: `{"m": "old"}`}
	require.NoError(t, db.Create(&tmpl).Error)
	for i, typ := range []string{"webhook", "gotify", "discord", "slack"} {
		p := models.NotificationProvider{ID: "multi-" + string(rune('a'+i)), Name: "multi-" + typ, Type: typ, URL: "https://hooks.example/x", Template: tmpl.ID, Enabled: true}
		require.NoError(t, db.Create(&p).Error)
	}

	singleStart := time.Now()
	_, _, renderErr := webhook.RenderPreview(slowValidTemplate, notify.Message{Title: "T", Body: "B", EventType: "test"})
	require.NoError(t, renderErr)
	single := time.Since(singleStart)

	start := time.Now()
	err := svc.UpdateTemplateContext(context.Background(), &models.NotificationTemplate{ID: tmpl.ID, Name: "multi", Config: slowValidTemplate})
	elapsed := time.Since(start)

	require.Error(t, err)
	// One shared budget: the save ends after roughly the budget plus one render, not after one render per type.
	// A per-type budget would render once for each of the four types. The shared budget renders once and stops. The
	// bound is taken from a single render timed in this test, so it scales with the machine, including under the race detector.
	assert.Less(t, elapsed, 2*single, "the save rendered once per provider type")
}
