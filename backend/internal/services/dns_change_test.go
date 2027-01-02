package services

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/crypto"
	"github.com/styxworks/charon/backend/internal/crypto/cryptotest"
	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	"github.com/styxworks/charon/backend/internal/testutil/gormfault"
)

// dnsChangeFixture is a route53 provider in multi-credential mode with one disabled zone credential, used by an enabled
// proxy host.
type dnsChangeFixture struct {
	db          *gorm.DB
	providers   DNSProviderService
	credentials CredentialService
	provider    models.DNSProvider
	zone        models.DNSProviderCredential
	host        models.ProxyHost
}

func route53Credentials(region string) map[string]string {
	return map[string]string{"access_key_id": "AKIAIOSFODNN7EXAMPLE", "secret_access_key": "example-secret", "region": region} //nolint:gosec // AWS documentation example key
}

func newDNSChangeFixture(t *testing.T) *dnsChangeFixture {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(
		&models.DNSProvider{}, &models.DNSProviderCredential{}, &models.SecurityAudit{}, &models.ProxyHost{}, &models.RedirectionHost{},
	))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1) // the audit worker must not write on a second shared-cache connection
	key, err := crypto.GenerateNewKey()
	require.NoError(t, err)
	encryptor, err := crypto.NewEncryptionService(key)
	require.NoError(t, err)

	f := &dnsChangeFixture{db: db}
	f.providers = NewDNSProviderService(db, cryptotest.SingleKey(encryptor))
	t.Cleanup(f.providers.Close)
	f.credentials = NewCredentialService(db, cryptotest.SingleKey(encryptor))
	t.Cleanup(f.credentials.Close)

	plaintext, err := json.Marshal(route53Credentials("us-east-1"))
	require.NoError(t, err)
	ciphertext, err := encryptor.Encrypt(plaintext)
	require.NoError(t, err)
	f.provider = models.DNSProvider{
		UUID: uuid.NewString(), Name: "p", ProviderType: "route53", Enabled: true, UseMultiCredentials: true,
		CredentialsEncrypted: ciphertext, KeyVersion: 7, PropagationTimeout: 240,
	}
	require.NoError(t, db.Create(&f.provider).Error)
	f.zone = models.DNSProviderCredential{
		UUID: uuid.NewString(), DNSProviderID: f.provider.ID, Label: "zone", ZoneFilter: "example.com",
		CredentialsEncrypted: ciphertext, KeyVersion: 7, PropagationTimeout: 300,
	}
	require.NoError(t, db.Create(&f.zone).Error)
	require.NoError(t, db.Model(&f.zone).UpdateColumn("enabled", false).Error)
	f.host = models.ProxyHost{
		UUID: uuid.NewString(), DomainNames: "*.example.com", ForwardHost: "10.0.0.1", ForwardPort: 80, Enabled: true, DNSProviderID: &f.provider.ID,
	}
	require.NoError(t, db.Create(&f.host).Error)
	f.provider, f.zone = f.storedProvider(t, f.provider.ID), f.storedZones(t)[0]
	return f
}

// idleDB returns the database once every audit of the fixture's services is stored. The audit workers write in the
// background, and gorm's list of create callbacks must not change while a create runs, so a create callback is
// registered on the database this returns.
func (f *dnsChangeFixture) idleDB(t *testing.T) *gorm.DB {
	t.Helper()
	for _, audits := range []*SecurityService{
		f.providers.(*dnsProviderService).securityService, f.credentials.(*credentialService).securityService,
	} {
		audits.Flush()
		require.Zero(t, audits.pendingAudits.Load(), "an audit is still being written")
	}
	return f.db
}

func (f *dnsChangeFixture) storedProvider(t *testing.T, id uint) models.DNSProvider {
	t.Helper()
	var row models.DNSProvider
	require.NoError(t, f.db.First(&row, id).Error)
	return row
}

func (f *dnsChangeFixture) storedZones(t *testing.T) []models.DNSProviderCredential {
	t.Helper()
	var rows []models.DNSProviderCredential
	require.NoError(t, f.db.Order("id").Find(&rows).Error)
	return rows
}

func (f *dnsChangeFixture) disableHost(t *testing.T) {
	t.Helper()
	require.NoError(t, f.db.Model(&models.ProxyHost{}).Where("id = ?", f.host.ID).UpdateColumn("enabled", false).Error)
}

func TestDNSProviderUpdate_NeedsApply(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  UpdateDNSProviderRequest
		want bool
	}{
		{"credentials", UpdateDNSProviderRequest{Credentials: route53Credentials("eu-west-1")}, true},
		{"timeout", UpdateDNSProviderRequest{PropagationTimeout: writerPtr(200)}, true},
		{"enabled", UpdateDNSProviderRequest{Enabled: writerPtr(false)}, true},
		{"name", UpdateDNSProviderRequest{Name: writerPtr("other")}, false},
		{"default", UpdateDNSProviderRequest{IsDefault: writerPtr(true)}, false},
		{"same values", UpdateDNSProviderRequest{PropagationTimeout: writerPtr(240), Enabled: writerPtr(true)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDNSChangeFixture(t)
			_, change, err := f.providers.Update(context.Background(), f.provider.ID, tc.req)
			require.NoError(t, err)
			assert.Equal(t, tc.want, change.NeedsApply)
		})
	}

	t.Run("no enabled host", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		f.disableHost(t)
		_, change, err := f.providers.Update(context.Background(), f.provider.ID, UpdateDNSProviderRequest{Enabled: writerPtr(false)})
		require.NoError(t, err)
		assert.False(t, change.NeedsApply)
	})
	t.Run("redirection host", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		f.disableHost(t)
		require.NoError(t, f.db.Create(&models.RedirectionHost{
			UUID: uuid.NewString(), DomainNames: "*.example.org", TargetURL: "https://example.com", Enabled: true, DNSProviderID: &f.provider.ID,
		}).Error)
		_, change, err := f.providers.Update(context.Background(), f.provider.ID, UpdateDNSProviderRequest{Enabled: writerPtr(false)})
		require.NoError(t, err)
		assert.True(t, change.NeedsApply)
	})
}

func TestDNSProviderUpdate_UndoRestoresEveryRow(t *testing.T) {
	f := newDNSChangeFixture(t)
	previous := models.DNSProvider{UUID: uuid.NewString(), Name: "previous", ProviderType: "vultr", IsDefault: true}
	require.NoError(t, f.db.Create(&previous).Error)
	previous = f.storedProvider(t, previous.ID)

	ctx, cancel := context.WithCancel(context.Background())
	updated, change, err := f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{
		Name: writerPtr("renamed"), Credentials: route53Credentials("eu-west-1"), PropagationTimeout: writerPtr(60),
		Enabled: writerPtr(false), IsDefault: writerPtr(true),
	})
	require.NoError(t, err)
	assert.Equal(t, 1, updated.KeyVersion)
	assert.False(t, f.storedProvider(t, previous.ID).IsDefault)

	// The client left, and a credential test finished in the meantime. Neither may stop the undo or be lost.
	cancel()
	require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("success_count", 5).Error)
	require.NoError(t, change.Undo())

	want := f.provider
	want.SuccessCount = 5
	assert.Equal(t, want, f.storedProvider(t, f.provider.ID), "ciphertext and key version come back together")
	assert.Equal(t, previous, f.storedProvider(t, previous.ID))
}

func TestDNSProviderUpdate_UndoKeepsANewerChange(t *testing.T) {
	f := newDNSChangeFixture(t)
	_, change, err := f.providers.Update(context.Background(), f.provider.ID, UpdateDNSProviderRequest{PropagationTimeout: writerPtr(60)})
	require.NoError(t, err)
	_, _, err = f.providers.Update(context.Background(), f.provider.ID, UpdateDNSProviderRequest{PropagationTimeout: writerPtr(90)})
	require.NoError(t, err)

	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded)
	assert.Equal(t, 90, f.storedProvider(t, f.provider.ID).PropagationTimeout)

	require.NoError(t, f.db.Delete(&models.ProxyHost{}, f.host.ID).Error)
	require.NoError(t, f.providers.Delete(context.Background(), f.provider.ID))
	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded)
}

func TestDNSProviderUpdate_FailedDefaultRestoreRestoresNothing(t *testing.T) {
	f := newDNSChangeFixture(t)
	require.NoError(t, f.db.Create(&models.DNSProvider{UUID: uuid.NewString(), Name: "previous", ProviderType: "vultr", IsDefault: true}).Error)
	_, change, err := f.providers.Update(context.Background(), f.provider.ID, UpdateDNSProviderRequest{IsDefault: writerPtr(true)})
	require.NoError(t, err)
	gormfault.Inject(t, f.db, gormfault.Update, "dns_providers", gormfault.UpdateSets("is_default"))

	require.ErrorContains(t, change.Undo(), "restore default DNS provider")
	assert.True(t, f.storedProvider(t, f.provider.ID).IsDefault, "both rows are restored, or none")
}

func TestDNSCredentialCreate_AppliesAndUndoes(t *testing.T) {
	f := newDNSChangeFixture(t)
	req := CreateCredentialRequest{Label: "new", Credentials: route53Credentials("us-east-1")}
	created, change, err := f.credentials.Create(context.Background(), f.provider.ID, req)
	require.NoError(t, err)
	assert.True(t, change.NeedsApply)
	assert.Equal(t, 240, created.PropagationTimeout, "a blank timeout takes the provider's value")

	require.NoError(t, change.Undo())
	assert.Equal(t, []models.DNSProviderCredential{f.zone}, f.storedZones(t))
	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded, "the row is already gone")

	created, change, err = f.credentials.Create(context.Background(), f.provider.ID, req)
	require.NoError(t, err)
	_, _, err = f.credentials.Update(context.Background(), f.provider.ID, created.ID, UpdateCredentialRequest{Label: writerPtr("newer")})
	require.NoError(t, err)
	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded, "a newer change is kept")
	assert.Len(t, f.storedZones(t), 2)
}

func TestDNSCredentialUpdate_NeedsApplyAndUndo(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  UpdateCredentialRequest
		want bool
	}{
		{"credentials", UpdateCredentialRequest{Credentials: route53Credentials("eu-west-1")}, true},
		{"zone filter", UpdateCredentialRequest{ZoneFilter: writerPtr("example.org")}, true},
		{"timeout", UpdateCredentialRequest{PropagationTimeout: writerPtr(60)}, true},
		{"enabled", UpdateCredentialRequest{Enabled: writerPtr(true)}, true},
		{"label", UpdateCredentialRequest{Label: writerPtr("other")}, false},
		{"same values", UpdateCredentialRequest{ZoneFilter: writerPtr(" example.com "), PropagationTimeout: writerPtr(300)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDNSChangeFixture(t)
			_, change, err := f.credentials.Update(context.Background(), f.provider.ID, f.zone.ID, tc.req)
			require.NoError(t, err)
			assert.Equal(t, tc.want, change.NeedsApply)

			require.NoError(t, change.Undo())
			assert.Equal(t, []models.DNSProviderCredential{f.zone}, f.storedZones(t))
		})
	}

	t.Run("a newer change is kept", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		_, change, err := f.credentials.Update(context.Background(), f.provider.ID, f.zone.ID, UpdateCredentialRequest{PropagationTimeout: writerPtr(60)})
		require.NoError(t, err)
		_, _, err = f.credentials.Update(context.Background(), f.provider.ID, f.zone.ID, UpdateCredentialRequest{PropagationTimeout: writerPtr(90)})
		require.NoError(t, err)
		require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded)
		assert.Equal(t, 90, f.storedZones(t)[0].PropagationTimeout)
	})
}

func TestDNSCredentialDelete_UndoRestoresADisabledCredential(t *testing.T) {
	f := newDNSChangeFixture(t)
	change, err := f.credentials.Delete(context.Background(), f.provider.ID, f.zone.ID)
	require.NoError(t, err)
	assert.True(t, change.NeedsApply)
	assert.Empty(t, f.storedZones(t))

	require.NoError(t, change.Undo())
	restored := f.storedZones(t)
	require.Len(t, restored, 1)
	assert.False(t, restored[0].Enabled, "a stored false must not become the column default")
	restored[0].UpdatedAt = f.zone.UpdatedAt
	assert.Equal(t, f.zone, restored[0])

	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded, "the row exists again")
}

func TestDNSCredentialDelete_UndoNeedsTheProvider(t *testing.T) {
	f := newDNSChangeFixture(t)
	change, err := f.credentials.Delete(context.Background(), f.provider.ID, f.zone.ID)
	require.NoError(t, err)
	require.NoError(t, f.db.Delete(&models.ProxyHost{}, f.host.ID).Error)
	require.NoError(t, f.providers.Delete(context.Background(), f.provider.ID))

	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded)
	assert.Empty(t, f.storedZones(t))
}

func TestEnableMultiCredentials_AppliesAndUndoes(t *testing.T) {
	f := newDNSChangeFixture(t)
	change, err := f.credentials.EnableMultiCredentials(context.Background(), f.provider.ID)
	require.NoError(t, err)
	assert.False(t, change.NeedsApply, "the mode was already on")

	require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("use_multi_credentials", false).Error)
	change, err = f.credentials.EnableMultiCredentials(context.Background(), f.provider.ID)
	require.NoError(t, err)
	assert.True(t, change.NeedsApply)
	assert.True(t, f.storedProvider(t, f.provider.ID).UseMultiCredentials)
	zones := f.storedZones(t)
	require.Len(t, zones, 2)
	assert.Equal(t, f.provider.PropagationTimeout, zones[1].PropagationTimeout)

	require.NoError(t, change.Undo())
	want := f.provider
	want.UseMultiCredentials = false
	assert.Equal(t, want, f.storedProvider(t, f.provider.ID))
	assert.Equal(t, []models.DNSProviderCredential{f.zone}, f.storedZones(t), "older zone credentials stay")
}

func TestEnableMultiCredentials_UndoKeepsANewerChange(t *testing.T) {
	f := newDNSChangeFixture(t)
	require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("use_multi_credentials", false).Error)
	change, err := f.credentials.EnableMultiCredentials(context.Background(), f.provider.ID)
	require.NoError(t, err)
	created := f.storedZones(t)[1]
	_, _, err = f.credentials.Update(context.Background(), f.provider.ID, created.ID, UpdateCredentialRequest{ZoneFilter: writerPtr("example.net")})
	require.NoError(t, err)

	require.ErrorIs(t, change.Undo(), ErrRestoreSuperseded)
	assert.True(t, f.storedProvider(t, f.provider.ID).UseMultiCredentials)
	assert.Len(t, f.storedZones(t), 2)
}

func TestDNSPropagationTimeoutRules(t *testing.T) {
	ctx := context.Background()
	create := func(timeout int) CreateDNSProviderRequest {
		return CreateDNSProviderRequest{Name: "new", ProviderType: "route53", Credentials: route53Credentials("us-east-1"), PropagationTimeout: timeout}
	}

	t.Run("create provider", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		provider, err := f.providers.Create(ctx, create(0))
		require.NoError(t, err)
		assert.Equal(t, 180, provider.PropagationTimeout, "a blank value takes the plugin's recommendation")
		for _, timeout := range []int{30, 600} {
			provider, err = f.providers.Create(ctx, create(timeout))
			require.NoError(t, err)
			assert.Equal(t, timeout, provider.PropagationTimeout)
		}
		for _, timeout := range []int{-1, 29, 601} {
			_, err = f.providers.Create(ctx, create(timeout))
			require.ErrorIs(t, err, ErrInvalidPropagationTimeout)
		}
	})

	t.Run("update provider", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		updated, _, err := f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{PropagationTimeout: writerPtr(0)})
		require.NoError(t, err)
		assert.Equal(t, 180, updated.PropagationTimeout)
		_, _, err = f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{Name: writerPtr("x"), PropagationTimeout: writerPtr(601)})
		require.ErrorIs(t, err, ErrInvalidPropagationTimeout)
		assert.Equal(t, "p", f.storedProvider(t, f.provider.ID).Name, "a refused save changes nothing")

		// A value stored before the bounds existed does not block other edits.
		require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("propagation_timeout", 900).Error)
		updated, _, err = f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{Name: writerPtr("x"), PropagationTimeout: writerPtr(900)})
		require.NoError(t, err)
		assert.Equal(t, 900, updated.PropagationTimeout)
	})

	t.Run("zone credential", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		_, _, err := f.credentials.Create(ctx, f.provider.ID, CreateCredentialRequest{
			Label: "new", Credentials: route53Credentials("us-east-1"), PropagationTimeout: 10,
		})
		require.ErrorIs(t, err, ErrInvalidPropagationTimeout)
		_, _, err = f.credentials.Update(ctx, f.provider.ID, f.zone.ID, UpdateCredentialRequest{PropagationTimeout: writerPtr(601)})
		require.ErrorIs(t, err, ErrInvalidPropagationTimeout)
		updated, _, err := f.credentials.Update(ctx, f.provider.ID, f.zone.ID, UpdateCredentialRequest{PropagationTimeout: writerPtr(0)})
		require.NoError(t, err)
		assert.Equal(t, 240, updated.PropagationTimeout, "a blank value takes the provider's")
	})

	t.Run("provider without a value", func(t *testing.T) {
		f := newDNSChangeFixture(t)
		require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("propagation_timeout", 0).Error)
		updated, _, err := f.credentials.Update(ctx, f.provider.ID, f.zone.ID, UpdateCredentialRequest{PropagationTimeout: writerPtr(0)})
		require.NoError(t, err)
		assert.Equal(t, 180, updated.PropagationTimeout)

		require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("provider_type", "gone-plugin").Error)
		saved, _, err := f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{Name: writerPtr("x"), PropagationTimeout: writerPtr(60)})
		require.NoError(t, err)
		assert.Equal(t, 60, saved.PropagationTimeout)
		saved, _, err = f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{PropagationTimeout: writerPtr(0)})
		require.NoError(t, err)
		assert.Zero(t, saved.PropagationTimeout, "an unregistered type has no recommendation; the config uses it once the plugin is back")
	})
}

// A save whose host lookup fails is refused as a whole, because Charon could not tell whether to apply it.
func TestDNSChanges_FailedHostLookupSavesNothing(t *testing.T) {
	for name, save := range dnsChangeCalls() {
		t.Run(name, func(t *testing.T) {
			f := newDNSFaultFixture(t, name)
			before := f.rows(t)
			gormfault.Inject(t, f.db, gormfault.Query, "proxy_hosts", nil)

			_, err := save(f)
			require.ErrorContains(t, err, "count proxy hosts using dns provider")
			assert.Equal(t, before, f.rows(t))
		})
	}
}

// dnsChangeCalls are the saves that return a DNSChange, each run on a fresh fixture.
func dnsChangeCalls() map[string]func(f *dnsChangeFixture) (DNSChange, error) {
	ctx := context.Background()
	return map[string]func(f *dnsChangeFixture) (DNSChange, error){
		"update provider": func(f *dnsChangeFixture) (DNSChange, error) {
			_, change, err := f.providers.Update(ctx, f.provider.ID, UpdateDNSProviderRequest{Enabled: writerPtr(false), IsDefault: writerPtr(true)})
			return change, err
		},
		"turn off multiple credentials": func(f *dnsChangeFixture) (DNSChange, error) {
			_, change, err := f.providers.Update(ctx, f.provider.ID, turnOffMulti())
			return change, err
		},
		"create credential": func(f *dnsChangeFixture) (DNSChange, error) {
			_, change, err := f.credentials.Create(ctx, f.provider.ID, CreateCredentialRequest{
				Label: "new", Credentials: route53Credentials("us-east-1"), Enabled: writerPtr(false),
			})
			return change, err
		},
		"update credential": func(f *dnsChangeFixture) (DNSChange, error) {
			_, change, err := f.credentials.Update(ctx, f.provider.ID, f.zone.ID, UpdateCredentialRequest{Enabled: writerPtr(true)})
			return change, err
		},
		"delete credential": func(f *dnsChangeFixture) (DNSChange, error) {
			return f.credentials.Delete(ctx, f.provider.ID, f.zone.ID)
		},
		"enable multiple credentials": func(f *dnsChangeFixture) (DNSChange, error) {
			return f.credentials.EnableMultiCredentials(ctx, f.provider.ID)
		},
		"enable with a catch-all": func(f *dnsChangeFixture) (DNSChange, error) {
			return f.credentials.EnableMultiCredentials(ctx, f.provider.ID)
		},
	}
}

// newDNSFaultFixture is a dnsChangeFixture ready for the named save, with another provider that is the default.
func newDNSFaultFixture(t *testing.T, name string) *dnsChangeFixture {
	t.Helper()
	f := newDNSChangeFixture(t)
	require.NoError(t, f.db.Create(&models.DNSProvider{UUID: uuid.NewString(), Name: "previous", ProviderType: "vultr", IsDefault: true}).Error)
	if name == "turn off multiple credentials" || name == "enable with a catch-all" {
		f.addCatchAll(t, "eu-west-1", 400)
	}
	if strings.HasPrefix(name, "enable ") {
		require.NoError(t, f.db.Model(&models.DNSProvider{}).Where("id = ?", f.provider.ID).UpdateColumn("use_multi_credentials", false).Error)
	}
	return f
}

type dnsRows struct {
	Providers   []models.DNSProvider
	Credentials []models.DNSProviderCredential
}

func (f *dnsChangeFixture) rows(t *testing.T) dnsRows {
	t.Helper()
	var rows dnsRows
	require.NoError(t, f.db.Order("id").Find(&rows.Providers).Error)
	rows.Credentials = f.storedZones(t)
	return rows
}

// TestDNSChanges_FailedStatementChangesNothing fails every statement of each save, and of its undo, in turn.
func TestDNSChanges_FailedStatementChangesNothing(t *testing.T) {
	for name, save := range dnsChangeCalls() {
		for _, undo := range []bool{false, true} {
			for _, op := range []gormfault.Op{gormfault.Query, gormfault.Update, gormfault.Delete, gormfault.Create} {
				for _, table := range []string{"dns_providers", "dns_provider_credentials"} {
					for nth := 1; ; nth++ {
						f := newDNSFaultFixture(t, name)
						run := func() error { _, err := save(f); return err }
						if undo {
							change, err := save(f)
							require.NoError(t, err)
							run = change.Undo
						}
						before := f.rows(t)
						gormfault.InjectNth(t, f.idleDB(t), op, table, nth, nil)
						err := run()
						if err == nil {
							break // the run has fewer statements of this kind than nth
						}
						require.True(t, gormfault.IsInjected(err), "%s: %v", name, err)
						assert.Equal(t, before, f.rows(t), "%s undo=%t %s %s %d", name, undo, op, table, nth)
					}
				}
			}
		}
	}
}

// TestDNSChanges_RowDeletedDuringTheSave covers a row that another request deletes between the lookup and the write.
func TestDNSChanges_RowDeletedDuringTheSave(t *testing.T) {
	for name, tc := range map[string]struct {
		table string
		want  error
	}{
		"update provider":             {"dns_providers", ErrDNSProviderNotFound},
		"enable multiple credentials": {"dns_providers", ErrDNSProviderNotFound},
		"update credential":           {"dns_provider_credentials", ErrCredentialNotFound},
		"delete credential":           {"dns_provider_credentials", ErrCredentialNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDNSFaultFixture(t, name)
			require.NoError(t, f.db.Callback().Update().Before("gorm:update").Register("test:delete_first", func(tx *gorm.DB) {
				if tx.Statement.Table == tc.table {
					for _, table := range []string{"proxy_hosts", "dns_provider_credentials", tc.table} {
						_ = tx.AddError(tx.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM " + table).Error)
					}
				}
			}))
			_, err := dnsChangeCalls()[name](f)
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestDNSCredentialCreate_MissingProvider(t *testing.T) {
	f := newDNSChangeFixture(t)
	_, _, err := f.credentials.Create(context.Background(), 9999, CreateCredentialRequest{Label: "new"})
	require.ErrorIs(t, err, ErrDNSProviderNotFound)
}

func TestDNSCredentialCreate_Enabled(t *testing.T) {
	for name, tc := range map[string]struct {
		enabled *bool
		want    bool
	}{
		"missing": {nil, true},
		"true":    {writerPtr(true), true},
		"false":   {writerPtr(false), false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDNSChangeFixture(t)
			created, _, err := f.credentials.Create(context.Background(), f.provider.ID, CreateCredentialRequest{
				Label: "new", Credentials: route53Credentials("us-east-1"), Enabled: tc.enabled,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.want, created.Enabled)
			assert.Equal(t, tc.want, f.storedZones(t)[1].Enabled)
		})
	}
}
