package services

import (
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/styxworks/charon/backend/internal/models"
	"github.com/styxworks/charon/backend/internal/testutil"
	_ "github.com/styxworks/charon/backend/pkg/dnsprovider/builtin"
	_ "github.com/styxworks/charon/backend/pkg/dnsprovider/custom"
)

const (
	dnsPolicyManual     = uint(1)
	dnsPolicyCloudflare = uint(2)
	dnsPolicyMissing    = uint(3) // its type is not registered
	dnsPolicyWebhook    = uint(4)
)

func setupHostDNSPolicyDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testutil.OpenMemoryDB(t)
	require.NoError(t, db.AutoMigrate(&models.ProxyHost{}, &models.RedirectionHost{}, &models.Location{}, &models.DNSProvider{}, &models.ProxyHostIcon{}))
	for id, providerType := range map[uint]string{
		dnsPolicyManual: "manual", dnsPolicyCloudflare: "cloudflare", dnsPolicyMissing: "missing_plugin", dnsPolicyWebhook: "webhook",
	} {
		require.NoError(t, db.Create(&models.DNSProvider{ID: id, UUID: uuid.NewString(), Name: providerType, ProviderType: providerType}).Error)
	}
	return db
}

// hostDNSPolicyWriter saves a proxy or redirection host, so both services run the same cases.
type hostDNSPolicyWriter struct {
	create func(domains string, providerID *uint) (id uint, err error)
	update func(id uint, name, domains string, providerID *uint) error
	// insert stores a host without the service checks, as an earlier version could.
	insert func(domains string, providerID *uint) (id uint)
}

func proxyHostWriter(t *testing.T, db *gorm.DB) hostDNSPolicyWriter {
	service := NewProxyHostService(db)
	build := func(domains string, providerID *uint) *models.ProxyHost {
		return &models.ProxyHost{UUID: uuid.NewString(), DomainNames: domains, ForwardScheme: "http", ForwardHost: "192.0.2.10", ForwardPort: 80, DNSProviderID: providerID}
	}
	return hostDNSPolicyWriter{
		create: func(domains string, providerID *uint) (uint, error) {
			host := build(domains, providerID)
			err := service.Create(host)
			return host.ID, err
		},
		update: func(id uint, name, domains string, providerID *uint) error {
			host := build(domains, providerID)
			host.ID, host.Name = id, name
			return service.Update(host)
		},
		insert: func(domains string, providerID *uint) uint {
			host := build(domains, providerID)
			require.NoError(t, db.Create(host).Error)
			return host.ID
		},
	}
}

func redirectionHostWriter(t *testing.T, db *gorm.DB) hostDNSPolicyWriter {
	service := NewRedirectionHostService(db)
	build := func(domains string, providerID *uint) *models.RedirectionHost {
		return &models.RedirectionHost{UUID: uuid.NewString(), DomainNames: domains, TargetURL: "https://target.test", StatusCode: 301, DNSProviderID: providerID}
	}
	return hostDNSPolicyWriter{
		create: func(domains string, providerID *uint) (uint, error) {
			host := build(domains, providerID)
			err := service.Create(host)
			return host.ID, err
		},
		update: func(id uint, name, domains string, providerID *uint) error {
			host := build(domains, providerID)
			host.ID, host.Name = id, name
			return service.Update(host)
		},
		insert: func(domains string, providerID *uint) uint {
			host := build(domains, providerID)
			require.NoError(t, db.Create(host).Error)
			return host.ID
		},
	}
}

func TestHostWrite_RefusesWildcardWithoutAutomaticCertificates(t *testing.T) {
	for name, newWriter := range map[string]func(*testing.T, *gorm.DB) hostDNSPolicyWriter{
		"proxy host": proxyHostWriter, "redirection host": redirectionHostWriter,
	} {
		t.Run(name, func(t *testing.T) {
			id := func(v uint) *uint { return &v }
			writer := newWriter(t, setupHostDNSPolicyDB(t))

			for _, provider := range []uint{dnsPolicyManual, dnsPolicyWebhook} {
				_, err := writer.create("a.test,*.a.test", id(provider))
				require.ErrorIs(t, err, ErrDNSProviderCannotAutomate)
			}

			// Allowed: a plain host, a usable provider, an unknown type and no provider.
			plain, err := writer.create("plain.test", id(dnsPolicyManual))
			require.NoError(t, err)
			usable, err := writer.create("*.usable.test", id(dnsPolicyCloudflare))
			require.NoError(t, err)
			_, err = writer.create("*.plugin.test", id(dnsPolicyMissing))
			require.NoError(t, err)
			_, err = writer.create("*.none.test", nil)
			require.NoError(t, err)

			require.ErrorIs(t, writer.update(plain, "", "*.plain.test", id(dnsPolicyManual)), ErrDNSProviderCannotAutomate)
			require.ErrorIs(t, writer.update(usable, "", "*.usable.test", id(dnsPolicyManual)), ErrDNSProviderCannotAutomate)

			// A host that already uses one can be edited, but not given other domains or another such provider.
			existing := writer.insert("*.old.test,old.test", id(dnsPolicyManual))
			require.NoError(t, writer.update(existing, "renamed", "old.test, *.OLD.test", id(dnsPolicyManual)))
			require.ErrorIs(t, writer.update(existing, "", "*.new.test", id(dnsPolicyManual)), ErrDNSProviderCannotAutomate)
			require.ErrorIs(t, writer.update(existing, "", "*.old.test,old.test", id(dnsPolicyWebhook)), ErrDNSProviderCannotAutomate)
			require.NoError(t, writer.update(existing, "", "*.old.test,old.test", id(dnsPolicyCloudflare)))
		})
	}
}

func TestRefuseUnautomatedWildcard_ProviderRead(t *testing.T) {
	db := setupHostDNSPolicyDB(t)
	unknown := uint(99)
	require.NoError(t, refuseUnautomatedWildcard(db, nil, hostDNSBinding{domainNames: "*.a.test", dnsProviderID: &unknown}), "the foreign key refuses this write")

	require.NoError(t, db.Migrator().DropTable(&models.DNSProvider{}))
	provider := dnsPolicyManual
	err := refuseUnautomatedWildcard(db, nil, hostDNSBinding{domainNames: "*.a.test", dnsProviderID: &provider})
	require.ErrorIs(t, err, ErrHostStorage)
}
