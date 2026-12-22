# Apprise Notification Provider: Implementation Spec

Date: 2026-12-22 (Rev 1 written 2026-12-21). Status: **Rev 2, revised to account for the merged private-network opt-in (PR #2366) and the already-merged Hermes v0.6.0 bump. Pending Supervisor review and user approval.**
Branch: `feat/apprise-provider` (off `development` at `79100d669`) → PR into `development`. It is a `feat`, so it gets its own branch and PR per `CLAUDE.md`.
Upstream: Hermes `v0.6.0` (`github.com/styxworks/hermes`, tag commit `a5ec0d1`), `providers/apprise` (Hermes PR #123, registered as `"apprise"`). `backend/go.mod` already pins `v0.6.0` (Renovate PR #2367, merged to `development` before this branch was cut).
Template: this spec mirrors the Pinglet spec (`docs/plans/pinglet_provider_spec.md`) and the Pinglet code that shipped from it. Where this spec says "as Pinglet", it means the Pinglet code on `development` at `79100d669`, which already includes the private-network changes from PR #2366. It does not mean the Pinglet spec text (its §13 lists where the code differs).

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the PR number instead.

---

## 0. Changes since Rev 1

Rev 1 was parked before any Supervisor review, so this is not a findings table. Every claim kept from Rev 1 was re-checked against the code on `development` at `79100d669`. Line numbers that had moved were removed rather than refreshed. Code is cited by symbol.

| Area | Rev 1 | Rev 2 | Why |
| --- | --- | --- | --- |
| Hermes bump | Commit 3, `deps: bump … to v0.6.0` | **Removed.** Already merged as #2367 (`backend/go.mod` reads `v0.6.0`) | Done before this branch existed |
| F1 docs bug (`notifications.md:119`) | Commit 2, a docs fix before the feature | **Removed.** PR #2366 rewrote that paragraph. It now says LAN/Docker addresses are blocked by default and points to the new switch | Already fixed |
| D1 private-network reachability | Open question, Option B recommended | **Resolved.** Option B shipped in PR #2366 (`notifications.allow_private_destinations`) | Prerequisite merged |
| §2.4 address policy | Two axes: production vs. env override | **Rewritten:** production without the opt-in, production with it, and the `CHARON_ENV` override (alone and with the opt-in), all depending on whether the type is `SelfHostedServer` | Matches the shipped code |
| `providerTypeSpec` | Did not have `SelfHostedServer` | Apprise's table entry sets **`SelfHostedServer: true`**, like gotify/webhook/ntfy/pinglet. The tests that pin that set gain `apprise` (Commit 3) | Without it the opt-in silently does not apply to Apprise |
| Save-path validation | `allowHTTP bool`, generic "not allowed" error | Takes a `notifyAddressPolicy`. A private address with the opt-in off gets the shared message that names the setting, as Pinglet's save path does | Pinglet's helpers changed shape in #2366 |
| Test-send diagnosis | Not mentioned | `providerDestinationURL` gains an Apprise case, so `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` reads the stored base URL (Commit 4) | New code path from #2366 |
| D2 transport | `NewAppriseTransportWrapper()` beside a shared `NewNotifyTransportWrapper` | Wrappers are now built per dispatch (`wrapperFor` → `newNotifyTransportWrapper(policy, guard)`). D2 becomes a per-type transport profile. The private-only plain-HTTP client's timeout must follow the profile too | The shared wrapper no longer exists |
| Frontend base-URL check | Browser allows `http:` always, because "the browser cannot see the opt-in" | Browser allows `http:` only when the opt-in is on (`useNotificationNetworkSettings`), as Pinglet does. Speculative help text replaced with concrete text | Since #2366 the browser can read the setting |
| §6.4 smoke test | Dev env override on loopback. LAN case "documents D1" | Primary run: production mode, Apprise on the Docker network, opt-in **on**. Secondary: opt-in off gives the refusal that names the setting | The real user setup is now supported |
| §11 R1 | Likelihood High | Low, mitigated by the opt-in. New R9 covers a missing `SelfHostedServer` flag; new R10 covers Basic Auth over plain HTTP on a LAN | D1 resolved |
| Commits | 9 | **7** (renumbered: old 4→2, 5→3, 6→4, 7→5, 8→6, 9→7) | Two commits removed |
| New finding F8 | — | `ARCHITECTURE.md` still says Hermes `v0.5.0` (lines 134, 388). Folded into the docs commit | Renovate bumped `go.mod` only |
| #2360 state | — | PR #2366 carries `Closes #2360`; GitHub does not auto-close it on a `development` merge (only on a merge to the default branch, `main`), but the user closed it manually on 2026-12-22, shortly after the PR merged. **Closed.** | Checked with `gh issue view 2360` |

---

## 1. Introduction

### 1.1 Goal

Add **Apprise** as a notification provider type. Charon does not run Apprise. The admin already runs their own [Apprise API](https://github.com/caronc/apprise-api) server and has saved their destinations (Discord, email, Matrix and so on) on it under a **configuration key**. In Charon they enter that server's address, the key, and optionally a tag and Basic Auth credentials. Charon then sends the events the provider subscribes to through the Hermes `apprise` sender, which POSTs to `{base_url}/notify/{config_key}`. The Apprise server fans the message out to its own destinations.

What the user does where:

| On their Apprise server (outside Charon) | In Charon |
| --- | --- |
| Run the server, optionally turn on Basic Auth (`APPRISE_AUTH_REQUIRED=yes` or an nginx `htpasswd`) | Server address (Base URL) |
| Save destinations, their credentials and tags under a config key | Config key |
| Decide which destinations carry which tag | Optional tag filter, message type and format |
| | Which Charon events go to this provider (existing checkboxes) |
| | If the server is on the LAN or Docker network: an admin turns on **Allow notification servers on my private network** (shipped in #2366) |

### 1.2 Objectives

1. Build on Hermes `v0.6.0`, which is already pinned (#2367). This PR contains no dependency change.
2. Store Apprise settings as typed JSON in `service_config`, as Pinglet does. Basic Auth credentials go in the existing `token` credential columns as `username:password` (sealed into `token_enc` when an encryption key is configured, otherwise stored as entered, exactly as every other credential). They are write-only and reported only through `has_token`.
3. Add the feature flag `feature.notifications.service.apprise.enabled`, default on.
4. Send the Base URL through Charon's existing outbound URL checks with no Apprise-specific exception. Mark Apprise `SelfHostedServer: true` so the shipped private-network opt-in applies to it exactly as it applies to Gotify, Ntfy, webhook and Pinglet.
5. Support security event routing, built-in and custom templates, test sends, previews, backup and restore, and key rotation through the existing paths.
6. Before merge, run a **live smoke test against a real Apprise API server** (a throwaway `caronc/apprise` container is enough, §6.4).

### 1.3 Non-goals

- **Bundling Apprise.** Neither the Apprise server nor any Apprise URL scheme (`discord://`, `mailto://` …) ships in Charon or its image. Charon stays a plain HTTP client to a server the user runs, exactly like Gotify, Ntfy and Pinglet. This keeps the "no external dependencies" promise: Apprise is optional and only for users who already run it.
- **Stateless `URLs` mode.** Hermes supports sending a list of Apprise URLs with each request. Charon does **not** expose it: no `urls` field, no list of destinations, no mode switch, and custom templates may not render a `urls` key (§3.3). Reason (settled with the user): Charon carries no Apprise URL catalog, and a field for raw Apprise URLs would suggest that Charon manages Apprise destinations. It does not. Destinations, their credentials and their tags live on the user's Apprise server and are managed there.
- **Charon-side routing beyond today's per-provider event checkboxes.** Finer routing uses Apprise tags on the user's server. Charon does not read, list or mirror the server's tags or saved configuration.
- **Any change to the outbound address policy.** The private-network opt-in is done (#2366). This PR only marks Apprise as a type the opt-in applies to.
- Apprise's server-side `template` substitution feature (Hermes does not expose it either).
- Attachments.
- Fixing out-of-scope findings (§10). They are filed as issues.

---

## 2. Research Findings

### 2.1 Hermes v0.5.0 → v0.6.0 diff (verified; bump already merged)

`git -C /projects/Hermes diff v0.5.0 v0.6.0 --stat` (38 files):

| Area | Change | Impact on Charon |
| --- | --- | --- |
| `providers/apprise/*` | **Added** (`apprise.go`, `register.go`, tests) | Linked only when Charon blank-imports it (Commit 3) |
| `providers/all/all.go` (+ test) | Adds the apprise import | None. Charon deliberately does not import `providers/all` |
| `message.go` | Doc comment only (provider list) | None |
| `go.mod` / `go.sum` | Indirect bumps from Hermes's own `tool` directive (lefthook) | None. #2367 changed only the Hermes line in `backend/go.mod` (`go.mod` 1 line, `go.sum` 2 lines) |
| `transport/`, `providers/internal/render`, other providers | **Unchanged** | None. Retry, timeout, URL-validator and redirect behaviour is identical |
| Docs, CI, `.claude/`, release files | Changed | None |

The bump landed on `development` as `79100d669` (#2367) and passed CI there. Nothing in this PR touches `go.mod`.

### 2.2 Hermes Apprise sender contract (`providers/apprise`, v0.6.0, re-read from the tag)

Registry keys (`register.go`): `transport` (required `*transport.Wrapper`), `base_url`, `config_key`, `urls`, `tag`, `notify_type`, `format`, `basic_auth_user`, `basic_auth_password`, `template`, `custom_template`. Charon sets every key except `urls`.

Checks inside `Client.Send` (all at send time, in this order):

| Field | Rule | Error text (verbatim) |
| --- | --- | --- |
| `base_url` | Required (no default host). Must parse with a host. No userinfo, query or fragment. Trailing `/` trimmed. Final URL re-checked by the wrapper's `URLValidator`. | `apprise base URL is not configured`, `apprise base URL is invalid`, `apprise base URL must not contain userinfo, a query or a fragment` |
| `config_key` | Trimmed. `^[A-Za-z0-9_-]{1,128}$` (Apprise API's own key rule, confirmed in its README). Non-empty selects stateful mode | `apprise config key must be 1-128 characters of letters, digits, '_' or '-'` |
| `urls` | Must be empty in stateful mode | `apprise: URLs must not be set when ConfigKey is set (stateful mode)` |
| `notify_type` | `info`/`success`/`warning`/`failure`, case-insensitive. Empty = omitted (server default `info`) | `apprise type %q is not supported` (echoes the value) |
| `format` | `text`/`markdown`/`html`, case-insensitive. Empty = omitted | `apprise format %q is not supported` (echoes the value) |
| Rendered payload | Must be a JSON object | `invalid JSON payload: …` (**no `apprise` prefix**, same text as Pinglet) |
| | Non-empty string `body` | `apprise payload must include a 'body' field` |
| | Template-supplied `type`/`format` must be an exact (case-sensitive) allowed value, and it **wins** over the configured default | `apprise payload "type" is not a supported value` |
| `tag` | Trimmed. Added when non-empty and the payload has no `tag`. Not parsed | none |
| Basic Auth | `Authorization: Basic base64(user:password)` when **either** value is non-empty. Never in errors | none |
| Transport | Wrapped | `failed to send apprise notification: …` |

Built-in templates (`minimalTemplate`/`detailedTemplate` constants), **byte-identical** to each other:

```text
minimal = detailed = {"body": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}
```

Hermes unmarshals the rendered payload, adds `type`/`format`/`tag` defaults, re-marshals with `json.Marshal` (sorted keys) and POSTs to `{base}/notify/{PathEscape(key)}` with `Content-Type: application/json`. The response body is discarded. In stateful mode a template-rendered `urls` key is **not** stripped (Hermes only adds `urls` when not stateful), which is why §3.3 has a template key allowlist.

**Important: the legacy "detailed" translation would break Apprise.** `resolveTemplateFields` (`notify_provider_adapter.go`) turns `detailed` into Charon's legacy flat template (`legacyDetailedTemplate`), which has a `message` key and no `body`, for every type except Pinglet. Hermes would reject every such send with `apprise payload must include a 'body' field`. Apprise must pass `detailed` through to Hermes, as Pinglet does (§3.4.3).

Hermes's own caveat (`Config.BaseURL` doc comment, `docs/providers/apprise.md`): the Apprise server answers `/notify` only after **every** destination has been tried. A config with many destinations can outlast the client timeout, and the transport retries timeouts, so a retry can **re-run the whole fan-out and send duplicates** to every destination. Charon builds every notify wrapper with `notifyClientTimeout` (10 s) and `RetryPolicy{MaxAttempts: 3}` (`newNotifyTransportWrapper`, `notify_client_adapter.go`). See D2.

The same doc comment says a private-network or plain-HTTP Base URL needs a host-side validator override. In Charon that override is the private-network policy from #2366 (§2.4).

### 2.3 Apprise API server behaviour (from its README, fetched 2026-12-21)

| Status | Meaning for `/notify/{KEY}` | Charon today |
| --- | --- | --- |
| 200 | Sent | success |
| 400 | Bad key, payload, field, format or tag | `PROVIDER_TEST_REMOTE_REJECTED` |
| 401 | Basic Auth missing or wrong | `PROVIDER_TEST_AUTH_REJECTED` |
| 403 | Server mode or the key's access level denied it | `PROVIDER_TEST_AUTH_REJECTED` |
| 404 | **No configuration saved under this key** | `PROVIDER_TEST_ENDPOINT_NOT_FOUND` ("Verify the provider URL path", misleading for Apprise, §3.4.4) |
| 424 | At least one destination failed, **or the tag matched nothing** | `PROVIDER_TEST_REMOTE_REJECTED (HTTP 424)` (no hint, §3.4.4) |
| 429, 5xx | Rate limit, worker or proxy failure (504 = worker did not answer before the proxy timeout) | retried by the wrapper |

Other facts that shape the UI and docs:

- **Tags:** a comma means OR, a space (or `+`) means AND (`dev, qa`; `devops after-hours`). **With no tag, only destinations that have no tag are notified.** Locked and public configs require a tag and reject `all`. (Hermes's doc example `"devops and not urgent"` on `Config.Tag` does not match this syntax; finding F5.)
- **Auth:** built-in Basic Auth is off by default (`APPRISE_AUTH_REQUIRED=yes`, `APPRISE_USER`, `APPRISE_PASSWORD`), or an nginx `htpasswd` in front. Auth is per server, not per key.
- **The config key works like a password when auth is off:** anyone who can reach the server and knows the key can send through it and can read the saved config (which holds destination credentials). This matters for D3 and §5.
- Default port is 8000, plain HTTP. Worker timeout defaults to 300 s.

### 2.4 Outbound address policy: what reaches a self-hosted Apprise server (verified against #2366)

Every notification dispatch, test send and typed-settings save resolves one `notifyAddressPolicy` (`notify_address_policy.go`) for the provider type:

- `NotificationService.addressPolicyFor(providerType)` → `resolveNotifyAddressPolicy(envAllowHTTP, selfHosted, privateOptIn)`.
- `envAllowHTTP` is read once at service construction from `resolveNotifyAllowHTTP()` (`CHARON_ENV=test`, or `CHARON_ENV=development` with `CHARON_NOTIFY_ALLOW_HTTP=true`).
- `selfHosted` is `providerUsesSelfHostedServer(type)`, the `SelfHostedServer` field of the type's `providerTypeSpec`. Today that is gotify, webhook, ntfy and pinglet. **This PR adds apprise.**
- `privateOptIn` is the stored setting `notifications.allow_private_destinations` (admin-only `PUT /api/v1/notifications/settings/network`, audited as `notifications_private_destinations`; `GET` is open to admins and users; a missing row or a read error means off). It is read only for self-hosted types.
- `privateNetworks = selfHosted && privateOptIn`. A type without `SelfHostedServer` never gets private addresses, whatever the setting says.

`notifyAddressPolicy.validationOptions()`/`clientOptions()` turn that into `security.ValidateExternalURL` options and `network.NewSafeHTTPClient` options. When `privateNetworks` is on and the env path is off, `notifyClientFactoryFor` routes `http://` through a second client whose dial guard is `network.RequirePrivateNetwork` (re-checked at connect time, so DNS rebinding cannot reach a public address over plain HTTP). `requirePrivateHTTPHost` pre-checks that **every** address the host resolves to is private (`network.IsPrivateNetwork`: RFC 1918, ULA `fc00::/7`, CGNAT; never loopback, link-local, multicast, unspecified or the cloud instance-service addresses). The reserved-port guard (`ReservedListenerGuard`: this machine on a port Charon keeps for itself) applies under every policy.

What an Apprise Base URL can reach once Apprise is `SelfHostedServer: true` (pinned for IP literals by `TestNotifyPolicyLiteralMatrix`, `notify_private_policy_test.go`):

| Destination | Production, opt-in **off** (strict) | Production, opt-in **on** | Env override (`CHARON_ENV=test`, or `development` + `CHARON_NOTIFY_ALLOW_HTTP=true`), opt-in off | Env override, opt-in on |
| --- | --- | --- | --- | --- |
| Public address, HTTPS | allowed | allowed | allowed | allowed |
| Public address, plain HTTP | **blocked** | **blocked** (HTTP only to private addresses) | allowed | allowed |
| CGNAT `100.64.0.0/10` (Tailscale), HTTPS | allowed | allowed | allowed | allowed |
| CGNAT, plain HTTP | blocked | allowed | allowed | allowed |
| RFC 1918 / ULA, HTTPS or HTTP (incl. Docker bridge names like `http://apprise:8000` that resolve to one) | **blocked**. Save and test name the setting | **allowed** | **blocked** (the env path adds only loopback) | allowed |
| A hostname that resolves to both private and public addresses, plain HTTP | blocked (the private answer is refused) | **blocked** (the public answer fails the private-only HTTP check) | blocked (the private answer is refused) | allowed |
| Loopback (`127.0.0.1`, `localhost`) | blocked | blocked | allowed | allowed |
| Link-local, cloud metadata (`169.254.169.254`, `fd00:ec2::254`, `fd20:ce::254`, `100.100.100.200`), benchmark `198.18/15` | blocked | blocked | blocked | blocked |
| Port below 1024 other than 80/443 on a private address (e.g. `http://nas:81`) | blocked | blocked | blocked | allowed (the env path sets `AllowLocalhost`) |

The opt-in also has no effect for public-service types (Discord, Slack, Telegram, Pushover, Web Push, email), and none for Apprise until its table entry carries `SelfHostedServer: true`. That one field is the whole integration with #2366 on the policy side. The save-path error and test-send diagnosis need two more small pieces (§3.4.1, §3.4.3).

Diagnosis paths that already exist and that Apprise reuses:

- **Save** (Pinglet today): `normalizePingletBaseURL` calls `diagnosePrivateDestinationWith(rawURL, policy, validatePingletBaseURLFunc)`. When the URL fails under the current policy but passes with `privateNetworks` turned on, the field error is `pingletPrivateDisabledMessage`: `This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.` Otherwise the error is the structural or "could not be resolved or is not allowed" message.
- **Test send**: `testProviderViaNotify` calls `diagnosePrivateTestDestination`, which reads `providerDestinationURL(provider)`, and returns `ErrPrivateDestinationDisabled`. The handler maps that to `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` before any URL or status branch.
- **Event dispatch**: no diagnosis (no extra DNS on the hot path). A refused send is logged by provider name only.

Consequences for Apprise:

1. Decision 4 holds: Apprise needs **no new HTTP/HTTPS or address-policy code**. It needs `SelfHostedServer: true`, a `providerDestinationURL` case, and the shared save-path diagnosis (§3.4.1).
2. The common Apprise setup (a container on the same Docker network or LAN, plain HTTP on port 8000) works in production once an admin turns on the setting. With the setting off, the admin gets a save error that names the setting instead of a vague refusal.

### 2.5 Current state map (Context First)

The places that know about typed per-provider settings today (symbols, not line numbers):

| # | Location | Pinglet-specific today | Apprise needs |
| --- | --- | --- | --- |
| B1 | `services/notification_provider_types.go` `notificationProviderTypes` | `pinglet` entry with `SelfHostedServer: true` | `apprise` entry **with `SelfHostedServer: true`** |
| B2 | `services/notification_feature_flags.go` | `FlagPingletServiceEnabled` | `FlagAppriseServiceEnabled` |
| B3 | `services/notify_providers_import.go` | blank import | blank import |
| B4 | `services/notify_provider_adapter.go` `resolveTemplateFields` | `!= pingletProviderType` | detailed passthrough too |
| B5 | `services/notify_provider_adapter.go` `providerConfigMap` | `case pingletProviderType` | `case appriseProviderType` |
| B6 | `services/notify_provider_adapter.go` `providerDestinationURL` | Pinglet reads `ServiceConfig`; others read `provider.URL` | Apprise reads `base_url` from `ServiceConfig` |
| B7 | `services/notification_service.go` `CreateProvider`/`UpdateProvider` | `if provider.Type == pingletProviderType` branches, pass `s.addressPolicyFor(pingletProviderType)` | Apprise branches |
| B8 | `services/notification_service.go` `UpdateProvider` `updates["service_config"]` | `== pingletProviderType` | owned by Apprise too |
| B9 | `services/notification_service.go` `validateCustomProviderTemplate` | Pinglet payload check | Apprise payload check |
| B10 | `services/notification_service.go` `RenderTemplate`, `notifyMessageDataFor` | Pinglet preview, Pinglet data | Apprise preview; legacy data |
| B11 | `services/notify_pinglet.go` `normalizePingletBaseURL`, `isPrivateDisabledDiagnosis`, `pingletPrivateDisabledMessage` | Pinglet-only | shared (§3.4.1) |
| B12 | `handlers/notification_provider_handler.go` `toModel`, `presentProvider` | `"pinglet"` literals | `apprise` too |
| B13 | `handlers/notification_provider_handler.go` `classifyProviderTestFailure`, `isPingletSettingsError` | Pinglet message, also catches the shared `invalid json payload` for every type | must not show a Pinglet message for an Apprise error |
| B14 | `handlers/notification_provider_handler.go` `notificationProviderRedactedFields` | `"pinglet"` | `"apprise"` |
| F1 | `frontend/src/api/notificationProviderMeta.ts` `PROVIDER_TYPE_META` | `pinglet` entry | `apprise` entry |
| F2 | `frontend/src/api/notifications.ts` `sanitizeProviderForWriteAction` | `type === 'pinglet'` | `apprise` too |
| F3 | `frontend/src/pages/Notifications.tsx` (`ProviderForm`) | `isPinglet` branches (template presets, hide generic URL block, hide generic token block, Pinglet fields, Detailed warning) | `isApprise` branches |
| F4 | `frontend/src/components/notifications/pingletSettings.ts` | `isValidPingletBaseUrl(value, allowPrivateHttp)`, `isPlainHttpPingletBaseUrl`, `pingletEffectiveHost` | shared URL helpers |
| F5 | `frontend/src/components/notifications/PingletProviderFields.tsx` | reads `useNotificationNetworkSettings()` to allow `http:` only with the opt-in | same pattern |

Several of these become `if type == pinglet || type == apprise` if added naively (B8, B12, B14, F2, F3's "hide generic URL/token block"), and the private-network save diagnosis (B11) would be copied. Per the DRY rule the second occurrence is consolidated first (Commit 2).

---

## 3. Technical Specifications

### 3.1 Data model decision

Same as Pinglet (Option C there): typed JSON in `service_config`, the credential in the existing `token`/`token_enc` columns, a server-derived display `url`. **No schema change, no migration.**

| Column | Apprise meaning |
| --- | --- |
| `type` | `"apprise"` |
| `url` | derived display URL `{base_url}/notify/{config_key}` (never used for dispatch; pinned by a test) |
| `token` / `token_enc` / `token_key_version` | Basic Auth as `username:password`, stored by `sealProviderToken` (ciphertext in `token_enc` with a key configured, otherwise as entered in `token`); empty = no auth |
| `service_config` | `{"base_url":"http://apprise:8000","config_key":"charon","tag":"ops","notify_type":"warning","format":"markdown"}` |
| `template` / `config` | `minimal` \| `detailed` \| `custom` (+ custom body) |
| `notify_*`, `engine`, `migration_state` | unchanged meaning |

**Display URL decision:** `{base_url}/notify/{PathEscape(config_key)}`. It is exactly the address Hermes POSTs to, so the provider list shows admins where messages go. It also keeps the handler's `/test` guard (`strings.TrimSpace(provider.URL) == ""` → `PROVIDER_CONFIG_MISSING`) satisfied, as Pinglet's display URL does. It contains the config key; `url` is already redacted for non-admins (`notificationProviderRedactedFields`), so the key is no more exposed than in `service_config`.

### 3.2 Types

Model (`backend/internal/models/notification_provider.go`, next to `PingletSettings`):

```go
// AppriseSettings is the client-facing shape of an Apprise provider's settings. It is stored as JSON in
// ServiceConfig, never as columns. Basic Auth credentials are not part of it; they travel in Token.
type AppriseSettings struct {
    BaseURL    string `json:"base_url"`
    ConfigKey  string `json:"config_key"`
    Tag        string `json:"tag"`
    NotifyType string `json:"notify_type"` // "", info, success, warning, failure
    Format     string `json:"format"`      // "", text, markdown, html
    // ClearBasicAuth is request-only: true removes the stored credentials on update. Responses never set it.
    ClearBasicAuth bool `json:"clear_basic_auth,omitempty"`
}
// on NotificationProvider, after Pinglet:
Apprise *AppriseSettings `json:"apprise,omitempty" gorm:"-"`
```

Stored config (`backend/internal/services/notify_apprise.go`):

```go
// appriseServiceConfig is the JSON stored in NotificationProvider.ServiceConfig for an Apprise provider.
// It is always built on the server from validated settings; client JSON is never stored as-is.
type appriseServiceConfig struct {
    BaseURL    string `json:"base_url"`
    ConfigKey  string `json:"config_key"`
    Tag        string `json:"tag,omitempty"`
    NotifyType string `json:"notify_type,omitempty"` // stored lower-case
    Format     string `json:"format,omitempty"`      // stored lower-case
}
```

`ClearBasicAuth` is not stored. There is no `urls` field anywhere.

### 3.3 API contract

No new endpoints. The typed `apprise` object is the only Apprise settings field clients read or write. Admin responses also carry the raw `service_config` string (as for every type); the frontend never reads it. Non-admins receive neither. The private-network setting keeps its own endpoint (`/api/v1/notifications/settings/network`, #2366) and is not touched.

#### `POST /api/v1/notifications/providers` (admin)

```json
{
  "name": "Home Apprise",
  "type": "apprise",
  "token": "charon:s3cret pass",
  "apprise": {
    "base_url": "http://apprise:8000",
    "config_key": "charon",
    "tag": "ops",
    "notify_type": "warning",
    "format": ""
  },
  "template": "minimal",
  "config": "",
  "enabled": true,
  "notify_proxy_hosts": true, "notify_certs": true, "notify_uptime": true,
  "notify_remote_servers": true, "notify_domains": true,
  "notify_security_waf_blocks": true, "notify_security_acl_denies": false,
  "notify_security_rate_limit_hits": false, "notify_security_crowdsec_decisions": false
}
```

(`http://apprise:8000` saves in production only with the private-network setting on. With it off, the answer is the `apprise.base_url` field error that names the setting, below.)

- `apprise` is required for `type == "apprise"` and ignored for every other type.
- `token` is **optional**. Absent or empty = no Basic Auth. When present it is `username:password` (§3.4.2 rules). The frontend builds it from two inputs; the user never types the colon.
- **Why the credentials travel in `token` and not inside `apprise`:** `token` is the one write-only field. It is never echoed, and `/test` and `/preview` already reject any body `token` for every type (`rejectCredentialInBody`). A password inside `apprise` would slip past that guard, because `/preview` unmarshals the raw body into the model.
- A client `url` is ignored (derived).

`201 Created` (admin view):

```json
{
  "id": "…", "name": "Home Apprise", "type": "apprise",
  "url": "http://apprise:8000/notify/charon",
  "has_token": true,
  "apprise": { "base_url": "http://apprise:8000", "config_key": "charon", "tag": "ops", "notify_type": "warning", "format": "" },
  "service_config": "{…}",
  "template": "minimal", "config": "", "enabled": true, "...": "..."
}
```

`presentProvider` always replaces `Apprise` with the view built from the stored config, so `clear_basic_auth` and any request values never come back. Non-admin reads redact `url`, `config`, `service_config`, `legacy_url`, `pinglet` **and `apprise`**, and keep `has_url`/`has_token`.

#### `PUT /api/v1/notifications/providers/:id` (admin)

Same body. `apprise` replaces the stored settings completely. Credential handling has three states:

| Request | Result |
| --- | --- |
| `token` empty, `clear_basic_auth` false | keep the stored credentials (if any) |
| `token` non-empty | replace them (validated) |
| `clear_basic_auth: true` | remove them (`token`, `token_enc` cleared, `token_key_version` 0). Sending a `token` as well is a `field: "token"` error |

**Re-entry on host change.** If credentials are stored, none are sent, `clear_basic_auth` is false, and the **effective origin** of the Base URL changes, the update fails with `400 PROVIDER_VALIDATION_FAILED`, `field: "token"`, `error: "Enter the Basic Auth credentials again, or remove them, when changing the server URL"`. A stored config that cannot be parsed counts as a change. With no stored credentials, changing the URL needs nothing extra.

Decision 3, confirmed with reasoning:

- **Keyed on the Base URL only.** The rule protects a secret the admin cannot see (write-only) from being sent somewhere it was not entered for. Basic Auth on Apprise is per server, not per key, so a new config key on the same server sends the credentials to the same place.
- **The config key itself does not need re-entry**, even though it acts like a password when the Apprise server has no auth (§2.3). It is not write-only: admins see it in the form and in the display URL. Re-entering a value that is already on screen protects nothing. It is still treated as sensitive: never logged, redacted for non-admins (§5).
- **Origin, not just host (deliberate difference from Pinglet, which compares `pingletEffectiveHost`):** the comparison is lower-cased `scheme://host[:port]`. Since #2366, plain HTTP to a private Apprise server is a normal **production** setup, and Basic Auth over HTTP is readable on the wire, so moving the same host from `https` to `http` must also ask for the credentials again. A spurious difference (`https://a` vs `https://a:443`) only asks for re-entry, which fails safe.

#### Validation errors: `400`

Existing envelope with `field` (`respondProviderValidationError`). Messages are fixed strings and never echo the value.

| `field` | Rule (server-side, create and update) |
| --- | --- |
| `apprise` | object present for type `apprise` |
| `apprise.base_url` | **required**. Shared `normalizeProviderBaseURL` (§3.4.1) with `s.addressPolicyFor(appriseProviderType)`: parses, has a host, no userinfo, query or fragment; scheme `https`, or `http` when the policy makes HTTP possible (`envAllowHTTP` or `privateNetworks`); then `validateAppriseBaseURLFunc` (default `validateNotifyDestination`: DNS, private/loopback rules, private-only HTTP). Trailing `/` trimmed. Messages: the shared private-network message (`This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.`) when the address fails only because the opt-in is off; otherwise "Server URL must be an HTTPS address with a host and no username, query or fragment" (or the http-or-https variant when HTTP is possible), or "Server URL could not be resolved or is not allowed" |
| `apprise.config_key` | trimmed, `^[A-Za-z0-9_-]{1,128}$` (Hermes and Apprise API's own rule, nothing stricter or looser) |
| `apprise.tag` | optional, trimmed, at most 256 characters, no control characters. Otherwise passed verbatim, never parsed. (Hermes has no limit; 256 is Charon's own cap for a stored display value, far above real tag expressions) |
| `apprise.notify_type` | `""` or info/success/warning/failure, case-insensitive, stored lower-case |
| `apprise.format` | `""` or text/markdown/html, case-insensitive, stored lower-case |
| `token` | optional. When present: contains `:`; username (before the first `:`) is 1-128 characters; password (after it) is 1-256 characters; neither has control characters; username does not end with, and password does not start with, whitespace (the handler trims the whole string, so edge whitespace elsewhere cannot survive; the UI rejects it up front). On update: required by the host-change rule above. With `clear_basic_auth`: must be empty |
| `config` (template `custom`) | renders valid JSON (existing check), **and** is a JSON object with a non-empty string `body`, any `type`/`format` key is a string exactly matching an allowed value (case-sensitive, as Hermes `checkPayloadEnum`), and **every key is in `{body, title, type, format, tag}`**. Anything else, in particular `urls` or `attach`, is rejected with "Custom template may only set body, title, type, format and tag" |

Why both username and password are required when credentials are used: Hermes sends the header when either is set, and RFC 7617 allows an empty user id, but both Apprise auth options (`APPRISE_USER`/`APPRISE_PASSWORD`, nginx `htpasswd`) expect both. Requiring both gives an inline error instead of a 401 at test time. Why split on the **first** `:`: RFC 7617 forbids `:` in the user id, so the split is unambiguous and the password may contain `:`.

Why the custom-template key allowlist: Hermes does not strip a template-rendered `urls` key in stateful mode (§2.2), so without it a custom template could re-introduce the stateless mode the user ruled out. `attach` makes the Apprise server fetch URLs. Both are out of scope; an allowlist is simpler to reason about than a denylist.

#### `POST /api/v1/notifications/providers/test` and `/preview` (admin)

Contracts unchanged. The type-agnostic `TOKEN_WRITE_ONLY` guard already covers Apprise. A test send to a private Apprise server while the opt-in is off answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` (existing code, via `providerDestinationURL`, §3.4.3). Preview reads defaults from the request body's `apprise` object, never from `service_config` (§3.4.5).

### 3.4 Backend component design

#### 3.4.1 Shared typed-settings helpers (Commit 2: refactor, no behaviour change)

Re-verified: `providerTypeSpec` today has exactly `JSONTemplates`, `HasToken`, `FlagKey`, `FlagDefault`, `SelfHostedServer`. Neither `TypedSettings` nor `NativeDetailedTemplate` exists. Pinglet's helpers become shared so Apprise does not copy them. Every Pinglet message and response stays byte-identical.

`backend/internal/services/notification_provider_types.go`, extend the table:

```go
type providerTypeSpec struct {
    JSONTemplates    bool
    HasToken         bool
    FlagKey          string
    FlagDefault      bool
    SelfHostedServer bool // unchanged (#2366)
    // TypedSettings: the server builds ServiceConfig from a typed request object and derives URL.
    // Only these types may have service_config written by CreateProvider/UpdateProvider.
    TypedSettings bool
    // NativeDetailedTemplate: "detailed" goes to the Hermes provider's own template instead of the
    // legacy flat-shape translation (types with no legacy consumers and their own payload schema).
    NativeDetailedTemplate bool
}
func providerHasTypedSettings(providerType string) bool
func providerUsesNativeDetailedTemplate(providerType string) bool
```

`pinglet` gets both new fields set. `UpdateProvider`'s `updates["service_config"]` and `resolveTemplateFields` use the helpers instead of `== pingletProviderType`.

New `backend/internal/services/notify_typed_settings.go` (moved from `notify_pinglet.go`, generalised):

```go
// privateDestinationDisabledMessage is the save-path field message for a server refused only because it is
// on a private network and the opt-in is off. Text identical to today's pingletPrivateDisabledMessage.
const privateDestinationDisabledMessage = `This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.`

// normalizeProviderBaseURL runs the structural checks, then validate (the network check), under policy.
// field names the API field for errors ("pinglet.base_url"). When the URL fails only because the
// private-network opt-in is off (diagnosePrivateDestinationWith with the same validate hook), the error
// is privateDestinationDisabledMessage. Returns the URL without a trailing slash, "" when raw is blank.
func normalizeProviderBaseURL(raw string, policy notifyAddressPolicy, field string,
    validate func(string, notifyAddressPolicy) error) (string, error)
// normalizeConfiguredEnum lower-cases and trims; "" is valid. (was normalizePingletEnum)
func normalizeConfiguredEnum(value string, allowed map[string]bool) (string, bool)
// payloadEnumValid: key absent, or a string exactly equal to an allowed value. (was pingletPayloadEnumValid)
func payloadEnumValid(payload map[string]any, key string, allowed map[string]bool) bool
// urlOrigin returns lower-cased scheme://host[:port], or "" when raw cannot be parsed.
func urlOrigin(raw string) string
// parseTypedServiceConfig decodes stored JSON into T. Fails closed on empty or invalid JSON.
func parseTypedServiceConfig[T any](raw, providerType string) (T, error)
```

`hasNonEmptyStringField` and `previewStringField` move to the same file unchanged. Pinglet keeps its own required/blank handling (blank base URL = default server) by calling `normalizeProviderBaseURL(raw, policy, "pinglet.base_url", validatePingletBaseURLFunc)` and treating `""` as default. `isPrivateDisabledDiagnosis` folds into `normalizeProviderBaseURL`. `pingletPrivateDisabledMessage` is renamed to `privateDestinationDisabledMessage` (same text). Its only test reference (`notify_pinglet_private_test.go`) changes the identifier and nothing else. `notify_pinglet_test.go` is unmodified.

Handler (`notification_provider_handler.go`):

- `toModel()` copies a typed object only when the request type owns it: `pinglet` → `Pinglet`, `apprise` → `Apprise` (Commit 3 adds the second line). Factor the type check into one `strings.ToLower(strings.TrimSpace(r.Type))` local.
- `presentProvider` uses a `switch p.Type` for the views.
- **Test-failure classification gets the provider type**: `classifyProviderTestFailure(providerType string, err error)`. Both callers in `Test` pass a type: the email branch passes `"email"`, the main branch passes the stored row's `provider.Type`. The `ErrPrivateDestinationDisabled` and `ErrProviderCredentialUnreadable` branches stay first and type-agnostic. The Pinglet branch becomes a table:

```go
// providerSettingsErrorRule maps a provider's own settings or template errors (raised by Hermes before any
// request is sent) to a fixed, value-free message.
type providerSettingsErrorRule struct{ prefix, message string }
var providerSettingsErrorRules = map[string]providerSettingsErrorRule{
    "pinglet": {"pinglet ", "Pinglet settings are invalid. Edit the provider and check the namespace, topic, server URL and template"},
}
```

  A match is `strings.HasPrefix(errText, rule.prefix) || strings.HasPrefix(errText, "invalid json payload")`, **only for the row's type**. Same position in the chain as today (after the URL, status and outbound branches), same code `PROVIDER_TEST_VALIDATION_FAILED`. Pinglet answers are unchanged. An `invalid json payload` error on a non-Pinglet type no longer gets the Pinglet message. It falls to `PROVIDER_TEST_FAILED`, which is what it got before Pinglet existed (F4). The `isPingletSettingsError` tests are rewritten as table tests of the rule.

- `notificationProviderRedactedFields` stays a literal list (it is one line); Commit 3 appends `"apprise"`.

Frontend:

- `notificationProviderMeta.ts`: add `dedicatedFields?: boolean` to `ProviderTypeMeta` ("the type renders its own settings component; hide the generic URL and token blocks") and `providerHasDedicatedFields(type)`. Set it for `pinglet`. `ProviderForm` in `Notifications.tsx` uses it instead of `!isPinglet` for the generic URL and token blocks.
- New `frontend/src/components/notifications/providerUrl.ts`: `effectiveOrigin(url)`, `isPlainHttpUrl(url)`, and `isHttpUrl(url, { allowPrivateHttp })` (https always; http only when `allowPrivateHttp`; host required; no userinfo, query or fragment). `pingletSettings.ts` keeps its exports (`isValidPingletBaseUrl`, `isPlainHttpPingletBaseUrl`, `pingletEffectiveHost`) as thin wrappers so Pinglet tests do not change.

#### 3.4.2 Apprise settings (Commit 3): `backend/internal/services/notify_apprise.go`

```go
const appriseProviderType = "apprise"
const (
    appriseTagMaxLength      = 256
    appriseUsernameMaxLength = 128
    apprisePasswordMaxLength = 256
)
// appriseConfigKeyPattern mirrors configKeyPattern in Hermes providers/apprise v0.6.0 (and Apprise API's key rule).
var appriseConfigKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
// Mirrors validNotifyTypes / validFormats in Hermes providers/apprise v0.6.0.
var (
    appriseNotifyTypes = map[string]bool{"info": true, "success": true, "warning": true, "failure": true}
    appriseFormats     = map[string]bool{"text": true, "markdown": true, "html": true}
)
// appriseTemplateKeys are the only keys a custom template may render (see §3.3).
var appriseTemplateKeys = map[string]bool{"body": true, "title": true, "type": true, "format": true, "tag": true}

// validateAppriseBaseURLFunc is the network-check test hook, the same shape as validatePingletBaseURLFunc.
// Default: validateNotifyDestination(rawURL, policy), discarding the normalised URL.
var validateAppriseBaseURLFunc = func(rawURL string, policy notifyAddressPolicy) error

func normalizeAppriseSettings(s *models.AppriseSettings, policy notifyAddressPolicy) (appriseServiceConfig, error)
func appriseDisplayURL(cfg appriseServiceConfig) string           // {base}/notify/{PathEscape(key)}
func parseAppriseServiceConfig(raw string) (appriseServiceConfig, error)
func AppriseSettingsView(serviceConfig string) *models.AppriseSettings // nil when unreadable
// parseAppriseBasicAuth splits a stored or requested "username:password" on the first ':'.
// "" means no auth and returns ("", "", nil). Applies the token rules in §3.3.
func parseAppriseBasicAuth(token string) (username, password string, err error)
func validateApprisePayload(rendered string) error
func parseApprisePayload(rendered string) (map[string]any, error)
func storeAppriseSettings(provider *models.NotificationProvider, cfg appriseServiceConfig) error
func prepareAppriseUpdate(provider *models.NotificationProvider, existing models.NotificationProvider,
    replaceCredential bool, credential string, policy notifyAddressPolicy) (clearCredential bool, err error)
```

`normalizeAppriseSettings` calls `normalizeProviderBaseURL(s.BaseURL, policy, "apprise.base_url", validateAppriseBaseURLFunc)` and treats `""` as a `field: "apprise.base_url"` "Server URL is required" error (no default server).

**Provider-type table entry (Commit 3), with the private-network integration:**

```go
"apprise": {JSONTemplates: true, HasToken: true, FlagKey: FlagAppriseServiceEnabled, FlagDefault: true,
    SelfHostedServer: true, TypedSettings: true, NativeDetailedTemplate: true},
```

`SelfHostedServer: true` is what lets `addressPolicyFor("apprise")` return `privateNetworks: true` when the setting is on. It applies on save, test send and dispatch. Without it, the setting does nothing for Apprise and every LAN/Docker Apprise server is refused with no way out, which is the failure #2366 exists to prevent.

Service rules (`CreateProvider` / `UpdateProvider`), next to the Pinglet branches:

1. Non-typed-settings types: `ServiceConfig` untouched (existing rule, now via `providerHasTypedSettings`).
2. Create: `normalizeAppriseSettings(provider.Apprise, s.addressPolicyFor(appriseProviderType))`; if `provider.Token != ""`, `parseAppriseBasicAuth` must pass; `ClearBasicAuth` on create is ignored; `storeAppriseSettings`.
3. Update: `prepareAppriseUpdate(…, s.addressPolicyFor(appriseProviderType))` validates settings; if `ClearBasicAuth`, a non-empty token is an error, otherwise it returns `clearCredential = true`; if a replacement token is sent, it is validated; otherwise, when `existing.HasStoredToken()`, compare `urlOrigin` of the stored and new Base URL (unparseable stored config = changed) and apply the re-entry rule.
4. `clearCredential` makes `UpdateProvider` write `token = ""`, `token_enc = ""`, `token_key_version = 0` into `updates` (a new branch next to `replaceCredential`), and clears `provider.LegacyToken`/`TokenEnc`/`TokenKeyVersion` on the returned struct, so `has_token` becomes false. Only Apprise can request it.
5. Custom templates: `validateCustomProviderTemplate` runs `validateApprisePayload` for Apprise, and an empty custom template is an error, as for Pinglet.

`ProviderTypeHasToken("apprise")` is true, so the existing "type without a credential clears it" logic leaves the token alone.

Turning the private-network setting **off** later does not touch saved providers (same as Gotify, Ntfy, webhook and Pinglet today). Their sends are refused at dispatch, and a test send answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`.

#### 3.4.3 Dispatch wiring (Commit 4)

- Already in Commit 3 (so the allowlist and the registry consistency test agree): blank import `_ "github.com/styxworks/hermes/providers/apprise"`, `FlagAppriseServiceEnabled = "feature.notifications.service.apprise.enabled"`, and the table entry above. Between Commits 3 and 4 a saved Apprise provider fails closed in Hermes ("apprise base URL is not configured", logged, nothing sent). The commits never ship separately.
- `registryTypeForProvider("apprise")` returns `"apprise"` unchanged (decision 6); a test pins it.
- `providerConfigMap` `case appriseProviderType`: parse `ServiceConfig` (error → no send), set `base_url`, `config_key`, `tag`, `notify_type`, `format`; split `provider.Token` with `parseAppriseBasicAuth` into `basic_auth_user`/`basic_auth_password` (an unparseable stored credential is an error, so nothing is sent with half a credential). **`urls` is never set.** Doc comment gains the Apprise line.
- `providerDestinationURL` `case appriseProviderType`: return the stored `base_url` (unreadable config → `"", false`, as Pinglet). The test-send diagnosis then checks the server Apprise actually sends to, not the display column. Doc comment lists Apprise.
- `resolveTemplateFields`: `detailed` passes through for Apprise (via `NativeDetailedTemplate`). Without this every Apprise send with Detailed fails (§2.2).
- `notifyMessageDataFor`: Apprise keeps the legacy four-key `Data`. Built-ins never render it; custom templates can still use `.Data.HostName` and so on.
- **Transport for Apprise (D2, recommended): a per-type transport profile.** Today `wrapperFor(providerType)` calls `newNotifyTransportWrapper(s.addressPolicyFor(providerType), s.reservedGuard.Check)`, and `notifyClientFactoryFor` hardcodes `notifyClientTimeout` in **two** places: the safe client's `WithTimeout` (via `notifyClientOptions`) and the `http.Client{Timeout: …}` it builds for the private-only plain-HTTP route. Change:

  ```go
  // notifyTransportProfile is the timeout and retry budget for one provider type's dispatch.
  type notifyTransportProfile struct {
      timeout     time.Duration
      maxAttempts int
  }
  var defaultNotifyTransportProfile = notifyTransportProfile{timeout: notifyClientTimeout, maxAttempts: 3}
  // appriseClientTimeout stays under the 60 s notificationSendTimeout.
  const appriseClientTimeout = 30 * time.Second
  // appriseTransportProfile: one attempt, no retries (D2).
  var appriseTransportProfile = notifyTransportProfile{timeout: appriseClientTimeout, maxAttempts: 1}
  func notifyTransportProfileFor(providerType string) notifyTransportProfile
  func newNotifyTransportWrapper(policy notifyAddressPolicy, guard network.DialGuard, profile notifyTransportProfile) *transport.Wrapper
  func notifyClientFactoryFor(policy notifyAddressPolicy, guard network.DialGuard, timeout time.Duration) transport.ClientFactory
  ```

  `wrapperFor` passes `notifyTransportProfileFor(providerType)`. Both timeout sites in `notifyClientFactoryFor` use the passed timeout. Otherwise Apprise over plain HTTP to a LAN server, now the most common setup, would keep the 10 s timeout. `WithNotifyTransportWrapper` keeps overriding every type in tests; no new option is added. Every other type keeps 10 s / 3 attempts byte for byte. Reason: a timeout or 5xx after the Apprise server has started its fan-out is retried today, which re-sends to every destination (§2.2, §2.3: a 504 means the worker may still be running). A lost notification after one failed attempt is better than duplicates to every destination. 424 partial failures are 4xx and were never retried. If the user rejects D2, Apprise uses the default profile and the docs warn about large configs.
- Logging unchanged: provider name only. Never log `ServiceConfig`, the config map or the display URL (it contains the config key).

#### 3.4.4 Test-failure classification (Commit 4)

- `providerSettingsErrorRules["apprise"] = {"apprise ", "Apprise settings are invalid. Edit the provider and check the server URL, config key, type, format and template"}`. Covers `apprise base url …`, `apprise config key …`, `apprise type/format … is not supported`, `apprise payload …`, and the shared `invalid json payload`. `failed to send apprise notification: …` does not start with `apprise` followed by a space and keeps its transport code. `apprise: URLs must …` (the stateless-mode guard) cannot happen because Charon never sets `urls`. If it ever did, it starts with `apprise:` (colon, no space), so it does not match the prefix and falls through to `PROVIDER_TEST_FAILED`, which is correct for an internal error.
- `ErrPrivateDestinationDisabled` keeps priority over everything Apprise-specific: a private Apprise server with the opt-in off answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`, never a URL or settings message.
- Apprise status hints, applied only when the row's type is `apprise` (a small `providerStatusMessages` map keyed by type and status, checked before the generic status switch):
  - 404 → `PROVIDER_TEST_ENDPOINT_NOT_FOUND`, "Your Apprise server has no configuration saved under this key. Check the config key"
  - 424 → `PROVIDER_TEST_REMOTE_REJECTED`, "Your Apprise server could not deliver to at least one destination, or no destination matched the tag. Check the Apprise server's logs and the tag"
  - 401/403 keep the generic auth message.

#### 3.4.5 Preview (Commit 4)

Decision: **reuse the Pinglet preview machinery; do not invent a simpler path.** Apprise's minimal and detailed templates are identical, which removes one local template copy, but the preview still has to apply defaults (`type`, `format`, `tag`), validate custom templates and re-marshal with sorted keys exactly as Hermes does. Dropping that would make Apprise the one typed provider whose preview differs from the real request, which is the bug tracked in #2336.

`renderApprisePreview(p models.NotificationProvider, data map[string]any) (string, any, error)`:

1. Data source: `p.Apprise` from the request body (unsaved form). Never `ServiceConfig`.
2. `notify.Message` from the flat payload (shared builder extracted from `renderPingletPreview` in Commit 4: `previewMessageFor(providerType, data)`).
3. Template: `apprisePreviewTemplate` (one local copy of the Hermes built-in, used for both `minimal` and `detailed`), or `p.Config` for custom. Selection mirrors `render.SelectTemplate`.
4. `webhook.RenderPreview`, `parseApprisePayload`, then add lower-cased `type`/`format` and trimmed `tag` when absent, `json.Marshal`.

Preview never makes a network request, so the address policy does not apply to it.

**Drift guard:** a unit test sends the same message and settings through the real Hermes apprise sender to an `httptest.Server` and compares the captured body with the preview as parsed JSON. Cases: minimal with and without title, **detailed equals minimal**, custom with and without template `type`, defaults for type, format and tag.

#### 3.4.6 Security events, backup, downgrade, key rotation

Identical to Pinglet (its §3.4.4 and §3.4.5): `providerReceives` is type-agnostic; backup carries `service_config` and `token_enc`; on a build without Apprise, reconciled rows stay `enabled` but are never dispatched and resume on re-upgrade, never-reconciled rows are disabled; `crypto/stores.go` re-seals the Basic Auth credential on key rotation. A cleared credential (`token_enc = ""`) is skipped by rotation as any empty row is. The private-network setting is a `settings` row and travels with backups like any other setting.

### 3.5 Error handling

| Scenario | Behaviour |
| --- | --- |
| Stored `service_config` corrupt or empty at dispatch | `buildNotifySender` errors, warning logged (name only), nothing sent; test returns `PROVIDER_TEST_FAILED` |
| Stored credential not `user:pass` (corrupt) at dispatch | Same as above |
| Stored `service_config` corrupt on update with stored credentials | Treated as an origin change: credentials must be re-entered or cleared |
| Credentials cannot be opened (rotated key missing) | Existing `PROVIDER_CREDENTIAL_UNREADABLE` |
| Base URL on a LAN or Docker network, opt-in **off** | Rejected at save, `apprise.base_url`, the shared private-network message naming the setting. Test send of an already-saved row: `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`. Event dispatch: refused, logged by name |
| Base URL on a LAN or Docker network, opt-in **on** | Accepted (HTTP or HTTPS). Rechecked at dispatch by the wrapper, and plain HTTP is re-checked at connect time (private-only dial guard) |
| Plain `http://` to a public address in production | Rejected at save, `apprise.base_url`, whatever the opt-in says: opt-in off → structural "must be an HTTPS address" message; opt-in on → "Server URL could not be resolved or is not allowed" (the private-only HTTP check fails). Never the private-network message |
| Loopback, link-local or metadata address in production | Rejected at save, "Server URL could not be resolved or is not allowed", whatever the opt-in says |
| Apprise 401/403 | `PROVIDER_TEST_AUTH_REJECTED`; dispatch logs an error; no retry |
| Apprise 404 / 424 | Apprise-specific messages (§3.4.4); no retry |
| Apprise 5xx, timeout | Not retried with D2 (one attempt, 30 s); otherwise the wrapper retries up to 3 times |
| Flag `feature.notifications.service.apprise.enabled=false` | Not dispatched; CRUD still works |

---

## 4. Frontend Design

### 4.1 Types and API (Commit 5)

```ts
export type AppriseNotifyType = '' | 'info' | 'success' | 'warning' | 'failure';
export type AppriseFormat = '' | 'text' | 'markdown' | 'html';
/** Typed Apprise settings. Basic Auth credentials are not part of this object; they travel in `token`. */
export interface AppriseSettings {
  base_url: string; config_key: string; tag: string;
  notify_type: AppriseNotifyType; format: AppriseFormat;
  /** Request-only: true removes the stored Basic Auth credentials. */
  clear_basic_auth?: boolean;
}
// NotificationProvider gains: apprise?: AppriseSettings;
```

`sanitizeProviderForWriteAction`: keeps `apprise` only for `type === 'apprise'`, removes `url` for both typed-settings types (via a `providerHasDedicatedFields` check), removes `pinglet`/`apprise` for every other type.

Meta entry: `apprise: { userEntersToken: true, jsonTemplates: true, dedicatedFields: true, tokenLabelKey: 'notificationProviders.appriseBasicAuthUsername', tokenPlaceholderKey: 'notificationProviders.appriseBasicAuthPasswordPlaceholder', urlPlaceholder: { literal: '' } }`. `userEntersToken` stays true so the sanitizer keeps `token`.

Form-only fields (never sent): `apprise_auth: { username: string; password: string }` on the form values type. Pure helper in `appriseSettings.ts`:

```ts
/** "" when both are blank (no auth or keep stored); otherwise "username:password". */
export const packAppriseBasicAuth = (username: string, password: string): string;
```

`ProviderForm`'s submit handler, for Apprise only, sets `gotify_token = packAppriseBasicAuth(...)` and deletes `apprise_auth` before calling `onSubmit`. The sanitizer then handles `token` as for any type.

### 4.2 `frontend/src/components/notifications/appriseSettings.ts` (new)

Client mirror of §3.3, server authoritative: `EMPTY_APPRISE_SETTINGS`, `isValidAppriseConfigKey` (same regex), `isValidAppriseTag` (≤ 256, no control characters), `isValidAppriseBaseUrl(value, allowPrivateHttp)` (required; wraps the shared `isHttpUrl`: `https:` always, `http:` only when `allowPrivateHttp`; host, no userinfo, query or fragment), `isPlainHttpAppriseBaseUrl` (wraps `isPlainHttpUrl`), `isValidAppriseUsername` (1-128, no `:`, no control characters, no leading or trailing whitespace), `isValidApprisePassword` (1-256, no control characters, no leading or trailing whitespace), `appriseEffectiveOrigin` (wraps the shared `effectiveOrigin`), `APPRISE_TEMPLATE_PRESETS` (`minimal` and `detailed` both `{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}`).

**Plain `http:` follows the private-network setting, exactly as Pinglet.** `AppriseProviderFields` reads `useNotificationNetworkSettings()` (`GET /api/v1/notifications/settings/network` is open to admins and users) and passes `allow_private_destinations` as `allowPrivateHttp`. With the setting off, an `http://` URL shows `appriseBaseUrlPrivateNetworkOff`, which names the setting, instead of the generic invalid message. With it on, `http://` passes the browser check, and the server still decides whether the host is actually private (a public `http://` address gets the server's field error). The browser cannot see the `CHARON_ENV` dev override, so in a development build with the setting off, an `http://` loopback URL is refused in the browser. Turning the setting on fixes that, as for Pinglet. This is dev-only and accepted.

### 4.3 Component: `frontend/src/components/notifications/AppriseProviderFields.tsx` (new)

Same props and structure as `PingletProviderFields`.

| Element | `data-testid` | Notes |
| --- | --- | --- |
| Intro line | `provider-apprise-intro` | "Sends to an Apprise API server you already run. Add destinations and tags on your Apprise server, then enter its address and config key here." Links to the docs section. Sets the expectation that Apprise is not built in |
| Server URL (required) | `provider-apprise-base-url` | `isValidAppriseBaseUrl(value, allowPrivateHttp)`. Placeholder `https://apprise.example.com`. Help (`appriseBaseUrlHelp`): "Your Apprise server's address, such as `https://apprise.example.com`. If the server is on your own network (for example `http://192.168.1.20:8000` or `http://apprise:8000`), an admin must first turn on \"Allow notification servers on my private network\" on the Notifications page." Error when `http:` and the setting is off: `appriseBaseUrlPrivateNetworkOff` (same wording as `pingletBaseUrlPrivateNetworkOff`) |
| Config key (required) | `provider-apprise-config-key` | Help: "The key your destinations are saved under on your Apprise server (letters, numbers, - or _)." |
| Advanced `<details>` (closed) | `provider-apprise-advanced` | |
| Tag | `provider-apprise-tag` | Help: "Only notify destinations with this tag. Use a comma for OR and a space for AND. Leave blank to notify destinations that have no tag." |
| Message type select | `provider-apprise-notify-type` | Default, Info, Success, Warning, Failure |
| Format select | `provider-apprise-format` | Default, Text, Markdown, HTML |
| Basic Auth username | `provider-apprise-auth-username` | `autoComplete="off"` |
| Basic Auth password | `provider-apprise-auth-password` | `type="password"`, `autoComplete="new-password"`. Help (`appriseBasicAuthHelp`) adds: "Over plain http:// these are sent unencrypted across your network." |
| Stored-credentials hint | `provider-apprise-auth-stored` | Shown when `has_token` and the origin is unchanged: "Credentials are saved. Leave blank to keep them." |
| Remove credentials checkbox | `provider-apprise-auth-clear` | Shown only when `has_token`. Checked: disables both inputs, sets `apprise.clear_basic_auth` |
| Re-enter hint | `provider-apprise-auth-reenter-hint` | Shown when `has_token` and the origin changed (including https→http on the same host); Advanced opens automatically so the inputs are visible |

Validation of the pair: both blank is fine (no auth, or keep stored) unless the origin changed with stored credentials and Remove is unchecked; then both are required. One filled and the other blank is an inline error ("Enter both username and password").

`ProviderForm` changes: `<option value="apprise">`; `providerHasDedicatedFields` hides the generic URL and token blocks; render `AppriseProviderFields` when `type === 'apprise'`; template presets from `APPRISE_TEMPLATE_PRESETS` and help text "Custom templates must include \"body\" and may set \"title\", \"type\", \"format\" and \"tag\""; no Detailed warning beyond a note that Detailed looks the same as Minimal for Apprise; preview request carries the form's `apprise`; reset merges `EMPTY_APPRISE_SETTINGS` with `initialData.apprise` and blanks `apprise_auth`.

`PrivateNetworkCard` needs no change: its description names providers as examples ("like Gotify, ntfy or a webhook receiver"), and Pinglet is not listed there either.

### 4.4 i18n

New keys under `notificationProviders.`: `apprise`, `appriseIntro`, `appriseDocsLink`, `appriseBaseUrl`, `appriseBaseUrlHelp`, `appriseBaseUrlInvalid`, `appriseBaseUrlPrivateNetworkOff`, `appriseConfigKey`, `appriseConfigKeyHelp`, `appriseConfigKeyInvalid`, `appriseAdvanced`, `appriseTag`, `appriseTagHelp`, `appriseTagInvalid`, `appriseNotifyType`, `appriseNotifyTypeInfo|Success|Warning|Failure`, `appriseFormat`, `appriseFormatText|Markdown|Html`, `appriseDefaultOption`, `appriseBasicAuthUsername`, `appriseBasicAuthPassword`, `appriseBasicAuthPasswordPlaceholder`, `appriseBasicAuthHelp`, `appriseBasicAuthStored`, `appriseBasicAuthClear`, `appriseBasicAuthReenterHint`, `appriseBasicAuthReenterError`, `appriseBasicAuthPairError`, `appriseBasicAuthInvalid`, `appriseTemplateHelp`, `appriseDetailedSameAsMinimal`. All 28 locales (English text where untranslated, existing practice). `frontend/src/__tests__/appriseLocales.test.ts` mirrors `pingletLocales.test.ts`.

---

## 5. Security Considerations

| Concern | Mitigation |
| --- | --- |
| Secret storage | Basic Auth goes through `sealProviderToken` (ciphertext with a key configured); `BeforeSave` fails closed on an unsealed in-memory token; key rotation covers it |
| Secret exposure | `Token json:"-"`; only `has_token` returned; credentials travel only in `token`, so the type-agnostic `TOKEN_WRITE_ONLY` guard on `/test` and `/preview` covers them; `presentProvider` overwrites `apprise` with the stored view. Unit test: marshalled response contains neither username nor password. Playwright: GET body and DOM never contain them |
| Credentials sent to a new destination | Origin-change re-entry rule (§3.3) |
| Config key as a capability | Never logged; redacted for non-admins (`apprise`, `url`, `service_config`); docs advise turning on Apprise auth. Not write-only, because admins must see and edit it |
| Cleartext Basic Auth | HTTPS required for public addresses under every production policy. Plain HTTP is possible in production **only** to RFC 1918/ULA/CGNAT addresses and only after an admin turns on the audited private-network setting (#2366), with the private-only dial guard re-checking at connect time. A scheme downgrade forces re-entry. Form help and docs say credentials over `http://` cross the LAN unencrypted |
| SSRF (Base URL) | Checked at save (`validateAppriseBaseURLFunc` → `validateNotifyDestination` under `addressPolicyFor("apprise")`) and on every send (wrapper validator + `SafeHTTPClient` dial checks + reserved-port guard). Userinfo, query, fragment rejected. Marking Apprise `SelfHostedServer` widens its reach to private ranges only when the admin-only, audited, default-off setting is on, the same trust decision already made for Gotify, Ntfy, webhook and Pinglet. Loopback, link-local and metadata stay blocked. The Base URL is admin-entered only. Destinations behind the Apprise server are that server's responsibility; Charon never sends `urls` or `attach` (template key allowlist) |
| Log redaction | Name only. Test captures logs during a failed send (401 from httptest) and asserts no username, password, `Basic` auth header or config key |
| Error echo | Hermes enum errors echo values; Charon returns fixed messages |
| Header injection | No control characters in credentials; `net/http` rejects bad header values |
| Redirects | Existing policy (default 0; `Authorization` dropped on different-hostname redirects). Pinglet's redirect test is extended to the Apprise sender |
| Authorisation | Create, update, delete, test, preview stay admin-only. The private-network setting stays admin-only to write |
| **GORM security scan** | **Required**: `backend/internal/models/**` changes (new `Apprise` field) and `UpdateProvider` gains the clear-credential `updates` keys. `./scripts/scan-gorm-security.sh --check` must report zero CRITICAL/HIGH (Commit 3 gate and QA) |
| Commit scope | Not a security fix: `feat(notifications):`, never `(security)` |

---

## 6. Test Plan

All commands run in the **foreground** and block until done (`CLAUDE.md` Execution Discipline). Dev agents run scoped tests only; QA runs the full DoD once.

### 6.1 Backend (`go test ./internal/services/... ./internal/api/handlers/... ./internal/models/...`)

| File | Cases |
| --- | --- |
| `services/notification_provider_types_test.go` | Commit 2: `TypedSettings`/`NativeDetailedTemplate` true for pinglet only, false for the rest; `TestNotificationProviderTypes_PinsCurrentPolicy` unchanged otherwise. Commit 3: apprise row (allowlist, token, JSON templates, flag default true, flag off → not dispatchable, `SelfHostedServer` true, both new fields true); `TestSupportedNotificationProviderTypes_ListsTenSortedTypes` becomes `…ListsElevenSortedTypes` with `apprise`. Consistency: `SupportedNotificationProviderTypes()` ⊆ `notify.RegisteredTypes()` |
| `services/notify_address_policy_test.go` | **Commit 3:** `TestProviderTypeSelfHostedServerFlag` positive list becomes `{"gotify", "ntfy", "webhook", "pinglet", "apprise"}` (negative list unchanged) |
| `services/notify_private_destinations_test.go` | **Commit 3:** `TestAddressPolicyFor_SettingCountsOnlyForSelfHostedTypes` positive list gains `"apprise"` (setting on → `privateNetworks` true). **Commit 4:** `TestProviderDestinationURL` gains Apprise rows (stored `base_url` returned, not the display URL; corrupt config → `false`); a `TestTestProviderViaNotify_…` case for an Apprise row on `https://192.168.1.5` with the setting off → `ErrPrivateDestinationDisabled`, nothing sent |
| `services/notify_typed_settings_test.go` (new, Commit 2) | `normalizeProviderBaseURL` (moved Pinglet cases plus a custom field name; private address with policy off → `privateDestinationDisabledMessage`; private http with `privateNetworks` → accepted; public http with `privateNetworks` → "could not be resolved or is not allowed", not the private message; link-local with `privateNetworks` → refused), `normalizeConfiguredEnum`, `payloadEnumValid`, `urlOrigin` (case, port, scheme, unparseable), `parseTypedServiceConfig` |
| `services/notify_pinglet_test.go` | **Unmodified in Commit 2** (proves no behaviour change) |
| `services/notify_pinglet_private_test.go` | Commit 2: identifier rename only (`pingletPrivateDisabledMessage` → `privateDestinationDisabledMessage`); inputs and assertions unchanged |
| `services/notify_apprise_test.go` (new) | `validateAppriseBaseURLFunc` stubbed except named IP-literal cases. `normalizeAppriseSettings`: valid; base URL empty, userinfo, query, fragment, `http` under the strict policy / env policy / private policy, trailing slash, stub error; config key empty, 129 chars, `a b`, `a.b`, `a/b`, `A_b-9`; tag 257 chars, control char, `dev, qa` kept verbatim; notify_type/format `"WARNING"` → `warning`, bad values. `appriseDisplayURL` (escaping). `parseAppriseBasicAuth`: `""`, `u:p`, `u:p:q` → password `p:q`, `:p`, `u:`, no colon, control chars, length limits, `u :p`, `u: p`. `validateApprisePayload`: missing body, non-string body, `"type":"failure"` ok, `"type":"Failure"` rejected, `urls` key rejected, `attach` rejected, `tag` allowed |
| `services/notify_apprise_private_test.go` (new, Commit 3, mirrors `notify_pinglet_private_test.go`, real validator, IP literals so no DNS) | Setting off: `https://192.168.1.5`, `http://192.168.1.5:8000`, `http://[fd00::1]:8000` → `apprise.base_url` with `privateDestinationDisabledMessage`. Setting on: `http://192.168.1.5:8000/` accepted and stored without the slash. Setting on: `http://1.1.1.1` refused, not the private message. Setting off: `http://1.1.1.1` keeps the structural HTTPS message. Setting on: `https://169.254.1.2` refused, not the private message. Through the service: `CreateProvider` with the setting stored on accepts `http://192.168.1.5:8000`; with it off returns the private message (proves `addressPolicyFor("apprise")` is wired) |
| `services/notification_service_test.go` | Create: settings stored, URL derived, client URL ignored, no token → `has_token` false, token sealed, nil `Apprise` → `apprise` error. Update: empty token keeps credentials on same origin; config key or tag change keeps them; origin change with stored creds and no token → `field: token`; origin change with no stored creds → ok; scheme change https→http on the same private host (setting on) → `token` error; new creds + new origin → ok; `clear_basic_auth` → token columns empty, `has_token` false; clear + token → error; corrupt stored config with creds → `token` error. Regressions: Web Push and Pinglet `service_config` untouched by Apprise paths |
| `services/notify_provider_adapter_test.go` | `providerConfigMap` keys for Apprise, no `urls` key, Basic Auth split, empty token → no auth keys, corrupt config/credential → error. `resolveTemplateFields("detailed")` passes through for Apprise. `registryTypeForProvider("apprise") == "apprise"`. End to end via `buildNotifySender` + a real wrapper + `httptest.Server` (`notifyTestExactAllow` set to `127.0.0.1`, as the #2366 tests do): path `/notify/charon`, `Authorization: Basic …` present only with creds, body for minimal, detailed, custom, defaults vs template override, tag. Dispatch ignores the `url` column |
| `services/notify_client_adapter_test.go` | D2: `notifyTransportProfileFor("apprise")` is 30 s / 1 attempt, every other type 10 s / 3; `notifyClientFactoryFor(policy, nil, 30*time.Second)` returns a client with `Timeout == 30s` under both the strict and the private policy (the latter covers the private-only plain-HTTP client); a wrapper built from `wrapperFor("apprise")` does one attempt on 503 (server counts requests) while `wrapperFor("gotify")` does three. Redirect from `127.0.0.1` to `localhost` drops `Authorization` for Apprise. Existing callers updated for the new signatures; their assertions unchanged |
| `services/notification_service_template_test.go` | Apprise preview drift guard (§3.4.5); preview ignores `ServiceConfig` |
| `services/security_event_notifier_test.go` | Apprise subscribed to WAF → summary true, event reaches httptest; flag off → not sent |
| log-capture test (new or `notification_service_send_context_test.go`) | Failed Apprise send logs no username, password, `Basic` auth prefix or config key |
| `handlers/notification_provider_handler_test.go` | Commit 2: classifier table keeps every Pinglet answer; `invalid json payload` on a webhook row → `PROVIDER_TEST_FAILED`; `ErrPrivateDestinationDisabled` still wins for every type. Commit 3: Apprise create/update happy path, `has_token`, no secret in body; 400 with `field` (including the private-network message on `apprise.base_url`); non-admin redacts `apprise`/`url`/`service_config`; `apprise` ignored for Discord; `clear_basic_auth` never echoed. Commit 4: every Hermes Apprise message in §2.2 → `PROVIDER_TEST_VALIDATION_FAILED` with the Apprise message; `failed to send apprise notification: provider returned status 401` → AUTH_REJECTED; 404 and 424 → Apprise messages; 404 on a Gotify row keeps the generic message; DNS failure → DNS_FAILED; wrapped `ErrPrivateDestinationDisabled` on an Apprise row → `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` |
| `models/notification_provider_test.go` | `Apprise` is `gorm:"-"`, JSON tag `apprise` |

**Live smoke test (merge gate, not CI):** `backend/internal/services/apprise_live_test.go`, build tag `//go:build apprise_live`, reading `APPRISE_BASE_URL`, `APPRISE_CONFIG_KEY`, optional `APPRISE_USER`/`APPRISE_PASSWORD`/`APPRISE_TAG`, and `APPRISE_ALLOW_PRIVATE=true` to build the wrapper with the private policy (`resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), true, true)`) for a LAN address. It sends minimal, custom with `type`, and a tag case through `buildNotifySender` and `newNotifyTransportWrapper(…, appriseTransportProfile)`. Gate: `go vet -tags apprise_live ./internal/services/`.

### 6.2 Frontend (`npx vitest run <files>`)

| File | Cases |
| --- | --- |
| `src/api/__tests__/notificationProviderMeta.test.ts` | `dedicatedFields` for pinglet (Commit 2) and apprise (Commit 5) |
| `src/api/__tests__/notifications.test.ts` | Sanitizer keeps `apprise` and `token`, drops `url` for Apprise; drops `apprise` for Discord |
| `src/components/notifications/__tests__/providerUrl.test.ts` (new, Commit 2) | `effectiveOrigin`, `isPlainHttpUrl`, `isHttpUrl` with and without `allowPrivateHttp` |
| `src/components/notifications/__tests__/appriseSettings.test.ts` (new) | Every validator, including `isValidAppriseBaseUrl` with `allowPrivateHttp` false (http refused) and true (http accepted), blank refused; `packAppriseBasicAuth` (both blank → `""`, `u`/`p:q` → `u:p:q`) |
| `src/components/notifications/__tests__/AppriseProviderFields.test.tsx` (new) | Required fields; Advanced closed; key/tag/URL errors; `http://192.168.1.20:8000` with the network-settings query mocked off → `appriseBaseUrlPrivateNetworkOff`, mocked on → valid; pair error; stored hint; Remove disables inputs and sets the flag; origin change (including https→http) shows the re-enter hint and requires creds |
| `src/pages/__tests__/Notifications.apprise.test.tsx` (new, shape of `Notifications.pinglet.test.tsx`) | Choosing Apprise hides URL/token blocks; submit payload (`apprise`, packed `token`, no `apprise_auth`, no `url`); edit prefill; preview carries `apprise`; switching to Discord clears it |
| `src/pages/__tests__/Notifications.roles.test.tsx` | Non-admin row for Apprise |
| `src/__tests__/appriseLocales.test.ts` (new) | All 28 locales have every key |

### 6.3 Playwright (`--project=firefox` only)

`tests/settings/apprise-notification-provider.spec.ts` (new, modelled on `pinglet-notification-provider.spec.ts`, `page.route` mocks, `test.describe.configure({ mode: 'serial' })` as in `notifications-private-destinations.spec.ts`):

- Form: Apprise option; intro text; base URL and config key visible; generic URL and token blocks hidden; Advanced closed, opening it shows tag, type, format, username, password.
- CRUD: create (body `type=apprise`, `apprise{…}`, `token="user:pass"`, no `url`); create without auth (no `token`); edit keeping creds (no `token`); edit changing base URL with stored creds requires creds; remove creds (`clear_basic_auth: true`, no `token`); test; delete.
- Private network: with `GET /api/v1/notifications/settings/network` mocked to `{"allow_private_destinations": false}`, `http://192.168.1.20:8000` shows the private-network inline error and blocks submit; mocked to `true`, the same URL submits. A mocked test-send answer `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` shows its message.
- Security: GET body and DOM never contain the password; password input is `type=password`.
- Validation: bad config key (`bad key`) and missing base URL block submit; a server 400 with `field: apprise.base_url` shows a toast.
- `tests/settings/notifications-payload.spec.ts`: an Apprise scenario (separate `test.fixme` in Commit 1).

Run: `npx playwright test tests/settings/apprise-notification-provider.spec.ts tests/settings/notifications-payload.spec.ts --project=firefox`.

### 6.4 Live smoke test (merge blocker)

**Warranted, yes.** Hermes's Apprise sender has only been tested against `httptest`, and the risky parts are server behaviour Charon cannot mock with confidence: the 404/424 codes, tag semantics, Basic Auth, and fan-out timing. Unlike Pinglet, no account is needed: QA runs a throwaway `caronc/apprise` container, saves a config whose destination is a `json://` (or `form://`) receiver the tester controls, and removes the container afterwards. Nothing is added to Charon's image or compose files.

**Setup (primary, production mode):** run Charon with its normal production settings (no `CHARON_ENV` dev override). Attach the Apprise container to the same Docker network as the Charon container (`docker network connect`), so its Base URL is `http://apprise:8000`. That is exactly the setup users have. An admin turns on **Allow notification servers on my private network**. Charon's compose files are not edited.

Checklist (`docs/issues/apprise-notification-provider-manual-testing.md`, results in the QA report):

1. Minimal send reaches the receiver; record the status.
2. Detailed is identical to Minimal.
3. `type` and `format` arrive as configured; template override wins.
4. Tag: matching tag delivers; non-matching tag → 424 → the Apprise 424 message; blank tag with only tagged destinations → record the result.
5. Wrong config key → 404 → the Apprise 404 message.
6. `APPRISE_AUTH_REQUIRED=yes`: no creds → 401 → auth message; right creds → delivered; password containing `:` works.
7. Slow fan-out: a destination that sleeps longer than 10 s but less than 30 s delivers once; one that sleeps longer than 30 s produces exactly one delivery attempt at the receiver (D2).
8. A security event reaches the receiver end to end.
9. `docker logs` contain neither the password, the `Basic` auth prefix, nor the config key.
10. Backup with an Apprise provider, restore, send still works.
11. Kill switch via `POST /api/v1/settings` stops and resumes sends.
12. **Private-network opt-in:**
    - **(primary)** With the setting **on**, `http://apprise:8000` and the host's LAN address (`http://<lan-ip>:8000`) both save, test-send and deliver in production mode.
    - **(secondary)** With the setting **off**, saving a new Apprise provider on `http://apprise:8000` is refused with the field message naming the setting. A test send on the already-saved provider answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`. An event send is refused and logged by provider name only. Turning the setting back on restores delivery with no edit to the provider.
    - With the setting on, an `http://` **public** address is still refused on save.

---

## 7. Documentation Updates (Commit 7)

| File | Change |
| --- | --- |
| `docs/features/notifications.md` | Apprise in "Supported Services"; new `### Apprise` after Pinglet: "Apprise is not built into Charon; you need your own Apprise API server", setup steps, what lives on the Apprise server vs. in Charon (§1.1 table), tag syntax, Basic Auth (and that it is unencrypted over `http://`), the config key acting like a password when auth is off, reachability (point to the existing "Notification Servers on Your Own Network" section in that same file for LAN/Docker servers), templates (`body` required, allowed keys), troubleshooting for 401, 404, 424 and the private-network refusal, downgrade note, kill-switch note. Add "a self-hosted Apprise server" to the provider list in the "Notification Servers on Your Own Network" section |
| `docs/features.md` (~line 423) | Add Apprise to the provider sentence, phrased as "your own Apprise server" |
| `ARCHITECTURE.md` | Lines 134 and 388: Hermes `v0.5.0` → `v0.6.0` (F8, stale since #2367). Apprise in the provider lists (134, 388, 2389), the blank-import list (388) and the self-hosted types that the private-network setting covers (~1118). Typed-settings types (`TypedSettings`), Apprise's credential packing, and the Apprise transport profile (if D2) |
| `docs/issues/apprise-notification-provider-manual-testing.md` (new) | §6.4 checklist plus UI checks |
| `docs-site/zensical.toml` | No nav change. Verify with `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict` |
| `README.md` | Only if it lists providers |

---

## 8. Implementation Plan (phases)

1. **Phase 1, Playwright specs** (Commit 1, `test.fixme`).
2. **Phase 2, Backend** (Commits 2-4): typed-settings refactor (incl. F4 and the shared private-network save diagnosis), persistence and API (incl. `SelfHostedServer: true`), dispatch and preview.
3. **Phase 3, Frontend** (Commit 2 frontend part, Commit 5).
4. **Phase 4, Integration and testing** (Commit 6 + live smoke test + QA DoD: GORM scan, patch coverage, CodeQL, Trivy, `make lint-backend`, coverage ≥ 85%).
5. **Phase 5, Docs** (Commit 7).

No dependency phase: Hermes `v0.6.0` is already on `development` (#2367).

Complexity: refactor **M**, persistence/API **M** (three-state credential handling is the subtle part), dispatch/preview/transport profile **M**, frontend **M**, i18n **S**, E2E **M**, docs **S**. Overall **M/L**, 7 commits.

---

## 9. Commit Slicing Strategy

**Decision: one PR (`feat/apprise-provider` → `development`) with ordered logical commits.** Each commit builds and passes its own gate. The PR merges only when the feature is complete and the live smoke test has passed.

| # | Commit message | Scope / files | Depends on | Validation gate |
| --- | --- | --- | --- | --- |
| 1 | `test(e2e): add Apprise notification provider specs as fixme` | `tests/settings/apprise-notification-provider.spec.ts` (all `test.fixme`, including the private-network cases); Apprise scenario in `notifications-payload.spec.ts` as `test.fixme` | none | `npx playwright test <both> --project=firefox --list` lists them; a run shows them skipped, the rest passing |
| 2 | `refactor(notifications): share typed provider settings helpers` | §3.4.1: `notify_typed_settings.go` (+test) incl. `normalizeProviderBaseURL(raw, policy, field, validate)` and `privateDestinationDisabledMessage`; `providerTypeSpec` `TypedSettings`/`NativeDetailedTemplate`; `UpdateProvider`/`resolveTemplateFields` via helpers; `classifyProviderTestFailure(type, err)` + rule table (F4); handler `toModel`/`presentProvider` tidy; frontend `dedicatedFields`, `providerUrl.ts` (+test), `ProviderForm` checks. **No behaviour change; `notify_pinglet_test.go` and Pinglet page tests unmodified; `notify_pinglet_private_test.go` changes one identifier** | none | Scoped `go test ./internal/services/... ./internal/api/handlers/...`; `npx vitest run src/api src/components/notifications src/pages/__tests__/Notifications*.test.tsx`; `npm run type-check` |
| 3 | `feat(notifications): store and validate Apprise provider settings` | `models/notification_provider.go` (`AppriseSettings`, `Apprise`); `services/notify_apprise.go` (+test); `notify_apprise_private_test.go`; table entry **with `SelfHostedServer: true`** + flag + blank import; `notify_address_policy_test.go` and `notify_private_destinations_test.go` self-hosted lists gain `apprise`; Create/Update branches incl. three-state credential, using `s.addressPolicyFor(appriseProviderType)`; handler request field, redaction, view; tests | 2 | Scoped `go test` (services, handlers, models); `./scripts/scan-gorm-security.sh --check` |
| 4 | `feat(notifications): dispatch Apprise notifications through Hermes` | `providerConfigMap` case; `providerDestinationURL` case; detailed passthrough; transport profile (D2) incl. both timeout sites in `notifyClientFactoryFor`; classification rule + status hints; preview + drift guard; redirect/log/security-event tests; `apprise_live_test.go` | 3 | Scoped `go test ./internal/services/... ./internal/api/handlers/...`; `go vet -tags apprise_live ./internal/services/` |
| 5 | `feat(notifications): add Apprise provider form` | `api/notifications.ts`, `notificationProviderMeta.ts`, `appriseSettings.ts` (+test), `AppriseProviderFields.tsx` (+test, reads `useNotificationNetworkSettings`), `Notifications.tsx`, 28 locales, `appriseLocales.test.ts`, page/roles tests | 3 (API contract) | `npx vitest run <touched tests>`; `npm run type-check`; `npm run build` |
| 6 | `test(e2e): enable Apprise notification provider specs` | Remove `test.fixme`, align selectors | 4, 5 | `npx playwright test tests/settings/apprise-notification-provider.spec.ts tests/settings/notifications-payload.spec.ts --project=firefox`, zero skipped |
| 7 | `docs: document the Apprise notification provider` | §7 (incl. F8 `ARCHITECTURE.md` Hermes version) | 6 | `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict` |

**Before merge (no commit):** §6.4 smoke test, recorded by `qa-security` in `docs/reports/qa_report.md`. Code changes it calls for land as extra `fix(notifications): …` commits in this PR, with tests.

**Rollback and contingency (whole PR):**

- No schema change, so reverting the merge commit is clean. Apprise rows behave as described in §3.4.6 (reconciled rows stop sending and resume on re-apply; never-reconciled rows stay disabled). The private-network setting and its behaviour for the other four self-hosted types are unaffected by a revert.
- Kill switch without redeploy: `POST /api/v1/settings {"key":"feature.notifications.service.apprise.enabled","value":"false"}` (admin) or a settings-table edit. No UI (#2333).
- If the smoke test shows a Hermes bug, the PR waits for a Hermes patch (`v0.6.x`), which lands as its own `deps:` bump on `development` (Renovate or by hand) before this PR merges. No workarounds in Charon.
- Commit 2 stands alone (pure refactor + F4); it could be cherry-picked only on the user's explicit call. Default stays one PR.

Commit messages and the PR description contain no session IDs or `claude.ai/code/session_…` links.

---

## 10. Priorities & Ordering

This is our own feature work (user-requested, not a user-submitted issue). No critical or high findings, so nothing preempts it. Per `CLAUDE.md`, bug fixes go before the `feat` commits; out-of-scope findings are filed as issues, not rolled in.

| ID | Finding | Severity | Disposition |
| --- | --- | --- | --- |
| F1 | `docs/features/notifications.md:119` told users to target a LAN IP or Docker hostname, both blocked | Low (docs bug) | **Resolved by PR #2366** (merged to `development` 2026-12-21): line 119 now says these are blocked by default and links to the new switch. Nothing left for this PR |
| F2 | Notification destinations on RFC 1918 / Docker networks could not be reached in production. Blocked the common self-hosted Apprise, Gotify and Ntfy setups (#2360) | Medium (usability) | **Resolved by PR #2366**, merged to `development` 2026-12-21 (`0de4b38fd`), closing #2360. This PR plugs Apprise into it (`SelfHostedServer: true`, Commit 3) |
| F3 | Optional credentials (Gotify, Ntfy tokens) can never be removed once saved: empty means "keep" and no clear path exists | Low | **File a GitHub issue** when implementation starts (not yet filed; checked 2026-12-22). Apprise gets a scoped `clear_basic_auth` here because its credentials are optional by design; the issue can generalise it |
| F4 | `classifyProviderTestFailure` gives any `invalid json payload` error the Pinglet message regardless of provider type (still true: `isPingletSettingsError` matches it for every type) | Low | **In this PR, Commit 2** (it is the code Apprise extends; fixing it is the refactor) |
| F5 | Hermes `docs/providers/apprise.md` and the `Config.Tag` doc comment give the tag example `"devops and not urgent"`, which is not Apprise syntax (comma = OR, space = AND) | Low | **File a Hermes issue** (`styxworks/hermes`) when implementation starts (none exists) |
| F6 | Hermes `providers/apprise` exports no validator or preview helper, so Charon mirrors its rules and template (as Pinglet does, Pinglet spec F5) | Low | **File a Hermes issue** or add to the existing Pinglet one |
| F7 | Hermes transport retries timeouts and 5xx, which duplicates Apprise fan-outs; there is no per-status retry control | Low | Mitigated in Charon by D2. **File a Hermes issue** for a "no retry after the request was sent" option |
| F8 | `ARCHITECTURE.md` lines 134 and 388 still say Hermes `v0.5.0`; Renovate's #2367 bumped `go.mod` only | Low (docs drift) | **In this PR, Commit 7** (a one-word fix in a file Commit 7 already edits) |
| — | Feature-flags API omits provider flags | Low | Already tracked: #2333, #2137 (both open, re-checked 2026-12-22). Not widened |
| — | Preview shows a generic payload for most providers | Low | Already tracked: #2336, #2143 (both open, re-checked 2026-12-22). Apprise gets a correct preview here |

Order: file F3 and F5-F7 when implementation starts → Commit 1 (specs) → Commit 2 (refactor incl. F4) → Commits 3-7 (feature, incl. F8 in Commit 7) → smoke test → QA → merge. Nothing is waiting on another PR: the private-network opt-in (#2366) and Hermes `v0.6.0` (#2367) are both on `development`.

---

## 11. Risks

| ID | Risk | Likelihood | Mitigation |
| --- | --- | --- | --- |
| R1 | Users cannot reach their LAN/Docker Apprise server and conclude Charon is broken | **Low** (was High in Rev 1) | Mitigated by the shipped opt-in (#2366), as for Gotify, Ntfy and Pinglet. With the setting off, the save error and the test-send code name the setting. Form help points to it, and the docs reachability section links to it. Residual: the admin must find and turn on one switch |
| R2 | Duplicate notifications from retried fan-outs | Medium | D2 (one attempt, 30 s, on both the HTTPS and the private plain-HTTP client); smoke step 7 |
| R3 | A typo'd key or a tag matching nothing looks like a vague failure | Medium | Apprise-specific 404/424 messages; tag help text explains blank-tag behaviour |
| R4 | Charon's mirrors drift from Hermes on a later bump | Medium | Drift guard and end-to-end payload tests; F6 |
| R5 | Three-state credential logic clears or keeps credentials wrongly | Medium (high impact) | Table-driven service tests for every row in §3.3; E2E remove-credentials case |
| R6 | `service_config` written for a non-typed type | Low | `providerHasTypedSettings`; Web Push and Pinglet regression tests |
| R7 | Config key exposure (it acts like a password when Apprise auth is off) | Low | Admin-only fields, no logging, docs advise enabling auth |
| R8 | Downgrade/revert behaviour | Expected | As Pinglet; documented |
| R9 | Apprise's table entry lacks `SelfHostedServer: true` (or a later refactor drops it), so the opt-in silently does not apply | Low | Pinned by `TestProviderTypeSelfHostedServerFlag`, `TestAddressPolicyFor_SettingCountsOnlyForSelfHostedTypes` and the service-level `CreateProvider` case in `notify_apprise_private_test.go`; smoke step 12 |
| R10 | Basic Auth sent in clear over a LAN once plain HTTP is allowed | Medium (operator choice) | HTTP only to private addresses after an audited admin opt-in; scheme downgrade forces re-entry (D3); form help and docs say so |

---

## 12. Decisions

### 12.1 Settled with the user (not reopened)

Stateful `ConfigKey` mode only; fields BaseURL (required, no default), ConfigKey, Tag, NotifyType, Format, optional Basic Auth packed as `username:password` in the sealed `token`; re-entry on host change; no new HTTP/HTTPS code; flag `feature.notifications.service.apprise.enabled` default on; registry name `apprise` with no alias; Hermes `v0.6.0` bump in the foundation (satisfied: it landed on `development` as #2367 before this branch, so the PR carries no bump commit).

On the flag default: default on only makes Apprise **selectable**. Nothing is sent until an admin saves a provider with a reachable server and key, so default on is appropriate (as Ntfy, Pinglet, webhook).

"No new HTTP/HTTPS code" still holds after #2366: marking Apprise `SelfHostedServer: true` is a table entry, not new policy code. The D2 transport profile changes timeout and retry, not address policy.

### 12.2 Need the user's sign-off

1. **D1, private-network reachability: RESOLVED.** Option B shipped as PR #2366 (merged to `development` 2026-12-21, closing #2360). It adds an admin-only, audited, default-off setting `notifications.allow_private_destinations` that lets only `SelfHostedServer` types reach RFC 1918 / ULA / CGNAT addresses, with plain HTTP only to those addresses. Loopback, link-local and metadata stay blocked. This spec marks Apprise `SelfHostedServer: true` (Commit 3). No user decision is needed.
2. **D2, Apprise transport.** Recommended: a per-type transport profile giving Apprise a 30 s timeout and one attempt (no retries) to avoid duplicate fan-outs. It applies to both the HTTPS client and the private plain-HTTP client (§3.4.3). Premise re-verified: every notify wrapper is still 10 s / `MaxAttempts: 3`, and `notificationSendTimeout` is still 60 s. Alternative: keep the default profile (10 s, 3 attempts) and document the duplicate risk.
3. **D3, origin vs host for re-entry.** Recommended: compare scheme+host+port (stricter than Pinglet's `pingletEffectiveHost`) so an https→http change also asks for credentials. This matters more after #2366, because plain HTTP to a private Apprise server is now a normal production setup. Alternative: host only, as Pinglet.
4. **D4, custom template key allowlist** (`body`, `title`, `type`, `format`, `tag`). Recommended, because it keeps stateless `urls` and `attach` out. Premise re-verified: Hermes v0.6.0 does not strip a rendered `urls` key in stateful mode. Alternative: denylist only `urls` and `attach`.
5. **D5, both username and password required** when Basic Auth is used. Recommended. Premise re-verified: Hermes sends the header when either is non-empty. Alternative: allow an empty username, as RFC 7617 and Hermes do.
6. **D6, `clear_basic_auth`.** Recommended as an Apprise-scoped request flag now, with F3 filed to generalise. Premise re-verified: `UpdateProvider` still treats an empty token as "keep" for every type, with no clear path. Alternative: no way to remove credentials (matching Gotify/Ntfy today).
7. **D7, smoke-test setup.** Recommended: a throwaway `caronc/apprise` container run by QA, attached to Charon's Docker network with the private-network setting on (§6.4). Nothing is committed to compose files. Confirm that is acceptable, since the user does not run Apprise.
