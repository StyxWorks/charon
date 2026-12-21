# Apprise Notification Provider: Implementation Spec

Date: 2026-12-21. Status: **Rev 1, pending Supervisor review and user approval.**
Branch: `feat/apprise-provider` → PR into `development` (a `feat`, so it gets its own branch and PR per `CLAUDE.md`).
Upstream: Hermes `v0.6.0` (`github.com/styxworks/hermes`, tag commit `a5ec0d1`), `providers/apprise` (Hermes PR #123, registered as `"apprise"`).
Template: this spec mirrors the Pinglet spec (`docs/plans/pinglet_provider_spec.md`) and the Pinglet code that shipped from it. Where this spec says "as Pinglet", it means the code on `development` at `6bdf944c8`, not the Pinglet spec text (its §13 lists where the code differs).

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the PR number instead.

---

## 0. Review Responses

None yet (Rev 1). Supervisor findings will be recorded here in the Pinglet spec's table format: Finding | Verified? | Resolution.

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

### 1.2 Objectives

1. Move to Hermes `v0.6.0`, with no behaviour change in that commit.
2. Store Apprise settings as typed JSON in `service_config`, as Pinglet does. Basic Auth credentials go in the existing sealed `token` column as `username:password`, are write-only, and are reported only through `has_token`.
3. Add the feature flag `feature.notifications.service.apprise.enabled`, default on.
4. Send the Base URL through Charon's existing outbound URL checks with no Apprise-specific exception.
5. Support security event routing, built-in and custom templates, test sends, previews, backup and restore, and key rotation through the existing paths.
6. Before merge, run a **live smoke test against a real Apprise API server** (a throwaway `caronc/apprise` container is enough, §6.4).

### 1.3 Non-goals

- **Bundling Apprise.** Neither the Apprise server nor any Apprise URL scheme (`discord://`, `mailto://` …) ships in Charon or its image. Charon stays a plain HTTP client to a server the user runs, exactly like Gotify, Ntfy and Pinglet. This keeps the "no external dependencies" promise: Apprise is optional and only for users who already run it.
- **Stateless `URLs` mode.** Hermes supports sending a list of Apprise URLs with each request. Charon does **not** expose it: no `urls` field, no list of destinations, no mode switch, and custom templates may not render a `urls` key (§3.3). Reason (settled with the user): Charon carries no Apprise URL catalog, and a field for raw Apprise URLs would suggest that Charon manages Apprise destinations. It does not. Destinations, their credentials and their tags live on the user's Apprise server and are managed there.
- **Charon-side routing beyond today's per-provider event checkboxes.** Finer routing uses Apprise tags on the user's server. Charon does not read, list or mirror the server's tags or saved configuration.
- Apprise's server-side `template` substitution feature (Hermes does not expose it either).
- Attachments.
- Fixing out-of-scope findings (§10). They are filed as issues.

---

## 2. Research Findings

### 2.1 Hermes v0.5.0 → v0.6.0 diff (verified)

`git -C /projects/Hermes log --oneline v0.5.0..v0.6.0` and `git diff v0.5.0 v0.6.0 --stat` (38 files):

| Area | Change | Impact on Charon |
| --- | --- | --- |
| `providers/apprise/*` | **Added** (`apprise.go`, `register.go`, tests) | Linked only when Charon blank-imports it |
| `providers/all/all.go` (+ test) | Adds the apprise import | None. Charon deliberately does not import `providers/all` |
| `message.go` | Doc comment only (provider list) | None |
| `go.mod` / `go.sum` | Indirect bumps only: `mimetype` 1.4.16→1.4.17, `mapstructure/v2` 2.5.0→2.6.0, `urfave/cli/v3` 3.15.2→3.16.0. All three come from the `tool github.com/evilmartians/lefthook/v2` directive (Hermes's own dev tooling) | None expected: tool dependencies are not part of a consumer's build graph. Commit 3's gate confirms with `go mod tidy` + `git diff backend/go.mod`; any surprise line in Charon's `go.mod` is called out in the commit body |
| `transport/`, `providers/internal/render`, other providers | **Unchanged** | None. Retry, timeout, URL-validator and redirect behaviour is identical |
| Docs (per-provider pages), CI, `.claude/`, release files | Changed | None |

`go list -m -json github.com/styxworks/hermes@v0.6.0` resolves through the proxy (`Origin.Hash a5ec0d188ef5…`, tag `refs/tags/v0.6.0`). **The bump is additive and safe on its own.**

### 2.2 Hermes Apprise sender contract (`providers/apprise`, v0.6.0)

Registry keys (`register.go`): `transport` (required `*transport.Wrapper`), `base_url`, `config_key`, `urls`, `tag`, `notify_type`, `format`, `basic_auth_user`, `basic_auth_password`, `template`, `custom_template`. Charon sets every key except `urls`.

Checks inside `Send` (all at send time, in this order, `apprise.go:171-276`):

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

Built-in templates (`apprise.go:29-32`), **byte-identical** to each other:

```text
minimal = detailed = {"body": {{toJSON .Message}}{{if .Title}}, "title": {{toJSON .Title}}{{end}}}
```

Hermes unmarshals the rendered payload, adds `type`/`format`/`tag` defaults, re-marshals with `json.Marshal` (sorted keys) and POSTs to `{base}/notify/{PathEscape(key)}` with `Content-Type: application/json`. The response body is discarded.

**Important: the legacy "detailed" translation would break Apprise.** `resolveTemplateFields` (`notify_provider_adapter.go:72`) turns `detailed` into Charon's legacy flat template, which has a `message` key and no `body`. Hermes would reject every such send with `apprise payload must include a 'body' field`. Apprise must pass `detailed` through to Hermes, as Pinglet does (§3.4.3).

Hermes's own caveat (`apprise.go:59-71`, `docs/providers/apprise.md`): the Apprise server answers `/notify` only after **every** destination has been tried. A config with many destinations can outlast the client timeout, and the transport retries timeouts, so a retry can **re-run the whole fan-out and send duplicates** to every destination. Charon's shared wrapper uses a 10 s timeout and `MaxAttempts: 3` (`notify_client_adapter.go:20,128-132`). See D2.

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

- **Tags:** a comma means OR, a space (or `+`) means AND (`dev, qa`; `devops after-hours`). **With no tag, only destinations that have no tag are notified.** Locked and public configs require a tag and reject `all`. (Hermes's doc example `"devops and not urgent"` does not match this syntax; finding F5.)
- **Auth:** built-in Basic Auth is off by default (`APPRISE_AUTH_REQUIRED=yes`, `APPRISE_USER`, `APPRISE_PASSWORD`), or an nginx `htpasswd` in front. Auth is per server, not per key.
- **The config key works like a password when auth is off:** anyone who can reach the server and knows the key can send through it and can read the saved config (which holds destination credentials). This matters for D-list item 3 and §5.
- Worker timeout defaults to 300 s.

### 2.4 Outbound address policy: what reaches a self-hosted Apprise server (verified)

`notifyURLValidator` (`notify_client_adapter.go:98-111`) and `notifyClientFactory` (`:84-94`) apply to every provider:

| Destination | Production | `CHARON_ENV=development` + `CHARON_NOTIFY_ALLOW_HTTP=true` | `CHARON_ENV=test` |
| --- | --- | --- | --- |
| Public address, HTTPS | allowed | allowed | allowed |
| Public address, plain HTTP | **blocked** | allowed | allowed |
| CGNAT `100.64.0.0/10` (Tailscale) | allowed | allowed | allowed |
| RFC 1918 LAN (`192.168.x`, `10.x`, `172.16/12`), incl. Docker bridge hostnames like `http://apprise:8000` | **blocked** | **blocked** (the override adds only localhost) | **blocked** |
| Loopback | blocked | allowed | allowed |

Evidence: `security.ValidateExternalURL` blocks private IPs unless `WithAllowRFC1918()` is passed (`url_validator.go:249-381`); notify never passes it (only `probe_policy.go:345` and `uptime_check.go:118` do). `notify_client_adapter_test.go:120` pins that `https://192.168.1.5` is rejected.

Consequences:

1. Decision 4 holds as stated: Apprise needs **no new code** for HTTP/HTTPS or address policy; it goes through the same wrapper as every provider.
2. But the common Apprise setup (a container on the same Docker network or LAN, plain HTTP on port 8000) **cannot be reached** from a production Charon today. Gotify and Ntfy self-hosters have the same limit. A user who follows the obvious setup gets "Server URL could not be resolved or is not allowed" on save. This is the "looks broken" experience the user wants to avoid, so it is raised as **D1** (user decision) rather than worked around here.
3. `docs/features/notifications.md:119` tells users to "use the host's LAN IP or a Docker network hostname" for receivers on the same machine. Both are blocked. That is a documentation bug (F1), fixed in this PR before the feature commits.

### 2.5 Current state map (Context First)

Unchanged from the Pinglet spec §2.3, with Pinglet already wired in. The places that know about typed per-provider settings today:

| # | Location | Pinglet-specific today | Apprise needs |
| --- | --- | --- | --- |
| B1 | `services/notification_provider_types.go` table | `pinglet` entry | `apprise` entry |
| B2 | `services/notification_feature_flags.go` | `FlagPingletServiceEnabled` | `FlagAppriseServiceEnabled` |
| B3 | `services/notify_providers_import.go` | blank import | blank import |
| B4 | `services/notify_provider_adapter.go` `resolveTemplateFields` | `!= pingletProviderType` | detailed passthrough too |
| B5 | `services/notify_provider_adapter.go` `providerConfigMap` | `case pingletProviderType` | `case appriseProviderType` |
| B6 | `services/notification_service.go:709,776` Create/Update | Pinglet branches | Apprise branches |
| B7 | `services/notification_service.go:805` `updates["service_config"]` | `== pingletProviderType` | owned by Apprise too |
| B8 | `services/notification_service.go:825-845` `validateCustomProviderTemplate` | Pinglet payload check | Apprise payload check |
| B9 | `services/notification_service.go:630` `RenderTemplate` | Pinglet preview | Apprise preview |
| B10 | `handlers/notification_provider_handler.go:75,122` `toModel`, `presentProvider` | `"pinglet"` literals | `apprise` too |
| B11 | `handlers/notification_provider_handler.go:131,181` test classification | `isPingletSettingsError` + Pinglet message, also catches the shared `invalid json payload` | must not show a Pinglet message for an Apprise error |
| B12 | `handlers/notification_provider_handler.go:468` redacted fields | `"pinglet"` | `"apprise"` |
| F1 | `frontend/src/api/notificationProviderMeta.ts` | `pinglet` entry | `apprise` entry |
| F2 | `frontend/src/api/notifications.ts:84-89` sanitizer | `type === 'pinglet'` | `apprise` too |
| F3 | `frontend/src/pages/Notifications.tsx:69,115,174-175,243,297,306,367-374` | `isPinglet` branches | `isApprise` branches |

Several of these become `if type == pinglet || type == apprise` if added naively (B7, B10, B12, F2, F3's "hide generic URL/token block"). Per the DRY rule the second occurrence is consolidated first (Commit 4).

---

## 3. Technical Specifications

### 3.1 Data model decision

Same as Pinglet (Option C there): typed JSON in `service_config`, the credential in the sealed `token`, a server-derived display `url`. **No schema change, no migration.**

| Column | Apprise meaning |
| --- | --- |
| `type` | `"apprise"` |
| `url` | derived display URL `{base_url}/notify/{config_key}` (never used for dispatch; pinned by a test) |
| `token` / `token_enc` / `token_key_version` | Basic Auth as `username:password`, sealed by `sealProviderToken`; empty = no auth |
| `service_config` | `{"base_url":"https://apprise.example.com","config_key":"charon","tag":"ops","notify_type":"warning","format":"markdown"}` |
| `template` / `config` | `minimal` \| `detailed` \| `custom` (+ custom body) |
| `notify_*`, `engine`, `migration_state` | unchanged meaning |

**Display URL decision:** `{base_url}/notify/{PathEscape(config_key)}`. It is exactly the address Hermes POSTs to, so the provider list shows admins where messages go. It contains the config key; `url` is already redacted for non-admins (`notificationProviderRedactedFields`), so the key is no more exposed than in `service_config`.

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

No new endpoints. The typed `apprise` object is the only Apprise settings field clients read or write. Admin responses also carry the raw `service_config` string (as for every type); the frontend never reads it. Non-admins receive neither.

#### `POST /api/v1/notifications/providers` (admin)

```json
{
  "name": "Home Apprise",
  "type": "apprise",
  "token": "charon:s3cret pass",
  "apprise": {
    "base_url": "https://apprise.example.com",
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

- `apprise` is required for `type == "apprise"` and ignored for every other type.
- `token` is **optional**. Absent or empty = no Basic Auth. When present it is `username:password` (§3.4.2 rules). The frontend builds it from two inputs; the user never types the colon.
- **Why the credentials travel in `token` and not inside `apprise`:** `token` is the one write-only field. It is never echoed, and `/test` and `/preview` already reject any body `token` for every type (`rejectCredentialInBody`). A password inside `apprise` would slip past that guard, because `/preview` unmarshals the raw body into the model.
- A client `url` is ignored (derived).

`201 Created` (admin view):

```json
{
  "id": "…", "name": "Home Apprise", "type": "apprise",
  "url": "https://apprise.example.com/notify/charon",
  "has_token": true,
  "apprise": { "base_url": "https://apprise.example.com", "config_key": "charon", "tag": "ops", "notify_type": "warning", "format": "" },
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
- **Origin, not just host (deliberate difference from Pinglet):** the comparison is lower-cased `scheme://host[:port]`. Apprise servers are often plain HTTP in development, and Basic Auth over HTTP is readable on the wire, so moving the same host from `https` to `http` must also ask for the credentials again. Pinglet compares the host only because its default server is HTTPS-only in practice. A spurious difference (`https://a` vs `https://a:443`) only asks for re-entry, which fails safe.

#### Validation errors: `400`

Existing envelope with `field` (`respondProviderValidationError`). Messages are fixed strings and never echo the value.

| `field` | Rule (server-side, create and update) |
| --- | --- |
| `apprise` | object present for type `apprise` |
| `apprise.base_url` | **required**. Same checks as Pinglet's custom server URL (parses, has a host, no userinfo, query or fragment, `https`, or `http` only when `resolveNotifyAllowHTTP()`), then `validateAppriseBaseURLFunc` (default `notifyURLValidator`, DNS + private/loopback blocking). Trailing `/` trimmed |
| `apprise.config_key` | trimmed, `^[A-Za-z0-9_-]{1,128}$` (Hermes and Apprise API's own rule, nothing stricter or looser) |
| `apprise.tag` | optional, trimmed, at most 256 characters, no control characters. Otherwise passed verbatim, never parsed. (Hermes has no limit; 256 is Charon's own cap for a stored display value, far above real tag expressions) |
| `apprise.notify_type` | `""` or info/success/warning/failure, case-insensitive, stored lower-case |
| `apprise.format` | `""` or text/markdown/html, case-insensitive, stored lower-case |
| `token` | optional. When present: contains `:`; username (before the first `:`) is 1-128 characters; password (after it) is 1-256 characters; neither has control characters; username does not end with, and password does not start with, whitespace (the handler trims the whole string, so edge whitespace elsewhere cannot survive; the UI rejects it up front). On update: required by the host-change rule above. With `clear_basic_auth`: must be empty |
| `config` (template `custom`) | renders valid JSON (existing check), **and** is a JSON object with a non-empty string `body`, any `type`/`format` key is a string exactly matching an allowed value (case-sensitive, as Hermes `checkPayloadEnum`), and **every key is in `{body, title, type, format, tag}`**. Anything else, in particular `urls` or `attach`, is rejected with "Custom template may only set body, title, type, format and tag" |

Why both username and password are required when credentials are used: Hermes sends the header when either is set, and RFC 7617 allows an empty user id, but both Apprise auth options (`APPRISE_USER`/`APPRISE_PASSWORD`, nginx `htpasswd`) expect both. Requiring both gives an inline error instead of a 401 at test time. Why split on the **first** `:`: RFC 7617 forbids `:` in the user id, so the split is unambiguous and the password may contain `:`.

Why the custom-template key allowlist: Hermes does not strip a template-rendered `urls` key in stateful mode, so without it a custom template could re-introduce the stateless mode the user ruled out. `attach` makes the Apprise server fetch URLs. Both are out of scope; an allowlist is simpler to reason about than a denylist.

#### `POST /api/v1/notifications/providers/test` and `/preview` (admin)

Contracts unchanged. The type-agnostic `TOKEN_WRITE_ONLY` guard already covers Apprise. Preview reads defaults from the request body's `apprise` object, never from `service_config` (§3.4.5).

### 3.4 Backend component design

#### 3.4.1 Shared typed-settings helpers (Commit 4: refactor, no behaviour change)

Pinglet's helpers become shared so Apprise does not copy them. Every Pinglet message and response stays byte-identical; Pinglet tests pass unmodified.

`backend/internal/services/notification_provider_types.go`, extend the table:

```go
type providerTypeSpec struct {
    JSONTemplates bool
    HasToken      bool
    FlagKey       string
    FlagDefault   bool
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

`pinglet` gets both set. `UpdateProvider`'s `updates["service_config"]` and `resolveTemplateFields` use the helpers instead of `== pingletProviderType`.

New `backend/internal/services/notify_typed_settings.go` (moved from `notify_pinglet.go`, generalised):

```go
// normalizeProviderBaseURL runs the structural checks, then validate (the network check). field names the
// API field for errors ("pinglet.base_url"). Returns the URL without a trailing slash, "" when raw is blank.
func normalizeProviderBaseURL(raw string, allowHTTP bool, field string, validate func(string, bool) error) (string, error)
// normalizeConfiguredEnum lower-cases and trims; "" is valid. (was normalizePingletEnum)
func normalizeConfiguredEnum(value string, allowed map[string]bool) (string, bool)
// payloadEnumValid: key absent, or a string exactly equal to an allowed value. (was pingletPayloadEnumValid)
func payloadEnumValid(payload map[string]any, key string, allowed map[string]bool) bool
// urlOrigin returns lower-cased scheme://host[:port], or "" when raw cannot be parsed.
func urlOrigin(raw string) string
// parseTypedServiceConfig decodes stored JSON into T. Fails closed on empty or invalid JSON.
func parseTypedServiceConfig[T any](raw, providerType string) (T, error)
```

`hasNonEmptyStringField` and `previewStringField` move to the same file unchanged. Pinglet keeps its own required/blank handling (blank base URL = default server) by calling `normalizeProviderBaseURL` and treating `""` as default.

Handler (`notification_provider_handler.go`):

- `toModel()` copies a typed object only when the request type owns it: `pinglet` → `Pinglet`, `apprise` → `Apprise` (Commit 5 adds the second line). Factor the type check into one `strings.ToLower(strings.TrimSpace(r.Type))` local.
- `presentProvider` uses a `switch p.Type` for the views.
- **Test-failure classification gets the provider type**: `classifyProviderTestFailure(providerType string, err error)`. Both callers (`:373`, `:405`) pass the row's stored type. The Pinglet branch becomes a table:

```go
// providerSettingsErrorRule maps a provider's own settings or template errors (raised by Hermes before any
// request is sent) to a fixed, value-free message.
type providerSettingsErrorRule struct{ prefix, message string }
var providerSettingsErrorRules = map[string]providerSettingsErrorRule{
    "pinglet": {"pinglet ", "Pinglet settings are invalid. Edit the provider and check the namespace, topic, server URL and template"},
}
```

  A match is `strings.HasPrefix(errText, rule.prefix) || strings.HasPrefix(errText, "invalid json payload")`, **only for the row's type**. Same position in the chain as today (after URL, status and outbound branches), same code `PROVIDER_TEST_VALIDATION_FAILED`. Pinglet answers are unchanged; an `invalid json payload` error on a non-Pinglet type no longer gets the Pinglet message (it falls to `PROVIDER_TEST_FAILED`, which is what it got before Pinglet existed). The `isPingletSettingsError` tests are rewritten as table tests of the rule.

- `notificationProviderRedactedFields` stays a literal list (it is one line); Commit 5 appends `"apprise"`.

Frontend (`notificationProviderMeta.ts`): add `dedicatedFields?: boolean` to `ProviderTypeMeta` ("the type renders its own settings component; hide the generic URL and token blocks") and `providerHasDedicatedFields(type)`. Set it for `pinglet`. `Notifications.tsx:243,306` use it instead of `!isPinglet`. New `frontend/src/components/notifications/providerUrl.ts` holds `effectiveOrigin(url)` and `isHttpUrl(url, {allowHttp})`; `pingletSettings.ts` keeps its exports (`isValidPingletBaseUrl`, `pingletEffectiveHost`) as thin wrappers so Pinglet tests do not change.

#### 3.4.2 Apprise settings (Commit 5): `backend/internal/services/notify_apprise.go`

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

// validateAppriseBaseURLFunc is the DNS/private-address test hook (default: notifyURLValidator), as Pinglet's.
var validateAppriseBaseURLFunc = func(rawURL string, allowHTTP bool) error

func normalizeAppriseSettings(s *models.AppriseSettings, allowHTTP bool) (appriseServiceConfig, error)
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
    replaceCredential bool, credential string) (clearCredential bool, err error)
```

Service rules (`CreateProvider` / `UpdateProvider`), next to the Pinglet branches:

1. Non-typed-settings types: `ServiceConfig` untouched (existing rule, now via `providerHasTypedSettings`).
2. Create: `normalizeAppriseSettings`; if `provider.Token != ""`, `parseAppriseBasicAuth` must pass; `ClearBasicAuth` on create is ignored; `storeAppriseSettings`.
3. Update: `prepareAppriseUpdate` validates settings; if `ClearBasicAuth`, a non-empty token is an error, otherwise it returns `clearCredential = true`; if a replacement token is sent, it is validated; otherwise, when `existing.HasStoredToken()`, compare `urlOrigin` of the stored and new Base URL (unparseable stored config = changed) and apply the re-entry rule.
4. `clearCredential` makes `UpdateProvider` write `token = ""`, `token_enc = ""`, `token_key_version = 0` into `updates` (a new branch next to `replaceCredential`), so `has_token` becomes false. Only Apprise can request it.
5. Custom templates: `validateCustomProviderTemplate` runs `validateApprisePayload` for Apprise, and an empty custom template is an error, as for Pinglet.

`ProviderTypeHasToken("apprise")` is true, so the existing "type without a credential clears it" logic leaves the token alone.

#### 3.4.3 Dispatch wiring (Commit 6)

- Already in Commit 5 (so the allowlist and the consistency test agree): blank import `_ "github.com/styxworks/hermes/providers/apprise"`, `FlagAppriseServiceEnabled = "feature.notifications.service.apprise.enabled"`, table entry `"apprise": {JSONTemplates: true, HasToken: true, FlagKey: FlagAppriseServiceEnabled, FlagDefault: true, TypedSettings: true, NativeDetailedTemplate: true}`. Between Commits 5 and 6 a saved Apprise provider fails closed in Hermes ("apprise base URL is not configured", logged, nothing sent). The commits never ship separately.
- `registryTypeForProvider("apprise")` returns `"apprise"` unchanged (decision 6); a test pins it.
- `providerConfigMap` `case appriseProviderType`: parse `ServiceConfig` (error → no send), set `base_url`, `config_key`, `tag`, `notify_type`, `format`; split `provider.Token` with `parseAppriseBasicAuth` into `basic_auth_user`/`basic_auth_password` (an unparseable stored credential is an error, so nothing is sent with half a credential). **`urls` is never set.** Doc comment gains the Apprise line.
- `resolveTemplateFields`: `detailed` passes through for Apprise (via `NativeDetailedTemplate`). Without this every Apprise send with Detailed fails (§2.2).
- `notifyMessageDataFor`: Apprise keeps the legacy four-key `Data`. Built-ins never render it; custom templates can still use `.Data.HostName` and so on.
- **Transport for Apprise (D2, recommended):** a second wrapper, `NewAppriseTransportWrapper()`, identical to `NewNotifyTransportWrapper` except client timeout **30 s** (`appriseClientTimeout`, under the 60 s `notificationSendTimeout`) and `MaxAttempts: 1`. `NotificationService` gains `appriseWrapper`, a `wrapperFor(providerType)` helper used by both `buildNotifySender` call sites (`notification_service.go:418,531`), and a `WithAppriseTransportWrapper` test option. `WithNotifyTransportWrapper` keeps setting only the shared wrapper. Reason: a timeout or 5xx after the Apprise server has started its fan-out is retried today, which re-sends to every destination (§2.2, §2.3: a 504 means the worker may still be running). A lost notification after one failed attempt is better than duplicates to every destination; 424 partial failures are 4xx and were never retried. If the user rejects D2, Apprise uses the shared wrapper and the docs warn about large configs.
- Logging unchanged: provider name only. Never log `ServiceConfig`, the config map or the display URL (it contains the config key).

#### 3.4.4 Test-failure classification (Commit 6)

- `providerSettingsErrorRules["apprise"] = {"apprise ", "Apprise settings are invalid. Edit the provider and check the server URL, config key, type, format and template"}`. Covers `apprise base url …`, `apprise config key …`, `apprise type/format … is not supported`, `apprise payload …`, and the shared `invalid json payload`. `failed to send apprise notification: …` does not start with `apprise` followed by a space and keeps its transport code. `apprise: URLs must …` (the stateless-mode guard) cannot happen because Charon never sets `urls`. If it ever did, it starts with `apprise:` (colon, no space), so it does not match the prefix and falls through to `PROVIDER_TEST_FAILED`, which is correct for an internal error.
- Apprise status hints, applied only when the row's type is `apprise` (a small `providerStatusMessages` map keyed by type and status, checked before the generic status switch):
  - 404 → `PROVIDER_TEST_ENDPOINT_NOT_FOUND`, "Your Apprise server has no configuration saved under this key. Check the config key"
  - 424 → `PROVIDER_TEST_REMOTE_REJECTED`, "Your Apprise server could not deliver to at least one destination, or no destination matched the tag. Check the Apprise server's logs and the tag"
  - 401/403 keep the generic auth message.

#### 3.4.5 Preview (Commit 6)

Decision: **reuse the Pinglet preview machinery; do not invent a simpler path.** Apprise's minimal and detailed templates are identical, which removes one local template copy, but the preview still has to apply defaults (`type`, `format`, `tag`), validate custom templates and re-marshal with sorted keys exactly as Hermes does. Dropping that would make Apprise the one typed provider whose preview differs from the real request, which is the bug tracked in #2336.

`renderApprisePreview(p models.NotificationProvider, data map[string]any) (string, any, error)`:

1. Data source: `p.Apprise` from the request body (unsaved form). Never `ServiceConfig`.
2. `notify.Message` from the flat payload (shared builder extracted from `renderPingletPreview` in Commit 6: `previewMessageFor(providerType, data)`).
3. Template: `apprisePreviewTemplate` (one local copy of the Hermes built-in, used for both `minimal` and `detailed`), or `p.Config` for custom. Selection mirrors `render.SelectTemplate`.
4. `webhook.RenderPreview`, `parseApprisePayload`, then add lower-cased `type`/`format` and trimmed `tag` when absent, `json.Marshal`.

**Drift guard:** a unit test sends the same message and settings through the real Hermes apprise sender to an `httptest.Server` and compares the captured body with the preview as parsed JSON. Cases: minimal with and without title, **detailed equals minimal**, custom with and without template `type`, defaults for type, format and tag.

#### 3.4.6 Security events, backup, downgrade, key rotation

Identical to Pinglet (its §3.4.4 and §3.4.5): `providerReceives` is type-agnostic; backup carries `service_config` and `token_enc`; on a build without Apprise, reconciled rows stay `enabled` but are never dispatched and resume on re-upgrade, never-reconciled rows are disabled; `crypto/stores.go` re-seals the Basic Auth credential on key rotation. A cleared credential (`token_enc = ""`) is skipped by rotation as any empty row is.

### 3.5 Error handling

| Scenario | Behaviour |
| --- | --- |
| Stored `service_config` corrupt or empty at dispatch | `buildNotifySender` errors, warning logged (name only), nothing sent; test returns `PROVIDER_TEST_FAILED` |
| Stored credential not `user:pass` (corrupt) at dispatch | Same as above |
| Stored `service_config` corrupt on update with stored credentials | Treated as an origin change: credentials must be re-entered or cleared |
| Credentials cannot be opened (rotated key missing) | Existing `PROVIDER_CREDENTIAL_UNREADABLE` |
| Base URL is a LAN or Docker-network address | Rejected at save, `apprise.base_url`, "Server URL could not be resolved or is not allowed" (§2.4, D1). Rechecked at dispatch by the wrapper (DNS rebinding) |
| Plain `http://` in production | Rejected at save, `apprise.base_url` |
| Apprise 401/403 | `PROVIDER_TEST_AUTH_REJECTED`; dispatch logs an error; no retry |
| Apprise 404 / 424 | Apprise-specific messages (§3.4.4); no retry |
| Apprise 5xx, timeout | Not retried with D2 (one attempt, 30 s); otherwise wrapper retries up to 3 times |
| Flag `feature.notifications.service.apprise.enabled=false` | Not dispatched; CRUD still works |

---

## 4. Frontend Design

### 4.1 Types and API (Commit 7)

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

Client mirror of §3.3, server authoritative: `EMPTY_APPRISE_SETTINGS`, `isValidAppriseConfigKey` (same regex), `isValidAppriseTag` (≤ 256, no control characters), `isValidAppriseBaseUrl` (required; `http:` or `https:` with a host, no userinfo, query or fragment), `isValidAppriseUsername` (1-128, no `:`, no control characters, no leading or trailing whitespace), `isValidApprisePassword` (1-256, no control characters, no leading or trailing whitespace), `appriseEffectiveOrigin` (wraps the shared `effectiveOrigin`), `APPRISE_TEMPLATE_PRESETS` (`minimal` and `detailed` both `{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}`).

**Client allows `http:`** (unlike Pinglet, which requires `https:` in the browser). Apprise servers are often plain HTTP in development setups where the operator has opted in, and the browser cannot see that opt-in. The server rejects it in production with a field error, and the help text says so: "Must start with https:// unless your Charon administrator allows plain HTTP".

### 4.3 Component: `frontend/src/components/notifications/AppriseProviderFields.tsx` (new)

Same props and structure as `PingletProviderFields`.

| Element | `data-testid` | Notes |
| --- | --- | --- |
| Intro line | `provider-apprise-intro` | "Sends to an Apprise API server you already run. Add destinations and tags on your Apprise server, then enter its address and config key here." Links to the docs section. Sets the expectation that Apprise is not built in |
| Server URL (required) | `provider-apprise-base-url` | `isValidAppriseBaseUrl`. Placeholder `https://apprise.example.com` |
| Config key (required) | `provider-apprise-config-key` | Help: "The key your destinations are saved under on your Apprise server (letters, numbers, - or _)." |
| Advanced `<details>` (closed) | `provider-apprise-advanced` | |
| Tag | `provider-apprise-tag` | Help: "Only notify destinations with this tag. Use a comma for OR and a space for AND. Leave blank to notify destinations that have no tag." |
| Message type select | `provider-apprise-notify-type` | Default, Info, Success, Warning, Failure |
| Format select | `provider-apprise-format` | Default, Text, Markdown, HTML |
| Basic Auth username | `provider-apprise-auth-username` | `autoComplete="off"` |
| Basic Auth password | `provider-apprise-auth-password` | `type="password"`, `autoComplete="new-password"` |
| Stored-credentials hint | `provider-apprise-auth-stored` | Shown when `has_token` and the origin is unchanged: "Credentials are saved. Leave blank to keep them." |
| Remove credentials checkbox | `provider-apprise-auth-clear` | Shown only when `has_token`. Checked: disables both inputs, sets `apprise.clear_basic_auth` |
| Re-enter hint | `provider-apprise-auth-reenter-hint` | Shown when `has_token` and the origin changed; Advanced opens automatically so the inputs are visible |

Validation of the pair: both blank is fine (no auth, or keep stored) unless the origin changed with stored credentials and Remove is unchecked; then both are required. One filled and the other blank is an inline error ("Enter both username and password").

`ProviderForm` changes: `<option value="apprise">`; `providerHasDedicatedFields` hides the generic URL and token blocks; render `AppriseProviderFields` when `type === 'apprise'`; template presets from `APPRISE_TEMPLATE_PRESETS` and help text "Custom templates must include \"body\" and may set \"title\", \"type\", \"format\" and \"tag\""; no Detailed warning beyond a note that Detailed looks the same as Minimal for Apprise; preview request carries the form's `apprise`; reset merges `EMPTY_APPRISE_SETTINGS` with `initialData.apprise` and blanks `apprise_auth`.

### 4.4 i18n

New keys under `notificationProviders.`: `apprise`, `appriseIntro`, `appriseDocsLink`, `appriseBaseUrl`, `appriseBaseUrlHelp`, `appriseBaseUrlInvalid`, `appriseConfigKey`, `appriseConfigKeyHelp`, `appriseConfigKeyInvalid`, `appriseAdvanced`, `appriseTag`, `appriseTagHelp`, `appriseTagInvalid`, `appriseNotifyType`, `appriseNotifyTypeInfo|Success|Warning|Failure`, `appriseFormat`, `appriseFormatText|Markdown|Html`, `appriseDefaultOption`, `appriseBasicAuthUsername`, `appriseBasicAuthPassword`, `appriseBasicAuthPasswordPlaceholder`, `appriseBasicAuthHelp`, `appriseBasicAuthStored`, `appriseBasicAuthClear`, `appriseBasicAuthReenterHint`, `appriseBasicAuthReenterError`, `appriseBasicAuthPairError`, `appriseBasicAuthInvalid`, `appriseTemplateHelp`, `appriseDetailedSameAsMinimal`. All 28 locales (English text where untranslated, existing practice). `frontend/src/__tests__/appriseLocales.test.ts` mirrors `pingletLocales.test.ts`.

---

## 5. Security Considerations

| Concern | Mitigation |
| --- | --- |
| Secret storage | Basic Auth sealed by `sealProviderToken`; `BeforeSave` fails closed; key rotation covers it |
| Secret exposure | `Token json:"-"`; only `has_token` returned; credentials travel only in `token`, so the type-agnostic `TOKEN_WRITE_ONLY` guard on `/test` and `/preview` covers them; `presentProvider` overwrites `apprise` with the stored view. Unit test: marshalled response contains neither username nor password. Playwright: GET body and DOM never contain them |
| Credentials sent to a new destination | Origin-change re-entry rule (§3.3) |
| Config key as a capability | Never logged; redacted for non-admins (`apprise`, `url`, `service_config`); docs advise turning on Apprise auth. Not write-only, because admins must see and edit it |
| Cleartext Basic Auth | HTTPS required in production by the shared policy; `http` only with the development opt-in; scheme downgrade forces re-entry |
| Log redaction | Name only. Test captures logs during a failed send (401 from httptest) and asserts no username, password, `Basic` auth header or config key |
| Error echo | Hermes enum errors echo values; Charon returns fixed messages |
| SSRF (Base URL) | Checked at save (`validateAppriseBaseURLFunc` → `notifyURLValidator`) and on every send (wrapper + `SafeHTTPClient` dial checks). Userinfo, query, fragment rejected. Destinations behind the Apprise server are that server's responsibility; Charon never sends `urls` or `attach` (template key allowlist) |
| Header injection | No control characters in credentials; `net/http` rejects bad header values |
| Redirects | Existing policy (default 0; `Authorization` dropped on different-hostname redirects). Pinglet's redirect test is extended to the Apprise sender |
| Authorisation | Create, update, delete, test, preview stay admin-only |
| **GORM security scan** | **Required**: `backend/internal/models/**` changes (new `Apprise` field) and `UpdateProvider` gains the clear-credential `updates` keys. `./scripts/scan-gorm-security.sh --check` must report zero CRITICAL/HIGH (Commit 5 gate and QA) |
| Commit scope | Not a security fix: `feat(notifications):`, never `(security)` |

---

## 6. Test Plan

All commands run in the **foreground** and block until done (`CLAUDE.md` Execution Discipline). Dev agents run scoped tests only; QA runs the full DoD once.

### 6.1 Backend (`go test ./internal/services/... ./internal/api/handlers/... ./internal/models/...`)

| File | Cases |
| --- | --- |
| `services/notification_provider_types_test.go` | Commit 4: `TypedSettings`/`NativeDetailedTemplate` true for pinglet only, false for the rest. Commit 5: apprise row (allowlist, token, JSON templates, flag default true, flag off → not dispatchable). Consistency: `SupportedNotificationProviderTypes()` ⊆ `notify.RegisteredTypes()` |
| `services/notify_typed_settings_test.go` (new, Commit 4) | `normalizeProviderBaseURL` (moved Pinglet cases plus a custom field name), `normalizeConfiguredEnum`, `payloadEnumValid`, `urlOrigin` (case, port, scheme, unparseable), `parseTypedServiceConfig` |
| `services/notify_pinglet_test.go` | **Unmodified in Commit 4** (proves no behaviour change) |
| `services/notify_apprise_test.go` (new) | `validateAppriseBaseURLFunc` stubbed except named IP-literal cases. `normalizeAppriseSettings`: valid; base URL empty, userinfo, query, fragment, `http` with allowHTTP false/true, trailing slash, stub error; config key empty, 129 chars, `a b`, `a.b`, `a/b`, `A_b-9`; tag 257 chars, control char, `dev, qa` kept verbatim; notify_type/format `"WARNING"` → `warning`, bad values. `appriseDisplayURL` (escaping). `parseAppriseBasicAuth`: `""`, `u:p`, `u:p:q` → password `p:q`, `:p`, `u:`, no colon, control chars, length limits, `u :p`, `u: p`. `validateApprisePayload`: missing body, non-string body, `"type":"failure"` ok, `"type":"Failure"` rejected, `urls` key rejected, `attach` rejected, `tag` allowed |
| `services/notification_service_test.go` | Create: settings stored, URL derived, client URL ignored, no token → `has_token` false, token sealed, nil `Apprise` → `apprise` error. Update: empty token keeps credentials on same origin; config key or tag change keeps them; origin change with stored creds and no token → `field: token`; origin change with no stored creds → ok; scheme change https→http (allowHTTP) → `token` error; new creds + new origin → ok; `clear_basic_auth` → token columns empty, `has_token` false; clear + token → error; corrupt stored config with creds → `token` error. B2 regressions: Web Push and Pinglet `service_config` untouched by Apprise paths |
| `services/notify_provider_adapter_test.go` | `providerConfigMap` keys for Apprise, no `urls` key, Basic Auth split, empty token → no auth keys, corrupt config/credential → error. `resolveTemplateFields("detailed")` passes through for Apprise. `registryTypeForProvider("apprise") == "apprise"`. End to end via `buildNotifySender` + real wrapper + `httptest.Server` (`CHARON_ENV=test`): path `/notify/charon`, `Authorization: Basic …` present only with creds, body for minimal, detailed, custom, defaults vs template override, tag. Dispatch ignores the `url` column |
| `services/notify_client_adapter_test.go` | D2: `NewAppriseTransportWrapper` does one attempt on 503 (server counts requests) and uses the 30 s timeout; shared wrapper unchanged (3 attempts). Redirect from `127.0.0.1` to `localhost` drops `Authorization` for Apprise |
| `services/notification_service_template_test.go` | Apprise preview drift guard (§3.4.5); preview ignores `ServiceConfig` |
| `services/security_event_notifier_test.go` | Apprise subscribed to WAF → summary true, event reaches httptest; flag off → not sent |
| log-capture test (new or `…send_context_test.go`) | Failed Apprise send logs no username, password, `Basic` auth prefix or config key |
| `handlers/notification_provider_handler_test.go` | Commit 4: classifier table keeps every Pinglet answer; `invalid json payload` on a webhook row → `PROVIDER_TEST_FAILED`. Commit 5+: Apprise create/update happy path, `has_token`, no secret in body; 400 with `field`; non-admin redacts `apprise`/`url`/`service_config`; `apprise` ignored for Discord; `clear_basic_auth` never echoed. Commit 6: every Hermes Apprise message in §2.2 → `PROVIDER_TEST_VALIDATION_FAILED` with the Apprise message; `failed to send apprise notification: provider returned status 401` → AUTH_REJECTED; 404 and 424 → Apprise messages; 404 on a Gotify row keeps the generic message; DNS failure → DNS_FAILED |
| `models/notification_provider_test.go` | `Apprise` is `gorm:"-"`, JSON tag `apprise` |

**Live smoke test (merge gate, not CI):** `backend/internal/services/apprise_live_test.go`, build tag `//go:build apprise_live`, reading `APPRISE_BASE_URL`, `APPRISE_CONFIG_KEY`, optional `APPRISE_USER`/`APPRISE_PASSWORD`/`APPRISE_TAG`; sends minimal, custom with `type`, and a tag case through `buildNotifySender` and the real wrapper. Gate: `go vet -tags apprise_live ./internal/services/`.

### 6.2 Frontend (`npx vitest run <files>`)

| File | Cases |
| --- | --- |
| `src/api/__tests__/notificationProviderMeta.test.ts` | `dedicatedFields` for pinglet (Commit 4) and apprise (Commit 7) |
| `src/api/__tests__/notifications.test.ts` | Sanitizer keeps `apprise` and `token`, drops `url` for Apprise; drops `apprise` for Discord |
| `src/components/notifications/__tests__/appriseSettings.test.ts` (new) | Every validator; `packAppriseBasicAuth` (both blank → `""`, `u`/`p:q` → `u:p:q`) |
| `src/components/notifications/__tests__/AppriseProviderFields.test.tsx` (new) | Required fields; Advanced closed; key/tag/URL errors; pair error; stored hint; Remove disables inputs and sets the flag; origin change shows the re-enter hint and requires creds |
| `src/pages/__tests__/Notifications.apprise.test.tsx` (new, shape of `Notifications.pinglet.test.tsx`) | Choosing Apprise hides URL/token blocks; submit payload (`apprise`, packed `token`, no `apprise_auth`, no `url`); edit prefill; preview carries `apprise`; switching to Discord clears it |
| `src/pages/__tests__/Notifications.roles.test.tsx` | Non-admin row for Apprise |
| `src/__tests__/appriseLocales.test.ts` (new) | All 28 locales have every key |

### 6.3 Playwright (`--project=firefox` only)

`tests/settings/apprise-notification-provider.spec.ts` (new, modelled on `pinglet-notification-provider.spec.ts`, `page.route` mocks):

- Form: Apprise option; intro text; base URL and config key visible; generic URL and token blocks hidden; Advanced closed, opening it shows tag, type, format, username, password.
- CRUD: create (body `type=apprise`, `apprise{…}`, `token="user:pass"`, no `url`); create without auth (no `token`); edit keeping creds (no `token`); edit changing base URL with stored creds requires creds; remove creds (`clear_basic_auth: true`, no `token`); test; delete.
- Security: GET body and DOM never contain the password; password input is `type=password`.
- Validation: bad config key (`bad key`) and missing base URL block submit; a server 400 with `field: apprise.base_url` shows a toast.
- `tests/settings/notifications-payload.spec.ts`: an Apprise scenario (separate `test.fixme` in Commit 1).

Run: `npx playwright test tests/settings/apprise-notification-provider.spec.ts tests/settings/notifications-payload.spec.ts --project=firefox`.

### 6.4 Live smoke test (merge blocker)

**Warranted, yes.** Hermes's Apprise sender has only been tested against `httptest`, and the risky parts are server behaviour Charon cannot mock with confidence: the 404/424 codes, tag semantics, Basic Auth, and fan-out timing. Unlike Pinglet, no account is needed: QA runs a throwaway `caronc/apprise` container next to the dev stack, saves a config whose destination is a `json://` (or `form://`) receiver the tester controls, and removes the container afterwards. Nothing is added to Charon's image or compose files. Because §2.4 blocks private addresses, the run uses the development opt-in (`CHARON_ENV=development`, `CHARON_NOTIFY_ALLOW_HTTP=true`) with the container published on a loopback port; if D1 lands first, one extra run covers a LAN address in production mode.

Checklist (`docs/issues/apprise-notification-provider-manual-testing.md`, results in the QA report):

1. Minimal send reaches the receiver; record the status.
2. Detailed is identical to Minimal.
3. `type` and `format` arrive as configured; template override wins.
4. Tag: matching tag delivers; non-matching tag → 424 → the Apprise 424 message; blank tag with only tagged destinations → record the result.
5. Wrong config key → 404 → the Apprise 404 message.
6. `APPRISE_AUTH_REQUIRED=yes`: no creds → 401 → auth message; right creds → delivered; password containing `:` works.
7. Slow fan-out: a destination that sleeps longer than the client timeout. With D2, exactly one delivery attempt reaches the receiver.
8. A security event reaches the receiver end to end.
9. `docker logs` contain neither the password, the `Basic` auth prefix, nor the config key.
10. Backup with an Apprise provider, restore, send still works.
11. Kill switch via `POST /api/v1/settings` stops and resumes sends.
12. Production mode against a LAN address shows the expected save error (documents D1 if not fixed).

---

## 7. Documentation Updates (Commit 9, plus Commit 2)

| File | Change |
| --- | --- |
| `docs/features/notifications.md` | **Commit 2:** correct line 119 (F1): receivers on a LAN address or a Docker network hostname are blocked today; say what works (a public HTTPS address, or a Tailscale/CGNAT address) and, if D1 is approved, point to the upcoming option. **Commit 9:** Apprise in "Supported Services"; new `### Apprise` after Pinglet: "Apprise is not built into Charon; you need your own Apprise API server", setup steps, what lives on the Apprise server vs. in Charon (§1.1 table), tag syntax, Basic Auth, the config key acting like a password when auth is off, reachability (§2.4), templates (`body` required, allowed keys), troubleshooting for 401, 404, 424 and blocked addresses, downgrade note, kill-switch note |
| `docs/features.md` (~line 423) | Add Apprise to the provider sentence, phrased as "your own Apprise server" |
| `ARCHITECTURE.md` (lines 134, 388, 2382) | Hermes `v0.6.0`; Apprise in the provider lists and blank-import list; typed-settings types (`TypedSettings`) and Apprise's credential packing; the separate Apprise wrapper (if D2) |
| `docs/issues/apprise-notification-provider-manual-testing.md` (new) | §6.4 checklist plus UI checks |
| `docs-site/zensical.toml` | No nav change. Verify with `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict` |
| `README.md` | Only if it lists providers |

---

## 8. Implementation Plan (phases)

1. **Phase 1, Playwright specs** (Commit 1, `test.fixme`).
2. **Phase 2, Backend** (Commits 2-6): doc bug fix, Hermes bump, typed-settings refactor, persistence and API, dispatch and preview.
3. **Phase 3, Frontend** (Commit 4 frontend part, Commit 7).
4. **Phase 4, Integration and testing** (Commit 8 + live smoke test + QA DoD: GORM scan, patch coverage, CodeQL, Trivy, `make lint-backend`, coverage ≥ 85%).
5. **Phase 5, Docs** (Commit 9).

Complexity: refactor **M**, persistence/API **M** (three-state credential handling is the subtle part), dispatch/preview/wrapper **M**, frontend **M**, i18n **S**, E2E **M**, docs **S**. Overall **M/L**, 9 commits.

---

## 9. Commit Slicing Strategy

**Decision: one PR (`feat/apprise-provider` → `development`) with ordered logical commits.** Each commit builds and passes its own gate. The PR merges only when the feature is complete and the live smoke test has passed.

| # | Commit message | Scope / files | Depends on | Validation gate |
| --- | --- | --- | --- | --- |
| 1 | `test(e2e): add Apprise notification provider specs as fixme` | `tests/settings/apprise-notification-provider.spec.ts` (all `test.fixme`); Apprise scenario in `notifications-payload.spec.ts` as `test.fixme` | none | `npx playwright test <both> --project=firefox --list` lists them; a run shows them skipped, the rest passing |
| 2 | `docs: correct private-network guidance for notification receivers` | `docs/features/notifications.md:119` (F1, bug fix before feature work) | none | docs build: `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict` |
| 3 | `deps: bump github.com/styxworks/hermes to v0.6.0` | `backend/go.mod`, `backend/go.sum` (`go get …@v0.6.0 && go mod tidy`). **No apprise import yet** | none | `cd backend && go build ./... && go test ./internal/services/... ./internal/api/handlers/...`; `go mod verify`; `git diff backend/go.mod` shows only the Hermes line (§2.1) |
| 4 | `refactor(notifications): share typed provider settings helpers` | §3.4.1: `notify_typed_settings.go` (+test), `providerTypeSpec` fields, `UpdateProvider`/`resolveTemplateFields` via helpers, `classifyProviderTestFailure(type, err)` + rule table, handler `toModel`/`presentProvider` tidy; frontend `dedicatedFields`, `providerUrl.ts`, `Notifications.tsx` checks. **No behaviour change; `notify_pinglet_test.go` and Pinglet page tests unmodified** | 3 | Scoped `go test` services + handlers; `npx vitest run src/api src/components/notifications src/pages/__tests__/Notifications*.test.tsx`; `npm run type-check` |
| 5 | `feat(notifications): store and validate Apprise provider settings` | `models/notification_provider.go` (`AppriseSettings`, `Apprise`), `services/notify_apprise.go` (+test), table entry + flag + blank import, Create/Update branches incl. three-state credential, handler request field, redaction, view, tests | 4 | Scoped `go test` (services, handlers, models); `./scripts/scan-gorm-security.sh --check` |
| 6 | `feat(notifications): dispatch Apprise notifications through Hermes` | `providerConfigMap` case, detailed passthrough, Apprise wrapper (D2), classification rule + status hints, preview + drift guard, redirect/log/security-event tests, `apprise_live_test.go` | 5 | Scoped `go test ./internal/services/... ./internal/api/handlers/...`; `go vet -tags apprise_live ./internal/services/` |
| 7 | `feat(notifications): add Apprise provider form` | `api/notifications.ts`, `notificationProviderMeta.ts`, `appriseSettings.ts` (+test), `AppriseProviderFields.tsx` (+test), `Notifications.tsx`, 28 locales, `appriseLocales.test.ts`, page/roles tests | 5 (API contract) | `npx vitest run <touched tests>`; `npm run type-check`; `npm run build` |
| 8 | `test(e2e): enable Apprise notification provider specs` | Remove `test.fixme`, align selectors | 6, 7 | `npx playwright test tests/settings/apprise-notification-provider.spec.ts tests/settings/notifications-payload.spec.ts --project=firefox`, zero skipped |
| 9 | `docs: document the Apprise notification provider` | §7 (Commit 9 rows) | 8 | docs build as Commit 2 |

**Before merge (no commit):** §6.4 smoke test, recorded by `qa-security` in `docs/reports/qa_report.md`. Code changes it calls for land as extra `fix(notifications): …` commits in this PR, with tests.

**Rollback and contingency (whole PR):**

- No schema change, so reverting the merge commit is clean. Apprise rows behave as described in §3.4.6 (reconciled rows stop sending and resume on re-apply; never-reconciled rows stay disabled).
- Kill switch without redeploy: `POST /api/v1/settings {"key":"feature.notifications.service.apprise.enabled","value":"false"}` (admin) or a settings-table edit. No UI (#2333).
- If the smoke test shows a Hermes bug, the PR waits for a Hermes patch (`v0.6.x`) and Commit 3 is amended. No workarounds in Charon.
- Commits 2 and 4 stand alone; they could be cherry-picked only on the user's explicit call. Default stays one PR.

Commit messages and the PR description contain no session IDs or `claude.ai/code/session_…` links.

---

## 10. Priorities & Ordering

This is our own feature work (user-requested, not a user-submitted issue). No critical or high findings, so nothing preempts it. Per `CLAUDE.md`, bug fixes go before the `feat` commits; out-of-scope findings are filed as issues, not rolled in.

| ID | Finding | Severity | Disposition |
| --- | --- | --- | --- |
| F1 | `docs/features/notifications.md:119` tells users to target a LAN IP or Docker hostname; both are blocked (§2.4) | Low (docs bug) | **In this PR, Commit 2**, before any feature commit |
| F2 | Notification destinations on RFC 1918 / Docker networks cannot be reached in production, and the development opt-in does not help either. Blocks the common self-hosted Apprise, Gotify and Ntfy setups | Medium (usability) | **File a GitHub issue now.** Whether it ships before this PR merges is **D1** (user decision). If approved, it is its own spec and PR (it changes outbound policy for every provider) |
| F3 | Optional credentials (Gotify, Ntfy tokens) can never be removed once saved: empty means "keep" and no clear path exists | Low | **File a GitHub issue.** Apprise gets a scoped `clear_basic_auth` here because its credentials are optional by design; the issue can generalise it |
| F4 | `classifyProviderTestFailure` gives any `invalid json payload` error the Pinglet message regardless of provider type | Low | **In this PR, Commit 4** (it is the code Apprise extends; fixing it is the refactor) |
| F5 | Hermes `docs/providers/apprise.md` and `apprise.go:99` give the tag example `"devops and not urgent"`, which is not Apprise syntax (comma = OR, space = AND) | Low | **File a Hermes issue** (`styxworks/hermes`) |
| F6 | Hermes `providers/apprise` exports no validator or preview helper, so Charon mirrors its rules and template (as Pinglet does, Pinglet spec F5) | Low | **File a Hermes issue** or add to the existing Pinglet one |
| F7 | Hermes transport retries timeouts and 5xx, which duplicates Apprise fan-outs; there is no per-status retry control | Low | Mitigated in Charon by D2. **File a Hermes issue** for a "no retry after the request was sent" option |
| — | Feature-flags API omits provider flags | Low | Already tracked: #2333, #2137. Not widened |
| — | Preview shows a generic payload for most providers | Low | Already tracked: #2336, #2143. Apprise gets a correct preview here |

Order: file F2, F3, F5-F7 when implementation starts → Commit 1 (specs) → Commit 2 (F1 fix) → Commits 3-4 (bump, refactor incl. F4) → Commits 5-9 (feature) → smoke test → QA → merge. If the user picks D1 option B, the F2 PR is planned and merged into `development` before this PR merges; this PR's work can proceed in parallel since the two touch different code.

---

## 11. Risks

| ID | Risk | Likelihood | Mitigation |
| --- | --- | --- | --- |
| R1 | Users cannot reach their LAN/Docker Apprise server and conclude Charon is broken | **High** without D1 | D1; clear save error; docs reachability section; intro line in the form |
| R2 | Duplicate notifications from retried fan-outs | Medium | D2 (one attempt, 30 s); smoke step 7 |
| R3 | A typo'd key or a tag matching nothing looks like a vague failure | Medium | Apprise-specific 404/424 messages; tag help text explains blank-tag behaviour |
| R4 | Charon's mirrors drift from Hermes on a later bump | Medium | Drift guard and end-to-end payload tests; F6 |
| R5 | Three-state credential logic clears or keeps credentials wrongly | Medium (high impact) | Table-driven service tests for every row in §3.3; E2E remove-credentials case |
| R6 | `service_config` written for a non-typed type | Low | `providerHasTypedSettings`; Web Push and Pinglet regression tests |
| R7 | Config key exposure (it acts like a password when Apprise auth is off) | Low | Admin-only fields, no logging, docs advise enabling auth |
| R8 | Downgrade/revert behaviour | Expected | As Pinglet; documented |

---

## 12. Decisions

### 12.1 Settled with the user (not reopened)

Stateful `ConfigKey` mode only; fields BaseURL (required, no default), ConfigKey, Tag, NotifyType, Format, optional Basic Auth packed as `username:password` in the sealed `token`; re-entry on host change; no new HTTP/HTTPS code; flag `feature.notifications.service.apprise.enabled` default on; registry name `apprise` with no alias; Hermes `v0.6.0` bump in the foundation.

On the flag default: default on only makes Apprise **selectable**. Nothing is sent until an admin saves a provider with a reachable server and key, so default on is appropriate (as Ntfy, Pinglet, webhook).

### 12.2 Need the user's sign-off

1. **D1, private-network reachability (most important).** Today a production Charon cannot reach an Apprise server on a LAN or Docker network, or over plain HTTP (§2.4). Options:
   - **A.** Ship as specified. Apprise works only with a public HTTPS (or Tailscale/CGNAT) address; docs say so plainly.
   - **B. (recommended)** File F2 and plan a separate, explicit operator opt-in for private-network notification destinations (all providers, its own spec and PR, loopback/link-local/metadata still blocked), merged before this PR. This PR's code does not change either way.
   - **C.** An Apprise-only exception. Not recommended: it splits outbound policy per provider and contradicts decision 4.
2. **D2, Apprise transport.** Recommended: a dedicated wrapper with 30 s timeout and one attempt (no retries) to avoid duplicate fan-outs. Alternative: keep the shared wrapper (10 s, 3 attempts) and document the duplicate risk.
3. **D3, origin vs host for re-entry.** Recommended: compare scheme+host+port (stricter than Pinglet) so an https→http change also asks for credentials. Alternative: host only, as Pinglet.
4. **D4, custom template key allowlist** (`body`, `title`, `type`, `format`, `tag`). Recommended, because it keeps stateless `urls` and `attach` out. Alternative: denylist only `urls` and `attach`.
5. **D5, both username and password required** when Basic Auth is used. Recommended. Alternative: allow an empty username, as RFC 7617 and Hermes do.
6. **D6, `clear_basic_auth`.** Recommended as an Apprise-scoped request flag now, with F3 filed to generalise. Alternative: no way to remove credentials (matching Gotify/Ntfy today).
7. **D7, smoke-test setup.** Recommended: a throwaway `caronc/apprise` container run by QA, nothing committed to compose files. Confirm that is acceptable, since the user does not run Apprise.
