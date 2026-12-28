# DNS Provider Configuration Fixes: Implementation Spec

Date: 2026-12-27. Status: **Approved by the user 2026-12-27, yes to all decisions in section 9.**
Branch: `fix/dns-provider-caddy-config`, cut from `development`. One PR into `development`.
Closes: #2488, #2489, #2490, #2491, #2492, #2493, #2494, #2495, #2496, #2497, #2498, #2499, #2501.

The previous spec is archived at `docs/plans/archive/2026-12-27_described-notification-providers_spec.md`. The copy archived here matches the one on `feat/tencentcloud-dnspod`, but PR #2481 carries a later revision. Whichever branch merges second takes the PR #2481 version.

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the issue or PR number.

---

## 1. Introduction

Charon sends Caddy field names that most DNS provider modules refuse. Caddy loads a configuration all or nothing, so one wildcard host using such a provider makes **every** proxy apply fail and roll back, including changes to unrelated hosts.

**Goals**

- Every provider Charon offers either produces a config Caddy accepts, or is clearly marked as unable to issue certificates automatically.
- One unusable provider never blocks other hosts, or takes away their certificates.
- Saved credentials keep working without re-entry wherever the needed value is already stored.
- A test against the shipped Caddy binary fails when a provider is wrong or has no test row.
- Users see why a save was refused, and the settings they save take effect.

**Not in this PR:** making Webhook, Script and Manual issue certificates (section 3.4), and adding providers (#1374, #2438).

### Requirements (EARS)

| ID | Requirement |
| --- | --- |
| R1 | When Charon builds a config for a provider that supports automation, the system shall emit only fields the pinned Caddy module accepts, for ACME and ZeroSSL. |
| R2 | The system shall read credentials saved by earlier versions under their existing field names. |
| R3 | If a provider cannot be used (no Caddy module, or invalid credentials), then the system shall leave it out, record why, and still apply the rest of the config. Other hosts shall keep getting certificates. When an ACME email is set, requests for public names shall go only to the certificate authority the user chose. |
| R4 | When a Google Cloud DNS provider is in use, the system shall give Caddy a path to an owner-only key file, and remove the file once no running config needs it. |
| R5 | If a wildcard host is created with, or switched to, a provider that cannot issue automatically, then the system shall refuse with `400` and say why. |
| R6 | If credentials are refused, then the API shall answer `400` with the field-level reason, for providers and zone credentials. |
| R7 | If saving a DNS provider fails, then the form shall show the server's message and stay open. |
| R8 | When a saved propagation timeout exists, the system shall use it. Upgrading shall not shorten any wait in effect today. |
| R9 | If a registered provider has no contract test row, then CI shall fail. |
| R10 | In multi-credential mode, the system shall match every domain of every proxy and redirection host. |
| R11 | When a change alters how a provider in use is configured, the system shall re-apply the proxy config, and undo the change if Caddy refuses it. |
| R12 | When an admin turns off multi-credential mode and saves, the system shall save it, and use the provider's own credentials for all its domains. |
| R13 | If a wildcard has no way to get a certificate (no DNS provider, or no ACME email), then the system shall keep requesting certificates for all other names, keep serving a stored certificate for the wildcard until it expires, and stop requesting the wildcard when there is none. |
| R14 | While multi-credential mode is on, the provider form shall neither show nor send the provider's own credentials. |

---

## 2. Research Findings

### 2.1 How a config is built

| Step | Where |
| --- | --- |
| Save and encrypt | `services/dns_provider_service.go`, `credential_service.go` |
| Decrypt, resolve zone credentials | `caddy/manager.go` `ApplyConfig` |
| Build policies (single and multi-credential paths, duplicated code) | `caddy/config.go:224-374` |
| Wrap for the issuer | `buildACMEIssuer` (`challenges.dns`), `buildZeroSSLIssuer` (`cname_validation`), `config.go:1969-2005` |
| Load, and roll back on refusal | `manager.go` `load`, `rollback` |

### 2.2 Method

Configs came from the real `GenerateConfig`. They were checked with `caddy validate` from the digest-pinned toolchain image in `Dockerfile` (Caddy 2.11.9), for ACME and ZeroSSL. Both issuers gave the same result in every case. Module and `libdns` sources were read at the pinned versions. Entries marked "run" below called the `libdns` package directly.

### 2.3 Results per provider

| Provider | Today | Fix (stored key to module key) | Verified with the fix | User must act |
| --- | --- | --- | --- | --- |
| Cloudflare | Pass. **Refused** with a Zone ID (`zone_id`) or a token that fails the module's format check | Drop `zone_id` | Pass | Only if the token lacks `Zone.Zone:Read`, which the module needs to find the zone |
| Route 53 | Pass | Send `us-east-1` when region is empty | Pass | No |
| DigitalOcean | Refused | `api_token` to `auth_token` | Pass | No |
| Google Cloud DNS | Refused | Key file path to `gcp_application_default`, project to `gcp_project` (3.3) | Pass | No, unless the stored JSON is not a service account key or has no project |
| Azure | Refused | `resource_group` to `resource_group_name` | Pass | No. Tenant, client and subscription values are already required by Charon |
| Namecheap | Refused | `api_user` to `user` | Pass | No |
| GoDaddy | Refused | `api_key` + `:` + `api_secret` to `api_token` | Pass | No. The library sends `sso-key <api_token>`, and GoDaddy expects `key:secret` there |
| Hetzner | Pass | None | Pass | **If** the token is from the old DNS Console: the module only uses the Hetzner Cloud API |
| Vultr | Refused | `api_key` to `api_token` | Pass | No |
| DNSimple | Refused | `api_token` to `api_access_token` | Pass | **If** no Account ID is saved (3.1) |
| RFC 2136 | Refused | `nameserver` + `port` to `server`, `tsig_key_name` to `key_name`, `tsig_algorithm` to `key_alg`, `tsig_key_secret` to `key`, drop `zone` | Pass | Only for `hmac-md5` (2.4) |
| PowerDNS plugin | Refused | `api_url` to `server_url`, `api_key` to `api_token` | Pass | Must install the rebuilt plugin and update its signature entry, like every external plugin (3.3) |
| Webhook, Script, Manual | Refused: `unknown module` | No module exists (3.4) | Pass when left out | Yes, use another provider |

Every value the modules need is already on the form. The only field that changes from optional to required is DNSimple's Account ID.

### 2.4 Passing validation is not enough

`caddy validate` checks field names and module start-up. It does not catch these:

| Case | Validates | At issuance |
| --- | --- | --- |
| GoDaddy or RFC 2136 with every field empty | Yes | Fails |
| Google with inline JSON instead of a path | Yes | `open {"type":"service_account"}: no such file` (run) |
| Google with no project | Yes | Every API call needs it. Charon calls it optional and "auto-detected"; nothing detects it |
| RFC 2136 server without a port | Yes | `missing port in address` (run) |
| RFC 2136 with `hmac-md5` | Yes | `bad key algorithm`: the DNS library dropped MD5 (run) |
| DNSimple with no Account ID | Yes | The module panics and the certificate job is lost (source, #2496) |
| Route 53 with no region | Yes | `Invalid Configuration: Missing Region` (run). The form promises a `us-east-1` default |

So the contract test also asserts the exact emitted fields and values (3.7), and Charon's own validation covers these cases.

### 2.5 Claims checked

| Claim | Result |
| --- | --- |
| #2488 provider table | Confirmed for all rows, both issuers |
| PowerDNS plugin mismatch | Confirmed by running, no longer from source only |
| Webhook, Script, Manual not compiled in | Confirmed: `unknown module` for each |
| Google treats its value as a path | Confirmed by source and by running |
| Azure may need fields Charon never collects | Refuted: all five are required and stored |
| GoDaddy needs credentials re-entered | Refuted: the two stored values can be joined |
| RFC 2136 needs new `key_name`/`key_alg` fields | Refuted: they map from existing fields |
| #1374: ten providers have "full" support | Refuted: on `development` only Cloudflare without a Zone ID, Route 53 and Hetzner produce an accepted config |
| #2489: local E2E never builds provider config | Confirmed. CI uses `CHARON_ENV=test`, but no spec sets an ACME email, so CI does not build it either |
| Leaving out only the policy is safe | **Refuted** (2.6) |
| External plugins keep loading after an additive change to `pkg/dnsprovider` | **Refuted.** The plugin smoke test passed on an unchanged host and failed once one function was added to the package |

### 2.6 What happens when only the policy is left out

Caddy manages certificates for every host name in the routes, with or without a policy. Test config: a `*.example.org` host with no policy, plus `app.example.org` and `other.test` on the user's staging policy.

| Variant | `*.example.org` | `app.example.org` |
| --- | --- | --- |
| No policy (what Charon does today for an unregistered type) | Requested from **Let's Encrypt production**, ignoring the staging setting | **Never requested.** Caddy assumes the wildcard covers it |
| `skip_certificates: ["*.example.org"]` | Not requested | Requested from staging |
| `certificates.automate: ["app.example.org"]` | Still requested from production | Requested from staging |

`skip_certificates` fixes both problems, but **only when there is no stored certificate to lose**. Caddy does not load a stored certificate for a skipped name, and names served by it lose HTTPS at once.

The same sibling problem has two more causes. Each was run with `*.example.org`, `example.org` and `app.example.org`:

| Cause | Today | With `skip_certificates` |
| --- | --- | --- |
| #2498: no DNS provider, so the wildcard sits in the HTTP-01 policy | `app.example.org` never requested | Both plain names requested, from staging |
| No ACME email, so there are no policies at all | `app.example.org` never requested | Both plain names requested |

A skipped wildcard with a custom certificate still serves that certificate (run, with a real TLS connection).

**With a stored wildcard certificate.** Each row was run in Caddy 2.11.9 with a certificate placed in its storage, no outside network, and a TLS connection to `foo.` and `app.example.org`:

| Stored certificate | Config | Result |
| --- | --- | --- |
| Valid, same CA | Skip | **Both names fail TLS** until `app` gets its own certificate. `foo` never does |
| Valid, same CA | Wildcard in the HTTP-01 policy | Both served. `app` never requested |
| Valid, same CA | As above, plus `automate: ["app.example.org"]` | Both served, and `app` requested from staging |
| Valid ZeroSSL one, policy lists ACME and ZeroSSL | As above | Same good result |
| Valid production one, no email, no policy | `automate` only | Same good result, from Let's Encrypt production |
| Expired | Skip | `app` requested, nothing served meanwhile |
| Valid, but from another CA | Wildcard in the policy | Not loaded. Caddy also requests the wildcard, which cannot succeed |

**Two exceptions found in the same runs:**

- `automate` ignores custom certificates. It requested `app.example.org` although a custom certificate for it was loaded; without `automate`, Caddy did not.
- Caddy issues internal names itself (`.localhost`, `.local`, `.internal`, `.home.arpa`), wildcards included. `*.home.arpa` with no policy gets a certificate from Caddy's local authority. Skipping it, or listing it in the ACME policy, breaks HTTPS. The same goes for **a wildcard with a single dot**, such as `*.lan`, `*.home` or `*.corp`: with no policy `*.lan` was served by the local authority, and skipping it removed HTTPS (run). A plain `app.lan` is not internal to Caddy.

---

## 3. Technical Specifications

### 3.1 Field mapping

Change `BuildCaddyConfig` in `backend/pkg/dnsprovider/builtin/*.go`, `custom/rfc2136_provider.go` and `plugins/powerdns/main.go` as in 2.3. **Stored keys do not change**, so there is no credential migration and older databases keep working.

- **Removed form fields:** `zone_id` (Cloudflare) and `zone` (RFC 2136). The modules have no such setting. Saved values stay stored and are ignored.
- **RFC 2136 server:** use `net.JoinHostPort`, so IPv6 works. If `nameserver` already contains a port, keep it, because the old fallback form told users to enter `ns1.example.com:53`. An explicit `port` value wins.
- **RFC 2136 `BuildCaddyConfigForZone`:** no longer adds `zone`.
- **RFC 2136 algorithms:** drop `hmac-md5` from the options and refuse it with a message naming the alternatives. Sort the names in that message; today's order is random.
- **Hetzner:** change the hint and link to the Hetzner Cloud Console.
- **Cloudflare:** hint asks for `Zone:Read` and `DNS:Edit`.
- **DNSimple (#2496):** the Account ID becomes a required field. Without it, `libdns/dnsimple` v0.5.0 (`provider.go:42-43`) ignores the lookup error and reads through a null account, which panics for a rejected token and for any user token.
- **External plugins:** see 3.3 for the rebuild every plugin needs.

**Validation additions** (`ValidateCredentials`). Each only refuses values that cannot work today, except that a DNSimple account token without an Account ID could work once the field name is fixed. Requiring the ID is the safe choice, because Charon cannot tell the token types apart. No message may contain a credential value.

| Provider | Rule |
| --- | --- |
| Cloudflare | Token matches one of the module's two formats: `^[A-Za-z0-9_-]{35,50}$` or `^cf(ut\|at)_[A-Za-z0-9_-]{32,256}$` |
| DNSimple | `account_id` required |
| RFC 2136 | `hmac-md5` refused |
| Google | Service account JSON rules in 3.3 |

Trim surrounding whitespace from built-in credentials when building and validating, as RFC 2136 already does.

### 3.2 One place that decides if a provider is usable

Replace the duplicated single and multi-credential code in `config.go` with shared helpers (DRY):

```go
// buildDNSChallenge returns the module config, or a reason why the provider cannot be used.
func buildDNSChallenge(p dnsprovider.ProviderPlugin, domain string, creds map[string]string) (cfg map[string]any, reason string)

func buildDNSIssuers(sslProvider, acmeEmail string, staging bool, cfg map[string]any, timeoutSeconds int64) []any
```

`buildDNSChallenge` refuses when the provider does not support automation, `ValidateCredentials` fails, or `BuildCaddyConfig` returns nil.

**Every left-out case takes the same path.** Today they are separate `continue` statements, or fall through with empty credentials:

| Case | Today |
| --- | --- |
| Type not registered (plugin missing) | `continue`, no policy |
| Provider disabled, or its credentials cannot be decrypted | "not found" `continue` (`config.go:272-276`) |
| No zone credential matches any domain | Falls back to the single path with empty credentials. Cloudflare refuses that, so every apply fails |
| No zone credential matches one domain | No policy and no warning |
| Type cannot automate, invalid credentials, key file failure | New |
| Wildcard on a host with no DNS provider, or one that no longer exists (#2498) | Joins the HTTP-01 policy, which can never issue it |
| Any wildcard while no ACME email is set | No policy is built |

**What the path does**, per domain:

1. A name without a wildcard goes to the HTTP-01 policy, which carries the user's certificate authority, email and staging settings. This includes `example.com` on a mixed `example.com, *.example.com` host. IP addresses are skipped, as now. If the host's provider was left out, plain names with an internal suffix (2.6) are not listed either: an unregistered type gets them from Caddy's local authority today, and the policy would break that.
2. A wildcard is handled by the first matching row:

| Wildcard | Policy | `skip_certificates` | Names it covers |
| --- | --- | --- | --- |
| Internal wildcard: an internal suffix, or a single dot (2.6) | Not listed, so Caddy's local authority issues it | No | Nothing to do |
| Stored, unexpired certificate from a CA in use | HTTP-01 policy with an email. Without one, not listed, as today | No | Added to `certificates.automate` |
| No such certificate | Not listed | Yes | Nothing to do: Caddy requests them itself |

3. The reason is recorded.

`ApplyConfig` drops providers it cannot decrypt or parse, and all of them when no encryption key is set (`manager.go:255-292`), so `GenerateConfig` only sees them as missing. `ApplyConfig` must pass the reason on.

This must run before the HTTP-01 policy is built. Sort all lists, so the output does not change between applies.

**Types.** `AutoHTTPSConfig` (`types.go:135`) gets `SkipCertificates []string`, tag `skip_certificates,omitempty`. `CertificatesConfig` (`types.go:318`) gets `Automate []string`, tag `automate,omitempty`. The code that sets `load_pem` must add to `Certificates`, not replace it.

**Internal names.** Two small helpers, one using the other. The comment names the CertMagic rules they copy, since CertMagic is not a dependency:

```go
// hasInternalSuffix mirrors the suffix rule of CertMagic's SubjectIsInternal. Use it for plain names.
func hasInternalSuffix(name string) bool

// isInternalWildcard mirrors CertMagic's SubjectQualifiesForPublicCert: a wildcard with an internal suffix, or with
// only one dot (*.lan), gets no public certificate, so Caddy's local authority issues it.
func isInternalWildcard(name string) bool
```

**Finding a stored certificate.** Pass `GenerateConfig` a lookup through an option, so tests need no files:

- Look only in `<storageDir>/certificates/<issuer>/wildcard_.<domain>/`, for the issuers the config would use:

| Settings | Issuer folder |
| --- | --- |
| Let's Encrypt | `acme-v02.api.letsencrypt.org-directory` |
| Let's Encrypt staging | `acme-staging-v02.api.letsencrypt.org-directory` |
| ZeroSSL | `zerossl` |
| Both | The Let's Encrypt one in force, then `zerossl` |
| No email | `acme-v02.api.letsencrypt.org-directory`, Caddy's default, whatever the settings say |

- It counts when the `.crt`, `.key` and `.json` files exist, the certificate names the wildcard, and now is within its dates. Read only the certificate, never the key.
- A missing file means none. If a file exists but cannot be read, treat it as present: keeping is the harmless mistake, skipping could remove HTTPS.
- Do not use the certificates table. It holds one row per domain, prefers production over staging, and can be out of date.
- Do not load these files with `load_files` or `load_pem`. Caddy would stop managing the names they cover.

**The `automate` list** contains only plain names exactly one label below a kept wildcard, from all enabled proxy and redirection hosts. Leave out names covered by a loaded custom certificate, exactly or by its wildcard. Never list wildcards or IP addresses.

**No DNS provider (#2498).** `claimTLSDomains` marks such a host as not DNS, so its wildcard lands in `httpChallengeDomains`. Split those names with the same helper: plain names stay, wildcards follow the table above. This also applies to redirection hosts, whose form only asks for a provider when DNS challenge is on.

- Only names the host owns count, as today. A wildcard owned by another host with a working provider keeps its policy.
- Custom certificates need no exception (2.6).
- There is no provider row to flag, so log a warning naming the host's domains, at most once per apply. The proxy host form already asks for a provider when such a host is edited. The API does not start refusing these hosts, because they are valid for plain HTTP or with a custom certificate.

**No ACME email.** Charon builds no policies today, so Caddy uses Let's Encrypt production and ignores the staging and ZeroSSL settings. **This stays, as the stated exception in R3.** Building the policy without an email would switch the certificate authority on every such install, and by default add ZeroSSL, which is too much for this PR (#2500). Wildcards still follow the table above, and a provider in use gets the reason "no ACME email is set" in `config_issue`.

**E2E mode** is unchanged: the internal issuer can issue wildcards, so nothing is skipped or added to `automate`.

**Trade-off.** A kept wildcard cannot be renewed. Caddy tries by HTTP-01 near expiry and logs failures. When it expires, plain names already have their own certificate, but names routed only through the wildcard lose HTTPS. If a provider is involved, `config_issue` on its card gives the warning before that. A host with no provider has only the log warning. After the expiry, the next apply moves the wildcard to `skip_certificates`. Requesting each covered name also counts towards the certificate authority's rate limits.

**Telling the user: a new column, `config_issue`.** Provider table, text, `json:"config_issue,omitempty"`. The API does not return the model, so also add it to `DNSProviderResponse`, `NewDNSProviderResponse` and the TypeScript type.

| Column | Owner | Meaning |
| --- | --- | --- |
| `last_error` | The Test action, unchanged | Result of the last test |
| `config_issue` | `ApplyConfig` only | Why the provider was left out of the running config |

A separate column is chosen over a prefix in `last_error`, because `Test` overwrites and clears that field (`dns_provider_service.go:544-551`), and a passing test does not make a left-out provider work.

- `GenerateConfig` reports reasons through an option, like `WithEnforcementSink`. The manager writes them only **after a successful load**, and clears the column for providers no longer left out.
- For a zone credential, the text names its label or the unmatched domain. It never contains a value.
- A disabled provider that an enabled wildcard host still uses gets a reason too: "This provider is disabled, so its wildcard certificates will not be renewed." The inactive badge alone does not say that. A disabled provider that no such host uses gets none.
- The write changes only this column, does not touch `updated_at`, and a failure is logged without failing the apply.
- `DNSProviderCard` shows it separately from the last test error.

**Tests:** a sibling `app.example.org` keeps its place in the HTTP-01 policy; a mixed host splits; the staging setting and email are kept; each row of the case table; a stored certificate that is valid, expired, absent, from another CA, and unreadable, each with and without an email; the `automate` list, including a custom certificate for the exact name and for a wildcard; internal wildcards (`*.home.arpa` and `*.lan`, never skipped or listed) beside a public one (`*.example.lan`); a disabled provider with and without a wildcard host; custom certificates and `automate` together. For #2498: a proxy host and a redirection host without a provider, a deleted provider, a custom certificate, two hosts claiming one wildcard, no ACME email, and E2E mode unchanged.

### 3.3 Google Cloud DNS

**Chosen: a private key file per credential.** Rejected alternatives:

| Alternative | Why not |
| --- | --- |
| Inline JSON | The module opens the value as a path. Caddy's placeholder pass would also mangle the braces |
| `GOOGLE_APPLICATION_CREDENTIALS` | One key for the whole process, set only at start-up |
| Patch the module | A fork to maintain and a toolchain rebuild |

**Interface.** Optional, so existing plugin source compiles unchanged:

```go
// FileCredentialProvider is implemented by providers whose Caddy module reads a credential from a file.
type FileCredentialProvider interface {
    // CredentialFiles returns file content keyed by credential field name.
    CredentialFiles(creds map[string]string) (map[string][]byte, error)
}

// CredentialPathKey is the reserved credential key that carries the path for field.
func CredentialPathKey(field string) string
```

New file `backend/internal/caddy/credential_files.go`:

```go
type CredentialFileResult struct {
    Active   map[string]struct{}     // paths the new config may use
    Failures map[CredentialRef]error // CredentialRef: provider ID plus zone credential UUID, empty in single mode
}

func MaterializeCredentialFiles(configDir string, cfgs []DNSProviderConfig) CredentialFileResult
func pruneCredentialFiles(configDir string, active map[string]struct{}) error
```

| Concern | Rule |
| --- | --- |
| Location | `<configDir>/dns-credentials/`, absolute path. Caddy runs as the same user in the container |
| Name | `<type>-<first 32 hex of SHA-256 of the content>.json`. No user input in the path |
| Permissions | Directory `0700`, file `0600`, corrected on every apply |
| Writing | Temporary file in the same directory, sync, rename |
| Input | Works on copies of the credential maps, so the path is never stored |
| When written | In `ApplyConfig` before generation, for single and zone credentials, inside the existing lock |
| When removed | After a **successful** load, delete files the new config does not use. A failed apply removes nothing, because rollback reloads the previous config and its files |
| Reserved key | Always set or cleared by Charon. The service layer refuses it in API credentials, so a user cannot supply a path |
| Write failure | Reported per provider and zone credential. Only that one is left out (3.2); others still apply |
| Missing path | Google's `BuildCaddyConfig` returns nil, and nil means unusable. Never send an empty path: the library would fall back to the host's own identity |
| Backups | `addDirToZipTracked` returns `filepath.SkipDir` for `caddy/dns-credentials`. The restore already re-applies the config, which rewrites the files |

The directory gives the same exposure as today's config snapshots, which are `0600` files there and already hold other providers' credentials.

**What is accepted.** Parse the JSON and require `type` = `service_account`, `client_email`, `private_key` and a project ID, from the JSON or the Project ID field. Refuse other credential types. `token_uri` must be absent or `https` on a `googleapis.com` host. Write a new document containing only the known service account fields, never the raw input.

**Project.** Use the Project ID field, or else `project_id` from the JSON.

**Editing.** An update replaces the whole credential set (`dns_provider_service.go`, `len(req.Credentials) > 0`). A Google user who adds a Project ID must paste the JSON again. The form's hint says so, and the refusal now names the missing field.

**External plugins must be rebuilt.** Go refuses a plugin when a package it shares with the host has changed at all. This PR changes `pkg/dnsprovider`, so **every** external plugin needs a rebuild and a new signature entry, even though no required method changes. Moving the new interfaces to another package would not remove that need for long: a new Go version or shared dependency has the same effect. State it in the release notes and the plugin docs.

### 3.4 Webhook, Script and Manual

There is no Caddy module for these. Nothing in Charon receives a challenge from Caddy: the manual screens only show challenges created through the API with a caller-supplied value, and no UI code calls that. **These types have never been able to issue a certificate**, although the docs present Manual as the way out for any provider.

Making them work is a feature. It needs a Caddy module that calls back into Charon (for example `caddy-dns/acmeproxy`), a new authenticated endpoint, a security review for script execution, and a toolchain rebuild. **Recommendation: not in this PR.** This PR contains the damage and tells the truth:

1. Optional interface `AutomationReporter { SupportsAutomaticCertificates() bool }`, with helper `dnsprovider.SupportsAutomaticCertificates(p)` that defaults to `true`. The three return `false`.
2. `buildDNSChallenge` leaves them out, so they no longer block other hosts.
3. `GET /dns-providers/types` adds `supports_automatic_certificates`.
4. The provider form shows a notice for these types. The host form's provider selector (proxy and redirection hosts) lists them disabled with the reason. If a host already uses one, the selector still shows its name; only choosing it anew is blocked.
5. Host saves refuse them (R5) in both `checkHostWrite` functions, only when a wildcard host is created or its domains or provider change. Existing hosts can still be edited.
6. The types stay available, so saved rows and the manual screens keep working.

File the feature issue and update #1374 later; not part of this PR.

### 3.5 API errors (#2491)

- `services.ErrInvalidCredentials` becomes `errors.New("invalid credentials")`. Messages then read `invalid credentials: port must be between 1 and 65535`.
- `credential_handler.go`: replace every `==` with `errors.Is`. `ErrInvalidCredentials` and `ErrInvalidProviderType` answer `400` with the message; `ErrEncryptionFailed` keeps its fixed text.
- `dns_provider_handler.go`: turn `switch err` into `switch { case errors.Is(...) }`. For invalid credentials return the wrapped message, not "missing required fields".
- **Wrapped `ErrEncryptionFailed` in `dns_provider_handler.go`.** The service always wraps it: `dns_provider_service.go:254` and `:373`, and `encryptSecret` (`secret_cipher.go:16`, `:20`), which covers a missing encryption key. `switch err` compares with `==`, so the existing case never matches. The error falls to the default, which answers `400` with the wrapped detail. Create and update must both answer `500` with the fixed text "Failed to encrypt credentials" and no wrapped detail. Use `respondInternalError`, which logs the cause.

Update `dns_provider_handler_test.go:372` and `:1053`, and add wrapped-error cases for create and update in both handlers.

The existing encryption tests (`dns_provider_handler_test.go:903`, `:933`) return the bare sentinel, which the service never does, so they miss this bug. Make them return a wrapped error. For **create and update**, assert `500`, the exact fixed text, and that the wrapped detail is not in the body.

### 3.6 Propagation timeout and polling interval (#2490)

**Timeout: honour it.** It is the longest Caddy keeps checking for the record, so a larger value costs time only on failure.

| Part | Rule |
| --- | --- |
| Config | Zone credential's timeout, else the provider's, else the plugin default. The zone value travels with the matched credential (3.12) |
| No value, or 0, on create or update | The server stores the plugin default. A zone credential takes the provider's value |
| Bounds | 30 to 600 s, or `400`. Checked only when the value is sent and differs from the stored one |
| Form | Empty for a new provider, with a hint that blank uses the recommended value. Clearing it on edit resets to that value |

**Upgrade.** `services.MigrateDNSPropagationTimeouts(db)`, one time, marker `migration.dns_propagation_timeouts`:

- Raise each provider and zone credential row below its plugin default to that default. This covers the 120 s rows and any lower value, because neither has ever had an effect.
- Keep higher values; they start to apply.
- Leave rows of unregistered types alone.

Every wait is then equal to or longer than before. A user may set a shorter one afterwards. Run it next to `MigrateForwardSchemes` in `routes.go`, after plugins load and before the first apply, and as a restore fix-up like `ForwardSchemeRestoreFixup`.

**Polling interval: remove it.** Caddy checks every 2 s with no setting for it, so relabelling would keep a control that does nothing.

- Remove from both models, request and response types, the two forms, `DNSProviderCard`, API clients, all 28 locales, test helpers and docs.
- Requests that still send `polling_interval` are accepted and the field is ignored. The database column stays; no destructive migration.
- Keep `ProviderPlugin.PollingInterval()`, since removing it breaks external plugins. Correct its comment. The Manual type's own `polling_interval_seconds` is separate and stays.

**Making saves take effect (D2).** Provider and zone credential saves do not re-apply the proxy config today (`routes.go:877,901` give those handlers no Caddy manager). A new timeout or token waits for an unrelated change or a restart.

| Action | Applies when | Undo if Caddy refuses |
| --- | --- | --- |
| Update a provider | Credentials, timeout, enabled state or multi-credential mode changed | Restore the row, and the previous default provider if `is_default` was set |
| Create a zone credential | Always | Delete it |
| Update a zone credential | Credentials, `zone_filter`, timeout or enabled state changed | Restore the row |
| Delete a zone credential | Always | Re-insert the same row with `insertKeepingValues` (`host_restore.go`) |
| `EnableMultiCredentials` | It changed something | Clear the flag and delete the created credential, in one transaction. Commit 11 adds restoring an updated catch-all (3.13) |

- Only when an enabled proxy or redirection host uses the provider. Creating or deleting a provider needs no apply: a new one has no host, and one in use cannot be deleted.
- Use `applyOrRestore`, and answer a refusal with `respondProxyApplyFailed`, as the host handlers do.
- **Restore every changed row.** Setting `is_default` clears it on the previous default provider (`dns_provider_service.go:392`). Take that row into the snapshot, and restore both in one transaction.
- **A plain insert is not enough** to undo a delete. GORM replaces a stored `false` or `0` with the column default, so a disabled credential would come back enabled. `insertKeepingValues` writes every column back. Test with a disabled credential.
- **Restore ciphertext and key version together**, from one snapshot taken before the write. Restoring one alone makes the credential unreadable after a key rotation.
- **Build the response after the apply**, from a fresh read, so it includes the new `config_issue`.
- A left-out provider is not a refusal. The save succeeds and the response says why the provider is not in use.

### 3.7 Contract test

`backend/integration/dns_provider_caddy_config_test.go`, build tag `integration`.

1. Import the `builtin` and `custom` packages and loop over `dnsprovider.Global().List()`. A provider without a row fails the test. So does a row without a provider.
2. For each row, run the credential file step and `caddy.GenerateConfig` for a wildcard host, for ACME, ZeroSSL and multi-credential mode.
3. Assert the provider object equals the row's expected map exactly (for Google, also that the path exists with mode `0600`). This catches what validation cannot (2.4).
4. Pipe the config to `docker run -i --rm --network none --entrypoint /usr/bin/caddy <image> validate --config -`. The final image runs as `USER charon`, which could not read a mounted `0600` file. Checked as a non-root user: a good config passes and an unknown field fails.

```go
type contractRow struct {
    creds       map[string]string // every field, required and optional
    want        map[string]any    // exact module config
    unavailable bool              // Webhook, Script, Manual: expect no DNS policy, a skipped wildcard and a valid config
}
```

- **Negative control:** a config with an unknown field must fail, so the test cannot pass without checking anything.
- **Extra rows:** Cloudflare with a saved `zone_id`, Google with and without a Project ID, RFC 2136 with IPv6, and stored credentials in the old form for each mapped provider.
- **PowerDNS** is a separate module and is not in the registry. Its unit test compares `BuildCaddyConfig` with `plugins/powerdns/testdata/caddy_config.json`, and the contract test validates the same file.
- **Image:** `CHARON_CONTRACT_IMAGE`, default `charon:local`. A missing Docker or image is a failure, not a skip.
- `CHARON_ENV` is cleared in the test, so the `e2e` branch cannot hide the provider config.
- **Left-out certificates:** one extra config with `automate` and one with `skip_certificates` must validate.
- **Temporary files:** the storage directory in the config is a path the `charon` user can write inside the container, such as `/tmp`.

**CI.** Add job `dns-provider-config` to `integration-tests.yml`: `needs: build`, download and load the image, `actions/setup-go` pinned as in `quality-checks.yml`, then

```bash
set -o pipefail
cd backend && go test -v -tags=integration -count=1 -run '^TestDNSProviderCaddyConfig$' ./integration | tee contract.txt
grep -q '^--- PASS: TestDNSProviderCaddyConfig ' contract.txt
```

The `grep` matters: `go test` exits 0 with "no tests to run" if the test is renamed.

Fork pull requests are covered, because `build` compiles inline for them. Add the same command to `scripts/integration-test-all.sh`. Whether the job becomes a required check is a repository setting (D4).

**Reuse.** `feat/tencentcloud-dnspod` adds one row. Its spec plans a fallback schema entry, which 3.8 makes unnecessary, and needs updating after this merges.

### 3.8 Frontend (#2492, #2494)

| Issue | Change |
| --- | --- |
| #2494 | `DNSProviderForm.tsx`: keep a `saveError`, show it in an `Alert` with `role="alert"` above the buttons, and clear it on submit, type change and reopen. Use the server's message, else a translated fallback. Do the same for the failed multi-credential toggle, which also only logs. Remove both `console.error` calls |
| #2492 | Delete `src/data/dnsProviderSchemas.ts`. It is wrong for DigitalOcean, Google, Hetzner, DNSimple, RFC 2136, Script and Webhook, and only appears when the types request fails. Show an error with a Retry button instead |
| #2497 | Save the cleared multi-credential box (3.13) |
| #2499 | While multi-credential mode is on, hide the credential fields and the Test button in the form (3.13) |
| #2501 | `DNSProviderCard`: hide Test when `use_multi_credentials` is true, because it checks credentials that mode never uses. Each zone credential has its own test in Manage Credentials. The backend Test does not change |
| #2490 | Remove polling from `DNSProviderForm`, `CredentialManager` and `DNSProviderCard`; allow a blank timeout |
| 3.2, 3.4 | `config_issue` on the card; notice on the form; disabled options in `DNSProviderSelector` that still show a host's current provider |

Put the repeated `err.response?.data?.error || err.message` logic of the DNS form into one shared helper. New and changed strings go into all 28 locales, with a locale test using `missingLocaleKeys`. Changing the type also clears old credential values, so a hidden field from another type is not sent.

### 3.9 E2E regression spec (#2489)

**Narrow the claim.** Building the real provider config in E2E would need a production-like environment with an ACME email, and Caddy would then contact a real certificate authority. The contract test covers the config directly and for all providers.

- Reword the header, title and steps of `wildcard-dns01-certificate-save-regression.spec.ts`: it covers choosing a provider and saving a wildcard host. Point to the contract test for provider config.
- Add a refused-save case with a Manual provider (R5), which runs the same in every environment.

### 3.10 Data flow after the change

```text
save --> validate (400 with reason) --> encrypt --> apply if in use --> fresh read --> response
                                                      |
decrypt --> match domains --> write key files --> buildDNSChallenge
                                                      +--> usable: DNS-01 policy
                                                      +--> left out: plain names to HTTP-01,
                                                           wildcards kept (valid stored
                                                           certificate) or skipped
                  Caddy load ok --> remove unused key files, write config_issue
                  Caddy refuses --> roll back, keep files, undo the save
```

### 3.11 Edge cases

| Case | Behaviour |
| --- | --- |
| Two providers share one Google key | Same content, same file; removed when neither is used |
| Google key replaced, apply refused | Old row restored; old file was never removed |
| Restart after a crash between write and load | The next successful apply removes unused files |
| Backup restored to a new install | Migration fix-up runs, then the apply rewrites key files |
| Stored Cloudflare token fails the format check, or DNSimple has no Account ID | The provider is left out and flagged; other hosts apply |
| External plugin without the optional interfaces, after its rebuild | Treated as supporting automation, as before |

### 3.12 Multi-credential matching (#2495)

Confirmed in source: `manager.go:328` loops over proxy hosts only, and `extractBaseDomain` keeps only the first domain. For `foo.example.com, *.example.com` the key is `foo.example.com`, so the wildcard gets no policy.

- **Collect** every domain of every enabled proxy **and** redirection host that uses the provider, parsed with `tlsDomains`, as the policy builder does.
- **Match** each domain, without its `*.`, using the existing order: exact, `*.` filter, catch-all. The documented rules do not change: filter `example.com` still does not match `foo.example.com`.
- **Carry** the match, not a copy per base domain:

```go
type ZoneCredential struct {
    Credentials        map[string]string
    PropagationTimeout int
}

// On DNSProviderConfig, replacing ZoneCredentials map[baseDomain]credentials:
ZoneCredentials   map[string]ZoneCredential // by credential UUID
DomainCredentials map[string]ZoneMatch      // by normalized domain

type ZoneMatch struct {
    CredentialUUID string
    Zone           string
}
```

- **Zone:** the filter entry that matched, without `*.`. For a catch-all, the domain itself without `*.`, as today.
- **Emit** policies in sorted order. If `SupportsMultiCredential()` is true, one per credential **and zone**, because `BuildCaddyConfigForZone` takes one zone. Otherwise one per credential, holding all its owned domains. RFC 2136 is the only bundled provider that returns true; external plugins may. Today's order follows map iteration and can change between applies.
- **No match** for a domain: the left-out path in 3.2, with the domain named in `config_issue`.
- **One matcher.** `caddy.matchesZoneFilter` and `services.matchesDomain` duplicate the rule, and only the service version converts international names. Move it to `internal/domainname` and use it in both. `extractBaseDomain` then has no callers; delete it.

**Tests (#2495):** first, middle and last domain; mixed plain and wildcard; two credentials on one host; one credential with two zones, for both values of `SupportsMultiCredential()`; redirection host only; a domain owned by another host; an international name; no match; the same output on repeated runs.

### 3.13 Multi-credential mode in the form (#2497, #2499)

Confirmed in source: enabling calls its own endpoint at once, but clearing the checkbox only changes form state. `handleSubmit` does not send it, and `UpdateDNSProviderRequest` has no field for it.

The UI warning and the docs also disagree. The warning says all zone credentials will be removed. `docs/features/multi-credential.md` says they are kept and can be used again.

**API.** `PUT /dns-providers/:id` accepts an optional `use_multi_credentials`:

| Value | Stored mode | Result |
| --- | --- | --- |
| Missing | Any | No change |
| `false` | On | Turn off, in the same write as the other fields |
| `true` | Off | `400`, naming the enable endpoint, which does the migration |
| Same as stored | Any | No change |

**Turning off** reverses the enable step:

1. Zone credentials are **kept** but unused (D6). They are deleted with the provider, as now.
2. The provider uses, in order: credentials sent in the same request; else the enabled catch-all credential, copied as ciphertext, key version and timeout together; else its own saved credentials. The catch-all comes first because it is the one in use. The provider's own copy dates from when the mode was turned on and may hold a revoked token.
3. Validate the chosen credentials. If they cannot be decrypted or are invalid, answer `400` asking for new ones, and change nothing.
4. Check the timeout bounds as usual (3.6). Audit event `multi_credential_disabled`, without values.

**Turning on again.** `EnableMultiCredentials` always creates a new "Default (migrated)" row, which would now add a second catch-all. If an enabled catch-all exists, update it from the provider's own credentials instead. Create one only if none exists.

**Warn before enabling.** Zone credentials kept from earlier are used again **at once**. They may be old or revoked, and then those domains cannot get certificates. When any exist, ask for confirmation, say this, and add: "Review them in Manage Credentials right after turning this on." They cannot be reviewed before, because listing them answers `400` while the mode is off (`credential_handler.go:86`). Add the same warning to the docs.

For the same reason the form cannot count them itself. Add `zone_credential_count` to `DNSProviderResponse` (commit 11): the number of stored zone credentials, enabled or not, in either mode. List, get, create and update all return it. The list uses one grouped query, not one per provider. The form shows the warning when it is above 0 (commit 12).

**Form.** Send `use_multi_credentials: false` on save when the box was cleared. Closing the dialog without saving changes nothing. The warning becomes: zone credentials are kept but not used, and one credential will serve all domains. It is hard-coded English today, so add it to the 28 locales. Refresh the provider and credential queries after saving.

**Hide unused fields (#2499, frontend only).** With the mode on, the provider's own credentials are saved but never used.

| State of the box | Credential fields and Test button | Sent on save |
| --- | --- | --- |
| Checked | Hidden. Text points to Manage Credentials | No `credentials` |
| Just turned on | Hidden, and typed values and the test result are cleared | No `credentials` |
| Just cleared, not saved | Shown, optional, with a hint that blank keeps the credential in use | Only if filled in |
| Off | As today | Only if filled in |

**Tests:** each row of the form table, with typed values never sent while the box is checked; the enable warning, only when `zone_credential_count` is above 0; the count in list, get and update, with the mode on and off; each row of the API table; each credential source; copied ciphertext still decrypts after a key rotation; unusable credentials refused with nothing changed; Caddy refuses and the row is restored; off, edit, on again gives one catch-all with the new value; config uses the single path; the form sends the field, shows a refusal, and reopens with the box clear.

---

## 4. Priorities & Ordering

Issue #2488 is high severity and comes first. The others ship in the same PR because the user put them in scope and they touch the same code. #2490 and #2492 depend on the final field names, and #2495 on the rewritten policy code.

| Order | Item | Severity | Reason |
| --- | --- | --- | --- |
| 1 | #2488 | High | Blocks all proxy changes, not only certificates |
| 2 | #2491, sentinel text | Medium | New validation is unhelpful until its message reaches the user |
| 3 | #2496 | Medium | Small, and part of the final field list |
| 4 | #2495 | Medium | Needs the left-out path from 1 |
| 5 | #2490 | Medium | Needs the matched credential from 4 |
| 6 | #2498 | Medium | Reuses the left-out path from 1 |
| 7 | #2497 | Medium | Needs apply on save from 5 |
| 8 | #2494, #2492, #2499, #2501 | Medium, low | Need the final fields and messages |
| 9 | #2489, #2493 | Medium, low | Describe the finished behaviour |

The Tencent Cloud feature (#2438) stays blocked until this merges.

**New findings**

| ID | Severity | Finding | Handling |
| --- | --- | --- | --- |
| N1 | High | An unusable provider or malformed token blocks every proxy apply. Leaving it out the way unregistered types are today would take certificates from sibling hosts and use the wrong certificate authority | Fixed here (3.2) |
| N2 | High | Webhook, Script and Manual cannot issue certificates | Contained here; feature issue later (D1) |
| N3 | Medium | Provider and zone credential saves are not applied | Fixed here (D2) |
| N4 | Medium | Route 53 without a region fails at issuance | Fixed here |
| N5 | Medium | RFC 2136 `hmac-md5` cannot work | Fixed here |
| N6 | Medium | Hetzner hint points to the wrong token type | Fixed here |
| N7 | Medium | Multi-credential matching | #2495, fixed here |
| N8 | Medium | DNSimple panic without an Account ID | #2496, fixed here. Upstream: `libdns/dnsimple` should check the lookup error and the null account. Note only; the user decides whether to report it |
| N9 | Low | `codecov.yml` ignores `backend/pkg/dnsprovider/builtin/**`, claiming integration tests that did not exist | Remove the exclusion here |
| N10 | Low | Docs offer a Cloudflare Global API Key with email, which Charon does not support | Fixed here (docs) |
| N11 | Medium | Turning off multi-credential mode is not saved | #2497, fixed here (3.13) |
| N12 | Medium | A wildcard host with no DNS provider blocks sibling certificates | #2498, fixed here (3.2) |
| N13 | Medium | The sibling problem also occurs for every wildcard when no ACME email is set (run in Caddy) | Fixed here with #2498: same cause, same code |
| N14 | Low | The form accepts credentials that multi-credential mode never uses | #2499, fixed here (3.13) |
| N15 | Medium | With no ACME email, Charon ignores the staging and ZeroSSL settings and Caddy uses Let's Encrypt production (run in Caddy) | #2500. Stays out: fixing it changes the certificate authority on existing installs, so it gets its own PR |
| N16 | Low | With multi-credential mode on, Test on the provider card checks the provider's own, unused credentials (`DNSProviderCard.tsx:182`, `dnsProviderService.Test`). From source, not run | #2501, fixed here (3.8) |

---

## 5. Implementation Plan

### Phase 1: Playwright (Firefox, targeted)

Add as `test.fixme`, enabled in commit 13.

| Spec | Cases |
| --- | --- |
| `tests/dns-provider-crud.spec.ts` | A refused save shows the server's message and keeps the dialog open; no polling field; multi-credential mode stays off after saving and reopening |
| `tests/dns-provider-types.spec.ts` | Types API returns `supports_automatic_certificates`; the Manual notice shows; no Zone ID field for Cloudflare; DNSimple's Account ID is required. Check that the RFC 2136 cases still match |
| `tests/integration/wildcard-dns01-certificate-save-regression.spec.ts` | Section 3.9 |
| `tests/a11y/dns-providers.a11y.spec.ts` | The form with the error visible |

Also remove `polling_interval` from `tests/utils/TestDataManager.ts` and `tests/manual-dns-provider.spec.ts`.

### Phase 2 to 5

| Component | Complexity |
| --- | --- |
| Field mapping, validation | Low |
| Contract test and CI job | Medium |
| Left-out path, `config_issue`, host guard | High (changes certificate policies) |
| Multi-credential matching | Medium |
| Turning off multi-credential mode | Medium |
| Google key files | High (secrets on disk, rollback) |
| Handler errors | Low |
| Timeout, migration, apply on save | Medium |
| Frontend, 28 locales | Medium |
| Docs | Low |

**Unit tests that must exist**

| Area | Cases |
| --- | --- |
| Mapping | Exact map per provider from old stored credentials; whitespace; GoDaddy join; RFC 2136 port, IPv6 and embedded port |
| Validation | Each new rule; messages never contain the value |
| Left out | The list in 3.2; `config_issue` set, unchanged, cleared, not written after a refused load, and not cleared by Test |
| Multi-credential | The lists in 3.12 and 3.13 |
| Key files | Modes, atomic replace, one failed write leaves out only that provider or zone credential, missing path gives nil, directory absent from a backup, prune only after success, kept after refusal, reserved key refused, other credential types and foreign `token_uri` refused, unknown fields dropped |
| Timeout | Precedence; bounds; migration raises, keeps, skips, and runs once; restore fix-up; no row ends up shorter |
| Apply on save | Each row of the table in 3.6, applied and refused; not applied when unused; ciphertext and key version restored together; response shows `config_issue` |
| Handlers | Wrapped errors in create and update; a wrapped `ErrEncryptionFailed` answers `500` with the fixed text only, in both |
| Frontend | Server and fallback message, cleared on retry; types error and Retry; notice; disabled option still shown when selected; blank timeout; `config_issue`; no Test button on the card in multi-credential mode; no polling value sent |

Existing tests that assert the old field names (`builtin_test.go`, `rfc2136_provider_test.go`, `plugins/powerdns/main_test.go`, caddy config tests) are corrected, not removed.

**Docs**

- `docs/features/dns-challenge.md`, `README.md:268`: replace "15+ DNS providers" with the **11** that work out of the box (10 built-in plus RFC 2136), and mention the PowerDNS plugin. Remove Linode, OVH and NS1. Drop the Cloudflare Global API Key.
- `docs/features/dns-providers.md`, `docs/guides/manual-dns-provider.md`, `docs/guides/dns-providers.md`: state that Webhook, Script and Manual cannot issue certificates yet. Drop "you're never fully blocked". Remove RFC 2136 `zone` and `hmac-md5`.
- `docs/guides/dns-providers/*.md`, `docs/features/custom-plugins.md`: remove polling interval, correct timeouts, add the Cloudflare `Zone:Read` permission and the Hetzner Cloud token.
- `docs/development/plugin-development.md`: the optional interfaces, nil from `BuildCaddyConfig`, that field names must match the Caddy module, and that plugins must be rebuilt for each Charon release.
- `docs/features/multi-credential.md`: timeouts, and that every domain and redirection host is matched. Rewrite how to turn the mode off, warn that turning it on uses kept credentials at once, and replace the `disable-multi-credential` endpoint, which does not exist. The documented enable path is also wrong: it is `enable-multi-credentials`. `ARCHITECTURE.md`: key file directory and lifecycle.
- `docs/troubleshooting/dns-challenges.md`: a short upgrade note listing who must act.

---

## 6. Who Must Act After Upgrading

| Who | Action |
| --- | --- |
| Cloudflare users who set a Zone ID because the token cannot read zones | Add `Zone:Read` to the token |
| Hetzner users with an old DNS Console token | Create a Hetzner Cloud API token |
| RFC 2136 users on `hmac-md5` | Create a key with `hmac-sha256` |
| DNSimple users with no Account ID saved | Enter the token again together with the Account ID |
| Google users whose saved JSON is not a service account key, or has no project | Paste a service account key. To add a Project ID, paste the JSON again too |
| Webhook, Script or Manual users | Choose a supported provider for wildcard hosts |
| Users of any external plugin, PowerDNS included | Install a rebuilt plugin and update its signature entry |

Everyone else keeps their saved credentials. Editing any credential field means entering all of that provider's fields again, as today.

---

## 7. Commit Slicing Strategy

**Decision:** one PR, fourteen ordered commits. Merge when all are done.

| # | Example message | Scope | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `test: add DNS provider error and notice specs` | Phase 1 as `test.fixme` | | Specs list and lint |
| 2 | `fix: return DNS credential validation errors to the user` | 3.5 (#2491) | | Handler and service tests |
| 3 | `fix: send DNS provider settings in the format Caddy expects` | 3.1 except Google and DNSimple's Account ID, `plugins/powerdns`, `codecov.yml` (#2488) | 2 | Provider and plugin tests; `make lint-plugins`; `make plugin-powerdns-smoke` |
| 4 | `test: check every DNS provider config against the built Caddy` | 3.7, CI job, script. Google, Webhook, Script and Manual rows expect refusal for now | 3 | Contract test on the pinned image |
| 5 | `fix: require an Account ID for DNSimple` | #2496 | 3 | Provider tests, contract test |
| 6 | `fix: keep one unusable DNS provider from affecting other hosts` | 3.2, 3.4 backend, host guard. Kept and skipped wildcards, `automate`. Flips three rows | 4, 5 | Caddy tests including valid, expired, absent and different-CA certificates; service tests, contract test, GORM scan |
| 7 | `fix: request certificates for hosts beside a wildcard that cannot get one` | #2498 and no ACME email, in 3.2 | 6 | The same four certificate cases with no provider and with no email; contract test |
| 8 | `fix: match every host domain to its DNS zone credential` | 3.12 (#2495). Moves the contract test to the new `ZoneCredentials` shape | 6 | Caddy and service tests, contract test |
| 9 | `fix: give Caddy the Google Cloud DNS key as a file` | 3.3, backup exclusion. Flips the Google row | 8 | Caddy and backup tests, contract test |
| 10 | `fix: apply saved DNS provider settings and timeouts` | 3.6 backend, migration, restore fix-up, apply on save (#2490). Undoing the enable step only deletes the created row | 8 | Scoped tests, GORM scan |
| 11 | `fix: accept turning off multiple DNS credentials` | 3.13 backend (#2497). Reuses the catch-all when turned on again, and its undo restores that row. Adds `zone_credential_count` | 10 | Service and handler tests, GORM scan |
| 12 | `fix: show DNS provider save errors and save every setting` | 3.8, 3.13 form, 28 locales (#2492, #2494, #2497, #2499, #2501) | 6, 10, 11 | Vitest, type-check |
| 13 | `test: enable DNS provider specs and narrow the wildcard spec` | 3.9 (#2489) | 12 | Firefox run of the four specs |
| 14 | `docs: correct DNS provider support and setup` | Docs in section 5 (#2493) | 5 to 12 | Markdown lint, docs sync and strict build |

After QA, archive this spec on the branch.

**Between commits 10 and 12:** the server ignores `polling_interval`, so the old UI keeps saving. The card shows an empty value until commit 12.

**PR body** (no session links):

```text
The bundled Caddy now accepts the settings Charon sends for all built-in DNS providers and
RFC 2136. A provider that cannot be used, or a wildcard without one, no longer stops
changes to other hosts or their certificates. Adds a CI check of every provider against the built image.

Live certificate issuance was not tested with these providers.

External DNS provider plugins must be rebuilt for this version.

Closes #2488
Closes #2489
Closes #2490
Closes #2491
Closes #2492
Closes #2493
Closes #2494
Closes #2495
Closes #2496
Closes #2497
Closes #2498
Closes #2499
Closes #2501
```

**Rollback.** Revert the merge commit. Stored credentials keep their names, so an older version reads them. The migration only raised timeouts and the new column is unused, so older versions ignore both. External plugins need their older build again. A leftover `dns-credentials/` directory should be deleted by hand; say so in the PR.

**Contingency.** If Google (commit 9) runs into trouble, keep its row as `unavailable`, mark the type as not automatic, and ask the user before merging. #2488 would then stay open for Google.

---

## 8. Acceptance Criteria

- [ ] `caddy validate` accepts the config of every registered provider, for ACME, ZeroSSL and multi-credential mode, with exact field checks.
- [ ] Removing a contract row, or adding a provider without one, fails CI. The negative control fails as expected.
- [ ] Credentials saved by v0.56.0 produce a valid config for every mapped provider, apart from the cases in section 6.
- [ ] With any left-out case on `*.example.org`, other changes apply, and with an ACME email set `app.example.org` is requested from the user's certificate authority.
- [ ] If a valid certificate for `*.example.org` is stored, it is still served after the provider is left out. If none is, the wildcard is not requested.
- [ ] A name with a custom certificate is never in `automate`. `*.home.arpa` and `*.lan` keep their certificates from Caddy.
- [ ] The same holds for a wildcard host with no DNS provider. With no ACME email it also holds, except that Caddy uses Let's Encrypt production, as today. A custom wildcard certificate is still served.
- [ ] Turning off multi-credential mode survives a reopen and a restart, keeps the zone credentials, and turning it on again creates no second catch-all.
- [ ] While the mode is on, the form shows and sends no provider credentials, and the card has no Test button.
- [ ] A refused save leaves the default provider and a disabled zone credential exactly as they were.
- [ ] A left-out reason stays visible after a passing Test, and clears once the provider is used.
- [ ] Google key files are `0600` in a `0700` directory, survive a refused apply, are removed when unused, and are not in backups.
- [ ] No API error, log line, `last_error` or `config_issue` contains a credential value.
- [ ] An encryption failure while creating or updating a provider answers `500` without internal detail.
- [ ] Zone credential errors answer `400` and name the field. The form shows them.
- [ ] After upgrading, no wait is shorter than before. Each action in the 3.6 table takes effect without a restart, or is fully undone.
- [ ] No polling interval in the UI, API responses, locales or docs, except the Manual type's own setting.
- [ ] No page claims support for Linode, OVH, NS1 or "15+" providers.

**Definition of Done** (QA runs the full gates once)

- [ ] `npx playwright test <the four specs> --project=firefox`
- [ ] `./scripts/scan-gorm-security.sh --check`
- [ ] `bash scripts/local-patch-report.sh`, both artifacts, every changed line covered
- [ ] Backend and frontend coverage at 85% or higher
- [ ] CodeQL and Trivy: deferred to CI for `fix:` work. Run CodeQL Go locally anyway for commit 9, because it writes secrets to files
- [ ] `lefthook run pre-commit`, `make lint-fast`, `make lint-backend`, `make lint-plugins`
- [ ] `npm run type-check`, frontend and backend builds
- [ ] CI green, including `dns-provider-config`

No real certificate has been issued with these providers. We have no accounts for most of them, so state in the PR that live issuance is unconfirmed, and offer the RFC 2136 path as the one that can be tried locally.

---

## 9. Decisions for the User

These are recommendations. None is approved yet.

| ID | Question | Recommendation |
| --- | --- | --- |
| D1 | Webhook, Script, Manual: build the feature here, hide the types, or mark them? | **Mark them and refuse them on wildcard hosts.** Feature issue later |
| D2 | Re-apply the proxy when a change affects a provider in use? | **Yes.** Otherwise a saved timeout or new token does nothing until something else changes |
| D4 | Make `dns-provider-config` a required check? | **Yes:** on `development` after it is green there, then on `main` once the job has reached it |
| D5 | Is removing `polling_interval` from responses a breaking change? | **No.** It never had an effect and requests that send it still work. Mention it in the release notes |
| D6 | When multi-credential mode is turned off, keep or delete the zone credentials? The docs say keep, the UI warning says delete | **Keep them, unused.** Nothing is lost and the change can be reversed. The cost is that stored tokens stay in the database, encrypted, until the provider is deleted or the mode is turned on again to remove them |

D3 was settled and removed: #2491 is part of this PR.

---

## 10. Risks

| Risk | Mitigation |
| --- | --- |
| Renovate bumps a module that renames a field | The contract test fails on that PR |
| A config that validates still fails at issuance | Exact value checks, and the runtime cases in 2.4 have unit tests |
| Tighter validation refuses a working value | Rules copy the module's own checks |
| Leaving a provider out hides a problem | `config_issue` on the card and in the save response, and a log warning. The host save refusal only covers types that cannot automate, not bad credentials |
| A kept wildcard expires, and names served only through it lose HTTPS | `config_issue` on the provider card says so, including for a disabled provider still in use. A host with no provider gets only a log warning. The docs cover both. Plain names already have their own certificate (3.2) |
| Caddy changes its storage layout or issuer folder names, so stored certificates are not found | A unit test pins the folder names. Re-check them when Caddy or CertMagic is updated |
| Many covered names are requested at once | Only names under a kept wildcard. Mention rate limits in the docs |
| Turning off multi-credential mode leaves one credential without access to every zone | The warning says one credential will serve all domains; turning it on again uses the zone credentials at once, after a warning that they may be old |
| A changed policy layout makes Caddy re-issue certificates | Certificates are stored by issuer and name, and neither changes for working providers. QA compares policies before and after for a mixed setup |
| External plugins stop loading after the upgrade | Release note and docs; Charon logs the reason and leaves those providers out |
| Caddy runs on a different file system from Charon (custom setups) | Google needs a shared path. Document it; the container is not affected |
