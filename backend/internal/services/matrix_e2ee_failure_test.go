package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	notify "github.com/styxworks/hermes"
	"github.com/styxworks/hermes/providers/matrix/e2ee"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
)

const matrixNoticeEvent = `{"msgtype":"m.text","body":"Charon has a new alert that could not be encrypted. Open Charon to read it.","m.mentions":{}}`

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// newFailingEnv is an encrypted provider that cannot encrypt any alert: it was never set up or, when confirmed,
// its encryption data is damaged.
func newFailingEnv(t *testing.T, mode string, confirmed bool) (*matrixEnv, *testClock) {
	t.Helper()
	e := newMatrixEnv(t)
	clock := &testClock{now: time.Now()}
	e.svc.matrixLimits.now = clock.Now
	e.create(t, encryptionOn())
	e.setState(t, "on_failure", mode)
	if confirmed {
		e.setState(t, "setup_at", time.Now())
		e.setState(t, "state", []byte("damaged"))
		e.setState(t, "revision", 1)
	}
	return e, clock
}

func (e *matrixEnv) setState(t *testing.T, column string, value any) {
	t.Helper()
	require.NoError(t, e.db.Model(&models.MatrixE2EEState{}).Where("id = ?", e.id).UpdateColumn(column, value).Error)
}

func records(t *testing.T, db *gorm.DB) []models.Notification {
	t.Helper()
	var rows []models.Notification
	require.NoError(t, db.Where("kind = ?", "encryption_failure").Order("created_at, rowid").Find(&rows).Error)
	return rows
}

func onlyRecord(t *testing.T, db *gorm.DB) models.Notification {
	t.Helper()
	rows := records(t, db)
	require.Len(t, rows, 1)
	assert.Equal(t, models.NotificationTypeWarning, rows[0].Type)
	assert.Equal(t, "Alert not encrypted: matrix", rows[0].Title)
	assert.Contains(t, rows[0].Message, matrixAlertTitle)
	assert.Contains(t, rows[0].Message, matrixAlertBody)
	return rows[0]
}

func TestMatrixE2EEFailure_Modes(t *testing.T) {
	const nothing = "Nothing was sent to the room."
	const notice = "A short notice without details was sent to the room."
	const plain = "The whole alert was sent to the room without encryption."
	for name, tc := range map[string]struct {
		mode      string
		confirmed bool
		posts     int
		sent      string
	}{
		"skip":                {matrixOnFailureSkip, true, 0, nothing},
		"empty":               {"", true, 0, nothing},
		"unknown":             {"loud", true, 0, nothing},
		"notice":              {matrixOnFailureNotice, true, 1, notice},
		"notice before setup": {matrixOnFailureNotice, false, 1, notice},
		"plain":               {matrixOnFailurePlain, true, 1, plain},
		"plain before setup":  {matrixOnFailurePlain, false, 1, notice},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newFailingEnv(t, tc.mode, tc.confirmed)
			before := e.hs.requestCount()

			posts := e.newPosts(func() { e.dispatch(t) })

			require.Len(t, posts, tc.posts)
			assert.Equal(t, before+tc.posts, e.hs.requestCount(), "no other request")
			switch tc.sent {
			case notice:
				assert.Equal(t, "m.room.message", posts[0].EventType)
				assert.Equal(t, matrixNoticeEvent, string(posts[0].Body))
			case plain:
				assert.Equal(t, "m.room.message", posts[0].EventType)
				assert.Contains(t, string(posts[0].Body), matrixAlertTitle)
				assert.Contains(t, string(posts[0].Body), matrixAlertBody)
			}
			record := onlyRecord(t, e.db)
			reason := "Encryption is not set up"
			if tc.confirmed {
				reason = "The stored encryption data cannot be opened."
			}
			assert.Contains(t, record.Message, reason)
			assert.Contains(t, record.Message, tc.sent)
			assert.False(t, record.AdminOnly)
			assert.False(t, record.Read)
		})
	}
}

// The notice carries nothing of the alert, whatever the provider's template and the event's data.
func TestMatrixE2EEFailure_NoticeHoldsNothingOfTheAlert(t *testing.T) {
	e, _ := newFailingEnv(t, matrixOnFailureNotice, true)
	update := e.edit(t)
	update.Template = "custom"
	update.Config = `{"message": {{toJSON .Message}}, "title": {{toJSON .Title}}, "formatted_body": "template-text {{.EventType}}"}`
	update.Settings = e.settings(map[string]any{"msg_type": "m.notice"})
	require.NoError(t, e.svc.UpdateProvider(update))

	posts := e.newPosts(func() {
		e.svc.dispatchViaNotify(t.Context(), e.row(t), NotificationEventSecurityWAF, matrixAlertTitle, matrixAlertBody,
			map[string]any{"HostName": "secret-host", "HostIP": "203.0.113.9"})
	})

	require.Len(t, posts, 1)
	assert.Equal(t, strings.Replace(matrixNoticeEvent, "m.text", "m.notice", 1), string(posts[0].Body))
}

func TestMatrixE2EEFailure_ModeReadFailureSkips(t *testing.T) {
	e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
	assert.Equal(t, matrixOnFailurePlain, e.svc.matrixFailureMode(t.Context(), e.id, e2ee.ErrRoomNotEncrypted))
	assert.Equal(t, matrixOnFailureSkip, e.svc.matrixFailureMode(t.Context(), "no-such-provider", e2ee.ErrRoomNotEncrypted))
	require.NoError(t, e.db.Callback().Query().Before("gorm:query").Register("fail_reads", func(tx *gorm.DB) {
		_ = tx.AddError(errors.New("read failed"))
	}))
	assert.Equal(t, matrixOnFailureSkip, e.svc.matrixFailureMode(t.Context(), e.id, e2ee.ErrRoomNotEncrypted))
}

func TestMatrixE2EEFailure_UnusableEncryptionData(t *testing.T) {
	t.Run("missing state row sends nothing", func(t *testing.T) {
		e, _ := newFailingEnv(t, matrixOnFailureNotice, true)
		require.NoError(t, e.db.Where("id = ?", e.id).Delete(&models.MatrixE2EEState{}).Error)
		e.requireNothingPosted(t, func() { e.dispatch(t) })
		assert.Contains(t, onlyRecord(t, e.db).Message, "encryption data is missing")
	})
	t.Run("unreadable pickle key follows the mode", func(t *testing.T) {
		e, _ := newFailingEnv(t, matrixOnFailureNotice, true)
		e.setState(t, "pickle_key_enc", "junk")
		require.Len(t, e.newPosts(func() { e.dispatch(t) }), 1)
		assert.Contains(t, onlyRecord(t, e.db).Message, "cannot be opened")
	})
	for name, damage := range map[string]func(t *testing.T, e *matrixEnv){
		"no encryption key":    func(_ *testing.T, e *matrixEnv) { e.svc.secrets = nil },
		"wrong encryption key": func(t *testing.T, e *matrixEnv) { e.svc.secrets = wrongKeyCipher(t) },
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
			damage(t, e)
			before := e.hs.requestCount()
			e.dispatch(t)
			assert.Equal(t, before, e.hs.requestCount())
			record := onlyRecord(t, e.db)
			assert.Contains(t, record.Message, "access token cannot be opened")
			assert.Contains(t, record.Message, "Nothing was sent to the room.")
		})
	}
	t.Run("sender cannot be built", func(t *testing.T) {
		e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
		row := e.row(t)
		row.Type = "webhook" // only Matrix can be encrypted
		before := e.hs.requestCount()
		e.svc.dispatchViaNotify(t.Context(), row, "proxy_host", matrixAlertTitle, matrixAlertBody, nil)
		assert.Equal(t, before, e.hs.requestCount())
		assert.Contains(t, onlyRecord(t, e.db).Message, "Nothing was sent to the room.")
	})
}

func TestMatrixE2EEFailure_NoFallbackAfterCancellationOrDeadline(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		before := e.hs.requestCount()
		e.svc.dispatchViaNotify(ctx, e.row(t), "proxy_host", matrixAlertTitle, matrixAlertBody, nil)
		assert.Equal(t, before, e.hs.requestCount())
		record := onlyRecord(t, e.db)
		assert.Contains(t, record.Message, "stopped")
		assert.Contains(t, record.Message, "Nothing was sent to the room.")
	})
	t.Run("deadline while waiting", func(t *testing.T) {
		e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
		release := holdGate(t, e)
		defer release()
		shortenSendTimeout(t, 100*time.Millisecond)
		e.requireNothingPosted(t, func() { e.dispatch(t) })
		assert.Contains(t, onlyRecord(t, e.db).Message, "too long")
	})
	t.Run("settings changed while waiting", func(t *testing.T) {
		e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
		row := e.row(t)
		e.requireNothingPosted(t, func() {
			whileQueued(t, e, func() {
				e.svc.dispatchViaNotify(t.Context(), row, "proxy_host", matrixAlertTitle, matrixAlertBody, nil)
			},
				func() {
					require.NoError(t, e.svc.ResetMatrixEncryption(t.Context(), e.db))
				})
		})
		assert.Contains(t, onlyRecord(t, e.db).Message, "Settings changed while this alert was waiting")
	})
}

func shortenSendTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	previous := notificationSendTimeout.Load()
	notificationSendTimeout.Store(d)
	t.Cleanup(func() { notificationSendTimeout.Store(previous) })
}

// An error of the post itself never leads to a second message: the first may have arrived.
func TestMatrixE2EEFailure_NoFallbackAfterAPost(t *testing.T) {
	hang := func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	for name, arrange := range map[string]func(t *testing.T, e *matrixEnv, stop func()){
		"post error": func(_ *testing.T, e *matrixEnv, _ func()) {
			e.hs.onSend = func(w http.ResponseWriter, _ *http.Request) {
				fakeReply(w, http.StatusBadRequest, jsonObject{"errcode": "M_UNKNOWN", "error": "no"})
			}
		},
		"post timeout": func(t *testing.T, e *matrixEnv, _ func()) {
			e.hs.onSend = hang
			shortenSendTimeout(t, 3*time.Second)
		},
		"cancelled while posting": func(_ *testing.T, e *matrixEnv, stop func()) {
			e.hs.onSend = func(w http.ResponseWriter, r *http.Request) {
				stop()
				hang(w, r)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMatrixEnv(t)
			e.create(t, encryptionOn())
			e.setState(t, "on_failure", matrixOnFailurePlain)
			e.setUp(t)
			e.setState(t, "setup_at", time.Now())
			e.requireNextSendEncrypted(t)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			arrange(t, e, stop)

			posts := e.newPosts(func() {
				e.svc.dispatchViaNotify(ctx, e.row(t), "proxy_host", matrixAlertTitle, matrixAlertBody, nil)
			})

			require.Len(t, posts, 1)
			assert.Equal(t, "m.room.encrypted", posts[0].EventType)
			assert.Empty(t, records(t, e.db))
		})
	}
}

func TestMatrixE2EEFailure_OneFallbackAttempt(t *testing.T) {
	for _, mode := range []string{matrixOnFailureNotice, matrixOnFailurePlain} {
		t.Run(mode, func(t *testing.T) {
			e, _ := newFailingEnv(t, mode, true)
			e.hs.onSend = func(w http.ResponseWriter, _ *http.Request) {
				fakeReply(w, http.StatusBadRequest, jsonObject{"errcode": "M_UNKNOWN", "error": "no"})
			}

			posts := e.newPosts(func() { e.dispatch(t) })

			require.Len(t, posts, 1)
			assert.Contains(t, onlyRecord(t, e.db).Message, "Nothing reached the room")
		})
	}
}

func TestMatrixE2EEFailure_NoticeIsRateLimited(t *testing.T) {
	e, clock := newFailingEnv(t, matrixOnFailureNotice, true)
	require.Len(t, e.newPosts(func() { e.dispatch(t) }), 1)
	clock.advance(4 * time.Minute)
	e.requireNothingPosted(t, func() { e.dispatch(t) })
	rows := records(t, e.db)
	require.Len(t, rows, 2)
	assert.Contains(t, rows[1].Message, "in the last 5 minutes")
	clock.advance(time.Minute)
	require.Len(t, e.newPosts(func() { e.dispatch(t) }), 1)
}

func TestMatrixE2EEFailure_PlainSendsEveryAlert(t *testing.T) {
	e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
	require.Len(t, e.newPosts(func() { e.dispatch(t); e.dispatch(t) }), 2)
	assert.Len(t, records(t, e.db), 2)
}

func TestMatrixE2EEFailure_SecurityAlertsAreAdminOnly(t *testing.T) {
	e, _ := newFailingEnv(t, matrixOnFailureSkip, true)
	for _, event := range []string{
		NotificationEventSecurityWAF, NotificationEventSecurityACL,
		NotificationEventSecurityRateLimit, NotificationEventSecurityCrowdSec,
	} {
		e.svc.dispatchViaNotify(t.Context(), e.row(t), event, matrixAlertTitle, matrixAlertBody, nil)
	}
	plain, err := e.svc.Create(models.NotificationTypeInfo, "for everyone", "")
	require.NoError(t, err)

	visible, err := e.svc.List(false)
	require.NoError(t, err)
	require.Len(t, visible, 1)
	assert.Equal(t, plain.ID, visible[0].ID)
	all, err := e.svc.List(true, AllNotifications)
	require.NoError(t, err)
	assert.Len(t, all, 5)

	hidden := records(t, e.db)[0]
	require.True(t, hidden.AdminOnly)
	require.NoError(t, e.svc.MarkAsRead(hidden.ID))
	require.NoError(t, e.svc.MarkAllAsRead())
	unread, err := e.svc.List(true, AllNotifications)
	require.NoError(t, err)
	assert.Len(t, unread, 4, "a caller who cannot see them cannot mark them")

	require.NoError(t, e.svc.MarkAsRead(hidden.ID, AllNotifications))
	unread, err = e.svc.List(true, AllNotifications)
	require.NoError(t, err)
	assert.Len(t, unread, 3)
	require.NoError(t, e.svc.MarkAllAsRead(AllNotifications))
	unread, err = e.svc.List(true, AllNotifications)
	require.NoError(t, err)
	assert.Empty(t, unread)
}

func newRecordingService(t *testing.T) (*NotificationService, *testClock) {
	t.Helper()
	svc := NewNotificationService(newMatrixServiceDB(t), nil)
	clock := &testClock{now: time.Now()}
	svc.matrixLimits.now = clock.Now
	return svc, clock
}

func recordFor(svc *NotificationService, providerID string) {
	svc.recordMatrixFailure(models.NotificationProvider{ID: providerID, Name: providerID},
		notify.Message{Title: matrixAlertTitle, Body: matrixAlertBody, EventType: "proxy_host"}, e2ee.ErrNotSetUp, matrixSentNothing)
}

func TestMatrixE2EEFailure_HourlyLimitAndSummary(t *testing.T) {
	const summary = "The limit of 60 records an hour was reached. More alerts that were not encrypted, and are not listed: "
	svc, clock := newRecordingService(t)
	// Two alerts a minute, so a limit that refills would let more than 60 through.
	for range 118 {
		recordFor(svc, "one")
		clock.advance(30 * time.Second)
	}
	rows := records(t, svc.DB)
	require.Len(t, rows, 61, "60 alerts and one summary")
	assert.Equal(t, "Alert not encrypted: one", rows[60].Title)
	assert.Equal(t, summary+"58.", rows[60].Message)

	recordFor(svc, "two")
	assert.Len(t, records(t, svc.DB), 62, "the limit is per provider")

	clock.advance(time.Minute)
	for range 61 {
		recordFor(svc, "one")
	}
	rows = records(t, svc.DB)
	require.Len(t, rows, 62+61, "a new hour has its own 60 alerts and summary")
	assert.Equal(t, summary+"58.", rows[60].Message, "the summary of the last hour stays")
	assert.Contains(t, rows[62].Message, matrixAlertBody)
	assert.Equal(t, summary+"1.", rows[122].Message)
}

func TestMatrixE2EEFailure_KeepsTheNewest200Records(t *testing.T) {
	svc, _ := newRecordingService(t)
	old := time.Now().Add(-24 * time.Hour)
	for i := range 5 {
		require.NoError(t, svc.DB.Create(&models.Notification{Title: fmt.Sprint("other ", i), CreatedAt: old}).Error)
	}
	require.NoError(t, svc.DB.Create(&models.Notification{Title: "another kind", Kind: "else", CreatedAt: old}).Error)

	for provider := range 5 {
		for range 41 {
			recordFor(svc, fmt.Sprint("p", provider))
		}
	}

	rows := records(t, svc.DB)
	require.Len(t, rows, 200)
	assert.Equal(t, "Alert not encrypted: p0", rows[0].Title)
	assert.Equal(t, "Alert not encrypted: p4", rows[199].Title)
	var others int64
	require.NoError(t, svc.DB.Model(&models.Notification{}).Where("kind <> ?", "encryption_failure").Count(&others).Error)
	assert.EqualValues(t, 6, others)
}

func TestMatrixE2EEFailure_TestSend(t *testing.T) {
	for name, tc := range map[string]struct {
		mode  string
		posts int
		note  string
	}{
		"skip":   {matrixOnFailureSkip, 0, ""},
		"notice": {matrixOnFailureNotice, 1, "A short notice was sent instead"},
		"plain":  {matrixOnFailurePlain, 1, "The test message was sent without encryption"},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newFailingEnv(t, tc.mode, true)
			for range 2 { // the notice limit does not apply
				posts := e.newPosts(func() {
					err := e.svc.TestProvider(e.row(t))
					require.ErrorIs(t, err, ErrMatrixE2EEStateUnreadable)
					var fallback *MatrixFallbackError
					if tc.note == "" {
						assert.False(t, errors.As(err, &fallback))
						return
					}
					require.ErrorAs(t, err, &fallback)
					assert.Equal(t, tc.note, fallback.Note)
					assert.Contains(t, err.Error(), tc.note)
				})
				require.Len(t, posts, tc.posts)
			}
			assert.Empty(t, records(t, e.db))
		})
	}
	t.Run("failed fallback adds no note", func(t *testing.T) {
		e, _ := newFailingEnv(t, matrixOnFailurePlain, true)
		e.hs.onSend = func(w http.ResponseWriter, _ *http.Request) {
			fakeReply(w, http.StatusBadRequest, jsonObject{"errcode": "M_UNKNOWN", "error": "no"})
		}
		err := e.svc.TestProvider(e.row(t))
		require.ErrorIs(t, err, ErrMatrixE2EEStateUnreadable)
		var fallback *MatrixFallbackError
		assert.False(t, errors.As(err, &fallback))
	})
}

func TestMatrixE2EEFailure_UnencryptedProviderRecordsNothing(t *testing.T) {
	e := newMatrixEnv(t)
	e.create(t, nil)
	e.hs.onSend = func(w http.ResponseWriter, _ *http.Request) {
		fakeReply(w, http.StatusBadRequest, jsonObject{"errcode": "M_UNKNOWN", "error": "no"})
	}
	require.Len(t, e.newPosts(func() { e.dispatch(t) }), 1)
	e.svc.secrets = nil
	e.requireNothingPosted(t, func() { e.dispatch(t) })
	assert.Empty(t, records(t, e.db))
}

// Rows made before the two columns existed stay visible to everyone.
func TestNotificationMigration_OldRowsStayVisible(t *testing.T) {
	db := newMatrixServiceDB(t)
	require.NoError(t, db.Migrator().DropTable(&models.Notification{}))
	require.NoError(t, db.Exec("CREATE TABLE `notifications` (`id` text,`type` text,`title` text,`message` text,`read` numeric,`created_at` datetime,PRIMARY KEY (`id`))").Error)
	require.NoError(t, db.Exec("INSERT INTO notifications (id, type, title, message, read, created_at) VALUES ('old', 'info', 'old', '', 0, ?)", time.Now()).Error)

	require.NoError(t, db.AutoMigrate(&models.Notification{}))

	var admin, kind string
	require.NoError(t, db.Raw("SELECT quote(admin_only), quote(kind) FROM notifications").Row().Scan(&admin, &kind))
	assert.Equal(t, []string{"0", "''"}, []string{admin, kind})

	// A later start changes nothing.
	schema := func() (sql string) {
		require.NoError(t, db.Raw("SELECT sql FROM sqlite_master WHERE name = 'notifications'").Row().Scan(&sql))
		return sql
	}
	before := schema()
	require.NoError(t, db.AutoMigrate(&models.Notification{}))
	assert.Equal(t, before, schema())

	svc := NewNotificationService(db, nil)
	visible, err := svc.List(true)
	require.NoError(t, err)
	require.Len(t, visible, 1)
	require.NoError(t, svc.MarkAllAsRead())
	visible, err = svc.List(true)
	require.NoError(t, err)
	assert.Empty(t, visible)
}

func TestMatrixE2EEFailure_ReasonsAreFixedText(t *testing.T) {
	hostile := errors.New("server said: <token>")
	for _, cause := range []error{
		hostile, e2ee.ErrNotSetUp, e2ee.ErrCrossSigningMissing, e2ee.ErrRoomNotEncrypted, e2ee.ErrNoRecipients,
		e2ee.ErrDeviceMismatch, e2ee.ErrConflict, errMatrixE2EESettingsUnchecked, ErrMatrixE2EESettingsChanged,
	} {
		reason := matrixFailureReason(fmt.Errorf("%w: %w", cause, hostile))
		assert.NotContains(t, reason, "<token>")
		assert.NotEmpty(t, reason)
	}
	var sent map[string]any
	require.NoError(t, json.Unmarshal([]byte(matrixNoticeEvent), &sent))
	assert.Equal(t, matrixNoticeText, sent["body"])
}
