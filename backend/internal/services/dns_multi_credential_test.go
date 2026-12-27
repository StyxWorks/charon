package services

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/styxworks/charon/backend/internal/config"
	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

func turnOffMulti() UpdateDNSProviderRequest {
	return UpdateDNSProviderRequest{UseMultiCredentials: writerPtr(false)}
}

// addCatchAll creates an enabled catch-all credential for region. A blank zone filter with spaces is one too.
func (f *dnsChangeFixture) addCatchAll(t *testing.T, region string, timeout int) models.DNSProviderCredential {
	t.Helper()
	created, _, err := f.credentials.Create(context.Background(), f.provider.ID, CreateCredentialRequest{
		Label: "all", Credentials: route53Credentials(region), PropagationTimeout: timeout,
	})
	require.NoError(t, err)
	require.NoError(t, f.db.Model(created).UpdateColumns(map[string]any{"zone_filter": " ", "key_version": 9}).Error)
	zones := f.storedZones(t)
	return zones[len(zones)-1]
}

func (f *dnsChangeFixture) region(t *testing.T) string {
	t.Helper()
	credentials, err := f.providers.GetDecryptedCredentials(context.Background(), f.provider.ID)
	require.NoError(t, err)
	return credentials["region"]
}

func (f *dnsChangeFixture) auditDetails(t *testing.T, action string) []string {
	t.Helper()
	f.providers.Close() // waits until the queued events are stored
	var details []string
	require.NoError(t, f.db.Model(&models.SecurityAudit{}).Where("action = ?", action).Pluck("details", &details).Error)
	return details
}

// Turning the mode off keeps the zone credentials and picks the credential that was in use (GitHub #2497).
func TestDNSProviderUpdate_TurnOffMultiCredentials(t *testing.T) {
	ctx := context.Background()

	t.Run("catch-all", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		catchAll := f.addCatchAll(t, "eu-west-1", 400)
		f.addCatchAll(t, "ap-south-1", 500)
		zones := f.storedZones(t)

		// The form always sends the timeout it loaded, so an unchanged value does not replace the catch-all's.
		req := turnOffMulti()
		req.PropagationTimeout = writerPtr(f.provider.PropagationTimeout)
		updated, change, err := f.providers.Update(ctx, f.provider.ID, req)
		require.NoError(t, err)
		assert.True(t, change.NeedsApply)
		assert.False(t, updated.UseMultiCredentials)
		assert.Equal(t, catchAll.CredentialsEncrypted, updated.CredentialsEncrypted)
		assert.Equal(t, catchAll.KeyVersion, updated.KeyVersion)
		assert.Equal(t, 400, updated.PropagationTimeout)
		assert.Equal(t, *updated, f.storedProvider(t, f.provider.ID))
		assert.Equal(t, zones, f.storedZones(t), "zone credentials are kept")

		require.NoError(t, change.Undo())
		assert.Equal(t, f.provider, f.storedProvider(t, f.provider.ID))
		assert.Equal(t, zones, f.storedZones(t))

		details := f.auditDetails(t, "multi_credential_disabled")
		require.Len(t, details, 1)
		assert.JSONEq(t, `{"provider_id":1,"provider_name":"p","credential_source":"zone_credential"}`, details[0])
	})

	t.Run("credentials in the request", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		f.addCatchAll(t, "eu-west-1", 400)
		req := turnOffMulti()
		req.Credentials = route53Credentials("us-west-2")
		updated, _, err := f.providers.Update(ctx, f.provider.ID, req)
		require.NoError(t, err)
		assert.False(t, updated.UseMultiCredentials)
		assert.Equal(t, 240, updated.PropagationTimeout, "nothing is taken from the catch-all")
		assert.Equal(t, "us-west-2", f.region(t))
	})

	t.Run("own credentials", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		disabled := f.addCatchAll(t, "eu-west-1", 400)
		require.NoError(t, f.db.Model(&disabled).UpdateColumn("enabled", false).Error)
		updated, change, err := f.providers.Update(ctx, f.provider.ID, turnOffMulti())
		require.NoError(t, err)
		assert.True(t, change.NeedsApply)
		assert.False(t, updated.UseMultiCredentials)
		assert.Equal(t, f.provider.CredentialsEncrypted, updated.CredentialsEncrypted)
		assert.Equal(t, f.provider.KeyVersion, updated.KeyVersion)
		assert.Equal(t, 240, updated.PropagationTimeout)
	})

	t.Run("a timeout in the request wins", func(t *testing.T) {
		for sent, want := range map[int]int{60: 60, 0: 180} {
			f := newDNSChangeFixture(t)
			f.addCatchAll(t, "eu-west-1", 400)
			require.NoError(t, f.db.Model(&models.DNSProviderCredential{}).Where("1 = 1").UpdateColumn("timeout_raise_pending", true).Error)
			req := turnOffMulti()
			req.PropagationTimeout = &sent
			updated, _, err := f.providers.Update(ctx, f.provider.ID, req)
			require.NoError(t, err)
			assert.Equal(t, want, updated.PropagationTimeout)
			assert.False(t, updated.TimeoutRaisePending)
			assert.Equal(t, "eu-west-1", f.region(t))

			req.PropagationTimeout = writerPtr(601)
			require.NoError(t, f.db.Model(updated).UpdateColumn("use_multi_credentials", true).Error)
			_, _, err = f.providers.Update(ctx, f.provider.ID, req)
			require.ErrorIs(t, err, ErrInvalidPropagationTimeout)
			assert.True(t, f.storedProvider(t, f.provider.ID).UseMultiCredentials)
		}
	})

	t.Run("a catch-all without a timeout uses the provider's", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		catchAll := f.addCatchAll(t, "eu-west-1", 400)
		require.NoError(t, f.db.Model(&catchAll).UpdateColumn("propagation_timeout", 0).Error)
		updated, _, err := f.providers.Update(ctx, f.provider.ID, turnOffMulti())
		require.NoError(t, err)
		assert.Equal(t, 240, updated.PropagationTimeout)
	})
}

func TestDNSProviderUpdate_MultiCredentialModeValues(t *testing.T) {
	for name, tc := range map[string]struct {
		stored bool
		sent   *bool
		err    error
	}{
		"missing, on":  {true, nil, nil},
		"missing, off": {false, nil, nil},
		"same, on":     {true, writerPtr(true), nil},
		"same, off":    {false, writerPtr(false), nil},
		"turn on":      {false, writerPtr(true), ErrUseEnableMultiCredentials},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDNSChangeFixture(t)
			f.addCatchAll(t, "eu-west-1", 400)
			require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("use_multi_credentials", tc.stored).Error)
			before := f.storedProvider(t, f.provider.ID)

			_, change, err := f.providers.Update(context.Background(), f.provider.ID, UpdateDNSProviderRequest{UseMultiCredentials: tc.sent})
			require.ErrorIs(t, err, tc.err)
			assert.False(t, change.NeedsApply)
			after := f.storedProvider(t, f.provider.ID)
			after.UpdatedAt = before.UpdatedAt
			assert.Equal(t, before, after)
			assert.Empty(t, f.auditDetails(t, "multi_credential_disabled"))
		})
	}
}

// Saved credentials that cannot be used are refused, and nothing changes.
func TestDNSProviderUpdate_TurnOffWithUnusableCredentials(t *testing.T) {
	seal := func(t *testing.T, f *dnsChangeFixture, plaintext string) string {
		t.Helper()
		ciphertext, _, err := f.providers.(*dnsProviderService).secrets.EncryptWithCurrentKey([]byte(plaintext))
		require.NoError(t, err)
		return ciphertext
	}
	for name, tc := range map[string]struct {
		plaintext string // empty stores a value that cannot be decrypted
		detail    string
	}{
		"not readable": {"", ""},
		"not JSON":     {"nonsense", ""},
		"invalid":      {`{"access_key_id":"top-secret-value"}`, "secret_access_key"},
	} {
		for _, table := range []string{"dns_providers", "dns_provider_credentials"} {
			t.Run(name+" in "+table, func(t *testing.T) {
				f := newDNSChangeFixture(t)
				if table == "dns_provider_credentials" {
					f.addCatchAll(t, "eu-west-1", 400)
				}
				stored := "broken"
				if tc.plaintext != "" {
					stored = seal(t, f, tc.plaintext)
				}
				require.NoError(t, f.db.Table(table).Where("1 = 1").UpdateColumn("credentials_encrypted", stored).Error)
				before := f.rows(t)

				req := turnOffMulti()
				req.Name = writerPtr("renamed")
				_, _, err := f.providers.Update(context.Background(), f.provider.ID, req)
				require.ErrorIs(t, err, ErrSavedCredentialsUnusable)
				assert.Contains(t, err.Error(), "Enter new credentials")
				assert.Contains(t, err.Error(), tc.detail)
				assert.NotContains(t, err.Error(), "top-secret-value")
				assert.Equal(t, before, f.rows(t))

				req.Credentials = route53Credentials("us-west-2")
				_, _, err = f.providers.Update(context.Background(), f.provider.ID, req)
				require.NoError(t, err, "new credentials solve it")
			})
		}
	}

	t.Run("type not registered", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		require.NoError(t, f.db.Model(&f.provider).UpdateColumn("provider_type", "gone-plugin").Error)
		_, _, err := f.providers.Update(context.Background(), f.provider.ID, turnOffMulti())
		require.ErrorIs(t, err, ErrInvalidProviderType)
		require.NotErrorIs(t, err, ErrSavedCredentialsUnusable, "new credentials would not help")
	})
}

// The copied ciphertext keeps its own key version, so it is still readable after the next key rotation.
func TestTurnOffMultiCredentials_CopyDecryptsAfterKeyRotation(t *testing.T) {
	ctx := context.Background()
	f := newDNSChangeFixture(t)
	require.NoError(t, f.db.AutoMigrate(
		&models.EncryptionKeyVersion{}, &models.RemoteStorageTarget{}, &models.SSLCertificate{}, &models.TunnelConfig{},
		&models.Setting{}, &models.NotificationProvider{}, &models.WebPushSubscription{},
	))
	first, err := crypto.GenerateNewKey()
	require.NoError(t, err)
	second, err := crypto.GenerateNewKey()
	require.NoError(t, err)
	old, err := crypto.NewRotationService(f.db, config.EncryptionKeys{Current: first})
	require.NoError(t, err)
	rotation, err := crypto.NewRotationService(f.db, config.EncryptionKeys{Current: first, Next: second})
	require.NoError(t, err)
	f.providers.(*dnsProviderService).secrets = rotation
	f.credentials.(*credentialService).secrets = rotation

	seal := func(cipher crypto.VersionedCipher, region string) (ciphertext string, version int) {
		plaintext, marshalErr := json.Marshal(route53Credentials(region))
		require.NoError(t, marshalErr)
		ciphertext, version, sealErr := cipher.EncryptWithCurrentKey(plaintext)
		require.NoError(t, sealErr)
		return ciphertext, version
	}
	own, ownVersion := seal(old, "us-east-1")
	require.NoError(t, f.db.Model(&f.provider).UpdateColumns(map[string]any{"credentials_encrypted": own, "key_version": ownVersion}).Error)
	require.NoError(t, f.db.Model(&f.zone).UpdateColumns(map[string]any{"credentials_encrypted": own, "key_version": ownVersion}).Error)
	created, _, err := f.credentials.Create(ctx, f.provider.ID, CreateCredentialRequest{Label: "all", Credentials: route53Credentials("eu-west-1")})
	require.NoError(t, err)
	require.NotEqual(t, ownVersion, created.KeyVersion)

	updated, _, err := f.providers.Update(ctx, f.provider.ID, turnOffMulti())
	require.NoError(t, err)
	assert.Equal(t, created.KeyVersion, updated.KeyVersion)

	result, err := rotation.RotateAll(ctx)
	require.NoError(t, err)
	assert.Zero(t, result.UnreadableCount)
	// The old key is gone now.
	f.providers.(*dnsProviderService).secrets, err = crypto.NewRotationService(f.db, config.EncryptionKeys{Current: second})
	require.NoError(t, err)
	assert.Equal(t, "eu-west-1", f.region(t))
}

// Off, edit, on again leaves one catch-all, with the value saved while the mode was off.
func TestEnableMultiCredentials_ReusesTheCatchAll(t *testing.T) {
	ctx := context.Background()
	f := newDNSChangeFixture(t)
	catchAll := f.addCatchAll(t, "eu-west-1", 400)
	_, _, err := f.providers.Update(ctx, f.provider.ID, turnOffMulti())
	require.NoError(t, err)
	edited, _, err := f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{
		Credentials: route53Credentials("us-west-2"), PropagationTimeout: writerPtr(90),
	})
	require.NoError(t, err)

	change, err := f.credentials.EnableMultiCredentials(ctx, f.provider.ID)
	require.NoError(t, err)
	assert.True(t, change.NeedsApply)
	zones := f.storedZones(t)
	require.Len(t, zones, 2, "no second catch-all")
	assert.Equal(t, f.zone, zones[0])
	assert.Equal(t, catchAll.UUID, zones[1].UUID)
	assert.Equal(t, "all", zones[1].Label)
	assert.Equal(t, edited.CredentialsEncrypted, zones[1].CredentialsEncrypted)
	assert.Equal(t, edited.KeyVersion, zones[1].KeyVersion)
	assert.Equal(t, 90, zones[1].PropagationTimeout)

	require.NoError(t, change.Undo())
	assert.Equal(t, []models.DNSProviderCredential{f.zone, catchAll}, f.storedZones(t))
	assert.Equal(t, *edited, f.storedProvider(t, f.provider.ID))

	// A newer change of the catch-all is kept, and then nothing is undone.
	change, err = f.credentials.EnableMultiCredentials(ctx, f.provider.ID)
	require.NoError(t, err)
	_, _, err = f.credentials.Update(ctx, f.provider.ID, catchAll.ID, UpdateCredentialRequest{Label: writerPtr("newer")})
	require.NoError(t, err)
	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded)
	assert.True(t, f.storedProvider(t, f.provider.ID).UseMultiCredentials)
}

func TestEnableMultiCredentials_DisabledCatchAllIsNotReused(t *testing.T) {
	f := newDNSChangeFixture(t)
	catchAll := f.addCatchAll(t, "eu-west-1", 400)
	require.NoError(t, f.db.Model(&catchAll).UpdateColumn("enabled", false).Error)
	catchAll = f.storedZones(t)[1]
	require.NoError(t, f.db.Model(&f.provider).UpdateColumn("use_multi_credentials", false).Error)

	_, err := f.credentials.EnableMultiCredentials(context.Background(), f.provider.ID)
	require.NoError(t, err)
	zones := f.storedZones(t)
	require.Len(t, zones, 3)
	assert.Equal(t, catchAll, zones[1])
	assert.Equal(t, "Default (migrated)", zones[2].Label)
}

// A raise that waits for a plugin follows the timeout when the mode changes (GitHub #2490).
func TestMultiCredentialMode_TimeoutKeepsItsPendingRaise(t *testing.T) {
	ctx := context.Background()
	for _, pending := range []bool{true, false} {
		f := newDNSChangeFixture(t)
		catchAll := f.addCatchAll(t, "eu-west-1", 100)
		require.NoError(t, f.db.Model(&catchAll).UpdateColumn("timeout_raise_pending", pending).Error)
		require.NoError(t, f.db.Model(&f.provider).UpdateColumn("timeout_raise_pending", !pending).Error)

		updated, _, err := f.providers.Update(ctx, f.provider.ID, turnOffMulti())
		require.NoError(t, err)
		assert.Equal(t, 100, updated.PropagationTimeout)
		assert.Equal(t, pending, updated.TimeoutRaisePending)

		require.NoError(t, f.db.Model(&catchAll).UpdateColumn("timeout_raise_pending", !pending).Error)
		before := f.storedZones(t)[1]
		change, err := f.credentials.EnableMultiCredentials(ctx, f.provider.ID)
		require.NoError(t, err)
		assert.Equal(t, pending, f.storedZones(t)[1].TimeoutRaisePending)
		require.NoError(t, change.Undo())
		assert.Equal(t, before, f.storedZones(t)[1])
	}
}

func TestZoneCredentialCounts(t *testing.T) {
	ctx := context.Background()
	f := newDNSChangeFixture(t)
	f.addCatchAll(t, "eu-west-1", 400)
	other := models.DNSProvider{UUID: uuid.NewString(), Name: "other", ProviderType: "route53"}
	require.NoError(t, f.db.Create(&other).Error)

	counts, err := f.providers.ZoneCredentialCounts(ctx, f.provider.ID, other.ID)
	require.NoError(t, err)
	assert.Equal(t, map[uint]int64{f.provider.ID: 2}, counts, "disabled credentials count too")

	_, _, err = f.providers.Update(ctx, f.provider.ID, turnOffMulti())
	require.NoError(t, err)
	counts, err = f.providers.ZoneCredentialCounts(ctx, f.provider.ID)
	require.NoError(t, err)
	assert.Equal(t, int64(2), counts[f.provider.ID], "the count does not depend on the mode")

	gormfault.Inject(t, f.db, gormfault.Query, "dns_provider_credentials", nil)
	_, err = f.providers.ZoneCredentialCounts(ctx, f.provider.ID)
	require.ErrorContains(t, err, "count zone credentials")
}
