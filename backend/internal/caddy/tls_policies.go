package caddy

import (
	"cmp"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"

	"github.com/styxworks/charon/backend/internal/logger"
	"github.com/styxworks/charon/backend/pkg/dnsprovider"
)

// Reasons a DNS provider is left out of the running config. They are shown to the user on the provider, so they never
// contain a credential value.
const (
	issueDisabled       = "This provider is disabled, so its wildcard certificates will not be renewed."
	issueNotLoaded      = "This provider could not be loaded."
	issueNoKey          = "No encryption key is set (CHARON_ENCRYPTION_KEY), so the saved credentials cannot be read."
	issueNoCredentials  = "No credentials are saved."
	issueUnreadable     = "The saved credentials cannot be read. Enter them again."
	issueZonesNotLoaded = "The zone credentials could not be loaded."
	issueCannotAutomate = "This provider type cannot issue certificates automatically. Choose another provider for wildcard hosts."
	issueNoConfig       = "The saved credentials do not give a usable configuration."
	issueTypeMissing    = "The provider type %q is not available. If it comes from a plugin, check that the plugin is loaded."
	issueInvalid        = "The saved credentials are not valid: %v."
	issueKeyFile        = "The key file for Caddy could not be written. Check the permissions and the free space of the data folder."
	issueNoZoneMatch    = "No zone credential matches %s."
	issueZoneUnusable   = "Zone credential %q: %s"
)

// issuerSettings are the user's certificate authority settings.
type issuerSettings struct {
	sslProvider string
	acmeEmail   string
	staging     bool
}

// certificateAuthority is an ACME service that issues certificates.
type certificateAuthority struct {
	ca     string // directory URL, empty for Caddy's default
	folder string // the folder CertMagic stores the certificates under
}

var (
	letsEncrypt        = certificateAuthority{folder: letsEncryptFolder}
	letsEncryptStaging = certificateAuthority{ca: "https://acme-staging-v02.api.letsencrypt.org/directory", folder: letsEncryptStagingFolder}

	// Caddy creates the ZeroSSL account from the ACME email. Its "zerossl" module is another service, which needs an API
	// key (GitHub #2521).
	zeroSSL = certificateAuthority{ca: "https://acme.zerossl.com/v2/DV90", folder: zeroSSLFolder}
)

// authorities returns the certificate authorities the settings select, in the order Caddy tries them. Staging has no
// fallback, because a test system would then get trusted certificates from ZeroSSL. ZeroSSL needs an email, so without
// one Let's Encrypt takes its place.
func (s issuerSettings) authorities() []certificateAuthority {
	_, hasEmail := UsableACMEEmail(s.acmeEmail)
	switch {
	case s.sslProvider == "zerossl" && hasEmail:
		return []certificateAuthority{zeroSSL}
	case s.sslProvider == "zerossl":
		return []certificateAuthority{letsEncrypt}
	case s.staging:
		return []certificateAuthority{letsEncryptStaging}
	case s.sslProvider == "letsencrypt" || !hasEmail:
		return []certificateAuthority{letsEncrypt}
	default: // "both" or empty
		return []certificateAuthority{letsEncrypt, zeroSSL}
	}
}

// buildIssuers returns the issuers of the selected authorities. providerConfig sets the DNS-01 challenge; nil gives the
// plain HTTP-01 issuers.
func (s issuerSettings) buildIssuers(providerConfig map[string]any, timeoutSeconds int64) []any {
	var issuers []any
	for _, authority := range s.authorities() {
		issuers = append(issuers, buildACMEIssuer(s.acmeEmail, authority.ca, providerConfig, timeoutSeconds))
	}
	return issuers
}

// warnAboutEmail logs why the authority or the email in the config is not the saved one. The email itself is not logged.
func (s issuerSettings) warnAboutEmail() {
	if _, usable := UsableACMEEmail(s.acmeEmail); usable {
		return
	}
	if s.acmeEmail != "" {
		logger.Log().Warn("The saved ACME email cannot be used, so certificates are requested without an email; it must be one plain address without braces")
	}
	if s.sslProvider == "zerossl" {
		logger.Log().Warn("ZeroSSL needs an ACME email, so certificates are requested from Let's Encrypt; set an ACME email to use ZeroSSL")
	}
}

// certificatePlan says how Caddy gets the certificates of the hosts' names.
type certificatePlan struct {
	policies []*AutomationPolicy
	// skipped are the wildcards Caddy must not request. Without this it requests them from its default authority, and
	// never requests the names they cover.
	skipped []string
	// kept are the wildcards that no provider can renew but that have a stored certificate Caddy must go on serving.
	kept []string
	// withoutProvider are the public wildcards of hosts that have no DNS provider.
	withoutProvider []string
	// issues holds, by provider ID, why a provider is left out.
	issues map[uint]string
}

// internalPolicy gives the subjects a certificate from Caddy's local authority.
func internalPolicy(subjects []string) *AutomationPolicy {
	return &AutomationPolicy{Subjects: subjects, IssuersRaw: []any{map[string]any{"module": "internal"}}}
}

// withAddressPolicy adds the policy for the IP addresses of the hosts, which get a local certificate whatever the
// certificate authority settings are: Let's Encrypt issues for an address only with its short-lived profile, and ZeroSSL
// does not (GitHub #2504). It comes before a policy without subjects, which applies to every name, because Caddy uses the
// first policy that applies.
func withAddressPolicy(policies []*AutomationPolicy, cands []*tlsCandidate) []*AutomationPolicy {
	var addresses []string
	for _, c := range cands {
		for _, name := range c.owned {
			if net.ParseIP(name) != nil {
				addresses = append(addresses, name)
			}
		}
	}
	if len(addresses) == 0 {
		return policies
	}
	position := slices.IndexFunc(policies, func(policy *AutomationPolicy) bool { return len(policy.Subjects) == 0 })
	if position < 0 {
		position = len(policies)
	}
	return slices.Insert(policies, position, internalPolicy(sortedUnique(addresses)))
}

// planInternalCertificates gives every name a certificate from Caddy's local authority.
func planInternalCertificates(cands []*tlsCandidate) certificatePlan {
	dnsNames, httpNames := groupTLSNames(cands)
	var plan certificatePlan
	for _, providerID := range slices.Sorted(maps.Keys(dnsNames)) {
		plan.policies = append(plan.policies, internalPolicy(dedupeDomains(dnsNames[providerID])))
	}
	if len(httpNames) > 0 {
		plan.policies = append(plan.policies, internalPolicy(dedupeDomains(httpNames)))
	}
	if len(plan.policies) == 0 {
		plan.policies = append(plan.policies, internalPolicy(nil))
	}
	return plan
}

// planCertificates builds the TLS automation policies: DNS-01 for the names of a usable DNS provider, HTTP-01 for the
// rest. A provider that cannot be used is left out, because Caddy refuses a whole config over one bad provider
// (GitHub #2488). Its plain names move to the HTTP-01 policy, so they keep the user's certificate authority, and each of
// its wildcards is kept or skipped. The wildcards of a host without a provider take the same path (GitHub #2498).
//
// The policies are built with and without an ACME email, so the user's certificate authority always applies
// (GitHub #2500).
//
// Internal names are in no policy and are not skipped, so Caddy's local authority issues for them (GitHub #2523).
func planCertificates(cands []*tlsCandidate, providers []DNSProviderConfig, settings issuerSettings, stored storedCertificateLookup) certificatePlan {
	settings.warnAboutEmail()
	configs := make(map[uint]DNSProviderConfig, len(providers))
	for _, provider := range providers {
		configs[provider.ID] = provider
	}

	dnsNames, httpNames := publicTLSNames(cands)
	plan := certificatePlan{issues: make(map[uint]string)}
	httpNames, plan.withoutProvider = splitWildcards(httpNames)
	leftOut := slices.Clone(plan.withoutProvider)
	for _, providerID := range slices.Sorted(maps.Keys(dnsNames)) {
		config, ok := configs[providerID]
		if !ok {
			config = DNSProviderConfig{ID: providerID, Issue: issueNotLoaded}
		}
		policies, unusable, issue := buildDNSPolicies(config, dnsNames[providerID], settings)
		plan.policies = append(plan.policies, policies...)
		leftOut = append(leftOut, unusable...)
		if issue == "" {
			continue
		}
		plan.issues[providerID] = issue
		logger.Log().WithFields(map[string]any{
			"provider_id":   providerID,
			"provider_type": config.ProviderType,
			"domains":       unusable,
			"reason":        issue,
		}).Warn("DNS provider left out of the proxy configuration")
	}

	for _, name := range sortedUnique(leftOut) {
		switch {
		case !isWildcard(name):
			httpNames = append(httpNames, name)
		case stored(name, settings.issuerFolders()):
			httpNames = append(httpNames, name)
			plan.kept = append(plan.kept, name)
		default:
			plan.skipped = append(plan.skipped, name)
		}
	}

	// Without any named policy, one policy without subjects carries the settings to every name.
	if len(httpNames) > 0 || len(plan.policies) == 0 {
		policy := &AutomationPolicy{IssuersRaw: settings.buildIssuers(nil, 0)}
		if len(httpNames) > 0 {
			policy.Subjects = dedupeDomains(httpNames)
		}
		plan.policies = append(plan.policies, policy)
	}
	return plan
}

// splitWildcards separates the names a plain policy can serve from the wildcards that need a DNS provider.
func splitWildcards(names []string) (plain, wildcards []string) {
	for _, name := range names {
		if isWildcard(name) {
			wildcards = append(wildcards, name)
		} else {
			plain = append(plain, name)
		}
	}
	return plain, wildcards
}

// warnWithoutProvider logs the wildcards that no custom certificate serves and that need a DNS provider. Their hosts have
// no provider to show the reason on.
func (p certificatePlan) warnWithoutProvider(customNames []string) {
	var domains []string
	for _, name := range p.withoutProvider {
		if !slices.Contains(customNames, name) {
			domains = append(domains, name)
		}
	}
	if len(domains) > 0 {
		logger.Log().WithField("domains", domains).Warn("Wildcard domains without a DNS provider cannot get or renew a certificate; choose a DNS provider for their hosts")
	}
}

// groupTLSNames splits the owned names into those of each DNS provider and those for HTTP-01, in the order the config
// has always used (input order, then redirection hosts). IP addresses are in neither, because DNS-01 cannot issue
// for them. withAddressPolicy handles them, and Caddy refuses a config with a name in two policies.
func groupTLSNames(cands []*tlsCandidate) (dnsNames map[uint][]string, httpNames []string) {
	dnsNames = make(map[uint][]string)
	for _, c := range cands {
		for _, name := range c.owned {
			switch {
			case net.ParseIP(name) != nil:
			case c.dns:
				dnsNames[*c.dnsProviderID] = append(dnsNames[*c.dnsProviderID], name)
			default:
				httpNames = append(httpNames, name)
			}
		}
	}
	return dnsNames, httpNames
}

// publicTLSNames is groupTLSNames without the internal names. A provider left with no names is not in the result: it is
// not needed, and a policy without subjects would apply to every name.
func publicTLSNames(cands []*tlsCandidate) (dnsNames map[uint][]string, httpNames []string) {
	dnsNames, httpNames = groupTLSNames(cands)
	for providerID, names := range dnsNames {
		if names = slices.DeleteFunc(names, isInternalName); len(names) > 0 {
			dnsNames[providerID] = names
		} else {
			delete(dnsNames, providerID)
		}
	}
	return dnsNames, slices.DeleteFunc(httpNames, isInternalName)
}

// buildDNSPolicies returns the DNS-01 policies of one provider for its names. The names it cannot serve are returned as
// unusable. issue says why, and is empty when a managed wildcard serves them all.
func buildDNSPolicies(config DNSProviderConfig, names []string, settings issuerSettings) (policies []*AutomationPolicy, unusable []string, issue string) {
	names = dedupeDomains(names)
	if config.Issue != "" {
		return nil, names, config.Issue
	}
	provider, ok := dnsprovider.Global().Get(config.ProviderType)
	if !ok {
		return nil, names, fmt.Sprintf(issueTypeMissing, config.ProviderType)
	}
	providerTimeout := propagationTimeout(config.PropagationTimeout, int64(provider.PropagationTimeout().Seconds()))

	if !config.UseMultiCredentials {
		challenge, reason := buildDNSChallenge(provider, "", config.Credentials)
		if reason != "" {
			return nil, names, reason
		}
		return []*AutomationPolicy{{Subjects: names, IssuersRaw: settings.buildIssuers(challenge, providerTimeout)}}, nil, ""
	}

	var unmatched []string
	groups := make(map[ZoneMatch][]string)
	for _, name := range names {
		match, ok := config.DomainCredentials[name]
		if !ok {
			unusable = append(unusable, name)
			unmatched = append(unmatched, name)
			continue
		}
		if !provider.SupportsMultiCredential() {
			match.Zone = "" // The provider's config does not depend on the zone, so one policy per credential is enough.
		}
		groups[match] = append(groups[match], name)
	}

	var issues []string
	var managed []string // the names of the policies
	for _, match := range slices.SortedFunc(maps.Keys(groups), compareZoneMatches) {
		credential := config.ZoneCredentials[match.CredentialUUID]
		challenge, reason := buildZoneChallenge(provider, match.Zone, credential)
		if reason != "" {
			unusable = append(unusable, groups[match]...)
			if !slices.Contains(issues, reason) {
				issues = append(issues, reason)
			}
			continue
		}
		timeout := propagationTimeout(credential.PropagationTimeout, providerTimeout)
		policies = append(policies, &AutomationPolicy{Subjects: groups[match], IssuersRaw: settings.buildIssuers(challenge, timeout)})
		managed = append(managed, groups[match]...)
	}
	return policies, unusable, strings.Join(append(unmatchedIssues(unmatched, managed), issues...), " ")
}

// propagationTimeout returns the stored timeout in seconds, or fallback when none is stored (GitHub #2490).
func propagationTimeout(stored int, fallback int64) int64 {
	if stored > 0 {
		return int64(stored)
	}
	return fallback
}

// unmatchedIssues returns the reason for each name that no zone credential matches. A plain name directly below a managed
// wildcard has none: Caddy serves it with the wildcard's certificate and does not request its own (GitHub #2495).
func unmatchedIssues(unmatched, managed []string) []string {
	var zones []string
	for _, name := range unmatched {
		if isWildcard(name) || !slices.Contains(managed, parentWildcard(name)) {
			zones = append(zones, strings.TrimPrefix(name, "*."))
		}
	}
	var issues []string
	for _, zone := range sortedUnique(zones) {
		issues = append(issues, fmt.Sprintf(issueNoZoneMatch, zone))
	}
	return issues
}

// compareZoneMatches orders by credential, then zone, so the generated config does not change between applies.
func compareZoneMatches(a, b ZoneMatch) int {
	return cmp.Or(strings.Compare(a.CredentialUUID, b.CredentialUUID), strings.Compare(a.Zone, b.Zone))
}

// buildZoneChallenge is buildDNSChallenge for a zone credential. The reason names the credential's label.
func buildZoneChallenge(provider dnsprovider.ProviderPlugin, zone string, credential ZoneCredential) (challenge map[string]any, reason string) {
	reason = credential.Issue
	if reason == "" {
		challenge, reason = buildDNSChallenge(provider, zone, credential.Credentials)
	}
	if reason != "" {
		return nil, fmt.Sprintf(issueZoneUnusable, credential.Label, reason)
	}
	return challenge, ""
}

// buildDNSChallenge returns the provider's Caddy module config, or a reason why the provider cannot be used. zone is
// set only in multi-credential mode, for a provider that takes one.
func buildDNSChallenge(provider dnsprovider.ProviderPlugin, zone string, credentials map[string]string) (challenge map[string]any, reason string) {
	if !dnsprovider.SupportsAutomaticCertificates(provider) {
		return nil, issueCannotAutomate
	}
	if err := provider.ValidateCredentials(credentials); err != nil {
		return nil, fmt.Sprintf(issueInvalid, err)
	}
	if zone != "" {
		challenge = provider.BuildCaddyConfigForZone(zone, credentials)
	} else {
		challenge = provider.BuildCaddyConfig(credentials)
	}
	if challenge == nil {
		return nil, issueNoConfig
	}
	return challenge, ""
}
