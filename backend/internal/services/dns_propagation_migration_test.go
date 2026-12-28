package services

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

func setupPropagationMigrationDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.DNSProvider{}, &models.DNSProviderCredential{}, &models.Setting{}))
	return db
}

// seedTimeouts stores one provider and one zone credential of it with exactly these timeouts, and returns the provider ID.
func seedTimeouts(t *testing.T, db *gorm.DB, name, providerType string, provider, credential int) uint {
	t.Helper()
	row := models.DNSProvider{UUID: "p-" + name, Name: name, ProviderType: providerType}
	require.NoError(t, db.Create(&row).Error)
	require.NoError(t, db.Model(&row).UpdateColumn("propagation_timeout", provider).Error)
	zone := models.DNSProviderCredential{UUID: "c-" + name, DNSProviderID: row.ID, Label: name, CredentialsEncrypted: "x"}
	require.NoError(t, db.Create(&zone).Error)
	require.NoError(t, db.Model(&zone).UpdateColumn("propagation_timeout", credential).Error)
	return row.ID
}

// storedTimeouts returns the timeouts of the provider and of its zone credential.
func storedTimeouts(t *testing.T, db *gorm.DB, id uint) [2]int {
	t.Helper()
	var provider models.DNSProvider
	require.NoError(t, db.First(&provider, id).Error)
	var zone models.DNSProviderCredential
	require.NoError(t, db.Where("dns_provider_id = ?", id).First(&zone).Error)
	return [2]int{provider.PropagationTimeout, zone.PropagationTimeout}
}

func propagationMarkers(t *testing.T, db *gorm.DB) int64 {
	t.Helper()
	var markers int64
	require.NoError(t, db.Model(&models.Setting{}).Where("key = ?", DNSPropagationMigrationMarker).Count(&markers).Error)
	return markers
}

func TestMigrateDNSPropagationTimeouts_RaisesToTheRecommendedValue(t *testing.T) {
	db := setupPropagationMigrationDB(t)
	cases := []struct {
		name, providerType   string
		provider, credential int
		want                 [2]int
	}{
		{"old default", "route53", 120, 120, [2]int{180, 180}},
		{"no value", "namecheap", 0, 0, [2]int{300, 300}},
		{"lower", "cloudflare", 5, 60, [2]int{120, 120}},
		{"higher is kept", "azure", 400, 900, [2]int{400, 900}},
		{"only the zone credential", "godaddy", 240, 120, [2]int{240, 180}},
		{"unregistered type", "gone-plugin", 5, 7, [2]int{5, 7}},
	}
	ids := make([]uint, len(cases))
	for i, tc := range cases {
		ids[i] = seedTimeouts(t, db, tc.name, tc.providerType, tc.provider, tc.credential)
	}

	providers, credentials, err := MigrateDNSPropagationTimeouts(db)

	require.NoError(t, err)
	assert.Equal(t, int64(3), providers)
	assert.Equal(t, int64(4), credentials)
	for i, tc := range cases {
		assert.Equal(t, tc.want, storedTimeouts(t, db, ids[i]), tc.name)
	}
	assert.Equal(t, int64(1), propagationMarkers(t, db))
}

func TestMigrateDNSPropagationTimeouts_RunsOnceAndKeepsUpdatedAt(t *testing.T) {
	db := setupPropagationMigrationDB(t)
	first := seedTimeouts(t, db, "first", "route53", 120, 120)
	stamp := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	require.NoError(t, db.Model(&models.DNSProvider{}).Where("id = ?", first).UpdateColumn("updated_at", stamp).Error)
	_, _, err := MigrateDNSPropagationTimeouts(db)
	require.NoError(t, err)

	var after models.DNSProvider
	require.NoError(t, db.First(&after, first).Error)
	assert.True(t, after.UpdatedAt.Equal(stamp), "a data repair is not a user edit")

	// A shorter wait that the user sets later is kept.
	later := seedTimeouts(t, db, "later", "route53", 60, 60)
	providers, credentials, err := MigrateDNSPropagationTimeouts(db)
	require.NoError(t, err)
	assert.Zero(t, providers)
	assert.Zero(t, credentials)
	assert.Equal(t, [2]int{60, 60}, storedTimeouts(t, db, later))
}

func TestDNSPropagationRestoreFixup(t *testing.T) {
	db := setupPropagationMigrationDB(t)
	id := seedTimeouts(t, db, "old backup", "route53", 120, 120)

	require.NoError(t, DNSPropagationRestoreFixup(context.Background(), db))
	assert.Equal(t, [2]int{180, 180}, storedTimeouts(t, db, id), "a backup without the marker is migrated")

	require.NoError(t, db.Model(&models.DNSProvider{}).Where("id = ?", id).UpdateColumn("propagation_timeout", 45).Error)
	require.NoError(t, DNSPropagationRestoreFixup(context.Background(), db))
	assert.Equal(t, [2]int{45, 180}, storedTimeouts(t, db, id), "a backup with the marker is left alone")

	require.Error(t, DNSPropagationRestoreFixup(context.Background(), testutil.OpenMemoryDB(t)), "missing tables are reported")
}

func TestMigrateDNSPropagationTimeouts_FailedMarkerChangesNothing(t *testing.T) {
	for _, tc := range []struct {
		op     gormfault.Op
		table  string
		nth    int
		errMsg string
	}{
		{gormfault.Query, "settings", 1, "check DNS propagation timeout migration marker"},
		{gormfault.Query, "settings", 2, "write DNS propagation timeout migration marker"},
	} {
		t.Run(fmt.Sprintf("%s %s %d", tc.op, tc.table, tc.nth), func(t *testing.T) {
			db := setupPropagationMigrationDB(t)
			id := seedTimeouts(t, db, "kept", "route53", 120, 120)
			gormfault.InjectNth(t, db, tc.op, tc.table, tc.nth, nil)

			providers, credentials, err := MigrateDNSPropagationTimeouts(db)

			require.ErrorContains(t, err, tc.errMsg)
			assert.Zero(t, providers)
			assert.Zero(t, credentials)
			assert.Equal(t, [2]int{120, 120}, storedTimeouts(t, db, id))
			assert.Zero(t, propagationMarkers(t, db))
		})
	}
}

// latePlugin is a provider type that is registered only after the upgrade, as a rebuilt external plugin is.
type latePlugin struct{ dnsprovider.ProviderPlugin }

func (latePlugin) Type() string                      { return "late-plugin" }
func (latePlugin) PropagationTimeout() time.Duration { return 300 * time.Second }

func registerLatePlugin(t *testing.T) {
	t.Helper()
	base, ok := dnsprovider.Global().Get("cloudflare")
	require.True(t, ok)
	require.NoError(t, dnsprovider.Global().Register(latePlugin{base}))
	t.Cleanup(func() { dnsprovider.Global().Unregister("late-plugin") })
}

// A plugin that is missing at the upgrade gets the raise once it is registered. Only rows from before the upgrade whose
// timeout the user has not changed since are raised, and only once.
func TestMigrateDNSPropagationTimeouts_PluginRegisteredLater(t *testing.T) {
	ctx := context.Background()
	f := newDNSChangeFixture(t)
	require.NoError(t, f.db.AutoMigrate(&models.Setting{}))
	untouched := seedTimeouts(t, f.db, "untouched", "late-plugin", 120, 60)
	higher := seedTimeouts(t, f.db, "higher", "late-plugin", 500, 400)
	edited := seedTimeouts(t, f.db, "edited", "late-plugin", 120, 120)
	refused := seedTimeouts(t, f.db, "refused", "late-plugin", 120, 120)
	enabled := seedTimeouts(t, f.db, "enabled", "late-plugin", 120, 120)
	_, _, err := MigrateDNSPropagationTimeouts(f.db)
	require.NoError(t, err)
	assert.Equal(t, [2]int{120, 60}, storedTimeouts(t, f.db, untouched), "the recommended value is not known yet")

	zoneOf := func(id uint) uint {
		var zone models.DNSProviderCredential
		require.NoError(t, f.db.Where("dns_provider_id = ?", id).First(&zone).Error)
		return zone.ID
	}
	// The user picks another value and then the old one again: both are the user's choice.
	for _, timeout := range []int{200, 120} {
		_, _, err = f.providers.Update(ctx, edited, UpdateDNSProviderRequest{PropagationTimeout: &timeout})
		require.NoError(t, err)
		_, _, err = f.credentials.Update(ctx, edited, zoneOf(edited), UpdateCredentialRequest{PropagationTimeout: &timeout})
		require.NoError(t, err)
	}
	// An edit that Caddy refuses, and an edit of another field, leave the raise due.
	_, change, err := f.providers.Update(ctx, refused, UpdateDNSProviderRequest{PropagationTimeout: writerPtr(45)})
	require.NoError(t, err)
	require.NoError(t, change.Undo())
	_, change, err = f.credentials.Update(ctx, refused, zoneOf(refused), UpdateCredentialRequest{PropagationTimeout: writerPtr(45)})
	require.NoError(t, err)
	require.NoError(t, change.Undo())
	_, _, err = f.providers.Update(ctx, refused, UpdateDNSProviderRequest{Name: writerPtr("renamed"), PropagationTimeout: writerPtr(120)})
	require.NoError(t, err)
	// Turning on multiple credentials copies the provider's timeout, so the copy is raised too.
	require.NoError(t, f.db.Where("dns_provider_id = ?", enabled).Delete(&models.DNSProviderCredential{}).Error)
	require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", enabled).UpdateColumn("credentials_encrypted", "x").Error)
	_, err = f.credentials.EnableMultiCredentials(ctx, enabled)
	require.NoError(t, err)
	created := seedTimeouts(t, f.db, "created after the upgrade", "late-plugin", 45, 50)

	registerLatePlugin(t)
	providers, credentials, err := MigrateDNSPropagationTimeouts(f.db)
	require.NoError(t, err)
	assert.Equal(t, int64(3), providers)
	assert.Equal(t, int64(3), credentials)
	assert.Equal(t, [2]int{300, 300}, storedTimeouts(t, f.db, untouched))
	assert.Equal(t, [2]int{500, 400}, storedTimeouts(t, f.db, higher))
	assert.Equal(t, [2]int{120, 120}, storedTimeouts(t, f.db, edited))
	assert.Equal(t, [2]int{300, 300}, storedTimeouts(t, f.db, refused))
	assert.Equal(t, [2]int{300, 300}, storedTimeouts(t, f.db, enabled))
	assert.Equal(t, [2]int{45, 50}, storedTimeouts(t, f.db, created))

	require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id IN ?", []uint{untouched, higher}).UpdateColumn("propagation_timeout", 40).Error)
	providers, credentials, err = MigrateDNSPropagationTimeouts(f.db)
	require.NoError(t, err)
	assert.Zero(t, providers+credentials, "a raise is never repeated")
}

// A zone credential that is reset to the provider's value shares the raise that is still due for the provider.
func TestUpdateCredential_BlankTimeoutTakesTheProvidersPendingRaise(t *testing.T) {
	f := newDNSChangeFixture(t)
	require.NoError(t, f.db.AutoMigrate(&models.Setting{}))
	id := seedTimeouts(t, f.db, "blank", "late-plugin", 120, 200)
	_, _, err := MigrateDNSPropagationTimeouts(f.db)
	require.NoError(t, err)
	var zone models.DNSProviderCredential
	require.NoError(t, f.db.Where("dns_provider_id = ?", id).First(&zone).Error)
	_, _, err = f.credentials.Update(context.Background(), id, zone.ID, UpdateCredentialRequest{PropagationTimeout: writerPtr(0)})
	require.NoError(t, err)

	registerLatePlugin(t)
	_, _, err = RaisePendingDNSPropagationTimeouts(f.db)
	require.NoError(t, err)
	assert.Equal(t, [2]int{300, 300}, storedTimeouts(t, f.db, id))
}

// A backup taken while a raise was still due gets it on restore; the values the user chose stay.
func TestDNSPropagationRestoreFixup_PluginRegisteredSinceTheBackup(t *testing.T) {
	db := setupPropagationMigrationDB(t)
	id := seedTimeouts(t, db, "old", "late-plugin", 120, 120)
	_, _, err := MigrateDNSPropagationTimeouts(db)
	require.NoError(t, err)
	chosen := seedTimeouts(t, db, "chosen", "late-plugin", 45, 45)

	registerLatePlugin(t)
	require.NoError(t, DNSPropagationRestoreFixup(context.Background(), db))
	assert.Equal(t, [2]int{300, 300}, storedTimeouts(t, db, id))
	assert.Equal(t, [2]int{45, 45}, storedTimeouts(t, db, chosen))
}

func TestMigrateDNSPropagationTimeouts_FailedStepRunsAgain(t *testing.T) {
	for _, table := range []string{"dns_providers", "dns_provider_credentials"} {
		for nth := 1; ; nth++ {
			db := setupPropagationMigrationDB(t)
			id := seedTimeouts(t, db, "kept", "route53", 120, 120)
			gormfault.InjectNth(t, db, gormfault.Update, table, nth, nil)
			_, _, err := MigrateDNSPropagationTimeouts(db)
			if err == nil {
				require.Greater(t, nth, 2)
				break
			}
			require.True(t, gormfault.IsInjected(err))
			assert.Equal(t, [2]int{120, 120}, storedTimeouts(t, db, id), "%s %d", table, nth)

			_, _, err = MigrateDNSPropagationTimeouts(db)
			require.NoError(t, err)
			assert.Equal(t, [2]int{180, 180}, storedTimeouts(t, db, id), "%s %d", table, nth)
		}
	}
}
