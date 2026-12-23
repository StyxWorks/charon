package services

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
)

// inFlightRoundTripper records the highest number of requests in flight at once. Each request waits until the
// expected number is in flight, or until its context ends, so the parallel sends are observed without a sleep.
type inFlightRoundTripper struct {
	*statusByEndpointRoundTripper
	gateMu   sync.Mutex
	inFlight int
	peak     int
	want     int
	full     chan struct{}
}

func (rt *inFlightRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rt.gateMu.Lock()
	rt.inFlight++
	rt.peak = max(rt.peak, rt.inFlight)
	if rt.inFlight == rt.want {
		select {
		case <-rt.full:
		default:
			close(rt.full)
		}
	}
	rt.gateMu.Unlock()
	defer func() {
		rt.gateMu.Lock()
		rt.inFlight--
		rt.gateMu.Unlock()
	}()
	select {
	case <-rt.full:
	case <-req.Context().Done():
		return nil, req.Context().Err()
	}
	return rt.statusByEndpointRoundTripper.RoundTrip(req)
}

// createWebPushDevices stores n subscriptions of user "7", each with FailureCount 2.
func createWebPushDevices(t *testing.T, db *gorm.DB, providerID string, n int) []models.WebPushSubscription {
	t.Helper()
	subs := make([]models.WebPushSubscription, n)
	for i := range subs {
		p256dh, auth := validSubscriberKeys(t)
		subs[i] = models.WebPushSubscription{ProviderID: providerID, UserID: "7", Endpoint: fmt.Sprintf("https://push.example.net/device-%02d", i), P256dh: p256dh, LegacyAuth: auth, FailureCount: 2}
		require.NoError(t, db.Create(&subs[i]).Error)
	}
	return subs
}

func TestTestWebPushProvider_ManyDevicesAreEachSentOnceWithinTheParallelLimit(t *testing.T) {
	db, _ := testutil.OpenFileDB(t, testutil.WithProductionPool(), testutil.WithModels(&models.User{}, &models.NotificationProvider{}, &models.WebPushSubscription{}))
	seedRecipientUser(t, db, 7, models.RoleUser, true)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)
	subs := createWebPushDevices(t, db, provider.ID, 30)

	rt := &inFlightRoundTripper{statusByEndpointRoundTripper: newStatusByEndpointRoundTripper(), want: webPushTestConcurrency, full: make(chan struct{})}
	for i, sub := range subs {
		switch i % 3 {
		case 1:
			rt.statusByURL[sub.Endpoint] = http.StatusInternalServerError
		case 2:
			rt.statusByURL[sub.Endpoint] = http.StatusGone
		}
	}
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	require.NoError(t, svc.TestWebPushProvider(context.Background(), provider, "7"))

	assert.Equal(t, webPushTestConcurrency, rt.peak, "sends run in parallel, and never above the limit")
	for i, sub := range subs {
		assert.Equal(t, 1, rt.count(sub.Endpoint), "device %d is sent to once", i)
		var stored models.WebPushSubscription
		err := db.First(&stored, "id = ?", sub.ID).Error
		switch i % 3 {
		case 0:
			require.NoError(t, err)
			assert.Zero(t, stored.FailureCount, "device %d passed, so its count is reset", i)
		case 1:
			require.NoError(t, err)
			assert.Equal(t, 3, stored.FailureCount, "device %d failed once more", i)
		case 2:
			require.ErrorIs(t, err, gorm.ErrRecordNotFound, "device %d is gone", i)
		}
	}
}

func TestTestWebPushProvider_CancelMidSendKeepsAnswersAndCountsNothingElse(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)
	subs := createWebPushDevices(t, db, provider.ID, 12)

	// The first device answers. Every other device hangs until the caller goes away.
	hang := make(map[string]bool)
	for _, sub := range subs[1:] {
		hang[sub.Endpoint] = true
	}
	rt := hangingEndpointRoundTripper{statusByEndpointRoundTripper: newStatusByEndpointRoundTripper(), hang: hang}
	svc := NewNotificationService(db, nil, WithNotifyTransportWrapper(newWebPushTestWrapper(rt)))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- svc.TestWebPushProvider(ctx, provider, "7") }()
	hanging := func() (n int) {
		for endpoint := range hang {
			n += rt.count(endpoint)
		}
		return n
	}
	// All slots are held by hanging devices only once the first device's send has ended.
	require.Eventually(t, func() bool { return hanging() == webPushTestConcurrency }, 5*time.Second, 5*time.Millisecond)
	cancel()

	select {
	case err := <-done:
		require.NoError(t, err, "one device accepted before the caller went away")
	case <-time.After(5 * time.Second):
		t.Fatal("the test send did not stop when its caller went away")
	}
	assert.Equal(t, webPushTestConcurrency, hanging(), "no device is started after the cancel")
	for i, sub := range subs {
		var stored models.WebPushSubscription
		require.NoError(t, db.First(&stored, "id = ?", sub.ID).Error)
		if i == 0 {
			assert.Zero(t, stored.FailureCount, "the answer that arrived is recorded")
			continue
		}
		assert.Equal(t, 2, stored.FailureCount, "device %d is not blamed for the cancel", i)
	}
}

func TestCountWebPushFailure_ParallelFailuresAreAllCounted(t *testing.T) {
	db, path := testutil.OpenFileDB(t, testutil.WithProductionPool(), testutil.WithModels(&models.NotificationProvider{}, &models.WebPushSubscription{}))
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)
	subs := createWebPushDevices(t, db, provider.ID, 2)
	kept, pruned := subs[0], subs[1]

	// Two handles on one file, so the writers also compete for the SQLite lock and not only for one connection.
	services := []*NotificationService{NewNotificationService(db, nil), NewNotificationService(testutil.OpenFileDBAt(t, path, testutil.WithProductionPool()), nil)}
	sendErr := errors.New("provider returned status 500")
	var wg sync.WaitGroup
	for i := range webpushMaxConsecutiveFailures - 2 {
		svc := services[i%len(services)]
		wg.Go(func() { svc.recordWebPushSendResult("Web Push", pruned, sendErr) })
		if i < 5 {
			wg.Go(func() { svc.recordWebPushSendResult("Web Push", kept, sendErr) })
		}
	}
	wg.Wait()

	var stored models.WebPushSubscription
	require.NoError(t, db.First(&stored, "id = ?", kept.ID).Error)
	assert.Equal(t, 7, stored.FailureCount, "no failure is lost: 2 stored and 5 added")
	assert.ErrorIs(t, db.First(&models.WebPushSubscription{}, "id = ?", pruned.ID).Error, gorm.ErrRecordNotFound, "2 stored and 8 added reach the limit")
}

func TestCountWebPushFailure_FailedPruneLeavesTheStoredCount(t *testing.T) {
	db := setupWebPushAdapterTestDB(t)
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)
	sub := createWebPushDevices(t, db, provider.ID, 1)[0]
	require.NoError(t, db.Model(&sub).Update("failure_count", webpushMaxConsecutiveFailures-1).Error)
	require.NoError(t, db.Exec("CREATE TRIGGER keep_subscriptions BEFORE DELETE ON web_push_subscriptions BEGIN SELECT RAISE(ABORT, 'kept'); END").Error)

	NewNotificationService(db, nil).recordWebPushSendResult("Web Push", sub, errors.New("provider returned status 500"))

	var stored models.WebPushSubscription
	require.NoError(t, db.First(&stored, "id = ?", sub.ID).Error)
	assert.Equal(t, webpushMaxConsecutiveFailures-1, stored.FailureCount, "the count and the prune are stored together or not at all")
}

func TestCountWebPushFailure_WaitsForABusyDatabase(t *testing.T) {
	db, path := testutil.OpenFileDB(t, testutil.WithProductionPool(), testutil.WithModels(&models.NotificationProvider{}, &models.WebPushSubscription{}))
	provider := validWebPushProvider(t)
	require.NoError(t, db.Create(&provider).Error)
	sub := createWebPushDevices(t, db, provider.ID, 1)[0]

	// Another connection holds the write lock while the failure is recorded.
	blocker := testutil.OpenFileDBAt(t, path, testutil.WithProductionPool()).Begin()
	require.NoError(t, blocker.Error)
	require.NoError(t, blocker.Exec("UPDATE notification_providers SET name = 'busy'").Error)

	done := make(chan struct{})
	go func() {
		defer close(done)
		NewNotificationService(db, nil).recordWebPushSendResult("Web Push", sub, errors.New("provider returned status 500"))
	}()
	select {
	case <-done:
		t.Error("the count was recorded, or given up on, while the database was locked")
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, blocker.Rollback().Error)
	<-done

	var stored models.WebPushSubscription
	require.NoError(t, db.First(&stored, "id = ?", sub.ID).Error)
	assert.Equal(t, 3, stored.FailureCount)
}
