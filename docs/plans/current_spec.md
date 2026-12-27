# Tencent Cloud DNSPod as a Built-in DNS Provider

> **Pending revisions (apply before implementation; they override the text below).**
> Blocked until the fix for #2488 is merged. That PR also takes #2491, #2494 and the
> "invalid credentials: missing required fields" error prefix, and adds the `caddy validate`
> contract test.
>
> - Drop `region` (section 3.7). Keep a test that a stored `region` is never emitted.
> - Sign with `libdns/tencentcloud` `SignRequest`: POST to `/` with no query string,
>   `Content-Type: application/json` exactly, caller sets `X-TC-Version: 2021-03-23`,
>   the body is the exact signed bytes, empty session token. Tests assert these headers.
> - The connection test ignores proxy variables while Caddy honours them, and it proves
>   neither write access nor zone ownership.
> - Also take the supervisor's smaller points: cite the source for
>   `ResourceNotFound.NoDataOfDomain`, cover bare `AuthFailure` and `RequestLimitExceeded`,
>   check `docs/development/plugin-development.md`, and correct the PowerDNS claim in section 4.

**Status:** Draft 1, waiting for supervisor review and user approval
**Type:** `feat`
**Branch:** `feat/tencentcloud-dnspod`, one PR into `development`
**Closes:** #2438 (submitted by a user)
**Related:** #1374 (provider coverage tracker), #1361 (why Caddy modules are compiled in), #2075 (token format check at save)

---

## 1. Introduction

### 1.1 Goal

A user whose domain is hosted on Tencent Cloud DNSPod can choose "Tencent Cloud DNSPod" under DNS Providers, enter an API key pair, test it, and get a wildcard certificate through DNS-01.

### 1.2 Decisions already made by the user

| # | Decision |
| --- | --- |
| U1 | Built-in provider in `backend/pkg/dnsprovider/builtin/`, with `caddy-dns/tencentcloud` compiled into Caddy. No `plugins/dnspod`, no `.so`. |
| U2 | Fields: `secret_id`, `secret_key`, optional `region`. Section 2.3 found a problem with `region`; see open decision Q1. |
| U3 | API 3.0 only. No legacy `dnsapi.cn` tokens. |

### 1.3 Open decisions for the user

| # | Question | Recommendation |
| --- | --- | --- |
| Q1 | Keep the `region` field? The pinned library signs every request for the default host but sends it to the regional host. Tencent's documentation says that is a signature error, and also says this API needs no region. | **Drop it.** The field has no benefit for DNSPod and very likely breaks issuance for anyone who fills it in. The spec below still includes it, as decided in U2. Section 3.7 lists exactly what to remove. |
| Q2 | Seven of the ten existing built-in providers produce a config that Caddy refuses (section 6, F1). Fix that first in its own PR? | **Yes.** It is high severity, and CLAUDE.md puts high findings first. That PR also creates the contract test this feature needs. |
| Q3 | How should "Test Connection" sign its read-only call? | **Use `SignRequest` from `libdns/tencentcloud`** instead of the Tencent SDK named in the issue (section 3.3). |

---

## 2. Research Findings

"Verified" means it was run or read directly on 2026-12-27.

### 2.1 How a built-in provider works

1. `builtin/init.go` registers each provider in `dnsprovider.Global()`. `cmd/api/main.go:33` imports the package.
2. `GET /api/v1/dns-providers/types` lists the registry, so the form draws a new provider's fields without frontend logic.
3. `dns_provider_service.go` calls `ValidateCredentials` on create, on update when credentials are sent, and on test. Zone credentials in `credential_service.go` do the same.
4. The credential map is stored encrypted (`encryptSecret`) with a key version. Responses carry only `has_credentials`.
5. `caddy/manager.go` decrypts the map and `caddy/config.go` calls `BuildCaddyConfig`. The result goes under `challenges.dns.provider` for ACME and `cname_validation.provider` for ZeroSSL.
6. If Caddy refuses the result, the whole config rolls back and the user's save fails.

Existing `TestCredentials` implementations in `builtin/` only repeat the validation. None makes a network call. The PowerDNS plugin does make one, through `backend/pkg/safehttp`.

`config.go` uses the provider's `PropagationTimeout()`, not the value saved by the user (finding F3).

### 2.2 The Caddy module: verified

| Claim | Result |
| --- | --- |
| Latest is `caddy-dns/tencentcloud` v0.4.3 with `libdns/tencentcloud` v1.4.3 | **Confirmed.** Both MIT, not archived. |
| It builds with the forced `libdns/libdns` v1.1.1 | **Confirmed.** `xcaddy build` of Caddy 2.11.9 with the 27 existing DNS modules, the two forced `libdns` pins and this module succeeds. The Dockerfile's later patch stage was not part of that build, so section 5 repeats the check on the real image. |
| README keys `secret_id` / `secret_key` fail | **Confirmed.** `caddy validate` returns `json: unknown field "secret_id"`. Upstream issue 28 reports the same. |
| `SecretId` / `SecretKey` / `Region` work | **Confirmed**, for both the ACME and ZeroSSL shapes. |
| Caddy catches missing keys | **No.** An empty provider object is "Valid configuration", so Charon must check. |

### 2.3 The region field

`Region` is placed in the host name without any check: `"https://dnspod." + Region + ".tencentcloudapi.com"`.

- **Injection, confirmed.** With `Region` set to `x.evil.example/?`, a capturing transport showed the signed request going to `dnspod.x.evil.example`. The signature is made for the real host, so whoever receives it could replay it against Tencent while it is still fresh.
- **Wrong signature, confirmed in code.** `SignRequest` always signs `host:dnspod.tencentcloudapi.com`. With `ap-guangzhou`, the wire host was `dnspod.ap-guangzhou.tencentcloudapi.com` and the signed host was still the default.
- **Effect at Tencent, not confirmed.** The signature documentation says signed headers must match the sent ones or a signature error is returned. A probe with a made-up key only returns `AuthFailure.SecretIdNotFound`, so proof needs a real account.
- **Not needed.** Tencent's page for `DescribeDomainList` says the Region parameter does not need to be passed. In the official SDK, a region is only a header.

### 2.4 Record handling and DNS-01

Tested by running the real library against a fake DNSPod transport.

| Topic | Result |
| --- | --- |
| Apex plus wildcard (two TXT values, one name) | Works. `AppendRecords` creates a second record. |
| Cleanup | Works. `DeleteRecords` matches on value, so deleting B leaves A. |
| TTL | Works. The field is omitted when unset, so the API applies its default of 600. |
| `SetRecords` | Overwrites the first record of the same name. DNS-01 does not call it. |
| `GetRecords` with SVCB records | Fails (upstream issue 15). DNS-01 does not call it. |
| Error reporting | **Poor.** API errors arrive with HTTP 200 and the library ignores the error body. A wrong key shows as `returned value is not valid` on create and `record not found` on delete. |
| Failed cleanup | Leaves a stale TXT record. Harmless to later issuance, which uses a new value. |
| Record line | Hard-coded to `默认`. Acceptance on the international site is unconfirmed; ask the reporter. |
| Zone | The domain sent is the zone Caddy finds by SOA lookup. A split-horizon resolver can break that lookup, as for any provider. |

The poor error reporting is the main reason for a real connection test.

### 2.5 Everything that lists provider types

| Place | Change |
| --- | --- |
| `backend/pkg/dnsprovider/builtin/init.go` | Register |
| `backend/pkg/dnsprovider/builtin/builtin_test.go` (`TestProviderRegistration`) | Add to list |
| `backend/internal/api/handlers/dns_provider_handler_test.go:705` | Add to expected types |
| `backend/internal/services/dns_provider_service_test.go:780` | Add a credentials row. **Not** in the list at `:1170`: that test calls `TestCredentials`, which would contact Tencent from a unit test |
| `backend/internal/services/dns_detection_service.go` | Nameserver patterns |
| `backend/internal/services/dns_detection_service_test.go:380` | Add to completeness list |
| `frontend/src/api/dnsProviders.ts` | `DNSProviderType` union |
| `frontend/src/data/dnsProviderSchemas.ts` | Fallback schema; the `Record` type makes this compulsory |
| `frontend/src/locales/*/translation.json` (28 files) | `dnsProviders.types.tencentcloud` |
| `frontend/src/components/DNSProviderCard.tsx` | No change; unknown types use the globe icon |
| `tests/fixtures/dns-providers.ts` | `mockProviderTypes` and `DnsProviderType` |
| `Dockerfile` | Version ARG, stage ARG, `--with` line, "27" becomes "28", built-in count 10 becomes 11, final-stage module check |
| `scripts/toolchain-key.sh` | Add the ARG to `arg_re`; "27" becomes "28"; `SCHEMA_VERSION` 9 with a rev-9 note |
| `renovate.json` (repository root) | Custom manager. The `toolchain` package rule already covers it |
| `ARCHITECTURE.md` (toolchain section, line 1663) | "27" becomes "28" |

`.gitignore`, `.dockerignore` and `.codecov.yml` need no change. There is no model or migration change.

---

## 3. Technical Specification

### 3.1 Requirements

| ID | Requirement |
| --- | --- |
| R1 | WHEN an administrator opens Add Provider, THE SYSTEM SHALL offer "Tencent Cloud DNSPod". |
| R2 | WHEN credentials are saved without `secret_id` or `secret_key`, THE SYSTEM SHALL refuse and name the field. |
| R3 | WHEN a key contains anything but letters, digits, `-` or `_`, THE SYSTEM SHALL refuse without echoing the value. |
| R4 | WHEN `region` is set and does not match the region pattern, THE SYSTEM SHALL refuse. |
| R5 | IF a stored `region` is invalid when the Caddy config is built, THEN THE SYSTEM SHALL leave it out and log a warning without the value. |
| R6 | WHEN the connection is tested, THE SYSTEM SHALL make one signed, read-only API 3.0 request and report a clear result. |
| R7 | THE SYSTEM SHALL never put a key, a signature or the upstream message text in an error, log or audit entry. |
| R8 | WHEN a host uses this provider, THE generated config SHALL load in the Caddy binary shipped in the image. |

### 3.2 Provider: `backend/pkg/dnsprovider/builtin/tencentcloud.go`

```go
type TencentCloudProvider struct{}

func (p *TencentCloudProvider) Type() string // "tencentcloud", the Caddy module name
```

| Method | Behaviour |
| --- | --- |
| `Metadata` | Name `Tencent Cloud DNSPod`; documentation URL `https://www.tencentcloud.com/document/product/1157`; built-in |
| `RequiredCredentialFields` | `secret_id` (text), `secret_key` (password). The hint says these are Tencent Cloud API keys, **not a DNSPod Token**, a mix-up reported upstream |
| `OptionalCredentialFields` | `region` (text), hint "Leave empty unless Tencent support told you to set it" |
| `SupportsMultiCredential` | `false`, like the other built-ins |
| `BuildCaddyConfigForZone` | Calls `BuildCaddyConfig` |
| `PropagationTimeout` / `PollingInterval` | 180 s / 5 s. The first is an upper limit, not a wait |

**Validation**

| Field | Rule |
| --- | --- |
| `secret_id`, `secret_key` | Required, `^[A-Za-z0-9_-]{1,128}$` |
| `region` | Empty, or at most 32 characters matching `^[a-z]{2}(-[a-z0-9]{1,20}){1,3}$` |

The key rule also blocks Caddy placeholders such as `{env.NAME}`, which this module would expand and send to Tencent. The region rule allows no dot, slash, colon or `@`, so the host always stays one label under `tencentcloudapi.com`. A fixed list of regions is avoided because it goes stale.

**Caddy config**

```json
{ "name": "tencentcloud", "SecretId": "...", "SecretKey": "...", "Region": "ap-guangzhou" }
```

`Region` is present only when non-empty and valid. The build path needs its own check because `BuildCaddyConfig` also receives values that never passed the current rule: a restored backup, a direct database edit, or a row saved before a rule change. The method cannot return an error, so it falls back to the default host, which is the safe choice. A code comment must explain the capitalised keys, because the upstream README contradicts them.

### 3.3 Connection test

**Why a real call here when the others make none:** the module hides authentication errors, so without this the first sign of a wrong key is a failed certificate with a misleading message.

| Option | Cost | Verdict |
| --- | --- | --- |
| Official Tencent SDK (`common` and `dnspod`) | Two modules, a client for the entire DNSPod API, more than 1,300 published versions (steady Renovate PRs) | Not worth it for one call |
| Hand-written TC3 signing | No dependency, but our own security-sensitive code | Rejected: CLAUDE.md prefers existing packages |
| **`SignRequest` from `github.com/libdns/tencentcloud` v1.4.3** | One small package plus `libdns/libdns` | **Recommended.** Same signing code Caddy will use, so the test predicts issuance |

The backend pin is separate from the Dockerfile's transitive one. Drift is harmless because they are separate binaries.

**Request:** `POST` to `/` on the host the module would use, action `DescribeDomainList`, version `2021-03-23`, body `{"Limit":1}`.

- Client: `safehttp.NewClient(safehttp.PublicHTTPSOnly(), 10*time.Second)`, with redirects not followed.
- Read at most 1 MiB of the body.
- Structure it like the PowerDNS plugin: `TestCredentials` builds the client and calls an unexported `probe(ctx, client, endpoint, creds)`, so tests can use `httptest`.

| Response | Result |
| --- | --- |
| No `Error`, or `ResourceNotFound.NoDataOfDomain` | Success |
| `AuthFailure.SecretIdNotFound` | "Tencent Cloud does not recognise this SecretId." |
| `AuthFailure.SignatureFailure` | "The SecretKey does not match." With a region set, add "or the Region is not supported; clear it and try again" |
| `AuthFailure.SignatureExpire` | "The clock on this server is wrong." |
| `UnauthorizedOperation*`, `AuthFailure.UnauthorizedOperation`, `OperationDenied.AccessDenied` | "The key is valid but is not allowed to list domains. Add `dnspod:DescribeDomainList` to its policy." |
| Other error code | "Tencent Cloud refused the request (`<Code>`)." Show the code only if it matches `^[A-Za-z0-9.]{1,80}$` |
| Network failure, non-200 or invalid JSON | A generic message without the response body |

The test does not prove write access, and the documentation must say so. It never blocks saving.

### 3.4 Encryption and redaction

No new code is needed. The map is encrypted at rest as one value. `caddy/admin_error_secrets.go` treats every string in a `provider` object except `name` as a credential, whatever the key's case, so the capitalised keys are covered. Add a test that proves it for `SecretId` and `SecretKey` in both the ACME and ZeroSSL shapes; confirm in particular that a key without an underscore is caught under `cname_validation`. Config snapshots hold the keys in the same way as for every other provider.

### 3.5 Nameserver detection

Add these patterns, all mapping to `tencentcloud`: `dnspod.net`, `dnsv2.com`, `dnsv3.com`, `dnsv4.com`, `dnsv5.com`. Lookups today show `dnspod.cn` on `ns3.dnsv5.com`, and hosts such as `f1g1ns1.dnspod.net` resolve.

### 3.6 Dockerfile

```dockerfile
# renovate: datasource=go depName=github.com/caddy-dns/tencentcloud
ARG CADDY_DNS_TENCENTCLOUD_VERSION=0.4.3
```

Redeclare the ARG in `caddy-inline` and add `--with github.com/caddy-dns/tencentcloud@v${CADDY_DNS_TENCENTCLOUD_VERSION}`. Add `dns.providers.tencentcloud` to the final stage's `list-modules` check so that a stale toolchain image fails the build. No forced `libdns` pin is needed.

This changes the toolchain key. On a same-repository PR, `toolchain-image.yml` builds the image and a bot pushes the new `CHARON_TOOLCHAIN_TAG` and `CHARON_TOOLCHAIN_DIGEST` to the branch. **Do not edit those two by hand**, and pull before pushing again. Checks that use the pinned image stay red until the bot commit lands.

### 3.7 If Q1 is answered "drop region"

Remove R4, R5, the optional field, the region rule, `Region` from the config and fallback schema, the region wording in the test messages, and their tests. `BuildCaddyConfig` then never emits `Region`, even if one is stored. Offer in the issue comment to add it when there is a need and the library signs the right host.

### 3.8 Frontend

Add the union member, the fallback schema (same names and types as the backend) and the locale key. The product name stays "Tencent Cloud DNSPod" in every language; `zh` may use "腾讯云 DNSPod". There is no new component.

---

## 4. Approaches

| | A: built-in (**chosen by the user**) | B: `plugins/dnspod` as requested |
| --- | --- | --- |
| Appears in the form | Yes | Only after the user installs a file |
| Certificates work | Yes | No, unless the Caddy module is also compiled in |
| Delivery | In the image | The image ships no plugins, so the user must build a `.so` that matches the exact Go version and dependencies |
| Upkeep | One file, one Renovate pin | Separate module, Makefile target, smoke test, README |

A plugin only supplies the form and the config. The DNS work happens inside Caddy, which needs the module compiled in either way. The PowerDNS plugin works only because its Caddy module is already in the image.

**Comment for the issue (draft, not posted):**

> Thanks for the detailed request. We are adding Tencent Cloud DNSPod as a built-in provider instead of a plugin. A plugin only adds the form in Charon. The DNS changes are made by Caddy, which needs its own Tencent Cloud module compiled in, so a plugin alone would not get you a certificate. Built in, there is nothing extra to install.
>
> It uses API 3.0 with a SecretId and SecretKey, not a DNSPod Token.
>
> We don't have a Tencent Cloud account to test with. Would you be willing to try a test build and issue one wildcard certificate, ideally from the Let's Encrypt staging server? Please also tell us whether your account is on cloud.tencent.com or tencentcloud.com, and whether you need the region setting. Please never post your keys here.

Adjust the last question to match the answer to Q1.

---

## 5. Implementation Plan

### 5.1 Tests

**Playwright, Firefox only.** Extend `tests/dns-provider-types.spec.ts`:

1. The types API includes `tencentcloud` with the expected fields and `required` flags.
2. Choosing "Tencent Cloud DNSPod" shows SecretId and a masked SecretKey.
3. Saving a bad value shows the refusal and creates nothing.

Do not press Test Connection against the real service. Mock that response if the UI state is checked.

A wildcard host save is **not** useful proof here: with `CHARON_ENV=e2e`, `config.go` swaps in the internal issuer and never builds the provider config. The contract test below covers it.

**Backend unit tests:** `tencentcloud_test.go`

| Area | Cases |
| --- | --- |
| Validation | Missing keys; space, newline, `{env.X}`; region accepted: `ap-guangzhou`, `na-siliconvalley`, `ap-shanghai-fsi`; region refused: `x.evil.example/?`, `a@b`, `ap-guangzhou.`, `AP-GUANGZHOU`, trailing newline, 33 characters. Errors never contain the value |
| Config | Exact map with and without region; an invalid stored region is left out |
| Probe | Every row of the table in 3.3, plus a redirect, an oversized body and a timeout. Assert the signed action, version and body |

Add the list changes from 2.5 and the redaction test from 3.4.

**Frontend unit tests:** the form shows the fields from the fallback schema and submits `provider_type: 'tencentcloud'`; one locale test uses the shared `missingLocaleKeys` helper.

**Contract test (required gate):** `backend/integration/dns_provider_caddy_config_test.go`, build tag `integration`.

1. For each provider row, call `caddy.GenerateConfig` for a wildcard host, with both issuers.
2. Run `caddy validate` from the built image with no network (`docker run --network none --entrypoint caddy`).
3. Expect success.

`caddy validate` provisions the module, so it catches unknown modules and unknown fields without contacting Tencent or a certificate authority. Run it from `integration-tests.yml`, which already builds the image, and from `scripts/integration-test-all.sh`. If the PR for F1 lands first, it owns this file and this PR only adds a row.

### 5.2 Real issuance

We have no Tencent account, so this cannot be a merge gate.

1. Ask the reporter, using the comment in section 4, to test the PR or nightly image against staging.
2. Ask for an apex and wildcard host on one domain, then confirmation that the certificate was issued and that no `_acme-challenge` records remain.
3. If there is no reply, merge on the automated gates. The PR description says live issuance is unconfirmed, and #2438 stays open until someone confirms it.

If the user prefers to close the issue at merge, use `Closes #2438` in the PR; otherwise use `Refs #2438`.

### 5.3 Documentation

| File | Change |
| --- | --- |
| `docs/guides/dns-providers/tencent-cloud-dnspod.md` (new) | Setup guide: API key versus DNSPod Token, sub-user, policy, form, test, troubleshooting |
| `docs-site/zensical.toml` | Add the page to "DNS provider setup"; the sync fails without it. No `docs-manifest.json` change, because `guides` is already listed |
| `docs/guides/dns-providers.md` | "These 10 providers" becomes 11, with a table row |
| `docs/features.md`, `docs/features/dns-challenge.md` | Add the provider |
| `docs/features/dns-auto-detection.md`, `docs/features/dns-autodetection.md`, `docs/api/DNS_DETECTION_API.md` | Patterns; the API example's `total` goes from 12 to 17 |
| `ARCHITECTURE.md` | Module count |

The guide's policy allows `dnspod:DescribeDomainList`, `dnspod:DescribeRecordList`, `dnspod:CreateRecord` and `dnspod:DeleteRecord`. The first is only for the connection test.

After the merge, the main session updates #1374: compiled 28, supported 11, and `tencentcloud` removed from the "not compiled" list. `dnspod` stays there because it is the legacy token module.

### 5.4 Complexity

| Part | Size |
| --- | --- |
| Provider and connection test | Medium |
| Dockerfile, toolchain key, Renovate | Small, with a slow image build |
| Contract test | Medium, or small after F1 |
| Frontend, locales, documentation | Small |

---

## 6. Priorities & Ordering

### 6.1 Findings outside this issue

These have not been filed. The orchestrating session decides and files them.

| # | Severity | Finding | Evidence and suggested approach |
| --- | --- | --- | --- |
| F1 | **High** | Seven of ten built-in providers build a config that Caddy refuses, so saving a wildcard host with them fails and rolls back: DigitalOcean, Google Cloud DNS, Azure, Namecheap, GoDaddy, Vultr, DNSimple. Cloudflare fails too when the optional Zone ID is set. | `caddy validate` on each `BuildCaddyConfig` shape returns `unknown field`. Names Caddy accepted: DigitalOcean `auth_token`, Azure `resource_group_name`, Namecheap `user`, GoDaddy `api_token`, Vultr `api_token`, DNSimple `api_access_token`, Google `gcp_project`. Google needs design work, because the module rejects inline service account JSON. The custom RFC 2136 provider also uses different names from the module and needs checking. Own PR, with the contract test from 5.1 |
| F2 | Medium | The #1361 regression spec cannot fail under `CHARON_ENV=e2e`, the setting in `docker-compose.playwright-local.yml`, because no provider config is built. | `caddy/config.go`, `isE2E` branch. The contract test closes the gap |
| F3 | Medium | The propagation timeout and polling interval users save are ignored. | `caddy/config.go:311` and `:355` use the provider's default |
| F4 | Low | Zone credential handlers compare with `==`, but the service wraps `ErrInvalidCredentials`, so a validation error returns 500 with a generic message. | `credential_handler.go:119` and `:182`; use `errors.Is` |
| F5 | Low | Fallback schemas use wrong field names (DigitalOcean, Hetzner, DNSimple, Google). | `frontend/src/data/dnsProviderSchemas.ts`; used only when the types request fails |
| F6 | Low | Documentation lists Linode, OVH and NS1 as fully working, but Charon does not offer them. | `docs/features/dns-challenge.md:110` |
| F7 | Low, upstream | `libdns/tencentcloud` signs the wrong host when a region is set, does not check the region and hides API errors. | Report to `libdns/tencentcloud`. No Charon release uses this module yet |

### 6.2 Order

1. **F1**, as its own PR. #2438 is user-submitted and normally comes first, but a high finding takes priority. Existing users of seven providers cannot get wildcard certificates.
2. **#2438**, this spec. Work can start in parallel only on files F1 does not touch.
3. F2 closes with the contract test. F3 to F6 are scheduled afterwards. F7 is reported upstream.

---

## 7. Commit Slicing Strategy

**Decision:** one PR into `development`, with ordered commits.

| # | Example message | Scope | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `docs: plan Tencent Cloud DNSPod support` | This spec and the archived #2439 spec | none | Markdown lint |
| 2 | `test: add specs for the Tencent Cloud DNSPod provider` | Playwright cases as `test.fixme`, fixtures | none | Spec parses; TypeScript passes |
| 3 | `chore: compile the Tencent Cloud DNS module into Caddy` | `Dockerfile`, `toolchain-key.sh`, `renovate.json`, `ARCHITECTURE.md` | none | `bats scripts/tests/toolchain-key.bats`; the inline Caddy build succeeds; `list-modules` shows the module |
| 4 | `feat: add Tencent Cloud DNSPod as a DNS provider` | Provider, connection test, registration, detection, backend tests, `go.mod`, contract test or row | 3 | Scoped Go tests; the contract test passes on an image from commit 3 |
| 5 | `feat: show Tencent Cloud DNSPod in the DNS provider form` | Union, schema, locales, frontend tests | 4 | Scoped Vitest; type check |
| 6 | `docs: explain how to set up Tencent Cloud DNSPod` | Enable the specs, documentation, navigation | 4, 5 | Targeted Playwright in Firefox; `sync-docs.sh` and `zensical build --strict` |

The bot's toolchain pin commit lands after commit 3 is pushed.

To build locally before the toolchain image exists, use `make build-offline`.

**Rollback:** revert the whole PR and let the bot restore the toolchain pin. There is no migration. Saved DNSPod providers would then have an unknown type, and Charon skips their certificate policy with a warning; delete them or restore the feature.

**If the module fails in the real image build:** stop and report. Do not drop another provider or change the `libdns` pin to make it fit.

---

## 8. The #2439 Spec and Merge Safety

This file replaced the spec for #2439 (PR #2481). At the user's request, that spec was moved with `git mv` to `docs/plans/archive/2026-12-27_described-notification-providers_spec.md`, the path PR #2481 also uses. The PR's copy differs in a few lines that record what was built, and it is the final version.

The outcomes below were computed with `git merge-tree`, using placeholder text for the new spec.

| State of this branch when it meets PR #2481's changes | Result |
| --- | --- |
| This spec is still `current_spec.md` | **Conflict** on the archive path |
| As above, but with the PR's exact text copied into the archive | No conflict, but **the archive file is silently damaged**. Do not copy the PR's version in |
| This spec is archived too (the normal end state) | Clean in both directions, and the PR's version is kept |
| The old spec was not archived here | Conflict (rename/delete) |

**Rules**

1. Leave the archived #2439 spec exactly as it is on this branch.
2. Archive this spec to `docs/plans/archive/YYYY-MM-DD_tencentcloud-dnspod_spec.md` before the PR merges.
3. If `development` must be merged in earlier and already contains #2481, resolve the conflict by taking the archive file from `development` and keeping this branch's `current_spec.md`. Then check that the archive file starts with `# Notification Providers Drawn From Hermes Descriptions` and that `git diff origin/development -- <archive path>` is empty.

---

## 9. Risks

| Risk | Handling |
| --- | --- |
| Live issuance is unproven | Section 5.2 |
| A region breaks issuance | Q1; otherwise the connection test uses the same host and signing code, and tells the user to clear it |
| A crafted region redirects signed requests | Checked at save and again when the config is built |
| Upstream renames its JSON fields, for example to match its README | The contract test fails on the Renovate PR |
| Users enter a DNSPod Token | Field hint, guide and a clear test message |
| Wrong key found only at issuance | The connection test |
| The international site rejects the record line | Ask the reporter; if confirmed, fix it upstream |

---

## 10. Acceptance Criteria

- [ ] Every requirement in 3.1 has a passing test, subject to Q1.
- [ ] The shipped Caddy binary lists `dns.providers.tencentcloud`, and the contract test passes for ACME and ZeroSSL.
- [ ] No key, signature or upstream message appears in errors, logs or audit entries.
- [ ] Provider lists in 2.5 and documentation in 5.3 are updated.
- [ ] The reporter has been asked to test, and the PR states whether live issuance is confirmed.

**Definition of Done (CLAUDE.md), run once by `qa-security`:**

- [ ] `npx playwright test tests/dns-provider-types.spec.ts --project=firefox`
- [ ] GORM scan: not triggered, because no model, query or migration changes
- [ ] `bash scripts/local-patch-report.sh`, with both report files produced and new lines covered
- [ ] CodeQL Go and JS, and Trivy, because this is a `feat`; zero high or critical. Review scan results for the two new Go modules and the new Caddy module
- [ ] `lefthook run pre-commit`, then `make lint-backend` after the last edit
- [ ] Backend and frontend coverage at least 85%, all tests passing
- [ ] `npm run type-check`; backend and frontend builds
- [ ] No debug output; this spec archived before merge
