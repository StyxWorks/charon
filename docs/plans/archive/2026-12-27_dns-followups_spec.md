# DNS follow-ups: certificate authorities, credentials, plugins

Checked on 2026-12-27 against `fix/dns-followups` (branched from `development` at `b06c471b5`), Caddy 2.11.9 and CertMagic 0.25.6.

## 1. Introduction

PR #2512 fixed the provider settings Caddy refused. This spec plans what is left: seven listed issues, two related candidates, one more DNS issue found in the search (#2520), and the bugs found while checking the code, including #2523.

Result: six fix PRs, in order. #1374 stays a tracker and gets no code here.

## 2. Findings

### 2.1 Issue status

| Issue | Verified | Handling |
| --- | --- | --- |
| #2523 home-network names get no certificate when an ACME email is set | Valid, **high**. `planCertificates` puts names such as `nas.local` in the public ACME policy (`backend/internal/caddy/tls_policies.go`), for HTTP-01 and DNS-01 | PR 1, its own PR |
| #2438 Tencent Cloud DNSPod (reported by a user) | Delivered by PR #2518 | Merge #2518 first. The issue stays open for the reporter |
| #2500 CA settings ignored without an email | Valid. `planCertificates` returns before it builds a policy (`tls_policies.go:112`, `:144`) | PR 3 |
| #2503 no way to change the ACME email | Valid. Only the setup writes it (`user_handler.go:234`). The generic settings write neither checks nor applies it (`settings_handler.go`, `UpdateSetting`) | PR 3 |
| #2504 public IPs bypass the CA settings | Valid. Reproduced offline: with a policy for the domain name only, Caddy asks Let's Encrypt production for the public IP, without the email | PR 3, same planner |
| #2508 credential edit drops optional fields | Valid. Both `Update` methods seal only the sent map (`dns_provider_service.go:317`, `credential_service.go`, `Update`) | PR 4 |
| #2520 test cleanup deletes a provider still in use | Valid, but the order is already right: `CLEANUP_RANK` in `TestDataManager.ts` deletes hosts first. The cause is a host the manager does not know about (section 4.4) | PR 4, test commit |
| #1468 audit entries have no caller | Valid, and wider than reported: actor, IP address and user agent are missing on every DNS provider and zone credential entry. The actor is always `system` | PR 5 |
| #2059 plugin status after a reload | Valid. The second load also runs `Init` and then `Cleanup` on the plugin in use, so this is more than a wrong label | PR 6 |
| #2516 PowerDNS with `GOWORK=off` | Valid. The build fails; `go mod tidy -diff` adds only `golang.org/x/sys`. Its `go.sum` is also git-ignored, so tidying alone is not enough, and no check covers it | PR 6 |
| #1374 provider coverage | Valid as a tracker, but its lists are out of date | Section 6 |
| #2362 benchmarking range in notifications | Valid | Does not belong: it concerns notification delivery, not DNS providers or certificates. Leave it for notification work |
| #2075 Cloudflare token format | Fixed by `b366b483f` (merged with #2512). `ValidateCredentials` checks the format and the save answers 400 with the reason | Can be closed |

### 2.2 New findings

| ID | Finding | Severity | Handling |
| --- | --- | --- | --- |
| F1 | **ZeroSSL never issues a certificate.** Charon sends the `zerossl` issuer without the API key that module requires (`buildZeroSSLIssuer`, `backend/internal/caddy/config.go`). ZeroSSL's API answers `missing_access_key`. Hosts with "ZeroSSL" selected get no new or renewed certificate, and the ZeroSSL fallback of "Auto" does nothing | High | PR 2, its own PR |
| F2 | A plugin loading hardening item, tracked privately (GHSA-497g-57qm-gvp2) | Medium | PR 6, same function as #2059 |
| F3 | `caddy.ssl_provider` and the keepalive settings are not applied when written through the settings API. The settings page works only because it also saves the public URL, and a refused apply is not shown there | Medium | PR 3, same code path as #2503 |
| F4 | The certificate list labels every automatic certificate that is not from staging as Let's Encrypt (`certificate_service.go`, `SyncFromDisk`) | Low | File an issue. It becomes visible with PR 2 |
| F5 | The settings page saves every field at once. With no authority saved, any save stores "Auto", which silently turns `CHARON_ACME_STAGING` off (`manager.go`, provider switch) | Medium | PR 3 |
| F6 | A privately tracked settings item | Low | PR 3 |

Two dependencies follow from this:

- #2500 needs #2523. Building policies without an email would otherwise break internal names on the installs where they work today.
- #2500 needs F1. Honouring "ZeroSSL" before F1 is fixed would move working hosts to an issuer that cannot work.

## 3. Priorities & Ordering

1. **PR #2518** (user-submitted, finished and tested). Merge it before PRs 3 to 6 branch off.
2. **PR 1, #2523**: high. First of our own work, because it affects every install with an ACME email, which the setup stores, and an internal name. F1 affects only installs that select or fall back to ZeroSSL. It is also the smaller change.
3. **PR 2, F1**: high. After PR 1, because both change `tls_policies.go` and the contract test.
4. **PR 3, #2500, #2503, #2504, F3, F5, F6**: bugs in the certificate settings. Needs PRs 1 and 2.
5. **PR 4, #2508, #2520**: medium.
6. **PR 5, #1468**: low. After PR 4, because both edit the same two services.
7. **PR 6, #2059, F2, #2516**: independent of PRs 1 to 5. Needs #2518, which changes `backend/go.mod`.
8. **#1374**: new features, only after the bugs above.

None of PRs 1 to 6 fixes a user-submitted issue, so severity sets their order. PRs 1 and 2 may start before #2518 merges.

### Overlap with #2518

| File | #2518 | This work | Expected conflict |
| --- | --- | --- | --- |
| `backend/integration/dns_provider_caddy_config_test.go` | A contract row and a variant | PR 1 adds cases. PR 2 changes `contractModes`, `dnsChallenges` and the storage folders | Different hunks. PR 2 must also run the new `tencentcloud` row in every mode |
| `backend/internal/services/dns_provider_service_test.go` | A row in `TestAllProviderTypes` | PRs 4 and 5 | Small |
| `frontend/src/locales/*/translation.json` | One line under `dnsProviders.types` | PRs 3 and 4, other keys | Small |
| `backend/go.mod`, `go.sum` | A new dependency | PR 6 runs `go mod tidy` in `plugins/powerdns` | None if run after #2518 |
| `docs/reports/qa_report.md` | Rewritten | Rewritten by every PR | Certain. Keep the newer report |

## 4. Technical specifications

### 4.1 PR 1: internal names get a local certificate (#2523)

Internal names are `localhost` and names ending in `.localhost`, `.local`, `.internal` or `.home.arpa` (`hasInternalSuffix`), and the internal wildcards (`isInternalWildcard`).

- `planCertificates` removes them from the DNS-01 and HTTP-01 names before it builds any policy. Caddy's local authority issues for a managed name that no policy lists, as it already does for internal wildcards.
- Use one predicate for `splitWildcards`, the left-out names and the new filter, so the rule exists once. Keep `groupTLSNames` as it is: `planInternalCertificates` needs every name.
- **A DNS provider left with no names gets no policy and no issue.** A policy with an empty subject list applies to every name.
- **The subjectless fallback must not catch internal names.** When a host list has only internal names, the fallback policy is still built. Caddy then adds its own local policy for those names, ahead of the fallback. A contract case must prove this against the bundled binary, not only the generated JSON.
- Names without one of these endings, such as `nas` or `nas.lan`, do not change. Caddy treats them as public.

Contract cases, each accepted by Caddy and each checking which issuer the name gets:

| Hosts | With email | Without email |
| --- | --- | --- |
| One internal name only | Local | Local |
| An internal and a public name, HTTP-01 | Local, and ACME for the public name | Local, public name as today |
| An internal and a public name on a host with a DNS provider | Local, and DNS-01 for the public name | Local, public name as today |
| Only internal names on a host with a DNS provider | Local, no DNS-01 policy | Local |

`caddy validate` does not show which issuer a name gets. The check therefore runs Caddy with the config, without network access, and reads which certificate it stores for the internal name.

### 4.2 PR 2: ZeroSSL through its ACME service (F1)

- Replace the `zerossl` module with a second `acme` issuer whose `ca` is `https://acme.zerossl.com/v2/DV90`. Caddy creates the ZeroSSL account from the email, as its own default issuers do.
- `buildACMEIssuer` takes the CA URL (empty means Let's Encrypt production) in place of the staging flag. Delete `buildZeroSSLIssuer` and `cname_validation`: DNS-01 uses `challenges.dns` for both authorities.
- `issuerSettings.buildIssuers`: "Auto" with staging on (`CHARON_ACME_STAGING`) returns the staging issuer only. The fallback now works, so a test system would otherwise get real ZeroSSL certificates.
- `stored_certificates.go`: `zeroSSLFolder` becomes `acme.zerossl.com-v2-dv90`. The folder is **lowercase**, although the URL is not: CertMagic's `KeyBuilder.Safe` lowercases every storage key. With the wrong case, Charon would not find a stored wildcard on Linux and would stop serving it.
- `issuerFolders` must return exactly the authorities `buildIssuers` uses.
- The tests write the folder name as a literal. They must not use the constant or derive it from the URL. The contract test stores its certificate under the same literal (`storeContractCertificate`).
- No API, database or interface change.

### 4.3 PR 3: certificate authority settings (#2500, #2503, #2504, F3, F5)

**Without an email.** `planCertificates` builds policies whether or not an email is set. Delete `issueNoEmail` and the two early exits. Leave `email` out of the issuer when it is empty. The internal names stay out of the policies (4.1), and the PR 1 cases without an email must still pass.

| Setting | Today, no email | After, no email |
| --- | --- | --- |
| Auto | Let's Encrypt production | Same |
| Let's Encrypt (Prod) | Let's Encrypt production | Same |
| Let's Encrypt (Staging), or `CHARON_ACME_STAGING=true` with no choice saved | Let's Encrypt production | **Staging: browsers warn** |
| ZeroSSL | Let's Encrypt production | Same, because ZeroSSL needs an email. Logged, and shown next to the setting |

DNS providers also start to work without an email. `issuerFolders` follows the same table. Log one warning per apply when ZeroSSL is selected without an email, and one at startup when staging applies without an email.

**Setting the email.** It goes in Settings > System, directly under "SSL Provider".

- Setting key `caddy.acme_email`, through the existing `POST /api/v1/settings` and `PATCH /api/v1/config`. No new endpoint.

| Sent | Result |
| --- | --- |
| A first address, or a different one | Saved and applied. Caddy registers a new account at the next request for a certificate |
| Empty, none saved | Nothing changes |
| Empty, one saved | 400, `error_code: "acme_email_required"`. The text says that the address can be changed but not removed |
| Not one plain address (`net/mail`, no display name), or it contains `{` or `}` | 400, `error_code: "invalid_acme_email"` |

- The value is trimmed first.
- **Why clearing is refused:** it would not take effect. Without an email in the config, CertMagic reuses the address it remembers, or the newest account in its storage (`setEmail`, `mostRecentAccountEmail`). Charon never deletes account files: they hold the account keys.
- **Why braces are refused:** Caddy gives them a special meaning in this field. An address saved earlier, for example by the setup, may contain them. One helper therefore decides whether an address is usable, for the API and for the planner. `buildACMEIssuer` leaves out an address the helper refuses, `buildIssuers` and `issuerFolders` treat it as no email, and each apply logs a warning without the value.
- Helper text: certificate authorities send notices there; use a real address; ZeroSSL needs one; it can be changed later but not removed.
- With ZeroSSL selected and no email, the form shows a warning. With staging selected, it says that browsers will not trust the certificates.

**Saving the page (F5).** "Save" sends one `PATCH /api/v1/config` with only the fields the user changed, in place of five `POST /settings` requests. All of them are saved, or none.

- `caddy.ssl_provider` is sent only when the user changed it. An install that relies on `CHARON_ACME_STAGING` keeps it.
- Compare with the loaded settings, not with the form's defaults. With no saved authority the form shows "Auto", which counts as unchanged. To leave staging, the user selects "Let's Encrypt (Prod)".
- With no changes, no request is sent.
- Add a typed `patchConfig` to `frontend/src/api/settings.ts`. The uptime and feature flag saves stay as they are.

**Applying it (F3).** Four keys change the proxy configuration: `caddy.acme_email`, `caddy.ssl_provider`, `caddy.keepalive_idle`, `caddy.keepalive_count`. Write them like the `security.*` settings (`writeModuleState`, then `applyOrRestore`):

- An unchanged value applies nothing.
- A refused apply restores the old values and answers with `respondProxyApplyFailed`, so the page shows the error. The restore goes straight to the database, so it can also put back "no email".
- `PatchConfig` uses the same key list and applies **once** per request, also when the public URL is in it. The whole batch is restored together. Refresh the browser origin check only after the final values are stored.

**Public IP addresses (#2504).** A public IP on a host that also has names gets a certificate from Caddy's local authority, as hosts with only IP addresses already do. Following the CA setting would not work: Let's Encrypt issues for an IP address only with its short-lived profile, and ZeroSSL's ACME service does not issue for one. Add the owned addresses to the existing internal policy (`ipSubjects` in `config.go`) and remove duplicates. Do not add them to `autoHTTPS.Skip`, which would also change their redirects.

### 4.4 PR 4: merge credential edits (#2508) and test cleanup (#2520)

`PUT /dns-providers/:id` and `PUT /dns-providers/:id/credentials/:cred_id` keep their shape. The meaning of `credentials` changes:

| Sent | Result |
| --- | --- |
| Field missing | The saved value is kept |
| Field with a value | Replaced |
| Optional field as `""` | Removed, so the provider's default applies |
| Required field as `""` | 400, as today |
| No `credentials`, or an empty object | Nothing changes, as today |

One helper in `dns_change.go`, used by both services:

```go
// mergeDNSCredentials returns the saved credentials with the sent changes applied.
func mergeDNSCredentials(provider dnsprovider.ProviderPlugin, saved, sent map[string]string) (map[string]string, error)
```

- **Secrets stay with the account and server they were entered for.** Secret fields are those of type `password` and `textarea`: the Google service account JSON and the script's environment variables are text areas. When a required field that is not a secret changes (server address, key name, account, script path), the request must contain every saved secret field.
  - A new value satisfies the rule.
  - `""` also satisfies it for an optional secret, which is then removed.
  - Otherwise the answer is 400, and the text names the missing fields. This needs no change to the plugin interface.
- Drop saved keys that `IsCredentialPathKey` reserves. Validate the merged set with the existing `validateCredentials`.
- Decrypt, merge and seal inside the write lock, on the row read there, so two edits at once cannot lose a field.
- If the saved set cannot be read, use only the sent fields. A full set must still repair a provider after a lost key.
- When the update turns multi-credential mode off, merge into the credentials in use (`useSavedCredentials`: the catch-all, else the provider's own).
- Errors and audit entries never contain a value.

Form (`DNSCredentialFields`, `DNSProviderForm`, `CredentialManager`):

- Replace the "enter all fields" hint: blank fields keep their saved value.
- When editing, each optional field gets a "Remove saved value" checkbox, which sends `""`. The API does not say which fields are saved, so it is always shown.
- "Test connection" while editing:

| Form | Button |
| --- | --- |
| Nothing typed or marked for removal | Tests the saved provider (`POST /dns-providers/:id/test`). Today this fails with a missing-field error |
| Every field typed or marked for removal | Tests what was entered, as today |
| Anything in between | Disabled, with the hint "Save your changes first, then test the connection". A test of only the typed fields would not test what gets saved |

**Test cleanup (#2520).** In `wildcard-dns01-certificate-save-regression.spec.ts`, the first test saves a wildcard host **through the form** (about line 108). The manager never learns about it, so the provider is still in use at cleanup. The direct POST in the second test (about line 153) must be refused with 400, so it normally creates nothing.

- Add `trackProxyHost(uuid, domain)` to `TestDataManager`.
- First test: read the UUID from the save response and register it.
- Second test: register the host if the POST unexpectedly succeeds, before the assertion fails.
- Leave `CLEANUP_RANK` alone. `dns-provider-crud.spec.ts` already deletes its own hosts.

### 4.5 PR 5: audit attribution (#1468)

- In `services`: `type AuditCaller struct{ Actor, IPAddress, UserAgent string }` and `WithAuditCaller(ctx, AuditCaller) context.Context`, with one typed key. Delete the three `contextKey*` constants and the plain-string fallbacks nothing sets.
- In `handlers/audit_actor.go`: `auditContext(c)` fills it from `auditActor(c)`, `clientaddr.AuditAddr(c)` and the user agent, like the other audit entries (`user:<id>`).
- Use it for every call that writes an audit entry in `dns_provider_handler.go` and `credential_handler.go`. Calls without a request stay `system`.

### 4.6 PR 6: plugins (#2059, F2, #2516)

- `loadedPlugins` stores the path and signature of each type. After the allow-list and signature checks, and before `plugin.Open`:
  - Same path and signature: set the status to `loaded` and return. No second `Init` or `Cleanup`.
  - Same path, other signature: status `error`, "The plugin file changed. Restart Charon to use the new version." Go cannot replace a loaded plugin.
- A file no longer on the allow-list, or with a wrong signature, still reports its error on reload.
- Plugin loading hardening as described in GHSA-497g-57qm-gvp2. It includes a change to `ListPlugins` in `plugin_handler.go`, with a test. The advisory has the details.
- Run `GOWORK=off go mod tidy` in `plugins/powerdns`. Its `go.sum` is git-ignored (`.gitignore:356`), so a fresh clone has none: remove that line and its part of the comment, and commit the file, as for `backend` and `agent`.
- **CI check:** the `plugin-powerdns` make target also runs `GOWORK=off go mod tidy -diff` and `GOWORK=off go build ./...`. `quality-checks.yml` already runs that target on every PR, so no workflow change is needed.

## 5. Implementation plan

Each PR branches from `development`, targets `development`, and passes the full Definition of Done, including `make lint-backend`. No session links in commits or PR texts.

Specs go in first as `test.fixme` and are enabled in the last commit. Dev agents run scoped tests; QA runs the full gates once per PR.

### PR 1: `fix/dns-followups` (this branch)

| Commit | Files | Gate |
| --- | --- | --- |
| 1. `docs: plan the DNS follow-up fixes` | This spec | Markdown lint |
| 2. `fix: give home-network names a local certificate when an ACME email is set` | `caddy/tls_policies.go`, `tls_names.go`, tests, `dns_provider_caddy_config_test.go` | `go test ./internal/caddy/...`, contract test on the built image |
| 3. `docs: explain certificates for home-network names and archive the spec` | `docs/features/ssl-certificates.md`, archived spec | Docs site build |

Tests: every suffix and `localhost`, as HTTP-01 and DNS-01 names; an internal wildcard on a host with a DNS provider; a provider with only internal names gives no policy and no issue, also in multi-credential mode; no policy ever has an empty subject list except the fallback; the contract cases in 4.1.

No E2E spec: test runs use local certificates for every name.

### PR 2: `fix/zerossl-acme` (after PR 1)

| Commit | Files | Gate |
| --- | --- | --- |
| 1. `fix: request ZeroSSL certificates through its ACME service` | `caddy/config.go`, `tls_policies.go`, `stored_certificates.go`, their tests, `dns_provider_caddy_config_test.go` | `go test ./internal/caddy/...`, contract test on the built image |
| 2. `docs: describe the ZeroSSL fallback` | `docs/features/ssl-certificates.md`, `docs/getting-started.md`, `ARCHITECTURE.md` (known issue on the fallback) | Markdown lint, docs site sync |

Tests: issuer shape for each setting, plain and with DNS-01; "Auto" with staging has one issuer; the storage folder of each authority, as a literal. In the contract test, `dnsChallenges` keys by CA instead of module, because both issuers are now `acme`.

**Required before the release that contains this PR:** issue one real certificate from ZeroSSL on a public domain, with "ZeroSSL" selected. Check that the issuer is ZeroSSL and that the file is under `certificates/acme.zerossl.com-v2-dv90/`. Record the result in the PR. CI cannot do this.

### PR 3: `fix/certificate-authority-settings` (after PR 2)

| Commit | Files | Gate |
| --- | --- | --- |
| 1. `test: add pending certificate settings specs` | `tests/settings/certificate-settings.spec.ts` | Spec lists under firefox |
| 2. `fix: honour the certificate authority setting without an ACME email` | `tls_policies.go`, `config.go`, `stored_certificates.go`, tests, contract test | `go test ./internal/caddy/...`, contract test |
| 3. `fix: give public IP addresses on mixed hosts a local certificate` | `tls_policies.go`, `config.go`, tests | Same, and a contract case for a mixed host |
| 4. `fix: check and apply proxy settings when they are saved` | `settings_handler.go`, tests | `go test ./internal/api/handlers -run Setting` |
| 5. `fix: save only the changed system settings, in one request` | `api/settings.ts`, `SystemSettings.tsx`, tests | Vitest, type check |
| 6. `feat: let admins change the ACME email` | `SystemSettings.tsx`, tests, all locales | Vitest, type check |
| 7. `docs: explain the certificate settings` | Specs enabled, docs, `docs/acme-staging.md` | Targeted Playwright (firefox) |

Tests:

- Planner: the table in 4.3 as a table test; a wildcard host with a DNS provider and no email gets a policy; no name is in two policies; an address with braces is left out and counts as no email. The contract test's "no email" situations now expect policies.
- API: each row of the email table; an unchanged setting causes no apply; a refused apply restores every value of the batch; a batch with the public URL applies once.
- Page: one request with only the changed fields; with no saved authority, a change to another field does not send `caddy.ssl_provider`; no request without changes.
- E2E: set and change the address, clearing refused, invalid address, ZeroSSL warning, value kept after a reload.

### PR 4: `fix/dns-credential-edits`

| Commit | Files | Gate |
| --- | --- | --- |
| 1. `test: register hosts saved through the form for E2E cleanup` | `TestDataManager.ts`, `wildcard-dns01-certificate-save-regression.spec.ts` | That spec under firefox, no `dns_provider_in_use` in the log |
| 2. `fix: keep saved DNS credential fields that an edit does not send` | `dns_change.go`, both services, tests | `go test ./internal/services -run 'DNS\|Credential'` |
| 3. `fix: let the DNS forms change one credential field` | Three components, `filledCredentials.ts`, locales, tests | Vitest, type check |
| 4. `docs: explain partial credential edits` | `docs/guides/dns-providers.md`, API docs, `dns-provider-crud.spec.ts` | Targeted Playwright (firefox) |

Tests, for both services: each row of the first table in 4.4; changing only the RFC 2136 port keeps the key and algorithm; changing the server without the secret is refused; changing the script path without the environment variables is refused, and accepted with `""`; changing the webhook address with `""` for the optional secret removes it; an unreadable saved set with a full and with a partial set; turning multi-credential mode off with a partial set; key rotation; undo after a refused apply. Run the merge test over every registered provider, so new ones are covered. Form tests: each row of the "Test connection" table.

### PR 5: `fix/dns-audit-attribution` (after PR 4)

One commit: `fix: record who changed DNS providers in the audit log`. Files: both services, both handlers, `audit_actor.go`, tests.

Tests go through the router: each action, signed in as an admin, stores `user:<id>`, the address and the user agent. One test calls the service without a request and expects `system`.

### PR 6: `fix/dns-plugin-reload`

| Commit | Files | Gate |
| --- | --- | --- |
| 1. `fix: keep a loaded plugin untouched when plugins are reloaded` | `plugin_loader.go`, tests | `go test ./internal/services -run Plugin`, `make plugin-powerdns-smoke` |
| 2. `fix(security): harden plugin loading` | `plugin_loader.go`, `plugin_handler.go`, tests | Same, and `go test ./internal/api/handlers -run Plugin` |
| 3. `chore: tidy the PowerDNS plugin module and check it in CI` | `plugins/powerdns/go.mod`, `go.sum`, `.gitignore`, `Makefile` | `make plugin-powerdns`, `make lint-plugins` |

Tests: two reloads keep `loaded` and run `Init` once and `Cleanup` never; a changed file; the cases listed in the private advisory. For commit 3, check once that `make plugin-powerdns` fails with the old `go.mod`.

### The spec file

`docs/plans/current_spec.md` is committed on PR 1's branch and archived there as `docs/plans/archive/2026-12-27_dns-followups_spec.md`. PRs 2 to 6 work from the archived copy, so they do not compete for `current_spec.md`.

## 6. #1374: more providers, later

Keep the issue open as a tracker. Not in this batch.

- **Correct its lists** (owner action): RFC 2136 is built in, PowerDNS is a plugin, and Tencent Cloud arrives with #2518. Fifteen modules are compiled in without a Charon provider: ovh, gandi, linode, porkbun, netlify, desec, scaleway, duckdns, dnsmadeeasy, namedotcom, namesilo, inwx, loopia, bunny, vercel.
- **First slice, when wanted:** three to five of those fifteen that need only one or two keys. They need no Caddy build change. Suggested: DuckDNS, deSEC, Gandi, Porkbun, Bunny. One `feat` PR, one commit per provider.
- **After that:** one PR per user request.
- **Each provider needs,** as in #2518: field names checked against the module's JSON, validation, a contract row, detection patterns, the type name in all locales, and a guide. A read-only connection test where the API has one.
- Do not add modules that nobody asked for. Each one grows the image and the update work.

## 7. Upgrade notes and rollback

| PR | Who is affected | Release note |
| --- | --- | --- |
| 1 | An ACME email set, and hosts with names such as `nas.local` | These names now get a certificate from Charon's local authority. Browsers warn until its root certificate is trusted. They had no certificate before |
| 2 | "ZeroSSL" selected | Certificates now come from ZeroSSL, after the upgrade restart. Switching on a running system does not reissue at once: hosts keep their Let's Encrypt certificate until Charon restarts or it is due for renewal. ZeroSSL needs an ACME email. Domains with a CAA record must allow `sectigo.com`. From 1 January 2027 a free ZeroSSL account holds 3 certificates in total and no wildcards |
| 2 | "Auto" | If Let's Encrypt fails, Charon now really tries ZeroSSL and registers the ACME email there. ZeroSSL needs an ACME email, and CAA records must allow `sectigo.com`. Installs that set `CHARON_ACME_STAGING` now use staging only, with no ZeroSSL fallback. The free ZeroSSL plan (3 certificates in total, no wildcards, from 1 January 2027) does not cover wildcards or a fourth certificate. To prevent the fallback, select "Let's Encrypt (Prod)" |
| 3 | No ACME email **and** staging selected, in the settings or through `CHARON_ACME_STAGING` | **Certificates switch to untrusted staging ones. Before upgrading, select "Let's Encrypt (Prod)"** |
| 3 | Hosts that mix names and a public IP address | The address gets a local certificate that browsers do not trust. It had no valid certificate before |
| 3 | API clients that write proxy settings | A value Caddy refuses is now an error and is not saved. A saved ACME email can be changed but not cleared |
| 4 | API clients that left out optional fields to remove them | Send `""` instead |
| 5 | None | Old audit entries keep `system` |
| 6 | Plugin loading | See the release note drafted with GHSA-497g-57qm-gvp2 |

The staging case in PR 3 should be rare. The first-run setup has stored an email since 2025-11-19, two days after the project's first commit.

Rollback for each PR is a revert of its merge commit. There are no database changes. After reverting PR 2, issued ZeroSSL certificates stay on disk but are no longer used. Revert PR 3 before PR 2 or PR 1.

## 8. Risks

| Risk | Mitigation |
| --- | --- |
| Changing the authority requests many certificates at once and meets rate limits | Only changed settings do this. Release note |
| ZeroSSL cannot be tested end to end in CI | Contract test for the config, and the required manual certificate before release |
| A Caddy update changes how it treats names without a policy | The contract cases in 4.1 run against the bundled binary |
| Some authorities refuse addresses such as `admin@example.com` | Helper text. After PR 3 the email can be changed |
| The old ACME account stays registered after the email is changed | Stated in the docs. Charon does not delete account files |
| A merged set mixes values of two accounts | The rule on secrets in 4.4 |
| A dependency update in `backend` makes the plugin's `go.mod` out of date, so the new check fails on that PR | Intended. The error shows the difference; run `GOWORK=off go mod tidy` in `plugins/powerdns` and commit it |

## 9. Acceptance criteria

- Internal names get a local certificate with and without an ACME email, on hosts with and without a DNS provider.
- With ZeroSSL selected, the bundled Caddy accepts the config, and it names ZeroSSL's ACME address in every mode.
- One real ZeroSSL certificate has been issued and recorded before the release that contains PR 2.
- The certificate authority follows the table in 4.3 with and without an email.
- An admin can set and change the ACME email. It applies at once, or the page shows why not. Clearing a saved one is refused with a clear reason.
- Saving another system setting does not change `CHARON_ACME_STAGING`'s effect.
- Changing one credential field keeps the others, for providers and zone credentials.
- Audit entries for DNS changes name the signed-in user.
- Reloading plugins twice leaves the status at `loaded`.
- `GOWORK=off go build ./...` passes in `plugins/powerdns`, and CI checks it.
- Every PR passes the Definition of Done.

## 10. Decisions for the owner

All recommendations approved by the user on 2026-12-27, with the spec.

1. **Target of PRs 1 and 2:** `development` (recommended, both bugs are old), or hotfixes to `main`.
2. **#2500 on existing installs:** honour the setting and put the staging case in the release notes (recommended), or add a one-time migration that keeps Let's Encrypt production for them.
3. **"Auto" and ZeroSSL:** make the documented fallback work (recommended), or limit "Auto" to Let's Encrypt.
4. **ZeroSSL check:** which public domain to use, and who runs it. The release waits for it.
5. **Clearing the ACME email:** refuse it with an explanation (recommended), or accept it and state that Caddy keeps using the old address.
6. **F2:** fix it in PR 6 (recommended), or ship it separately.
7. **#1374:** which providers go in the first slice, and when.
