# Private Network Notification Servers: Implementation Spec

Date: 2026-12-21. Status: **Rev 2, revised after Supervisor review of Rev 1. Pending Supervisor re-review and user approval.**
Branch: `feat/notify-private-network-destinations` (off `development`) → PR into `development`. It is a `feat`, so it gets its own branch and PR per `CLAUDE.md`.
Merge order: this PR merges into `development` **before** the Apprise provider work starts. The Apprise spec is parked at `docs/plans/apprise_provider_spec.md` and is not changed by this PR.

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the PR number instead.

---

## 0. Review Responses (Rev 1 → Rev 2)

Each finding was checked against the code on `feat/notify-private-network-destinations` before it was applied.

| Finding | Verified? | Resolution |
| --- | --- | --- |
| **B1** gateway exact-address carve-out reopens loopback and link-local | **Yes.** `AddressPolicy.Blocked` (`network/safeclient.go:493-521`) checks `IsAlwaysBlocked` first, then `containsExact(AllowExact)`, and only then the loopback, link-local and range rules. `resolveGatewayAddrs`/`hostsFileAddrs` (`probe_policy.go:255-310`) return whatever `/etc/hosts` and DNS say for `host.docker.internal` and the other names, with no filtering. A loopback or link-local entry there would have been allowed by `WithAllowExact(gatewayAllowAddrs)`. | **The notification policy no longer uses the gateway carve-out at all** (stricter than filtering it). After dropping loopback, link-local, unspecified and multicast, every address the gateway names map to in normal setups (Docker Desktop, Linux `host-gateway` on the bridge) is RFC 1918, ULA or CGNAT, so the range rules already allow it. The only addresses a filtered carve-out would still add are public or reserved ones, and we do not want to open those for plain HTTP. So the gateway names keep working whenever they resolve to a private address, and nothing else. §2.4, §3.2, §3.4.2, §3.4.3 and D3 updated. New regression tests use `gatewayCache.setLoad` to inject `127.0.0.1` and `169.254.1.2` and assert both are refused under the private policy at pre-check and at dial (§6.1). `probe_policy.go` (uptime) keeps its own use of the carve-out unchanged; that is out of scope, see F8. |
| **B2a** "unit tests cannot exercise a real private-policy send" | **Yes, the claim was wrong.** A literal `127.0.0.1` passes `ValidateExternalURL` when it is in `AllowExact` (Phase 2 short-circuits only with `AllowLocalhost`; Phase 3 resolves the literal; Phase 4 exact-allow passes), random test ports are above 1024, and the dial guard accepts exact addresses. | Since B1 removes the gateway carve-out from the notification policy, injecting through `gatewayCache` no longer reaches it. Instead the policy gets one unexported test seam, `notifyTestExactAllow` (nil in production; §3.4.2), that tests set to `127.0.0.1`. That gives real end-to-end unit coverage through the validator, the scheme router, the private-only HTTP guard and the reserved-port guard against an `httptest` server (§6.1). |
| **B2b** "services-side resolver hook" does not exist | **Partly.** `network.lookupIPAddr` is a package-level seam, but unexported, so only `network` tests can swap it. `ValidateExternalURL` Phase 3 uses `&net.Resolver{}` directly (`url_validator.go:329`), with no seam at all. | No new exported test setter. (1) The dialer's name resolution goes through `LookupHostIPs` → `lookupIPAddr`, so mixed-resolution cases for `RequirePrivateNetwork` are tested **in the `network` package**. (2) The services-side "every address must be private for HTTP" check calls a new services package var `notifyLookupHost = network.LookupHostIPs`, so it is unit-tested directly. (3) Name-resolution cases that go **through `ValidateExternalURL`** are E2E-only, and §6.1 says so plainly. |
| **B2c** `dialPolicyProbe` assumes `*http.Transport` | **Yes** (`outbound_policy_wiring_test.go:16-18`). | New helper `notifyTransportFor(t, client, scheme)` in the test file unwraps `notifySchemeRouter` and returns the `*http.Transport` for a scheme; `dialPolicyProbe` takes the transport (§6.1). |
| S3 generic-settings refusal adds a parallel mechanism | **Yes.** `settings_handler.go:185-203` already has the keyed-list-plus-typed-response pattern for SMTP, and every sibling helper normalises with `strings.ToLower(strings.TrimSpace(...))`. | §3.4.6: `notificationNetworkSettingKeys` + `isNotificationNetworkSettingKey` (normalised) + `respondUseTypedNotificationNetworkSettings`, mirroring the SMTP trio. `GET /settings` does **not** filter the key (stated in §3.3). |
| S4 handler fields | **Yes.** `respondPermissionError` and `logPermissionAudit` take a concrete `*services.SecurityService`. | The handler keeps only `securitySvc *services.SecurityService`. The interface field is gone, so there is no typed-nil interface to worry about; `logAudit` checks the pointer for nil. The audit entry sets `EventCategory: "notifications"`, `IPAddress: clientaddr.AuditAddr(c)` and `UserAgent`, as `encryption_handler.go:110-117` does (§3.4.6). |
| S5 Playwright races | **Yes** (`playwright.config.js:188` `fullyParallel: true`; precedent `tests/settings/smtp-settings.spec.ts:293`). | `test.describe.configure({ mode: 'serial' })` (§6.3). |
| S6 privileged-port rule | **Yes** (`url_validator.go:313`: ports below 1024 other than 80/443 are refused unless `AllowLocalhost`). | Documented in §3.2 (new matrix row: `http://nas:81` stays refused under the private policy; the env path still allows it because it sets `AllowLocalhost`). Test pin in §6.1. |
| S7 reserved-port guard under the strict policy too | **Yes.** CGNAT is allowed in production today, and `isThisMachineAddr` counts this machine's own addresses, including a Tailscale (CGNAT) address. Web Push endpoints come from non-admin users and use the strict policy. | **Folded in** as its own commit (Commit 4, before the feature commits), flagged as a behaviour change outside the core feature. The guard applies to every policy, the env path included; a missing agent table is already tolerated, so existing `httptest`-based tests are unaffected (§3.4.3). F7 records it. |
| S8 §3.4.2 option table vs signatures | **Yes.** | Table now lists only options that `validationOptions()`/`clientOptions()` return; the guards are passed to `notifyClientFactoryFor` (§3.4.2, §3.4.3). |
| S9 ULA instance-service addresses | **Yes.** `fd00:ec2::254` and `fd20:ce::254` sit inside `fc00::/7`, which the private policy opens. They are in `alwaysBlockedCIDRs` (pinned in `network/dial_guard_test.go:19-21,166-167`). | Added to the `IsPrivateNetwork`-false cases and to the "still refused under the private policy" set, at pre-check and at dial (§6.1). New matrix row (§3.2). |
| D3-D6 | n/a | D4, D5 and D6 resolved as decided (§12.1), with the reasons the Supervisor gave. D3 resolved technically (B1). D1 and D2 stay open for the user. |

---

## 1. Introduction

### 1.1 Goal

Add an explicit, admin-only, default-off setting that lets notifications reach **servers on the admin's own private network** in production. Examples: a Gotify or ntfy server on the LAN (`http://192.168.1.20:8080`), a webhook receiver on the same Docker network as Charon (`http://gotify:80`), and later a self-hosted Apprise API server.

Today a production Charon cannot reach any of these. Every notification destination goes through one shared outbound policy that blocks all RFC 1918 and IPv6 unique-local addresses and requires HTTPS. The only escape hatch is the development env-var path, and as §2.2 shows, even that does not unblock LAN addresses.

### 1.2 Objectives

1. One setting, `notifications.allow_private_destinations`, off by default. It is stored in the settings table, changed through a typed admin-only endpoint, written to the audit log, and shown as a switch on the Notifications page.
2. When the setting is on, it applies **only to provider types whose server address the admin types in**: Gotify, ntfy, Custom Webhook, Pinglet's custom server URL, and Apprise later. Discord, Slack, Telegram, Pushover and Web Push keep today's public-only policy whatever the setting says.
3. When the setting is on, plain `http://` is allowed **only to private addresses**. Public destinations still need HTTPS. This is checked again when connecting, not only when the URL is checked.
4. Some addresses stay blocked whatever the setting says: loopback in production, link-local, cloud metadata (including the CGNAT alias `100.100.100.200`), multicast, reserved, transition and benchmarking ranges. Charon's own reserved ports on this machine are refused too.
5. When a test send fails because the server is on a private network and the setting is off, the admin gets a specific error message that names the setting. Today they get "Provider URL is invalid or blocked", which looks broken.
6. Fix the wrong guidance in `docs/features/notifications.md:119` (§2.6). This is a pre-existing documentation bug with the same root cause.
7. Existing setups keep working unchanged. `CHARON_ENV=test`, `CHARON_ENV=development` + `CHARON_NOTIFY_ALLOW_HTTP=true` and `CHARON_NOTIFY_MAX_REDIRECTS` behave exactly as they do today.

### 1.3 Non-goals

- **Apprise support itself.** That stays in `docs/plans/apprise_provider_spec.md`, parked. It gets un-parked into a fresh `current_spec.md` on its own branch once this PR merges. This PR only gives Apprise a destination class to join (§3.4.1, one table row).
- **Proxy-host, uptime, forward-target and probe SSRF checks.** These use `services/probe_policy.go`, `uptime_check.go`, `upstreamdns` and `pkg/safehttp`, and none of them change. The scope is outbound notification dispatch only (`internal/services/notify_*`, `notification_service.go`, `webpush_provider_service.go`).
- **Which provider types Charon supports.** No types are added or removed.
- **Email (SMTP).** It goes through `MailService`, not the notify transport, and is not affected.
- **Loopback for notifications in production.** It stays blocked (§3.2, D3).
- **Save-time URL checks for Gotify, ntfy and webhook URLs.** Today these are only checked when sending. This PR does not add save-time checks (finding F6).
- **The benchmarking (fake-IP) range `198.18.0.0/15` for notifications.** It stays blocked as today (finding F5).

---

## 2. Research Findings

### 2.1 Where the outbound notification policy lives (verified on `94a5c70fa`)

| What | Where | Behaviour today |
| --- | --- | --- |
| Env resolution | `services/notify_client_adapter.go:48-59` `resolveNotifyAllowHTTP()` | `true` when `CHARON_ENV=test`, or when `CHARON_NOTIFY_ALLOW_HTTP=true` **and** `CHARON_ENV` is `development`/`test`. Otherwise `false`. |
| Dial-time policy | `notify_client_adapter.go:87-97` `notifyClientFactory(allowHTTP, maxRedirects)` | `network.NewSafeHTTPClient` with `WithAllowCGNAT()` always, plus `WithAllowLocalhost()` when `allowHTTP` is true. **Never** passes `WithAllowRFC1918`/`WithAllowUniqueLocal`. |
| URL pre-check | `notify_client_adapter.go:102-113` `notifyURLValidator(rawURL, allowHTTP)` | `security.ValidateExternalURL` with `WithAllowCGNAT()`, plus `WithAllowHTTP()` and `WithAllowLocalhost()` when `allowHTTP` is true. |
| The one shared wrapper | `notify_client_adapter.go:124-136` `NewNotifyTransportWrapper()` | Built **once**, in `NewNotificationService` (`notification_service.go:116`), and stored as `s.notifyWrapper`. `allowHTTP` is fixed at construction. |
| Consumers of the wrapper | `notification_service.go:418` (`dispatchViaNotify`), `:531` (`testProviderViaNotify`), `notify_webpush_adapter.go:147-156` (Web Push fan-out) | Every HTTP provider type, **including Web Push**, uses the same wrapper. |
| Pinglet save-time check | `notify_pinglet.go:47-50` `validatePingletBaseURLFunc` → `notifyURLValidator`; `:126-159` `normalizePingletBaseURL` (scheme check at `:142`); called with `resolveNotifyAllowHTTP()` at `notification_service.go:710` and `notify_pinglet.go:419` | The custom server URL is the only notification destination checked when saving. |

How the Hermes wrapper calls these hooks (`hermes@v0.5.0/transport/wrapper.go`): `Send` calls `w.urlValidator(rawURL, w.allowHTTP)` (`:262`) and then `w.clientFactory(w.allowHTTP, w.maxRedirects)` (`:180`) **on every send**. The redirect guard calls the validator again for each hop (`:304-324`). Hermes does nothing with `allowHTTP` except pass it to these two Charon hooks. No provider package checks the scheme itself, apart from Discord's own URL check. **So Charon can change the policy for each dispatch, using the existing seams, with no change to Hermes.**

### 2.2 The private-range block applies in every mode, including development

`security.ValidateExternalURL` (`security/url_validator.go:249-368`) and the safe dialer (`network/safeclient.go:593-649`) both decide through `network.AddressPolicy.Blocked` (`safeclient.go:493-521`). In that policy, RFC 1918 and unique-local addresses are allowed only by `AllowRFC1918`/`AllowUniqueLocal`. Notify never sets either. `WithAllowLocalhost` lets through only the literal hosts `localhost`/`127.0.0.1`/`::1` (`url_validator.go:319-325`) and loopback at dial time.

| Destination | Production | `development` + `CHARON_NOTIFY_ALLOW_HTTP=true` | `CHARON_ENV=test` |
| --- | --- | --- | --- |
| Public, HTTPS | allowed | allowed | allowed |
| Public, plain HTTP | blocked | allowed | allowed |
| CGNAT `100.64.0.0/10` | allowed | allowed | allowed |
| RFC 1918 / ULA, incl. Docker bridge names like `gotify` | **blocked** | **blocked** | **blocked** |
| Loopback | blocked | allowed | allowed |
| Link-local, metadata, reserved, transition, benchmarking | blocked | blocked | blocked |

This corrects the task brief. The brief said private ranges are unblocked in development with the env var. They are not: the env var adds only plain HTTP and loopback. The regression test `notify_client_adapter_test.go:120-125` (`TestNotifyURLValidatorRejectsPrivateIPWithoutOverride`) pins `https://192.168.1.5/webhook` as rejected even over HTTPS. `outbound_policy_wiring_test.go:32-72` pins CGNAT as allowed, the metadata alias and link-local as refused, and benchmarking as refused for notify.

### 2.3 Which provider destinations reach the wrapper, and who chooses them

`providerConfigMap` (`notify_provider_adapter.go:108-148`) plus the provider handler:

| Type | Destination | Who sets it | Already limited? |
| --- | --- | --- | --- |
| `gotify` | `provider.URL` (free-form server) | admin (`notification_provider_handler.go:219-263` `requireAdmin`) | No: free-form, self-hosted by design |
| `ntfy` | `provider.URL` (free-form, ntfy.sh or self-hosted) | admin | No |
| `webhook` | `provider.URL` (free-form) | admin | No |
| `pinglet` | `base_url` (blank means pinglet.dev) | admin | Checked when saving (§2.1) |
| `discord` | `provider.URL` | admin | Host allowlist `discord.com`/`canary.discord.com` (`notification_service.go:127-130`) |
| `slack` | `provider.Token` | admin | Regex `^https://hooks\.slack\.com/services/...` (`:132`) |
| `telegram` | fixed Bot API base (Hermes default) | not user-chosen | Fixed host |
| `pushover` | fixed API base (Hermes default) | not user-chosen | Fixed host |
| `webpush` | browser push endpoint per subscription | **any management user** (role `user` too): `routes.go:1021` subscribe is not admin-gated; `webpush_provider_service.go:213-216` checks only `https` + host | Not limited to vendor hosts |

**Design consequence (decides objective 2).** If the opt-in applied to the whole shared wrapper, it would also widen Web Push. Web Push endpoints come from non-admin users, so a `user`-role account could register `https://192.168.1.1/...` as a "push endpoint" and make Charon POST into the LAN. The opt-in therefore **must not** be a wrapper-wide switch. It has to be chosen by provider type. The wrapper cannot see the provider type (it gets only a URL), but `buildNotifySender` and the Web Push adapter can, since both are given the provider row. Choosing the wrapper there costs one table field and no Hermes change.

### 2.4 Existing building blocks to reuse (no parallel validation paths)

- `security.WithAllowRFC1918()`, `WithAllowUniqueLocal()`, `WithAllowCGNAT()`, `WithAllowHTTP()`, `WithAllowLocalhost()`, `WithAllowExact(func() []netip.Addr)` (`url_validator.go:155-211`), and the matching `network.With*` options (`safeclient.go:384-465`), including `network.WithDialGuard(DialGuard)` (`:459`, `type DialGuard func(netip.AddrPort) error` at `dial_guard.go:15`).
- **Precedent: uptime monitors.** `uptime_check.go:108-126` and `probe_policy.go:326-352` (`probePolicy`, `ProbeHTTPOptions`) already allow RFC 1918, ULA, CGNAT and gateway addresses for **admin-configured** destinations. They keep link-local, instance-service and reserved ranges blocked, and they add `ReservedListenerGuard` (`probe_policy.go:88-145`). That guard refuses a destination that is *this machine* on a port Charon keeps for itself: agent listeners, the Caddy admin API, the emergency server and the bundled CrowdSec LAPI. This PR uses the same pieces, minus loopback, benchmarking and the gateway exact-address carve-out (§0 B1).
- `gatewayAllowAddrs()` (`probe_policy.go:242`) resolves `host.docker.internal`, `host.containers.internal`, `gateway.docker.internal` and `host.orb.internal` (`forward_target_policy.go:52-57`). A containerised Charon uses these names to reach a service on its own host. **Rev 2:** the notification policy does **not** reuse it as an exact-allow list. It is unfiltered (`resolveGatewayAddrs`/`hostsFileAddrs`, `probe_policy.go:255-310`), and real setups map these names to loopback (host networking with `extra_hosts` pointing at `127.0.0.1`) or link-local (rootless Podman with pasta maps `host.containers.internal` to `169.254.1.2`). Because `AddressPolicy.Blocked` checks the exact list before the loopback and link-local rules, an exact entry would have reopened both. The gateway names still work for notifications whenever they resolve to a private address, through the ordinary range rules.
- `NotificationService.getFeatureFlagValue(key, fallback)` (`notification_service.go:248-258`) reads a boolean setting row on every dispatch. It is already called once per provider per dispatch through `isDispatchEnabled`.
- Audit: `SecurityService.LogAudit(&models.SecurityAudit{Actor, Action, Details})` (`security_service.go:281`) and `auditActor(c)` (`handlers/audit_actor.go:16`). The provider handler already holds a `securityService` (`routes.go:1002`).

### 2.5 Settings write paths and their side effects

- `POST/PATCH /api/v1/settings` (`settings_handler.go:372-504`) is admin-only. `security.*` keys go through `saveSecuritySetting` (`:513-540`), which **reloads Caddy**. A notification policy key must not use the `security.` prefix.
- Typed-endpoint precedent: `backup.*` keys are refused by the generic endpoint (`:403-409`) so that their owner endpoint is the only writer. The generic path writes **no audit entry** for ordinary keys.
- `PATCH /api/v1/config` (`:601+`) flattens nested JSON into keys and has its own refusal list (`:617-637`). It does **not** refuse `backup.*` (finding F4).
- Feature flags (`feature_flags_handler.go:36-60`) only return keys listed in `defaultFlags`. They model "is this feature on", not a security boundary, so they are not the right home for this setting.

### 2.6 The documentation bug (pre-existing, same root cause)

`docs/features/notifications.md:119`:

> **Receivers on the same host:** Notification webhooks cannot target loopback addresses (...). If your receiver runs on the same machine as Charon, use the host's non-loopback address instead (for example its LAN IP or a Docker network hostname).

Both suggestions are blocked in every mode (§2.2). A user who follows this advice gets "Provider URL is invalid or blocked". It is fixed in this PR (Commit 2 for accuracy, Commit 9 for the new setting).

### 2.7 Frontend and E2E facts

- `frontend/src/pages/Notifications.tsx:760-1054`: page layout. `isAdmin` is derived at `:763`. `WebPushCard` (`:552-756`) is the precedent for a self-contained, admin-aware card on this page.
- `frontend/src/components/ui/Switch.tsx`: `Switch` with `onCheckedChange`. System Settings feature toggles (`SystemSettings.tsx:369-411`) show the label + tooltip + switch pattern.
- `frontend/src/components/notifications/pingletSettings.ts:41-54` `isValidPingletBaseUrl` rejects anything but `https:` in the browser. With the setting on, it must accept `http:` too. The server decides whether the address is private.
- Locales: 28 directories under `frontend/src/locales/*/translation.json`. Precedent (Pinglet, commit `fd70330cd`) adds new keys to every locale with English text.
- E2E stack: CI runs `CHARON_ENV=test` (`docker-compose.playwright-ci.yml:49`). Local runs `CHARON_ENV=e2e` (`docker-compose.playwright-local.yml:79`). Both stacks already run `upstream-main`, a busybox `nc` listener on `:8080` on the bridge network that answers `200` to any request (`playwright-ci.yml:158-165`). Its Docker-bridge address is RFC 1918, so it is a real private-network receiver with no new container.
- Test-failure codes: `classifyProviderTestFailure` (`notification_provider_handler.go:~135-195`) turns the wrapper's generic `destination URL validation failed` into `PROVIDER_TEST_URL_INVALID`.

---

## 3. Technical Specifications

### 3.1 Choosing the opt-in mechanism

| Option | Discoverable for a novice? | Granularity | Security posture | Code/UI cost | Verdict |
| --- | --- | --- | --- | --- | --- |
| **A. Settings-table toggle, typed admin endpoint, switch on the Notifications page** | Yes: next to the providers it affects, with an explanation | Whole instance, self-hosted types only | Default off, admin-only, audited, can be undone instantly without a restart | One endpoint, one card, policy plumbing | **Recommended** |
| B. Per-provider checkbox ("this server is on my network") | Yes, but repeated on every form | Per provider | Finest scope. But it adds a new field to every provider save/edit flow and the model (schema change), and the Apprise spec would need it too | High: model column, every provider form, import/restore, E2E for each type | Rejected: much more surface for little gain. The admin who can tick it on one provider can tick it on all |
| C. Let `CHARON_NOTIFY_ALLOW_HTTP=true` work in any `CHARON_ENV` | **No**: needs editing compose files, cannot be found in the UI, needs a container restart | Whole instance, **all** types including Web Push | Worse. That env var also allows HTTP everywhere and loopback, and §2.2 shows it does not even unblock RFC 1918 today | Smallest code change | Rejected: against "zero effort", widens far more than needed, and still would not fix LAN |
| D. Always allow private addresses for self-hosted types, like uptime monitors | No setting needed | Self-hosted types | Uptime only sends GETs and reads the status. Notifications POST admin-written bodies (custom templates) with credentials, so a default-on POST relay into the LAN is a bigger change than the user asked for | Smallest UI | Rejected: the user asked for an explicit opt-in. Default off is the safer choice |

**Recommendation: Option A.** The setting is called **"Allow notification servers on my private network"** in the UI. Key: `notifications.allow_private_destinations`, values `"true"`/`"false"`, absent means off.

### 3.2 Security posture: what the setting changes, and what it never changes

Two destination classes, chosen by provider type (§3.4.1):

- **Public service** (`discord`, `slack`, `telegram`, `pushover`, `webpush`, and any type not in the table): always today's policy. The setting is ignored.
- **Self-hosted server** (`gotify`, `ntfy`, `webhook`, `pinglet`; `apprise` in the later PR): today's policy when the setting is off. The expanded policy below when it is on.

Policy matrix for **self-hosted server** types (Production means any `CHARON_ENV` other than `test`, and `development` without the env var):

| Destination | Setting off (today) | **Setting on** | Setting on + `development`/`test` env path |
| --- | --- | --- | --- |
| Public address, HTTPS | allowed | allowed | allowed |
| Public address, plain HTTP | blocked | **blocked** (credentials would cross the internet in clear text) | allowed (env path, unchanged) |
| RFC 1918 (`10/8`, `172.16/12`, `192.168/16`), HTTPS or HTTP | blocked | **allowed** | allowed |
| IPv6 unique-local `fc00::/7`, HTTPS or HTTP | blocked | **allowed** | allowed |
| CGNAT `100.64/10` (Tailscale), HTTPS | allowed | allowed | allowed |
| CGNAT `100.64/10`, plain HTTP | blocked | **allowed** (counted as private for the HTTP rule) | allowed |
| Docker host-gateway names (`host.docker.internal` …) | blocked unless they resolve to CGNAT | **allowed only if every resolved address is private** (range rules; no exact-address carve-out, see §0 B1) | allowed if private, or loopback via the env path |
| Gateway name mapped to loopback or link-local (`127.0.0.1`, `169.254.1.2`) | blocked | **blocked** | loopback allowed (env path, unchanged); link-local blocked |
| Local DNS names (`gotify`, `nas.lan`) | blocked (they resolve to private addresses) | **allowed if every resolved address is allowed** | allowed |
| Non-standard privileged port (`http://nas:81`: below 1024, not 80/443) | blocked | **blocked** (`ValidateExternalURL`'s existing port rule, `url_validator.go:313`) | allowed (the env path sets `AllowLocalhost`, which lifts that rule; unchanged) |
| This machine on a Charon-reserved port (Caddy admin, agent, emergency, CrowdSec LAPI) | **blocked from Commit 4** (today the strict policy has no such guard, so this machine's own CGNAT address on a reserved port gets through; F7) | **blocked** (`ReservedListenerGuard`) | **blocked from Commit 4** (today loopback on a reserved port gets through on the env path) |
| Loopback `127/8`, `::1` | blocked | **blocked** | allowed (env path, unchanged) |
| Link-local `169.254/16`, `fe80::/10`, cloud metadata incl. `100.100.100.200` | blocked | **blocked** | blocked |
| Cloud instance-service addresses inside the ULA range (`fd00:ec2::254`, `fd20:ce::254`) | blocked | **blocked** (`IsAlwaysBlocked` runs before every allow rule) | blocked |
| Multicast, unspecified, reserved, transition, benchmarking `198.18/15` | blocked | **blocked** | blocked |

**One setting or two (HTTP vs. private ranges)?** One. It allows private ranges and plain HTTP to private addresses only. Self-hosted LAN servers almost never have a publicly trusted certificate, so "private but HTTPS-only" would leave most of the target users still unable to connect. A separate "allow HTTP" switch would let HTTP reach public hosts, which this design refuses on purpose. HTTPS still works and is still preferred, and the docs say so. This is D2 for sign-off.

**How "HTTP only to private" is enforced, not just checked.** The URL pre-check resolves the host and requires every address to be private when the scheme is `http`. A pre-check alone could be bypassed by DNS changing between the check and the connection (rebinding), which would send plain HTTP and the credential to a public host. So the client also sends each request through a scheme router (§3.4.3): `http://` requests use a transport whose dial guard refuses any non-private address, checked at connect time on the literal IP.

**Residual risks accepted** (§10): with the setting on, an admin (or a stolen admin session) can use a webhook provider as a blind POST relay into the LAN. A test send can show a short excerpt of a LAN service's error body (`extractProviderErrorHint`). This is admin-only, off by default, audited, and the same trust level already given to admin-configured uptime monitors.

### 3.3 API contract

#### `GET /api/v1/notifications/settings/network` (management: `admin` and `user`; `passthrough` refused by the group)

`200`:

```json
{ "allow_private_destinations": false }
```

`500 {"error": "Failed to read notification network settings"}` on a database error.

`user` can read it because the value is not sensitive and the card shows it read-only to them.

#### `PUT /api/v1/notifications/settings/network` (admin only: `RequireRole(admin)` on the route **and** `requireAdmin(c)` in the handler, matching the provider handler)

Request:

```json
{ "allow_private_destinations": true }
```

| Case | Response |
| --- | --- |
| Valid | `200` with the stored value in the GET shape |
| Field missing or not a boolean (`*bool` nil, or a JSON type error) | `400 {"error": "allow_private_destinations must be true or false", "error_code": "invalid_notification_network_setting"}` |
| Non-admin | `403` (existing middleware/helper body) |
| DB write failure | through `respondPermissionError` (as the settings handler) or `500 {"error": "Failed to save notification network settings"}` |

On a successful write **that changes the value**, one audit entry (`Action: "notifications_private_destinations"`, `EventCategory: "notifications"`, `Details` `{"allow_private_destinations":true|false}`, actor, client address and user agent; §3.4.6). A write that does not change the value is not audited.

#### Generic settings endpoints refuse the key

`POST/PATCH /api/v1/settings` with `key == "notifications.allow_private_destinations"`, and `PATCH /api/v1/config` whose flattened keys include it, answer:

`400 {"error": "notification network settings must be updated via PUT /api/v1/notifications/settings/network", "error_code": "use_typed_notification_network_settings_endpoint"}`

The key match is normalised (`strings.ToLower(strings.TrimSpace(key))`), as every sibling helper in `settings_handler.go` does, so `Notifications.Allow_Private_Destinations` is refused too. (Not exploitable today, because the dispatch read is exact-case, but consistent.) This keeps the audit log complete.

`GET /api/v1/settings` **does not filter** the key. It is not internal state (unlike `migration.*`, `maintenance.*` or the trusted-proxy list in `internalSettingKeys`), it holds no secret (unlike the SMTP password rows), and the same value is already readable by `admin` and `user` through the typed GET. Hiding it would only make the generic listing disagree with the typed one.

#### `POST /api/v1/notifications/providers/test`: new failure code

| Code | Category | Message (exact) | When |
| --- | --- | --- | --- |
| `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` | `validation` | `This server is on a private network. An admin can turn on "Allow notification servers on my private network" on the Notifications page.` | Self-hosted type, setting off, and the destination would pass the expanded policy (§3.4.5) |

All other test codes are unchanged.

#### Pinglet create/update validation: new message

When the custom server URL fails only because it is private and the setting is off: `400` `ProviderValidationError{Field: "pinglet.base_url", Message: "This server is on a private network. Turn on \"Allow notification servers on my private network\" on the Notifications page to use it."}`. Other base-URL failures keep their current messages.

### 3.4 Backend component design

#### 3.4.1 Destination class in the provider type table (`services/notification_provider_types.go`)

Add one field to `providerTypeSpec`:

```go
SelfHostedServer bool // the admin types in this type's server address; the private-network setting applies to it
```

`true` for `gotify`, `ntfy`, `webhook`, `pinglet`. `false` (zero value) for everything else, including `webpush`. A type missing from the table, such as the legacy `generic` alias, gets the public-service policy, so unknown types fail safe.

New helper in the same file:

```go
// providerUsesSelfHostedServer reports whether the private-network setting applies to providerType.
func providerUsesSelfHostedServer(providerType string) bool
```

The Apprise PR adds `"apprise": {..., SelfHostedServer: true}`. That is its only change for reachability.

#### 3.4.2 Address policy type (new file `services/notify_address_policy.go`)

```go
// NotificationAllowPrivateDestinationsKey is the settings row for the private-network opt-in.
const NotificationAllowPrivateDestinationsKey = "notifications.allow_private_destinations"

// notifyAddressPolicy is the outbound policy for one dispatch. The zero value is the strictest
// policy: HTTPS to public addresses only (CGNAT allowed, as today).
type notifyAddressPolicy struct {
	envAllowHTTP    bool // CHARON_ENV test/development opt-in: plain HTTP anywhere plus literal loopback (unchanged)
	privateNetworks bool // RFC 1918 and ULA ranges (no exact-address carve-out); plain HTTP only to private addresses
}

// resolveNotifyAddressPolicy combines the env path (read once at service construction) with the
// stored setting. The setting counts only for self-hosted server types.
func resolveNotifyAddressPolicy(envAllowHTTP, selfHosted, privateOptIn bool) notifyAddressPolicy

// validationOptions returns the security.ValidationOption list for the policy.
func (p notifyAddressPolicy) validationOptions() []security.ValidationOption

// clientOptions returns the network.Option list for the policy (timeout and redirects excluded).
func (p notifyAddressPolicy) clientOptions() []network.Option

// requiresPrivateForHTTP reports whether plain HTTP is allowed only to private addresses.
func (p notifyAddressPolicy) requiresPrivateForHTTP() bool // privateNetworks && !envAllowHTTP
```

Option mapping. These are exactly what `validationOptions()` and `clientOptions()` return. Neither method takes or returns a dial guard; guards are passed to `notifyClientFactoryFor` (§3.4.3).

| Policy | `validationOptions()` (`security`) | `clientOptions()` (`network`) |
| --- | --- | --- |
| always | `WithAllowCGNAT()` | `WithAllowCGNAT()` |
| `envAllowHTTP` | `+ WithAllowHTTP(), WithAllowLocalhost()` | `+ WithAllowLocalhost()` |
| `privateNetworks` | `+ WithAllowHTTP(), WithAllowRFC1918(), WithAllowUniqueLocal()` | `+ WithAllowRFC1918(), WithAllowUniqueLocal()` |
| `notifyTestExactAllow != nil` (tests only) | `+ WithAllowExact(notifyTestExactAllow)` | `+ WithAllowExact(notifyTestExactAllow)` |

`WithAllowHTTP()` under `privateNetworks` is safe only together with the private-only HTTP check in §3.4.3. `WithAllowResolvedLoopback`, `WithAllowBenchmarking` and `WithAllowExact(gatewayAllowAddrs)` are **never** passed (§0 B1).

Test seam, in the same file:

```go
// notifyTestExactAllow lets unit tests add exact addresses (an httptest server's 127.0.0.1) to every
// notification policy, so a real send runs through the validator, the scheme router and both dial guards.
// It is nil in production and nothing outside _test.go files assigns it. Tests that set it must not call
// t.Parallel().
var notifyTestExactAllow func() []netip.Addr
```

A unit test pins that it is nil in a fresh process (guards against a stray production assignment).

#### 3.4.3 Validator, client factory and wrapper builder (`services/notify_client_adapter.go`, refactored)

Replace `notifyURLValidator(rawURL, allowHTTP)`, `notifyClientFactory(allowHTTP, maxRedirects)` and `NewNotifyTransportWrapper()` with policy-bound builders. Keep `resolveNotifyAllowHTTP` and `resolveNotifyMaxRedirects` unchanged.

```go
// notifyURLValidatorFor returns the transport.URLValidator for policy. The allowHTTP argument Hermes
// passes is ignored: the policy is fixed for the dispatch.
func notifyURLValidatorFor(policy notifyAddressPolicy) transport.URLValidator

// validateNotifyDestination is the body of that validator, exported to the package for the Pinglet
// save path and the test pre-check (§3.4.5).
func validateNotifyDestination(rawURL string, policy notifyAddressPolicy) (string, error)

// notifyClientFactoryFor returns the transport.ClientFactory for policy, bound to guard for the
// reserved-port check.
func notifyClientFactoryFor(policy notifyAddressPolicy, guard network.DialGuard) transport.ClientFactory

// newNotifyTransportWrapper builds a wrapper for one policy (same retry policy, max redirects and
// timeout as today).
func newNotifyTransportWrapper(policy notifyAddressPolicy, guard network.DialGuard) *transport.Wrapper
```

`validateNotifyDestination` steps:

1. `security.ValidateExternalURL(rawURL, policy.validationOptions()...)`. Errors are wrapped as `notify client adapter: validate destination URL: %w`, as today.
2. If `policy.requiresPrivateForHTTP()` and the scheme is `http`: resolve the host with `notifyLookupHost` (3 s timeout). Require **every** address to satisfy `network.IsPrivateNetwork(ip)` or be in `notifyTestExactAllow()` (tests only). Otherwise return an error wrapping `network.ErrBlockedAddress` with the message `plain http is allowed only to private network addresses`.

```go
// notifyLookupHost resolves a host for the private-only HTTP check. A package var so unit tests can
// supply mixed-resolution answers; production uses network.LookupHostIPs.
var notifyLookupHost = network.LookupHostIPs
```

`notifyClientFactoryFor(policy, guard)`. `guard` is the reserved-port guard (`s.reservedGuard.Check`), or nil (Commit 3 passes nil everywhere, so it changes nothing). From Commit 4 the wrapper builder passes the guard for **every** policy: strict, private and the env path (F7). On the env path it costs nothing for tests: `httptest` ports are ephemeral and never reserved, and `listenerPortSet` already treats a missing `orthrus_agents` table as "no stored ports" (`forward_target_policy.go:102`), so test databases without that table still work. In development it adds protection where loopback is allowed: a webhook to `http://127.0.0.1:2019` (Caddy admin) is refused.

- If `!policy.requiresPrivateForHTTP()`: return `network.NewSafeHTTPClient(WithTimeout(10s), WithMaxRedirects(n), policy.clientOptions()..., [WithDialGuard(guard)])`. On the env path, and before Commit 4, this is byte-for-byte today's client.
- Otherwise build two safe clients with the same options and guard. The second also adds `WithDialGuard(network.RequirePrivateNetwork(notifyTestExactAllow))` (nil allow func in production). Return

  ```go
  &http.Client{
      Timeout:       notifyClientTimeout,
      Transport:     notifySchemeRouter{https: base.Transport, http: privateOnly.Transport},
      CheckRedirect: base.CheckRedirect, // Hermes wraps this with its own revalidation
  }
  ```

  `notifySchemeRouter.RoundTrip` sends `req.URL.Scheme == "http"` to the private-only transport and everything else to the base transport. An unknown scheme returns an error. This needs no `network` package change beyond the guard.

New in `internal/network` (small, reusable, next to `IsRFC1918`/`IsCGNAT`):

```go
// IsPrivateNetwork reports whether ip is in an RFC 1918, IPv6 unique-local or CGNAT range: addresses
// that stay inside the operator's own network. It excludes loopback, link-local and the cloud
// metadata alias (IsAlwaysBlocked wins).
func IsPrivateNetwork(ip net.IP) bool

// RequirePrivateNetwork returns a DialGuard that refuses any literal address that is not
// IsPrivateNetwork and not one of the exact addresses allow returns. allow may be nil.
func RequirePrivateNetwork(allow func() []netip.Addr) DialGuard
```

Cost of the reserved-port guard on every send: `Check` first asks `isThisMachineAddr`, which reads two cached address sets (host-side addresses and the gateway names, `hostAddrsTTL`). The database is queried only when the destination **is** this machine, so a send to a public vendor never touches it. A database error refuses only this-machine destinations, never others.

#### 3.4.4 `NotificationService` wiring (`services/notification_service.go`, `notify_webpush_adapter.go`, `notify_pinglet.go`)

- Struct: `notifyWrapper *transport.Wrapper` stays as the **test override only**. It is nil in production, and `WithNotifyTransportWrapper` keeps its contract, so existing tests do not change. Add `envAllowHTTP bool` (resolved once in `NewNotificationService` from `resolveNotifyAllowHTTP()`, which keeps today's construct-time semantics) and `reservedGuard *ReservedListenerGuard` (`NewReservedListenerGuard(db)`; with a nil `db` the guard falls back to the live agent ports, as `reservedListenerPorts(nil)` already does).
- Delete the dead fields `telegramAPIBaseURL` and `pushoverAPIBaseURL` (finding F3). They are set at `:118-119` and never read.
- New methods:

  ```go
  // privateDestinationsAllowed reads the opt-in. A read error or a missing row means off.
  func (s *NotificationService) privateDestinationsAllowed() bool // getFeatureFlagValue(NotificationAllowPrivateDestinationsKey, false)

  // addressPolicyFor resolves the policy for one provider type for this dispatch.
  func (s *NotificationService) addressPolicyFor(providerType string) notifyAddressPolicy

  // wrapperFor returns the wrapper for one dispatch: the test override when set, otherwise a wrapper
  // built for addressPolicyFor(providerType). The setting is read once here, so a dispatch never
  // sees two different answers.
  func (s *NotificationService) wrapperFor(providerType string) *transport.Wrapper
  ```

  `addressPolicyFor` reads the setting **only** for self-hosted types, so public-service dispatch makes no extra DB query.
- Call sites: `dispatchViaNotify` (`:418`) and `testProviderViaNotify` (`:531`) use `s.wrapperFor(p.Type)`. The Web Push fan-out (`notify_webpush_adapter.go:156`) uses `s.wrapperFor("webpush")`, which is always strict. It is built once per fan-out, not per subscription.
- Pinglet: `normalizePingletSettings(settings, policy notifyAddressPolicy)`, `normalizePingletBaseURL(raw, policy)`, `preparePingletUpdate(...)`. Callers pass `s.addressPolicyFor(pingletProviderType)`. `preparePingletUpdate` is a free function today, so add a `policy` parameter. The structural scheme check (`:142`) becomes `scheme == "https" || (scheme == "http" && (policy.envAllowHTTP || policy.privateNetworks))`. The network check (`validatePingletBaseURLFunc`, signature changed to `func(rawURL string, policy notifyAddressPolicy) error`) then enforces "HTTP only to private". The structural error message becomes `Server URL must be an http or https address with a host and no username, query or fragment` only when HTTP is possible under the policy. Otherwise it stays as today.
- Wrapper construction per dispatch is cheap: `transport.NewWrapper` is a struct literal. The safe clients are built by Hermes's `clientFactory` call on each `Send`, exactly as today.

#### 3.4.5 The specific "private and off" diagnosis

```go
// ErrPrivateDestinationDisabled marks a destination refused only because it is on a private network
// and the opt-in is off.
var ErrPrivateDestinationDisabled = errors.New("notification destination is on a private network and private destinations are off")

// diagnosePrivateDestination returns ErrPrivateDestinationDisabled when rawURL fails the current
// policy but passes the same policy with privateNetworks on. Otherwise nil. It is used only on
// admin-initiated paths (test send, Pinglet save), so the extra DNS lookups never touch event dispatch.
func diagnosePrivateDestination(rawURL string, current notifyAddressPolicy) error

// providerDestinationURL returns the server URL a provider row sends to (gotify/ntfy/webhook:
// provider.URL; pinglet: base_url or the default), and false for public-service types.
func providerDestinationURL(provider models.NotificationProvider) (string, bool) // notify_provider_adapter.go, beside providerConfigMap
```

- `testProviderViaNotify`: when the type is self-hosted and the setting is off, call `diagnosePrivateDestination` before sending. If it returns the error, return it **without sending**.
- `classifyProviderTestFailure`: `errors.Is(err, services.ErrPrivateDestinationDisabled)` maps to the new code (§3.3). This is checked before the `destination url validation failed` branch.
- Pinglet `normalizePingletBaseURL`: when the network check fails, call `diagnosePrivateDestination`. If it matches, return the new message.
- Event dispatch (`dispatchViaNotify`) does **not** run the diagnosis: no extra DNS on the hot path, and the existing failure log stays as it is.

#### 3.4.6 Setting service and handler

`services/notify_address_policy.go` (service side):

```go
// NotificationNetworkSettings is the typed view of the private-network opt-in.
type NotificationNetworkSettings struct {
	AllowPrivateDestinations bool `json:"allow_private_destinations"`
}

// NotificationNetworkSettings returns the stored settings. A missing row means off.
func (s *NotificationService) NotificationNetworkSettings() (NotificationNetworkSettings, error)

// UpdateNotificationNetworkSettings upserts the row ("true"/"false", category "notifications",
// type "bool") and reports whether the stored value changed.
func (s *NotificationService) UpdateNotificationNetworkSettings(in NotificationNetworkSettings) (changed bool, err error)
```

The read distinguishes "not found" (off, nil error) from other DB errors (returned). Dispatch keeps the fail-closed `getFeatureFlagValue` read.

New file `api/handlers/notification_settings_handler.go`:

```go
type notificationNetworkSettingsService interface {
	NotificationNetworkSettings() (services.NotificationNetworkSettings, error)
	UpdateNotificationNetworkSettings(services.NotificationNetworkSettings) (bool, error)
}
type NotificationSettingsHandler struct {
	svc         notificationNetworkSettingsService
	securitySvc *services.SecurityService // audit log and respondPermissionError; nil disables auditing
	dataRoot    string                    // path shown by respondPermissionError
}

func NewNotificationSettingsHandler(svc notificationNetworkSettingsService, securitySvc *services.SecurityService, dataRoot string) *NotificationSettingsHandler
func (h *NotificationSettingsHandler) GetNetworkSettings(c *gin.Context)
func (h *NotificationSettingsHandler) UpdateNetworkSettings(c *gin.Context)

// logAudit writes one audit entry. A failed write is logged and never changes the response.
func (h *NotificationSettingsHandler) logAudit(c *gin.Context, enabled bool)

type updateNotificationNetworkSettingsRequest struct {
	AllowPrivateDestinations *bool `json:"allow_private_destinations"`
}
```

There is one dependency for auditing, the concrete `*services.SecurityService` (the same pointer `respondPermissionError` needs), and no auditor interface. `logAudit` returns early when `h.securitySvc == nil`. Because the field is a concrete pointer, never an interface, a nil value cannot hide inside a non-nil interface and panic in `LogAudit`. The entry matches `encryption_handler.go:110-117`:

```go
models.SecurityAudit{
	Actor:         auditActor(c),
	Action:        "notifications_private_destinations",
	EventCategory: "notifications",
	Details:       `{"allow_private_destinations":true}`, // json.Marshal of the new value
	IPAddress:     clientaddr.AuditAddr(c),
	UserAgent:     c.Request.UserAgent(),
}
```

Routes (`api/routes/routes.go`, next to `:743-744`):

```go
notificationSettingsHandler := handlers.NewNotificationSettingsHandler(notificationService, securityService, dataRoot)
management.GET("/notifications/settings/network", notificationSettingsHandler.GetNetworkSettings)
management.PUT("/notifications/settings/network", middleware.RequireRole(models.RoleAdmin), notificationSettingsHandler.UpdateNetworkSettings)
```

Generic settings refusal (`settings_handler.go`): reuse the SMTP pattern at `:189-203`, no new mechanism:

```go
// notificationNetworkSettingKeys are owned by PUT /api/v1/notifications/settings/network, the only writer,
// so every change is audited.
var notificationNetworkSettingKeys = []string{services.NotificationAllowPrivateDestinationsKey}

// isNotificationNetworkSettingKey reports whether key is one of those rows (normalised, as isSMTPPasswordSettingKey).
func isNotificationNetworkSettingKey(key string) bool

// respondUseTypedNotificationNetworkSettings refuses a generic write of one of those rows (§3.3 body).
func respondUseTypedNotificationNetworkSettings(c *gin.Context)
```

`UpdateSetting` calls it next to the SMTP check (`:412`). `PatchConfig` calls it in a loop over the flattened keys (`for key := range updates`), so both the flat and nested spellings and any letter case are caught. The SMTP loop at `:632` matches exact keys only; aligning it is F4's follow-up, not widened here.

No model or schema change, no AutoMigrate change. The row is an ordinary `models.Setting`.

#### 3.4.7 Backup, restore, downgrade

- Backups carry the settings table, so a restore brings the setting with it. That matches how other settings behave.
- Downgrade to a build without this PR: the row is ignored and the old strict policy applies. Self-hosted providers fail to send, which is safe.
- Hermes `v0.6.0` (the Apprise PR's bump) keeps the same `ClientFactory`/`URLValidator` seams (`transport/wrapper.go`). The Apprise spec's D2 (a dedicated wrapper with a 30 s timeout and one attempt) should call `newNotifyTransportWrapper` with a tuning parameter added then, not build a separate policy. Note this in the Apprise spec when it is un-parked.

### 3.5 Data flow

```text
Admin flips switch (Notifications page)
  → PUT /notifications/settings/network (admin) → settings row + audit entry
Event (or admin test) for provider P
  → NotificationService.wrapperFor(P.Type)
      ├─ public-service type → strict policy (no DB read)            → wrapper(strict)
      └─ self-hosted type → read setting once → policy(off|on)       → wrapper(policy)
  → buildNotifySender(P, wrapper) → Hermes Sender.Send
      → URLValidator(policy): ValidateExternalURL(+opts) [+ HTTP-only-to-private check]
      → ClientFactory(policy): safe client [+ scheme router + private-only dial guard + reserved-port guard]
      → redirect hops revalidated by both Hermes and the safe client
Admin test, self-hosted type, setting off, destination private
  → diagnosePrivateDestination → ErrPrivateDestinationDisabled → PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED
```

### 3.6 Error handling and edge cases

| Case | Behaviour |
| --- | --- |
| Setting row unreadable at dispatch | Treated as off (fail closed) |
| Setting flipped during a dispatch | That dispatch uses the value read in `wrapperFor`. The next dispatch sees the new value |
| Host resolves to one private and one public address, plain HTTP, setting on | Refused (every address must be private), at pre-check and again at dial |
| Host resolves to private and link-local addresses | Refused (`AddressPolicy.Blocked` on any address refuses all) |
| HTTPS to a LAN host with a self-signed certificate | TLS verification is unchanged and fails with `PROVIDER_TEST_TLS_FAILED`. The docs suggest plain HTTP on the LAN or a trusted certificate. Skipping TLS verification is out of scope |
| `http://` public URL, setting on | `PROVIDER_TEST_URL_INVALID` (unchanged message) |
| Redirect from a public HTTPS host to a private HTTP host, setting on, redirects enabled | Allowed only if the private hop passes the same policy (both guards rerun). Default `CHARON_NOTIFY_MAX_REDIRECTS=0` follows none |
| `ntfy` URL `https://ntfy.sh/topic` with setting on | Unchanged (public HTTPS) |
| Web Push endpoint on a private address, setting on | Still refused (public-service class) |
| Pinglet blank base URL | Default pinglet.dev, unchanged |
| Destination is this machine's LAN IP on the Caddy admin port | Refused by `ReservedListenerGuard` ("port reserved on this machine") |

---

## 4. Frontend Design

### 4.1 API and hook

`frontend/src/api/notifications.ts`:

```ts
export interface NotificationNetworkSettings { allow_private_destinations: boolean }
export const getNotificationNetworkSettings = async (): Promise<NotificationNetworkSettings>   // GET /notifications/settings/network
export const updateNotificationNetworkSettings = async (data: NotificationNetworkSettings): Promise<NotificationNetworkSettings> // PUT
```

`frontend/src/hooks/useNotificationNetworkSettings.ts` (new): `useNotificationNetworkSettings()` (query key `['notificationNetworkSettings']`) and `useUpdateNotificationNetworkSettings()` (mutation, invalidates that key, `toast.success(t('common.saved'))`, `toast.error(err.message)`).

### 4.2 Component `frontend/src/components/notifications/PrivateNetworkCard.tsx` (new)

- A `Card` with `data-testid="private-network-card"`, rendered in `Notifications.tsx` **after the provider list** (settings-style, below the content it affects). Not a banner, and nothing prompts the user (Passive UI, No Nudges).
- Title: **"Private network servers"**. Switch label: **"Allow notification servers on my private network"** (`aria-label` the same, `data-testid="allow-private-destinations-switch"`).
- Description (always shown, plain language):
  > Turn this on if a notification server you run yourself, like Gotify, ntfy or a webhook receiver, is on your home network or the same Docker network as Charon (for example `http://192.168.1.20:8080` or `http://gotify:80`). Plain `http://` is then allowed only for those private addresses; anything on the internet still needs `https://`. Discord, Slack, Telegram, Pushover and Web Push are not affected. Charon's own ports, this machine's `localhost` and cloud metadata addresses stay blocked.
- Admin: switch enabled, mutates on change. The switch is disabled while the mutation is pending, and no confirm dialog is shown (same as the System Settings feature toggles).
- Non-admin: switch disabled, showing the current value, with a one-line note "Only an admin can change this."
- Loading: `Skeleton` in place of the switch. Query error: an inline muted message, and the switch is hidden.

### 4.3 Pinglet form rule

`isValidPingletBaseUrl(value, allowPrivateHttp = false)`: accepts `http:` too when `allowPrivateHttp` is true. Callers in the Pinglet fields component pass `allow_private_destinations` from `useNotificationNetworkSettings()` (`false` while loading). Update the JSDoc at `pingletSettings.ts:41-43`: the server decides whether an `http` address is private.

### 4.4 i18n

New keys under `notificationProviders.privateNetwork.*`: `title`, `switchLabel`, `description`, `adminOnly`, `loadFailed`. Plus `notificationProviders.pingletBaseUrlHttpAllowedHelp` if the Pinglet help text changes. English text goes into all 28 `translation.json` files (Pinglet precedent).

---

## 5. Implementation Plan (phases)

| Phase | Content | Commits | Complexity |
| --- | --- | --- | --- |
| 1. Playwright specs | `test.fixme` specs for the card, persistence, private receiver blocked/allowed, link-local still blocked | 1 | Low |
| 1b. Docs bug | Correct `notifications.md:119` to what is true today | 2 | Low |
| 2. Foundation | Destination class, policy type, per-dispatch wrapper, dead-field removal; opt-in hard-wired off, guard nil, no behaviour change | 3 | Medium |
| 2b. Hardening (F7) | Reserved-port guard for every notification policy | 4 | Low |
| 3. Backend | Opt-in policy (private-only HTTP check, scheme router), Pinglet path, diagnosis; then the typed endpoint, audit, generic refusal | 5, 6 | **High** (security-sensitive) |
| 4. Frontend | API, hook, card, Pinglet rule, i18n, vitest | 7 | Medium |
| 5. Integration | Enable E2E | 8 | Low |
| 6. Docs | Feature docs, architecture, security docs | 9 | Low |

---

## 6. Test Plan

All commands run in the foreground (`CLAUDE.md`, Execution Discipline).

### 6.1 Backend unit tests (scoped: `go test ./internal/network/... ./internal/services/... ./internal/api/handlers/...`)

| File | Cases |
| --- | --- |
| `network/private_network_test.go` (new) | `IsPrivateNetwork`: true for `10.1.2.3`, `172.16.0.1`, `192.168.1.5`, `fd00::1`, `100.64.0.1`, `::ffff:192.168.1.5`. False for `127.0.0.1`, `::1`, `169.254.169.254`, `169.254.1.2`, `100.100.100.200`, **`fd00:ec2::254`, `fd20:ce::254`**, `fe80::1`, `8.8.8.8`, `198.18.0.1`, `224.0.0.1`, `0.0.0.0`, nil. `RequirePrivateNetwork`: refuses `1.1.1.1:80`, `127.0.0.1:80`, `169.254.1.2:80`, `[fd00:ec2::254]:80`; allows `192.168.1.5:80`; allows an exact address from `allow`; a nil `allow` works. **Mixed resolution through the dialer** (this package can swap `lookupIPAddr`; no `t.Parallel()`): a name resolving to `192.168.1.5` + `1.1.1.1` is refused by a safe client with `RequirePrivateNetwork`; a name resolving to `192.168.1.5` + `169.254.1.2` is refused by the address policy |
| `services/notify_address_policy_test.go` (new) | `resolveNotifyAddressPolicy` truth table (env × selfHosted × optIn). Option lists per policy (assert presence and absence of `AllowRFC1918`/`AllowUniqueLocal`/`AllowHTTP`/`AllowLocalhost`; never `AllowBenchmarking`/`AllowResolvedLoopback`). Setting read: missing → off, `"true"` → on, DB error → off at dispatch and error from `NotificationNetworkSettings()`. `UpdateNotificationNetworkSettings` reports `changed` |
| `services/notify_client_adapter_test.go` (updated) | **Keep the pinned regression**: `https://192.168.1.5/webhook` rejected under the zero policy. Table over literal-IP URLs (no DNS) × {strict, private, env, env+private}: `https://192.168.1.5`, `http://192.168.1.5`, `http://[fd00::1]`, `http://100.64.0.1`, `http://1.1.1.1`, `https://1.1.1.1`, `https://169.254.169.254`, `http://100.100.100.200`, `http://127.0.0.1`, `http://169.254.1.2`, **`http://[fd00:ec2::254]`, `http://[fd20:ce::254]`**, `http://198.18.0.1`, `http://[fe80::1]`, **`http://192.168.1.5:81`** (privileged port: refused under strict and private, allowed on the env path). **Private-only HTTP check** (`validateNotifyDestination` step 2) with `notifyLookupHost` replaced (no real DNS, no `t.Parallel()`): all private → ok; private + public → refused; private + link-local → refused. **Gateway regression (§0 B1):** `gatewayCache.setLoad` injects `127.0.0.1` and `169.254.1.2`; under the private policy both `http://127.0.0.1:8080/` and `http://169.254.1.2:8080/` are refused at pre-check and at dial (the notification policy never consults the gateway set). Restore with `resetProbeAddrCaches`. Existing env tests unchanged. Name cases that go through `ValidateExternalURL` itself are **not** unit-tested: its Phase 3 uses `&net.Resolver{}` directly (`url_validator.go:329`) with no seam, so they are covered only by Playwright (§6.3) |
| `services/notify_send_e2e_test.go` (new) | **Real send under the private policy.** `notifyTestExactAllow = 127.0.0.1` (restored in cleanup, no `t.Parallel()`), an `httptest.Server` on `127.0.0.1:<random>`, a test DB with `models.OrthrusAgent` migrated (so the "reserved port" case below can store the server's port as an agent's `external_proxy_port`). Through `newNotifyTransportWrapper(privatePolicy, guard)` and the real webhook sender: `http://127.0.0.1:<port>/hook` is delivered (validator exact-allow, scheme router `http` branch, `RequirePrivateNetwork` exact-allow, reserved guard passes a non-reserved port). Same URL with the strict policy → refused. Reserved guard: the test stores the server's port as an `OrthrusAgent.external_proxy_port` (after the guard's cache TTL, or with a fresh guard) → refused with `ErrBlockedAddress`. A test pins `notifyTestExactAllow == nil` at package init |
| `services/outbound_policy_wiring_test.go` (updated) | `dialPolicyProbe(t, transport *http.Transport, addr)` now takes a transport; new helper `notifyTransportFor(t, client, scheme)` returns the `*http.Transport` directly for a plain safe client, or unwraps `notifySchemeRouter` for the given scheme. Same refused set for the notify client under strict **and** private policies (metadata alias, link-local, transition, benchmarking, `[fd00:ec2::254]:9`, `[fd20:ce::254]:9`), on both router branches. Private policy: `192.168.1.5:9` and `[fd00::1]:9` not refused by policy. Scheme router: an `http://1.1.1.1:9/` round trip is refused with `ErrBlockedAddress` at dial; `https://1.1.1.1:9/` gets past the policy. Reserved guard: this-machine address on `caddyAdminAPIPort` refused under **strict** (F7), private and the env path; an ephemeral `httptest` port on `127.0.0.1` still passes on the env path (no existing test changes) |
| `services/notification_service_*_test.go` | `wrapperFor`: public-service types and `webpush` get the strict policy with the setting on (and make no settings query, checked by counting queries or by a nil-DB-safe path). Self-hosted types follow the setting. Test override still wins. `testProviderViaNotify` with setting off and a private webhook URL returns `ErrPrivateDestinationDisabled` and sends nothing (fake RoundTripper sees zero requests). With setting off and a link-local URL it returns the ordinary validation error |
| `services/notify_pinglet_test.go` (updated) | `normalizePingletBaseURL`: `http://192.168.1.5` rejected off (new message), accepted on. `http://1.1.1.1` rejected on. `https://pinglet.dev` unchanged. Structural message variants |
| `services/webpush_provider_service_test.go` | Dispatch to a subscription with `https://192.168.1.5/...` refused with the setting on |
| `api/handlers/notification_settings_handler_test.go` (new) | GET for admin/user. PUT admin 200 + exactly one audit row on change (with `EventCategory: "notifications"`, actor, `IPAddress`, `UserAgent`, `Details`) and none on no-op. PUT user 403. Missing field / string value 400 with `invalid_notification_network_setting`. DB error paths. Handler built with a nil `*SecurityService`: PUT succeeds and does not panic |
| `api/handlers/settings_handler_test.go` | `POST /settings` and `PATCH /config` (flat and nested spelling, and mixed case `Notifications.Allow_Private_Destinations`) with the key → 400 `use_typed_notification_network_settings_endpoint`. `GET /settings` still lists the row |
| `api/handlers/notification_provider_handler_test.go` | `classifyProviderTestFailure(ErrPrivateDestinationDisabled)` → new code and exact message |

What is covered where:

| Path | Unit | Playwright |
| --- | --- | --- |
| Policy decisions on literal addresses (validator and dialer) | yes | — |
| Real send through validator, scheme router, both guards (`notifyTestExactAllow` → `127.0.0.1`) | yes (`notify_send_e2e_test.go`) | — |
| Mixed resolution at dial time (`RequirePrivateNetwork`) | yes (`network` package, `lookupIPAddr` swap) | — |
| Private-only HTTP pre-check on names | yes (`notifyLookupHost` swap) | — |
| Name resolution inside `ValidateExternalURL` (no seam) | **no** | yes (`upstream-main` resolves to a real Docker-bridge RFC 1918 address) |

### 6.2 Frontend vitest (scoped: `npx vitest run <files>`)

- `components/notifications/__tests__/PrivateNetworkCard.test.tsx`: renders off/on, admin toggles and calls PUT with the right body, pending disables the switch, non-admin sees a disabled switch and the note, loading skeleton, error state.
- `hooks/__tests__/useNotificationNetworkSettings.test.ts`: query and mutation, invalidation.
- `api/__tests__/notifications.test.ts`: the two client functions.
- `components/notifications/__tests__/pingletSettings.test.ts`: `http:` accepted only when `allowPrivateHttp` is true.
- `pages/__tests__/Notifications.test.tsx` / `Notifications.roles.test.tsx`: the card is present for admin and user.

### 6.3 Playwright (`tests/settings/notifications-private-destinations.spec.ts`, `--project=firefox`)

`tests/settings/` is not excluded from firefox. The spec changes a global setting and `playwright.config.js` runs `fullyParallel: true`, so the file starts with `test.describe.configure({ mode: 'serial' })` (precedent: `tests/settings/smtp-settings.spec.ts:293`). `beforeEach`/`afterEach` reset the setting to `false` through the API and delete the test providers.

1. Admin sees the card, and the switch is off by default.
2. Turning it on persists across a reload (and `GET /notifications/settings/network` returns `true`).
3. Setting off: create a Custom Webhook provider `http://upstream-main:8080/hook` (via API), click **Send Test**. The response has `code: PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` and the UI shows the message.
4. Setting on: the same provider's test succeeds ("Test notification sent").
5. Setting on: a webhook to `http://169.254.169.254/latest` still fails with `PROVIDER_TEST_URL_INVALID`.

Case 4 depends on `upstream-main` accepting a POST. Busybox `nc` answers before reading the body. If that proves flaky in Firefox runs, switch the receiver to `upstream-headers` (busybox `httpd` CGI, which reads the body). Do not add a new container. Runs locally against both `CHARON_ENV=test` (CI) and `CHARON_ENV=e2e` (local). The result is the same in both because the private-HTTP rule does not depend on the env path.

### 6.4 Manual check (QA, before merge)

On the live dev container in **production mode** (`CHARON_ENV=production`, no `CHARON_NOTIFY_ALLOW_HTTP`), with a throwaway receiver on the same Docker network: setting off → test fails with the new message. Setting on → test succeeds over `http://<container-name>:<port>`. A webhook to the Charon container's own address on port 2019 → refused. Reverse the setting afterwards. Nothing is added to compose files.

---

## 7. Documentation Updates (Commit 2 and Commit 9)

| File | Change |
| --- | --- |
| `docs/features/notifications.md` | **Commit 2:** replace line 119 with what is true at that commit: loopback, LAN addresses and Docker network names are all refused; a public HTTPS address or a Tailscale (CGNAT) address works. **Commit 9:** new section `### Notification Servers on Your Own Network` under Configuration: what the switch does, where it is, the HTTP-only-to-private rule, what stays blocked, examples (`http://192.168.1.20:8080`, `http://gotify:80`, `http://host.docker.internal:8080` when that name resolves to a private address), the self-signed-certificate note. Note that on OrbStack and rootless Podman the gateway name resolves to a reserved or link-local address and stays blocked by design — use the host's LAN IP instead on those setups. Rewrite line 119 to point at it. Mention in the Ntfy section (self-hosted) and the Pinglet custom-server bullet. Troubleshooting entry for the new test message |
| `docs/features.md` | One sentence in the Notifications blurb: self-hosted servers on your own network work once an admin allows them |
| `ARCHITECTURE.md` | Service Layer NotificationService paragraph (`:388`): wrapper per dispatch, destination classes, the setting. Layer 5 Outbound Destination Checks (`:1114`): notification policy, the opt-in, scheme router, reserved-port guard |
| `SECURITY.md` | "Protected Features" (`:205`): one line that notification servers on private networks are allowed only for admin-entered self-hosted provider types after an admin opt-in, and that loopback, link-local and metadata stay blocked |
| `docs/security.md` | SSRF details (`~:1610-1632`): the same note |
| `frontend/.../pingletSettings.ts` JSDoc | Covered in Commit 7 |

`docs-site`: no new files. `features/notifications.md` is already in the nav, so no manifest change is needed.

---

## 8. Commit Slicing Strategy

**Decision: one PR, `feat/notify-private-network-destinations` → `development`, nine ordered commits.** It is one feature, so one PR, merged only when complete. Each commit builds and passes its own gate. The PR as a whole passes the full Definition of Done (QA runs the full suites, patch coverage, CodeQL Go/JS and Trivy locally since this is a `feat`, `make lint-backend`, and the GORM scan because new settings queries are added).

| # | Commit message | Scope / files | Depends on | Validation gate |
| --- | --- | --- | --- | --- |
| 1 | `test: add e2e specs for private network notification servers` | `tests/settings/notifications-private-destinations.spec.ts` (all `test.fixme`) | none | `npx playwright test tests/settings/notifications-private-destinations.spec.ts --project=firefox` reports skipped and no errors; `npm run lint` on the file |
| 2 | `docs: correct notification guidance for receivers on the same host` | `docs/features/notifications.md` (line 119 only) | none | `bash docs-site/scripts/sync-docs.sh && (cd docs-site && zensical build --strict)` |
| 3 | `refactor(notifications): resolve the outbound address policy per dispatch` | `services/notification_provider_types.go` (+`SelfHostedServer`), `services/notify_address_policy.go` (policy type, opt-in **hard-wired false**, `notifyTestExactAllow` seam), `services/notify_client_adapter.go` (builders; guard parameter, **nil** in this commit), `notification_service.go` (`wrapperFor`, `envAllowHTTP`, `reservedGuard` field, dead fields removed), `notify_webpush_adapter.go`, `notify_pinglet.go` (policy parameter), the tests that called the old functions, `outbound_policy_wiring_test.go` helper (`notifyTransportFor`) | none | `go test ./internal/services/...` green with **no expected-behaviour edits** to existing assertions (only call-signature updates); `make lint-fast` |
| 4 | `fix(security): harden outbound notification destination checks` | Pass `s.reservedGuard.Check` to `notifyClientFactoryFor` for every policy (F7). Tests: this-machine address on a reserved port refused under strict and env path, ephemeral `httptest` port still passes, a public destination makes no DB query. **Behaviour change outside the core feature**, called out in the commit body and PR description | 3 | `go test ./internal/services/...`; `make lint-fast` |
| 5 | `feat(notifications): allow notification servers on private networks when opted in` | `internal/network` (`IsPrivateNetwork`, `RequirePrivateNetwork` + tests incl. mixed resolution), policy reads the setting, scheme router, private-only HTTP check (`notifyLookupHost`), Pinglet save path, `ErrPrivateDestinationDisabled` + diagnosis, the new test-failure code, `notify_send_e2e_test.go`, gateway-regression and ULA instance-service pins | 4 | `go test ./internal/network/... ./internal/services/... ./internal/api/handlers/...`; `make lint-fast` |
| 6 | `feat(notifications): add an admin setting for private network notification servers` | `api/handlers/notification_settings_handler.go` + test, `api/routes/routes.go`, `settings_handler.go` refusal (SMTP-style trio) + tests, service get/update methods | 5 | handler tests; `go build ./...`; `./scripts/scan-gorm-security.sh --check` |
| 7 | `feat(notifications): add the private network switch to the notifications page` | `api/notifications.ts`, `hooks/useNotificationNetworkSettings.ts`, `components/notifications/PrivateNetworkCard.tsx`, `pages/Notifications.tsx`, `pingletSettings.ts` + Pinglet fields caller, 28 locale files, vitest files | 6 | `npx vitest run <touched test files>`; `npm run type-check`; `npm run lint` |
| 8 | `test: enable e2e specs for private network notification servers` | remove `test.fixme`; `test.describe.configure({ mode: 'serial' })` already present from Commit 1 | 7 | `npx playwright test tests/settings/notifications-private-destinations.spec.ts --project=firefox` all pass |
| 9 | `docs: document private network notification servers` | §7 files | 8 | docs-site strict build; `scripts/ci/check-no-current-spec-refs.sh` |

Notes:

- Commits 5 and 6 use `feat(notifications)`, not `feat(security)`. The `(security)` scope is for vulnerability fixes and new protective mechanisms, and this change relaxes a boundary on purpose. Commit 4 is a genuine new protective check (it also covers Web Push endpoints, which non-admin users supply), so it uses `fix(security)` with a deliberately vague subject that names neither the ports nor the address class. Every subject lands verbatim in the public changelog.
- Commit 1's spec file already carries `test.describe.configure({ mode: 'serial' })`.
- Commit 3 is the safety net for reviewers: it moves every caller onto the per-dispatch builder while the opt-in cannot be on, so any behaviour change shows up as a failing existing test there and not later.
- No example commit or PR text in this spec carries any session link or ID, and none should be added.

**Rollback / contingency (PR as a whole).** If the PR has to be reverted after merging, the settings row stays and is ignored, and every provider goes back to the strict policy (safe). Users who turned the switch on lose LAN delivery until it is re-landed. If a problem shows up in the scheme router only, the narrowest safe fallback is to drop plain-HTTP support (`privateNetworks` without `WithAllowHTTP`, HTTPS-only LAN). That is a one-line policy change and still allows HTTPS LAN servers. The Apprise PR must not start until this PR is merged into `development`, and if this PR is reverted it waits again.

---

## 9. Priorities & Ordering

**Origin:** this is the orchestrator's **own finding**, not a user-submitted issue. It was found while planning the Apprise provider (`docs/plans/apprise_provider_spec.md` §2.4, finding F2, decision D1). The project owner chose to ship it as its own PR covering all affected providers, merged before Apprise. Per `CLAUDE.md`, bug fixes come before new `feat` work, and the bug here (F1) is fixed in Commit 2, ahead of the feature commits.

| ID | Finding | Severity | Disposition |
| --- | --- | --- | --- |
| F1 | `docs/features/notifications.md:119` tells users to use a LAN IP or Docker hostname. Both are refused in every mode (§2.2, §2.6) | Low (docs bug) | **In this PR, Commit 2**, then completed in Commit 9 |
| F2 | Self-hosted notification servers on RFC 1918/ULA/Docker networks cannot be reached in any mode. Hits Gotify, ntfy, webhook and Pinglet custom servers today, and Apprise next | Medium (usability, existing users) | **This PR.** No GitHub issue exists yet. The orchestrator should file one for traceability and link the PR to close it |
| F3 | `NotificationService.telegramAPIBaseURL`/`pushoverAPIBaseURL` are set and never read (`notification_service.go:64-65,118-119`) | Low (dead code) | **In this PR, Commit 3.** The constructor is being edited anyway, and `CLAUDE.md` says to delete dead code on sight |
| F4 | `PATCH /api/v1/config` does not refuse `backup.*` keys, so it can bypass the typed backup endpoint and desync the scheduler, which `settings_handler.go:398-402` warns about | Low | **File a GitHub issue.** Include in the same issue: `PatchConfig`'s SMTP-password loop (`:632`) matches exact keys while `UpdateSetting` normalises them. Both are small fixes following the SMTP-style helpers. Not widened here |
| F5 | Notification dispatch refuses the benchmarking range `198.18.0.0/15`, so users with a fake-IP DNS resolver (Clash, sing-box) cannot reach public vendors. Uptime allows this range | Low | **File a GitHub issue.** Out of scope |
| F6 | Gotify, ntfy and webhook URLs are not checked when saving, only when sending, so a bad or blocked URL is found only on test or first event | Low | **File a GitHub issue.** Out of scope. The Apprise spec checks its base URL on save |
| F7 | Notification dispatch has no reserved-port guard, so this machine's own CGNAT (Tailscale) address, or loopback on the env path, on a port Charon reserves is not refused. Applies to every notification type, including Web Push, whose endpoints non-admin users supply | Low/Medium (hardening) | **In this PR, Commit 4** (`fix(security)`, vague subject), before the feature commits. A behaviour change outside the core feature, called out in the PR description. Raised by the Supervisor review |
| F8 | Other policies that reuse the gateway exact-address list as an allow entry (uptime / probe in `probe_policy.go`) may let a loopback or link-local gateway mapping through, for the same reason as §0 B1 | To be assessed privately | **Do not file publicly.** The orchestrator assesses it and, if it is a real gap, reports it through a private security advisory per `SECURITY.md`. If rated high or critical it ships first as its own PR. Not changed here: this PR removes the carve-out from the notification policy only |

No critical or high findings, so nothing preempts this PR. Order: file F2 (tracking), F4, F5 and F6 when implementation starts, and assess F8 privately → Commits 1-9 → manual check (§6.4) → QA → merge into `development` → un-park the Apprise spec on its own branch.

---

## 10. Risks

| ID | Risk | Likelihood | Mitigation |
| --- | --- | --- | --- |
| R1 | With the setting on, an admin (or a stolen admin session) uses a webhook as a blind POST relay into the LAN | Low (admin-only) | Default off. Admin-only write, audited. Link-local, metadata and loopback blocked. Reserved-port guard. Same trust as admin uptime monitors. Documented |
| R2 | Plain HTTP and credentials sent to a public host through DNS rebinding | Low | Private-only dial guard on the `http` transport, checked at connect time on the literal IP, not only at pre-check |
| R3 | Web Push or another public-service type widened by accident | Low | Opt-in is chosen by type in one table. Tests assert `webpush`/`discord`/`slack`/`telegram`/`pushover` stay strict with the setting on |
| R4 | Behaviour change in existing env-var setups | Low | `resolveNotifyAllowHTTP` is unchanged. Commit 3 gate: existing assertions untouched |
| R5 | Extra DB read per dispatch | Low | Only for self-hosted types, one indexed key lookup, the same cost as the existing feature-flag read |
| R6 | Test-send error hints leak short excerpts of LAN service error bodies | Low | Existing capped hint extraction, admin-only test endpoint. Accepted and documented |
| R7 | Users with self-signed LAN certificates still fail over HTTPS | Medium | Docs point to plain HTTP on the LAN (now allowed) or a trusted certificate. TLS skip is out of scope |
| R8 | The `nc` receiver is flaky for POST in E2E | Low | Fallback receiver `upstream-headers` already in both stacks (§6.3) |

---

## 11. Acceptance Criteria

1. With the setting off (default), every destination in §3.2's "Setting off" column behaves exactly as on `94a5c70fa`, except the one intended hardening: this machine's own addresses on Charon-reserved ports are refused (F7, Commit 4). Existing tests, including `TestNotifyURLValidatorRejectsPrivateIPWithoutOverride`, pass unedited apart from signature and test-helper updates.
2. With the setting on, Gotify, ntfy, webhook and Pinglet custom server reach RFC 1918/ULA/CGNAT addresses (including gateway names that resolve to them) over HTTPS or plain HTTP. Public hosts still need HTTPS. Loopback (production), link-local, metadata (including `fd00:ec2::254` and `fd20:ce::254`), non-standard privileged ports, reserved, transition, benchmarking and Charon-reserved ports stay refused, both at pre-check and at dial, **even when a gateway name maps to loopback or link-local**.
3. Discord, Slack, Telegram, Pushover and Web Push are unaffected by the setting.
4. `GET/PUT /api/v1/notifications/settings/network` match §3.3. PUT is admin-only, and value changes are audited. Generic settings endpoints refuse the key.
5. An admin test send to a private server with the setting off returns `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` with the exact message, and nothing is sent.
6. The Notifications page shows the card. Admins can toggle it, non-admins see it read-only. The Pinglet form accepts `http://` when the setting is on.
7. `docs/features/notifications.md` no longer gives wrong guidance and documents the setting. ARCHITECTURE and security docs are updated.
8. Full Definition of Done passes: targeted Playwright (firefox), GORM scan, local patch coverage, CodeQL Go/JS + Trivy, lefthook, `make lint-backend`, backend and frontend coverage ≥ 85%, `npm run type-check`, both builds.

---

## 12. Decisions

### 12.1 Settled with the user (not reopened)

- Ship as its own spec and PR, covering every affected provider consistently, merged into `development` before the Apprise PR starts.
- No Apprise-only exception, and no "ship Apprise broken for LAN use".

### 12.2 Resolved in Rev 2 (decided, not questions)

These were open in Rev 1. Each is decided by a security requirement in the code or an established project pattern, not by preference.

- **D3, what counts as "private" (technical call).** RFC 1918, IPv6 unique-local and CGNAT (CGNAT also counts as private for plain HTTP). The Docker host-gateway names work **only when they resolve to one of those ranges**. No exact-address carve-out (§0 B1), so a name mapped to loopback or link-local stays refused. Loopback stays blocked in production, a non-standard privileged port stays blocked, and Charon's reserved ports are refused (Commit 4). No behaviour change for loopback, so no user question is needed.
- **D4, which providers.** Only types where the admin types the server address (Gotify, ntfy, Custom Webhook, Pinglet custom server; Apprise later). Discord, Slack, Telegram, Pushover and Web Push never change. This is a security requirement, shown by the code: Web Push endpoints are registered by any management user, including the `user` role (`routes.go:1021`, `webpush_provider_service.go:213-216`), so widening Web Push would let a non-admin aim Charon at the LAN.
- **D5, where the switch lives.** A "Private network servers" card on the Notifications page, below the providers. It follows the Passive UI, No Nudges rule and the existing `WebPushCard` pattern on the same page.
- **D6, env-var seed.** None. An env-var seed would bypass the audit log, which is the point of the admin-only typed endpoint. The UI switch is the only source.

### 12.3 Need the user's sign-off

1. **D1, mechanism.** Recommended: the settings-table switch on the Notifications page, admin-only, audited, default off (Option A, §3.1). Alternatives: a checkbox on each provider (B), or loosening the env var (C).
2. **D2, plain HTTP.** Recommended: the same switch also allows plain `http://`, **but only to private addresses**, enforced when connecting. Alternatives: HTTPS-only even on the LAN (most self-hosted servers would still fail), or a separate HTTP switch.
