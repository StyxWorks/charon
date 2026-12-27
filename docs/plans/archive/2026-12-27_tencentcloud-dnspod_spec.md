# Tencent Cloud DNSPod as a Built-in DNS Provider

**Status:** Rev 2, ready for supervisor review, then user approval
**Type:** `feat`
**Branch:** `feat/tencentcloud-dnspod`, one PR into `development`
**Issue:** #2438 (submitted by a user, `@peyoot` on GitHub, called "the reporter" below)
**Depends on:** PR #2512 (DNS provider configuration fixes, not merged yet)
**Related:** #1374 (provider coverage tracker), #1361 (why Caddy modules are compiled in)

---

## 1. Introduction

### 1.1 Goal

A user whose domain is hosted on Tencent Cloud DNSPod can choose "Tencent Cloud DNSPod" under DNS Providers, enter an API key pair, test it, and get a wildcard certificate through DNS-01.

### 1.2 Settled decisions

| # | Decision |
| --- | --- |
| U1 | Built-in provider in `backend/pkg/dnsprovider/builtin/`, with `caddy-dns/tencentcloud` compiled into Caddy. No `plugins/dnspod`, no `.so` |
| U2 | Two fields only: `secret_id` and `secret_key`. No region field, and a stored `region` is never sent to Caddy (2.3) |
| U3 | API 3.0 only. No legacy `dnsapi.cn` tokens |
| U4 | Test Connection makes a real, read-only call through `safehttp`, signed with `SignRequest` from `libdns/tencentcloud` |

### 1.3 Branch order

The branch is stacked on `fix/dns-provider-caddy-config`, tip `2905ab53f`. Implementation can start there, but:

1. **Do not open the PR until #2512 is merged.** Before that, the PR would show the fix's commits too.
2. If #2512 gets more commits first, rebase this branch onto the new tip and note that tip.
3. After #2512 merges, and before the PR is opened, replay only this branch's commits:

   ```bash
   git fetch origin
   git rebase --onto origin/development <fix tip> feat/tencentcloud-dnspod
   ```

   `<fix tip>` is the fix commit this branch sits on at that moment (`2905ab53f` today).
4. Check that `git log origin/development..HEAD` lists only this feature's commits. If the toolchain pin conflicts, take `development`'s two pin lines.
5. Run the Definition of Done (section 8) **after** the rebase.

---

## 2. Research Findings

Library, Caddy and API behaviour was run or read on 2026-12-27.

### 2.1 What PR #2512 already provides

| In the tree now | Effect on this feature |
| --- | --- |
| `builtin/credentials.go`: `credential()` trims a value, `requireCredentials()` names the missing field | Use both. Pasted whitespace is not an error |
| `buildDNSChallenge` (`caddy/tls_policies.go`) calls `ValidateCredentials` when it builds the config | A bad stored key leaves only this provider out, with the reason in `config_issue`. `BuildCaddyConfig` needs no second check |
| `dnsprovider.AutomationReporter` | Optional, and a provider without it is taken to support automation. **Do not implement it** |
| `services.ErrInvalidCredentials` wraps the provider's message; the form shows it | Validation messages reach the user as written, so they must be clear and hold no values |
| Contract test `backend/integration/dns_provider_caddy_config_test.go`, CI job `dns-provider-config` | Fails for a registered provider without a row, so the row goes in the same commit as the provider |
| `DNSCredentialFields` draws fields from the types API; the fallback schemas are deleted | No form code and no schema entry |
| `codecov.yml` no longer ignores `builtin/` | The new file counts for patch coverage |
| Propagation timeout is honoured; `PollingInterval()` is unused | The timeout is the real default for new rows |

### 2.2 The Caddy module

`caddy-dns/tencentcloud` v0.4.3 with `libdns/tencentcloud` v1.4.3, both MIT and maintained.

| Topic | Result |
| --- | --- |
| Builds with the 27 existing DNS modules and forced `libdns/libdns` v1.1.1 | Yes, with plain `xcaddy`. The Dockerfile's later patch stage was not part of that build, so commit 3 repeats it on the real image |
| JSON keys | `SecretId` and `SecretKey`. The README's `secret_id` and `secret_key` are for the Caddyfile only; in JSON, Caddy answers `unknown field` |
| Missing keys | Caddy accepts an empty provider, so Charon must check |
| Placeholders | The module expands `{env.NAME}` in both keys |
| Two TXT values on one name (apex plus wildcard) | Works, and cleanup deletes by value |
| Errors | **Poor.** API errors arrive with HTTP 200 and the library ignores them. A wrong key shows as `returned value is not valid` |
| Record line | Hard-coded to `默认` ("default"). Acceptance by the international site is unconfirmed; ask the reporter |

The poor error reporting is the reason for a real connection test.

### 2.3 Why there is no region field

The library puts `Region` into the host name unchecked, but always signs for the default host. A region therefore very likely breaks the signature, and a crafted one (`x.evil.example/?`) sends signed requests to another server. Tencent's page for `DescribeDomainList` says the parameter is not needed.

### 2.4 Tencent's error codes

- The [DNSPod error code page](https://cloud.tencent.com/document/api/1427/56192) is the source for every code in 3.3. It describes `ResourceNotFound.NoDataOfDomain` as "Domain list is empty".
- The official Go SDK (`dnspod/v20210323/client.go`) lists the codes per action. For `DescribeDomainList` it includes bare `AuthFailure`, bare `UnauthorizedOperation`, `OperationDenied.AccessDenied`, `RequestLimitExceeded` and `RequestLimitExceeded.RequestLimitExceeded`. It lists `NoDataOfDomain` only for other actions, so handling it here is a precaution.

---

## 3. Technical Specification

### 3.1 Requirements (EARS)

| ID | Requirement |
| --- | --- |
| R1 | WHEN an administrator opens Add Provider, THE SYSTEM SHALL offer "Tencent Cloud DNSPod" with a SecretId and a masked SecretKey field, both required. |
| R2 | WHEN credentials are saved without `secret_id` or `secret_key`, THE SYSTEM SHALL refuse and name the field. |
| R3 | WHEN a key contains anything but letters, digits, `-` or `_`, THE SYSTEM SHALL refuse and name the field. |
| R4 | IF the stored credentials contain a `region`, THEN THE SYSTEM SHALL NOT send it to Caddy or use it in the connection test. |
| R5 | WHEN the connection is tested, THE SYSTEM SHALL make one signed, read-only API 3.0 request and report a clear result. |
| R6 | THE SYSTEM SHALL never put a submitted value, a signature, or text from Tencent's `Message` in an error, log or audit entry. |
| R7 | WHEN a wildcard host uses this provider, THE generated config SHALL load in the Caddy binary shipped in the image. |

### 3.2 Provider: `backend/pkg/dnsprovider/builtin/tencentcloud.go`

`type TencentCloudProvider struct{}`, registered in `init.go`. `Type()` is `tencentcloud`, the Caddy module name.

| Method | Behaviour |
| --- | --- |
| `Metadata` | Name `Tencent Cloud DNSPod`; documentation URL `https://www.tencentcloud.com/document/product/1157`; built-in |
| `RequiredCredentialFields` | `secret_id` (text, label `SecretId`), `secret_key` (password, label `SecretKey`). The hint says these are Tencent Cloud API keys, not a DNSPod Token |
| `OptionalCredentialFields` | Empty |
| `ValidateCredentials` | `requireCredentials`, then the trimmed value must match `^[A-Za-z0-9_-]{1,128}$`. This also blocks Caddy placeholders |
| `SupportsMultiCredential` | `false`, like the other built-ins. Zone credentials still work |
| `BuildCaddyConfig`, `BuildCaddyConfigForZone` | Below |
| `PropagationTimeout` / `PollingInterval` | 180 s, an upper limit and not a wait / 5 s, unused |

Format message, for either field: `secret_id may contain only letters, digits, hyphens and underscores (up to 128 characters)`.

```json
{ "name": "tencentcloud", "SecretId": "...", "SecretKey": "..." }
```

A code comment explains the capitalised keys, because the upstream README seems to contradict them. The provider reads only the two known fields, so a stored `region` is ignored without extra code.

### 3.3 Connection test

`TestCredentials` validates, builds the client and calls an unexported `probe(ctx, client, creds)`. Tests pass a client with a stub transport, so no test contacts Tencent.

| Part | Value |
| --- | --- |
| Request | `POST https://dnspod.tencentcloudapi.com/`, a constant, no query string |
| Body | `{"Limit":1}`: exactly the bytes that are signed |
| Headers set by the caller | `Content-Type: application/json` exactly (no charset) and `X-TC-Version: 2021-03-23` |
| Signing | `SignRequest(secretID, secretKey, "", req, "DescribeDomainList", body)`. It adds `Authorization`, `X-TC-Action` and `X-TC-Timestamp`. The session token stays empty |
| Client | `safehttp.NewClient(safehttp.PublicHTTPSOnly(), 10*time.Second)`. It does not follow redirects and ignores proxy variables |
| Response | Read at most 1 MiB |

**Dependency:** `github.com/libdns/tencentcloud` v1.4.3 in `backend/go.mod`, which brings `libdns/libdns`. It is the signing code Caddy uses, so the test predicts issuance. The official SDK is far larger and brings steady updates for one call; signing by hand would be our own security code. The Dockerfile pins its copy separately, and drift is harmless.

| Result | Message |
| --- | --- |
| No `Error`, or `ResourceNotFound.NoDataOfDomain` | Success |
| `AuthFailure.SecretIdNotFound`, `AuthFailure.InvalidSecretId` | "Tencent Cloud does not accept this SecretId. Use an API key from the Tencent Cloud console, not a DNSPod Token." |
| `AuthFailure.SignatureFailure` | "The SecretKey does not match the SecretId." |
| `AuthFailure.SignatureExpire` | "Tencent Cloud refused the request time. Check the clock of the Charon server." |
| `UnauthorizedOperation` and its sub-codes, `AuthFailure.UnauthorizedOperation`, `OperationDenied.AccessDenied` | "The key is valid but is not allowed to list domains. Add dnspod:DescribeDomainList to its policy." |
| Bare `AuthFailure` and any other `AuthFailure.*` | "Tencent Cloud could not verify this key. Check both values." |
| `RequestLimitExceeded` and its sub-codes | "Tencent Cloud is limiting requests. Wait a minute and test again." |
| Any other code | "Tencent Cloud refused the request (`<Code>`)." See the rule below |
| Status other than 200 (a redirect included), cut-off or invalid JSON, no `Response` object | "Tencent Cloud sent an unexpected answer." |
| Network failure | "Could not reach Tencent Cloud." No wrapped error |

**No echo.** All text is fixed except `<Code>`. Show the code only if it matches `^[A-Za-z]+(\.[A-Za-z0-9]+)?$`, has at most 80 characters, and contains neither submitted value. Otherwise leave out the brackets. A key alone could match the pattern, so the last condition is needed. `Message` is never decoded.

**Limits of the test,** which the guide must state:

- It proves neither write access nor that the account owns the domain.
- It ignores proxy variables, while Caddy honours them. On a network that needs a proxy, the test can fail although issuance works.
- It never blocks saving.

### 3.4 Encryption and redaction

No new code. Credentials are stored encrypted like those of the other providers. `caddy/admin_error_secrets.go` treats every string in a `provider` object except `name` as secret, whatever the key's case. Add a `tencentcloud` provider object to `TestConfigSecretValuesCollectsOnlyCredentialLeaves`, to pin this for the capitalised keys.

### 3.5 Nameserver detection

Add `dnspod.net`, `dnsv2.com`, `dnsv3.com`, `dnsv4.com` and `dnsv5.com` to `BuiltInNameservers`, all mapping to `tencentcloud`. Hosts under all five resolve today, and `dnspod.cn` itself uses `ns3.dnsv5.com`.

### 3.6 Dockerfile and toolchain

```dockerfile
# renovate: datasource=go depName=github.com/caddy-dns/tencentcloud
ARG CADDY_DNS_TENCENTCLOUD_VERSION=0.4.3
```

| File | Change |
| --- | --- |
| `Dockerfile` | The ARG above, its redeclaration in `caddy-inline`, and the `--with` line. Comment counts: 27 modules become 28, 10 supported become 11 |
| `scripts/toolchain-key.sh` | Add the ARG to `arg_re`; 27 becomes 28 in the header (not in the historical rev-3 note); `SCHEMA_VERSION` 9 with a rev-9 note |
| `renovate.json` (repository root) | One custom manager, copied from the Vultr entry. The toolchain group already covers it |

No forced `libdns` pin is needed. The final stage's `list-modules` check stays as it is: `verify-toolchain-pin` and the contract test already fail on a stale toolchain image.

This changes the toolchain key. When the PR is open, `toolchain-image.yml` builds the image and a bot pushes `CHARON_TOOLCHAIN_TAG` and `CHARON_TOOLCHAIN_DIGEST` to the branch. **Do not edit those two by hand**, and pull before pushing again. Checks that use the pinned image stay red until then.

### 3.7 Frontend

- `frontend/src/api/dnsProviders.ts`: add `'tencentcloud'` to `DNSProviderType`.
- `frontend/src/locales/*/translation.json` (28 files): add `dnsProviders.types.tencentcloud`. The value is "Tencent Cloud DNSPod" in every language; `zh` may use "腾讯云 DNSPod".

The card, form and selector need no change. The card's globe icon is the default.

No model, migration, route, `.gitignore`, `.dockerignore` or `codecov.yml` change.

---

## 4. Built-in Instead of a Plugin

The issue asks for a `.so` like PowerDNS. A plugin only supplies the form and the config; Caddy does the DNS work and needs its own module compiled in either way. The PowerDNS plugin can issue certificates only because its Caddy module is already in the image, and only since PR #2512 corrected the field names it sends. A plugin must also be rebuilt for each Charon release, and the image ships none.

**Comment for the issue (draft; the main session posts it only after the user approves):**

> Thanks for the detailed request. We are adding Tencent Cloud DNSPod as a built-in provider instead of a plugin. A plugin only adds the form in Charon. The DNS changes are made by Caddy, which needs its own Tencent Cloud module compiled in, so a plugin alone would not get you a certificate. Built in, there is nothing extra to install.
>
> It uses API 3.0 with a SecretId and SecretKey, not a DNSPod Token. We left out the region setting: Tencent's DNSPod API does not need one, and the library Caddy uses signs requests incorrectly when it is set.
>
> We don't have a Tencent Cloud account to test with. Would you be willing to try a test build and issue one certificate for a domain and its wildcard, using the Let's Encrypt staging server? Please tell us whether your account is on cloud.tencent.com or tencentcloud.com, whether the certificate was issued, and whether any `_acme-challenge` records were left behind. Please never post your keys here.

---

## 5. Implementation Plan

### 5.1 Tests

**Playwright (Firefox), `tests/dns-provider-types.spec.ts`,** using the helpers in `tests/utils/dns-provider-form.ts`:

1. The types API lists `tencentcloud` with exactly `secret_id` and `secret_key`, both required, and `supports_automatic_certificates: true`.
2. Choosing "Tencent Cloud DNSPod" shows SecretId and a masked SecretKey, no Region field and no "cannot issue" notice.

Do not press Test Connection: it would contact Tencent. `tests/dns-provider-crud.spec.ts` already covers how the form shows a refused save. Add the type to both lists in `tests/fixtures/dns-providers.ts`.

**Backend, new `tencentcloud_test.go`:**

| Area | Cases |
| --- | --- |
| Validation | Missing and blank keys; inner space, inner newline, `{env.X}`, 129 characters; padded values accepted. Each refusal names the field and does not contain the value |
| Config | Exact map; padded values trimmed; a stored `region` left out |
| Request | URL, method, the headers in 3.3, `X-TC-Action`, no `X-TC-Token`, exact body. `Authorization` names the SecretId and never holds the SecretKey. A stored `region` does not change the host |
| Results | Every row of the table in 3.3, a 302, an oversized body, a transport error and an expired context |
| No echo | A server that repeats both keys in `Code` and in `Message`: neither appears in the error |

**Existing tests:**

| File | Change |
| --- | --- |
| `builtin/builtin_test.go`, `TestProviderRegistration` | Add to the list |
| `builtin/caddy_config_test.go`, `TestValidateCredentials_BlankRequiredFields` | Add the provider |
| `builtin/caddy_config_test.go`, `TestBuildCaddyConfig_ExactFields` | **Do not add.** It calls `TestCredentials` for each row and would contact Tencent |
| `handlers/dns_provider_handler_test.go`, expected types | Add to the list |
| `services/dns_provider_service_test.go`, `TestAllProviderTypes` | Add a row |
| `services/dns_provider_service_test.go`, `TestDNSProviderService_TestCredentials_AllProviders` | **Do not add,** for the same reason |
| `services/dns_detection_service_test.go` | Add to the completeness list, plus one match on `ns3.dnsv5.com` |
| `caddy/client_admin_error_test.go` | The case in 3.4 |

**Contract test (required gate):** add a `tencentcloud` row to `contractRows`, and a "saved region" entry to `contractVariants` that expects a config without `Region`. The existing modes cover ACME, ZeroSSL and multi-credential. Before the bot has published the new toolchain image, run it against a local build:

```bash
make build-offline
CHARON_CONTRACT_IMAGE=charon:offline scripts/dns_provider_config_integration.sh
```

**Frontend:** in `dnsProviderLocales.test.ts`, assert with `missingLocaleKeys` that the name exists in every locale. Do not add it to `NEW_KEYS`: that list must differ from English, and a product name does not.

### 5.2 Live issuance needs the reporter

We have no Tencent account. The automated gates prove that Caddy accepts the config, not that DNSPod accepts our records. **Only the reporter can confirm live issuance**, so it cannot be a merge gate.

1. After the PR image is built, post the comment from section 4 with the image tag.
2. Ask for a domain plus its wildcard, against Let's Encrypt staging. This covers two TXT values on one name, cleanup and the record line.
3. Without a reply, merge on the automated gates. The PR says that live issuance is unconfirmed.

Use `Refs #2438` in the PR, so the issue stays open until someone confirms (decision D1).

### 5.3 Documentation

| File | Change |
| --- | --- |
| `docs/guides/dns-providers/tencent-cloud-dnspod.md` (new) | Setup guide: API key versus DNSPod Token, sub-user, policy, form, the test and its limits (3.3), troubleshooting |
| `docs-site/zensical.toml` | Add the page to "DNS provider setup"; the sync fails without it. No manifest change |
| `docs/guides/dns-providers.md` | "These 10 providers" becomes 11, plus a table row |
| `docs/features/dns-challenge.md` | "11 DNS providers" becomes 12 in two places, plus a Tier 1 row |
| `README.md:268` | 11 becomes 12 |
| `ARCHITECTURE.md` | Line 42: 11 becomes 12, and 10 built-in becomes 11. Line 2407: 10 becomes 11. Line 1666: 27 modules become 28 |
| `.github/instructions/ARCHITECTURE.instructions.md` | Lines 42 and 1327, the same counts |
| `docs/features.md` | Add the name to the provider list |
| `docs/features/dns-auto-detection.md`, `docs/features/dns-autodetection.md`, `docs/api/DNS_DETECTION_API.md` | The new patterns. The API example's `total` goes from 12 to 17 |

How the counts add up: 11 built-in providers plus RFC 2136 make 12.

`docs/development/plugin-development.md` was checked and needs no change: it has no provider list or count, and already says that `TestCredentials` may use the network. Leave the old reports under `docs/implementation/` alone.

The guide's policy allows `dnspod:DescribeDomainList`, `dnspod:DescribeRecordList`, `dnspod:CreateRecord` and `dnspod:DeleteRecord`. The first is only for the connection test.

After the merge, the main session updates #1374: 28 compiled, and `tencentcloud` moves to supported. `dnspod` stays on the "not compiled" list, because it is the legacy token module.

### 5.4 Complexity

| Part | Size |
| --- | --- |
| Provider and connection test | Medium |
| Dockerfile, toolchain key, Renovate | Small, with a slow image build |
| Contract rows, detection, frontend, locales | Small |
| Documentation | Small |

---

## 6. Priorities & Ordering

1. **PR #2512** first. It contains the high-severity fix (#2488), and this feature builds on it.
2. **#2438**, this spec: a user-submitted issue.

The findings F1 to F6 of the first draft are fixed by #2512 (#2488 to #2493). One is left:

| # | Severity | Finding | Handling |
| --- | --- | --- | --- |
| F7 | Low, upstream | `libdns/tencentcloud` signs the wrong host when a region is set, does not check the region, and hides API errors | Not a Charon risk, because no region is sent. Report upstream after this merges, if the user agrees |

---

## 7. Commit Slicing Strategy

**Decision:** one PR into `development`, with ordered commits.

| # | Example message | Scope | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `docs: plan the built-in Tencent Cloud DNSPod provider` | This revision | none | Markdown lint |
| 2 | `test: add specs for the Tencent Cloud DNSPod provider` | Playwright cases as `test.fixme`, fixtures | none | The spec parses |
| 3 | `chore: compile the Tencent Cloud DNS module into Caddy` | `Dockerfile`, `toolchain-key.sh`, `renovate.json`, module counts in `ARCHITECTURE.md` | none | `bats scripts/tests/toolchain-key.bats`; `make build-offline`; `caddy list-modules` shows `dns.providers.tencentcloud` |
| 4 | `feat: add Tencent Cloud DNSPod as a DNS provider` | Provider, connection test, registration, detection, `go.mod`, tests, contract rows | 3 | Scoped Go tests; the contract test on the image from commit 3 |
| 5 | `feat: name Tencent Cloud DNSPod in the interface` | Union, 28 locales, locale test | 4 | Scoped Vitest; type check |
| 6 | `docs: explain how to set up Tencent Cloud DNSPod` | Specs enabled, documentation, navigation | 4, 5 | Targeted Playwright; `sync-docs.sh`. `zensical build --strict` runs in CI, as `zensical` is not installed here |

Then: QA, archive this spec to `docs/plans/archive/YYYY-MM-DD_tencentcloud-dnspod_spec.md`, and open the PR. The rebase in 1.3 comes before QA. The bot's pin commit lands after the PR is opened.

**Rollback:** revert the whole PR and let the bot restore the toolchain pin. There is no migration. Saved DNSPod providers then have an unknown type: Charon leaves them out and says why on the provider card. Other hosts are not affected.

**If the module fails in the real image build:** stop and report. Do not drop another provider or change the `libdns` pin to make it fit.

---

## 8. Acceptance Criteria

- [ ] Every requirement in 3.1 has a passing test.
- [ ] The contract test passes for ACME, ZeroSSL and multi-credential, with and without a stored region.
- [ ] No test contacts Tencent.
- [ ] The documentation in 5.3 is updated and the counts agree.
- [ ] The branch is rebased onto `origin/development` and holds only this feature's commits.
- [ ] The PR states whether live issuance is confirmed, and the reporter has been asked if the user approved the comment.

**Definition of Done (CLAUDE.md), run once by `qa-security` after the rebase:**

- [ ] `npx playwright test tests/dns-provider-types.spec.ts --project=firefox`
- [ ] GORM scan: not triggered, because no model, query or migration changes
- [ ] `bash scripts/local-patch-report.sh`, with both report files produced and new lines covered
- [ ] CodeQL Go and JS, and Trivy, because this is a `feat`: zero high or critical. Include the new Go modules and the new Caddy module
- [ ] `lefthook run pre-commit`, then `make lint-backend` after the last edit
- [ ] Backend and frontend coverage at least 85%, all tests passing
- [ ] `npm run type-check`; backend and frontend builds
- [ ] No debug output; this spec archived before merge

---

## 9. Decision for the User

| # | Question | Recommendation |
| --- | --- | --- |
| D1 | May the comment in section 4 be posted, and may the PR merge without the reporter's confirmation? | **Yes to both.** Merge on the automated gates with `Refs #2438`, and close the issue when issuance is confirmed. Waiting could block the feature indefinitely |

---

## 10. Risks

| Risk | Handling |
| --- | --- |
| Live issuance is unproven | 5.2 |
| The international site refuses the record line | Ask the reporter; if confirmed, fix it upstream |
| Upstream renames its JSON fields, for example to match its README | The contract test fails on the Renovate PR |
| Users enter a DNSPod Token | Field hint, guide and the test's message |
| Tencent uses an error code not listed here | The code is shown under the rule in 3.3, so a user can report it |
| #2512 changes in review | 1.3, step 2 |
