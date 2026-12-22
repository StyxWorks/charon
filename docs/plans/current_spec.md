# Apprise Notification Provider: Implementation Spec

Date: 2026-12-22 (Rev 1 written 2026-12-21). Status: **Rev 4, revised after Supervisor's re-review of Rev 3 (verdict REVISE: one blocking finding, B1-R, plus three non-blocking). Pending Supervisor re-review and user approval.**
Branch: `feat/apprise-provider` (off `development` at `79100d669`) → PR into `development`. It is a `feat`, so it gets its own branch and PR per `CLAUDE.md`.
Upstream: Hermes `v0.6.0` (`github.com/styxworks/hermes`, tag commit `a5ec0d1`), `providers/apprise` (Hermes PR #123, registered as `"apprise"`). `backend/go.mod` already pins `v0.6.0` (Renovate PR #2367, merged to `development` before this branch was cut).
Template: this spec mirrors the Pinglet spec (`docs/plans/pinglet_provider_spec.md`) and the Pinglet code that shipped from it. Where this spec says "as Pinglet", it means the Pinglet code on `development` at `79100d669`, which already includes the private-network changes from PR #2366. It does not mean the Pinglet spec text (its §13 lists where the code differs).

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the PR number instead.

Numbering used in this spec, so a label always says what it is:

- **S1-S8**: decisions settled with the user (§12.1). Not reopened.
- **D1-D7**: decisions that need the user's sign-off (§12.2). D1 is resolved (§12.1).
- **F1-F9**: findings (§10).
- **R1-R11**: risks (§11).
- **BK1-BK15 / FE1-FE5**: rows of the current-state map (§2.5) only.
- **B1, SF1-SF6, N1-N7**: Supervisor's Rev 2 review items (blocking, should-fix, non-blocking). Used in the change log and cited where an item is implemented.
- **B1-R, N-a, N-b, N-c**: Supervisor's Rev 3 re-review items (blocking, non-blocking).

---

## 0. Change log

### Rev 3 → Rev 4

B1-R was independently re-verified by the orchestrating session and again while writing this revision (Hermes `v0.6.0` `providers/internal/render/render.go` `SelectTemplate`, called by `providers/apprise/apprise.go` `Client.Send`; Charon `resolveTemplateFields`, `validateCustomProviderTemplate`, the handler's `toModel` and `NotificationProvider.BeforeCreate`).

| Item | Rev 3 | Rev 4 | Why |
| --- | --- | --- | --- |
| **B1-R** guard on/off condition | Guard applied "only when `resolveTemplateFields` returns template `custom`"; save check gated on the selector being exactly `custom` | **One shared helper, `hermesUsesCustomTemplate(selector, customTemplate)`** (`notify_typed_settings.go`, Commit 4), a line-for-line mirror of Hermes's `render.SelectTemplate`: any selector other than `minimal`/`detailed` (trimmed, case-insensitive) with `customTemplate != ""`. It drives the send-time guard (§3.4.5), the Apprise save-time check (§3.4.3) and the preview's template choice (§3.4.7). A behavioural drift test runs the real Hermes sender for each selector shape (§6.1). §2.2, §3.3, §3.4.3, §3.4.5, §3.4.7, §3.4.8, §3.5, §5, §6.1, §9, §11 now describe this | Hermes uses the custom template for **any** selector that is not `minimal`/`detailed`, including `""` and `"bogus"`. A row with such a selector skipped the save check, would have skipped an exact-match guard, and Hermes would have sent its template verbatim |
| B1-R defense in depth | — | Apprise save path canonicalises the selector: blank → `custom` when a non-blank (trimmed) template is present, else `minimal` (`BeforeCreate`'s existing rule); `minimal`/`detailed`/`custom` in any case or spacing → stored lower-case; anything else → `400`, `field: "template"`. Stated as defense in depth only: rows restored from a backup, edited in the database or written by any other path that skips the save rules never pass through it, and only the send-time guard protects them | A legitimate admin gets a clear error instead of a silently accepted odd selector |
| B1-R type lookup | `sendTimeTemplateValidators[provider.Type]` | `sendTimeTemplateValidators[normalizeProviderType(provider.Type)]` | `providerConfigMap` and `registryTypeForProvider` normalise the type; the guard lookup must agree |
| B1-R blank custom template | "non-blank custom template" | Defined as exactly `customTemplate != ""` (Hermes's own test). A whitespace-only template counts as present: the guard renders it, it is not JSON, the send is refused (fails closed) | No gap between the spec's word and Hermes's behaviour |
| N-a | Commit 5 row named symbols only | Commit 5 lists every source and test file it touches | Gate must be checkable |
| N-b | `APPRISE_TEMPLATE_PRESETS` described without caveat | Stated as a starting point for a custom template, not a copy of Hermes's built-in (which adds `title` only when `.Title` is set). The drift guard compares against the real built-in, never the preset | Nobody "fixes" the drift guard to match the preset |
| N-c | Test-send outcome of a guard refusal stated only in §3.3 | §3.4.6 and §3.5 state it: the template message (`PROVIDER_TEST_VALIDATION_FAILED`), never the generic "Apprise settings are invalid" message, including for a whitespace-only template | Already-intended behaviour, now written where it is implemented |
| New, F9 extended | F9 described Pinglet's save-only check | F9 also records that Pinglet's save check has the same exact-match gate, and that `BeforeCreate` turns a blank selector with a template into `custom` **after** the skipped check, so a created Pinglet row can hold an unchecked custom template. Same low severity; to be added to `StyxWorks/charon#2369` by the orchestrating session, not widened into this PR | Found while tracing B1-R |

### Rev 2 → Rev 3

Every item from Supervisor's Rev 2 review is addressed below. B1 was independently re-verified by the orchestrating session and again while writing this revision (Hermes `v0.6.0` `providers/apprise/apprise.go` `Client.Send`; Charon `validateCustomProviderTemplate`).

| Item | Rev 2 | Rev 3 | Why |
| --- | --- | --- | --- |
| **B1** custom-template allowlist | Checked once at save, with a fixed preview message. §5 said "Charon never sends `urls` or `attach`" | **Enforced on every send.** A new send-time guard (§3.4.5, Commit 5) re-renders an Apprise custom template with the real message, through the same Hermes renderer, and refuses the send if the result is not an allowed payload. Nothing is sent and the log names only the provider. The save-time check stays as early feedback and is described as that. §3.3, §5, §6, §7, §11 (new R11) and D4 now describe this | The save check never sees the real message, so a conditional template or an unescaped `{{.Message}}` could add `attach`/`urls` at send time, and Hermes does not stop them in stateful mode. Option taken: the Charon-side fix, because it closes both holes whatever Hermes does. Upstream defense-in-depth is tracked separately (`styxworks/hermes#132`) and is not a dependency |
| B1 docs and help text | "Custom templates must include `body` …" | Docs and the in-app help both say to use `toJSON` for every inserted value, with an example | Unescaped interpolation is the injection path in B1(b) |
| SF1 | F4 shipped inside the `refactor:` commit | **F4 is its own commit**, `fix(notifications): classify provider test failures by provider type` (Commit 2), ahead of the refactor. The refactor (now Commit 3) has no behaviour change | A fix inside a `refactor:` commit drops out of the release notes |
| SF2 | D1 listed under "need sign-off"; §12.1 un-numbered but cited as "Decision 3/4/6", which collided with D3/D4/D6 | §12.1 is numbered **S1-S8**; D1 moved to §12.1 as resolved; every citation now uses S- or D- numbers. The §2.5 row labels (which reused `B1`/`F1`-style IDs that collided with findings) are now `BK`/`FE` | A number alone must say whether something is settled or open |
| SF3 | F3, F5-F7 "file when implementation starts" | Cited: F3 → `StyxWorks/charon#2368`; F5 → `styxworks/hermes#131`; F6 → `styxworks/hermes#132`; F7 → `styxworks/hermes#133` | Filed by the orchestrating session |
| SF4 | Server `urlOrigin` (Go `url.Parse`) kept explicit default ports; the browser's `effectiveOrigin` (WHATWG `URL`) drops them | `urlOrigin` now canonicalises the same way the browser does: lower-case scheme and host, default port dropped, IPv6 literal canonicalised, IDN host converted to ASCII. **One shared vector file** (`backend/internal/services/testdata/url_origin_vectors.json`) is read by both the Go and the Vitest tests | For `https://a:443` vs `https://a` the UI said "leave blank to keep" and the server then answered 400 on `token` |
| SF5 | Rev 2's refactor commit file list incomplete; `notifyClientOptions` missing the timeout | Every touched file is listed per commit (§9), including the 15 `classifyProviderTestFailure` call sites in `notification_coverage_test.go` (Supervisor counted 13; `grep` finds 15 calls), 3 in `notification_provider_pinglet_classify_test.go`, 1 in `notification_provider_private_destination_test.go`, and the 8 test files that call `notifyClientFactoryFor`/`newNotifyTransportWrapper`. `notifyClientOptions` gains a `timeout` parameter (§3.4.4) | The per-commit gate must be checkable |
| SF6 | New `appriseBaseUrlPrivateNetworkOff`, a copy of `pingletBaseUrlPrivateNetworkOff`, in 28 locales | One shared key, `notificationProviders.providerBaseUrlPrivateNetworkOff`, added in the refactor commit; Pinglet's component points at it and the old key is removed. `appriseBaseUrlInvalid` stays separate: `pingletBaseUrlInvalid` names `pinglet.dev` and the blank-means-default rule, so it is not a copy | DRY on the second occurrence, as for the backend message |
| N1 | Rev 2's dispatch commit (then Commit 4) listed "detailed passthrough" | Passthrough is live from the persistence commit (table entry) via the refactor's helper; the dispatch commit only adds its test | Accurate scope |
| N2 | D2 did not state what one attempt loses | D2 states that dial errors (refused, DNS) also lose their retry, and accepts it; `styxworks/hermes#133` tracks a finer upstream control | Known, accepted trade-off |
| N3 | Redirects row said only "dropped on different-hostname redirects" | Adds that a same-host https→http redirect keeps `Authorization` under Go's default policy; redirects default to 0 | D3 exists to protect credentials across a scheme change |
| N4 | §2.4 mixed-DNS row, production opt-in off: "the private answer is refused" | "plain HTTP is refused by scheme before DNS matters" (outcome unchanged) | Correct reason |
| N5 | Apprise meta entry set `tokenLabelKey`/`tokenPlaceholderKey` | Dropped. Both fields are optional in `ProviderTypeMeta`; `AppriseProviderFields` uses its own `appriseBasicAuth*` keys | The generic token block that reads them is hidden |
| N6 | `ARCHITECTURE.md` provider count | Docs commit also fixes "all nine provider types" (now ten) and the claim that `isSupportedNotificationProviderType` "remains independently hardcoded" (it reads the `notificationProviderTypes` table via `lookupProviderType`) | Same paragraph is already being edited |
| N7 | — | Docs commit rewords `docs/features/notifications.md` "Planned Provider Expansion" to point users of unsupported services at Apprise | Apprise changes what that placeholder should say |
| New F9 | — | Pinglet custom templates have the same save-time-only check. Low severity (no fetch-capable key in Pinglet's payload). Filed as `StyxWorks/charon#2369`; the guard from B1 is built so Pinglet can opt in with one map entry | Found while tracing B1 |
| Commits | 7 | **8** (old 2 split into 2 = fix, 3 = refactor; old 3-7 → 4-8) | SF1 |

### Rev 1 → Rev 2

Rev 1 was parked before any Supervisor review, so this is not a findings table. Every claim kept from Rev 1 was re-checked against the code on `development` at `79100d669`. Line numbers that had moved were removed rather than refreshed. Code is cited by symbol.

| Area | Rev 1 | Rev 2 | Why |
| --- | --- | --- | --- |
| Hermes bump | Commit 3, `deps: bump … to v0.6.0` | **Removed.** Already merged as #2367 (`backend/go.mod` reads `v0.6.0`) | Done before this branch existed |
| F1 docs bug (`notifications.md:119`) | Commit 2, a docs fix before the feature | **Removed.** PR #2366 rewrote that paragraph. It now says LAN/Docker addresses are blocked by default and points to the new switch | Already fixed |
| D1 private-network reachability | Open question, Option B recommended | **Resolved.** Option B shipped in PR #2366 (`notifications.allow_private_destinations`) | Prerequisite merged |
| §2.4 address policy | Two axes: production vs. env override | **Rewritten:** production without the opt-in, production with it, and the `CHARON_ENV` override (alone and with the opt-in), all depending on whether the type is `SelfHostedServer` | Matches the shipped code |
| `providerTypeSpec` | Did not have `SelfHostedServer` | Apprise's table entry sets **`SelfHostedServer: true`**, like gotify/webhook/ntfy/pinglet. The tests that pin that set gain `apprise` | Without it the opt-in silently does not apply to Apprise |
| Save-path validation | `allowHTTP bool`, generic "not allowed" error | Takes a `notifyAddressPolicy`. A private address with the opt-in off gets the shared message that names the setting, as Pinglet's save path does | Pinglet's helpers changed shape in #2366 |
| Test-send diagnosis | Not mentioned | `providerDestinationURL` gains an Apprise case, so `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` reads the stored base URL | New code path from #2366 |
| D2 transport | `NewAppriseTransportWrapper()` beside a shared `NewNotifyTransportWrapper` | Wrappers are now built per dispatch (`wrapperFor` → `newNotifyTransportWrapper(policy, guard)`). D2 becomes a per-type transport profile. The private-only plain-HTTP client's timeout must follow the profile too | The shared wrapper no longer exists |
| Frontend base-URL check | Browser allows `http:` always, because "the browser cannot see the opt-in" | Browser allows `http:` only when the opt-in is on (`useNotificationNetworkSettings`), as Pinglet does. Speculative help text replaced with concrete text | Since #2366 the browser can read the setting |
| §6.4 smoke test | Dev env override on loopback. LAN case "documents D1" | Primary run: production mode, Apprise on the Docker network, opt-in **on**. Secondary: opt-in off gives the refusal that names the setting | The real user setup is now supported |
| §11 R1 | Likelihood High | Low, mitigated by the opt-in. New R9 covers a missing `SelfHostedServer` flag; new R10 covers Basic Auth over plain HTTP on a LAN | D1 resolved |
| Commits | 9 | 7 (two commits removed) | Bump and F1 already done |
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
5. Support security event routing, built-in and custom templates, test sends, previews, backup and restore, and key rotation through the existing paths. Custom templates are checked against the allowed payload keys **on every send**, not only at save (§3.4.5).
6. Before merge, run a **live smoke test against a real Apprise API server** (a throwaway `caronc/apprise` container is enough, §6.4).

### 1.3 Non-goals

- **Bundling Apprise.** Neither the Apprise server nor any Apprise URL scheme (`discord://`, `mailto://` …) ships in Charon or its image. Charon stays a plain HTTP client to a server the user runs, exactly like Gotify, Ntfy and Pinglet. This keeps the "no external dependencies" promise: Apprise is optional and only for users who already run it.
- **Stateless `URLs` mode (S1).** Hermes supports sending a list of Apprise URLs with each request. Charon does **not** expose it: no `urls` field, no list of destinations, no mode switch, and a custom template may not render a `urls` (or `attach`) key. That rule is checked at save and enforced on every send (§3.3, §3.4.5). Reason (settled with the user): Charon carries no Apprise URL catalog, and a field for raw Apprise URLs would suggest that Charon manages Apprise destinations. It does not. Destinations, their credentials and their tags live on the user's Apprise server and are managed there.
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
| `providers/apprise/*` | **Added** (`apprise.go`, `register.go`, tests) | Linked only when Charon blank-imports it (Commit 4) |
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
| `urls` (config) | Must be empty in stateful mode. This checks only the **config** field `Config.URLs`, never the rendered payload | `apprise: URLs must not be set when ConfigKey is set (stateful mode)` |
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

Hermes renders the selected template with `render.Render(tmpl, render.TemplateData(msg))` (`text/template`, so nothing is escaped unless the template calls `toJSON`), unmarshals the result into a `map[string]any`, adds `type`/`format`/`tag` defaults, re-marshals with `json.Marshal` (sorted keys) and POSTs to `{base}/notify/{PathEscape(key)}` with `Content-Type: application/json`. The response body is discarded.

**Which template Hermes uses (B1-R).** `Client.Send` calls `render.SelectTemplate(cfg.Template, cfg.CustomTemplate, minimalTemplate, detailedTemplate)` (`providers/internal/render`, not importable by Charon):

```go
switch strings.ToLower(strings.TrimSpace(selector)) {
case "detailed": return detailedTemplate
case "minimal":  return minimalTemplate
default: // "custom" and any unrecognized/empty selector
    if custom == "" { return minimalTemplate }
    return custom
}
```

So the custom template is used for **every** selector other than `minimal`/`detailed`, including `""`, `"bogus"` and `" Custom "`, whenever the custom string is not exactly `""` (a whitespace-only string counts as present). Charon passes the stored selector through raw for Apprise (`resolveTemplateFields` changes only `detailed`, and only for non-native types), and neither the handler (`toModel`) nor the service checks the selector's value today. Any Charon code that must know "will Hermes use this custom template?" therefore calls one helper that mirrors this switch exactly, `hermesUsesCustomTemplate` (§3.4.5).

**What Hermes does not check in stateful mode (the B1 gap).** Apart from `body`, `type` and `format`, nothing inspects the rendered payload's keys. The only code that touches a payload `urls` key is gated on `!stateful` (it adds `urls` when absent). So in Charon's mode a template-rendered `urls` or `attach` key goes out unchanged. `attach` makes the Apprise server fetch the given URL and forward its content to every destination under the key. Charon therefore enforces its own key allowlist on the payload rendered for **each send** (§3.4.5). An upstream guard is filed as defense-in-depth for other Hermes consumers (`styxworks/hermes#132`); Charon's fix does not depend on it.

**Important: the legacy "detailed" translation would break Apprise.** `resolveTemplateFields` (`notify_provider_adapter.go`) turns `detailed` into Charon's legacy flat template (`legacyDetailedTemplate`), which has a `message` key and no `body`, for every type except Pinglet. Hermes would reject every such send with `apprise payload must include a 'body' field`. Apprise must pass `detailed` through to Hermes, as Pinglet does (§3.4.4).

Hermes's own caveat (`Config.BaseURL` doc comment, `docs/providers/apprise.md`): the Apprise server answers `/notify` only after **every** destination has been tried. A config with many destinations can outlast the client timeout, and the transport retries timeouts, so a retry can **re-run the whole fan-out and send duplicates** to every destination. Charon builds every notify wrapper with `notifyClientTimeout` (10 s) and `RetryPolicy{MaxAttempts: 3}` (`newNotifyTransportWrapper`, `notify_client_adapter.go`). See D2.

The same doc comment says a private-network or plain-HTTP Base URL needs a host-side validator override. In Charon that override is the private-network policy from #2366 (§2.4).

### 2.3 Apprise API server behaviour (from its README, fetched 2026-12-21)

| Status | Meaning for `/notify/{KEY}` | Charon today |
| --- | --- | --- |
| 200 | Sent | success |
| 400 | Bad key, payload, field, format or tag | `PROVIDER_TEST_REMOTE_REJECTED` |
| 401 | Basic Auth missing or wrong | `PROVIDER_TEST_AUTH_REJECTED` |
| 403 | Server mode or the key's access level denied it | `PROVIDER_TEST_AUTH_REJECTED` |
| 404 | **No configuration saved under this key** | `PROVIDER_TEST_ENDPOINT_NOT_FOUND` ("Verify the provider URL path", misleading for Apprise, §3.4.6) |
| 424 | At least one destination failed, **or the tag matched nothing** | `PROVIDER_TEST_REMOTE_REJECTED (HTTP 424)` (no hint, §3.4.6) |
| 429, 5xx | Rate limit, worker or proxy failure (504 = worker did not answer before the proxy timeout) | retried by the wrapper |

Other facts that shape the UI and docs:

- **Tags:** a comma means OR, a space (or `+`) means AND (`dev, qa`; `devops after-hours`). **With no tag, only destinations that have no tag are notified.** Locked and public configs require a tag and reject `all`. (Hermes's doc example `"devops and not urgent"` on `Config.Tag` does not match this syntax; F5.)
- **Auth:** built-in Basic Auth is off by default (`APPRISE_AUTH_REQUIRED=yes`, `APPRISE_USER`, `APPRISE_PASSWORD`), or an nginx `htpasswd` in front. Auth is per server, not per key.
- **The config key works like a password when auth is off:** anyone who can reach the server and knows the key can send through it and can read the saved config (which holds destination credentials). This matters for D3 and §5.
- **`attach`** (and its form-upload equivalent) makes the server download each given URL and send the content as an attachment to every destination. This is why a custom template must never be able to add it (§3.4.5).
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
| A hostname that resolves to both private and public addresses, plain HTTP | blocked (plain HTTP is refused by scheme under the strict policy, before DNS matters) | **blocked** (the public answer fails the private-only HTTP check) | blocked (HTTP is allowed here, but the private answer is refused) | allowed |
| Loopback (`127.0.0.1`, `localhost`) | blocked | blocked | allowed | allowed |
| Link-local, cloud metadata (`169.254.169.254`, `fd00:ec2::254`, `fd20:ce::254`, `100.100.100.200`), benchmark `198.18/15` | blocked | blocked | blocked | blocked |
| Port below 1024 other than 80/443 on a private address (e.g. `http://nas:81`) | blocked | blocked | blocked | allowed (the env path sets `AllowLocalhost`) |

The opt-in also has no effect for public-service types (Discord, Slack, Telegram, Pushover, Web Push, email), and none for Apprise until its table entry carries `SelfHostedServer: true`. That one field is the whole integration with #2366 on the policy side. The save-path error and test-send diagnosis need two more small pieces (§3.4.2, §3.4.4).

Diagnosis paths that already exist and that Apprise reuses:

- **Save** (Pinglet today): `normalizePingletBaseURL` calls `diagnosePrivateDestinationWith(rawURL, policy, validatePingletBaseURLFunc)`. When the URL fails under the current policy but passes with `privateNetworks` turned on, the field error is `pingletPrivateDisabledMessage`: `This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.` Otherwise the error is the structural or "could not be resolved or is not allowed" message.
- **Test send**: `testProviderViaNotify` calls `diagnosePrivateTestDestination`, which reads `providerDestinationURL(provider)`, and returns `ErrPrivateDestinationDisabled`. The handler maps that to `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` before any URL or status branch.
- **Event dispatch**: no diagnosis (no extra DNS on the hot path). A refused send is logged by provider name only.

Consequences for Apprise:

1. S5 holds: Apprise needs **no new HTTP/HTTPS or address-policy code**. It needs `SelfHostedServer: true`, a `providerDestinationURL` case, and the shared save-path diagnosis (§3.4.2).
2. The common Apprise setup (a container on the same Docker network or LAN, plain HTTP on port 8000) works in production once an admin turns on the setting. With the setting off, the admin gets a save error that names the setting instead of a vague refusal.

### 2.5 Current state map (Context First)

The places that know about typed per-provider settings or custom templates today (symbols, not line numbers). Row labels are local to this table.

| # | Location | Pinglet-specific today | Apprise needs |
| --- | --- | --- | --- |
| BK1 | `services/notification_provider_types.go` `notificationProviderTypes` | `pinglet` entry with `SelfHostedServer: true` | `apprise` entry **with `SelfHostedServer: true`** |
| BK2 | `services/notification_feature_flags.go` | `FlagPingletServiceEnabled` | `FlagAppriseServiceEnabled` |
| BK3 | `services/notify_providers_import.go` | blank import | blank import |
| BK4 | `services/notify_provider_adapter.go` `resolveTemplateFields` | `!= pingletProviderType` | detailed passthrough too |
| BK5 | `services/notify_provider_adapter.go` `providerConfigMap` | `case pingletProviderType` | `case appriseProviderType` |
| BK6 | `services/notify_provider_adapter.go` `providerDestinationURL` | Pinglet reads `ServiceConfig`; others read `provider.URL` | Apprise reads `base_url` from `ServiceConfig` |
| BK7 | `services/notification_service.go` `CreateProvider`/`UpdateProvider` | `if provider.Type == pingletProviderType` branches, pass `s.addressPolicyFor(pingletProviderType)` | Apprise branches |
| BK8 | `services/notification_service.go` `UpdateProvider` `updates["service_config"]` | `== pingletProviderType` | owned by Apprise too |
| BK9 | `services/notification_service.go` `validateCustomProviderTemplate` | Renders **once, at save**, with a fixed `notify.Message{Title: "Preview", Body: "Preview", EventType: "preview"}`, and only when the selector is exactly `custom` (narrower than Hermes's rule, §2.2); Pinglet payload check | Apprise branch: selector canonicalised, then payload check whenever `hermesUsesCustomTemplate` says Hermes would use the template (early feedback only) |
| BK10 | `services/notification_service.go` `RenderTemplate`, `notifyMessageDataFor` | Pinglet preview, Pinglet data | Apprise preview; legacy data |
| BK11 | `services/notify_pinglet.go` `normalizePingletBaseURL`, `isPrivateDisabledDiagnosis`, `pingletPrivateDisabledMessage` | Pinglet-only | shared (§3.4.2) |
| BK12 | `handlers/notification_provider_handler.go` `toModel`, `presentProvider` | `"pinglet"` literals | `apprise` too |
| BK13 | `handlers/notification_provider_handler.go` `classifyProviderTestFailure(err)`, `isPingletSettingsError` | Pinglet message, also catches the shared `invalid json payload` for every type | type-aware (F4, Commit 2) |
| BK14 | `handlers/notification_provider_handler.go` `notificationProviderRedactedFields` | `"pinglet"` | `"apprise"` |
| BK15 | `services/notify_provider_adapter.go` `buildNotifySender` (used by both `dispatchViaNotify` and `testProviderViaNotify`) | No template check at send time for any type | Send-time custom-template guard for Apprise (§3.4.5) |
| FE1 | `frontend/src/api/notificationProviderMeta.ts` `PROVIDER_TYPE_META` | `pinglet` entry | `apprise` entry |
| FE2 | `frontend/src/api/notifications.ts` `sanitizeProviderForWriteAction` | `type === 'pinglet'` | `apprise` too |
| FE3 | `frontend/src/pages/Notifications.tsx` (`ProviderForm`) | `isPinglet` branches (template presets, hide generic URL block, hide generic token block, Pinglet fields, Detailed warning) | `isApprise` branches |
| FE4 | `frontend/src/components/notifications/pingletSettings.ts` | `isValidPingletBaseUrl(value, allowPrivateHttp)`, `isPlainHttpPingletBaseUrl`, `pingletEffectiveHost` | shared URL helpers |
| FE5 | `frontend/src/components/notifications/PingletProviderFields.tsx` | reads `useNotificationNetworkSettings()` to allow `http:` only with the opt-in; error key `pingletBaseUrlPrivateNetworkOff` | same pattern; shared error key |

Several of these become `if type == pinglet || type == apprise` if added naively (BK8, BK12, BK14, FE2, FE3's "hide generic URL/token block"), and the private-network save diagnosis (BK11) and its i18n message (FE5) would be copied. Per the DRY rule the second occurrence is consolidated first (Commit 3).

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
  "notify_security_wafs": true, "notify_security_acl_denies": false,
  "notify_security_rate_limit_hits": false, "notify_security_crowdsec_decisions": false
}
```

(`http://apprise:8000` saves in production only with the private-network setting on. With it off, the answer is the `apprise.base_url` field error that names the setting, below.)

- `apprise` is required for `type == "apprise"` and ignored for every other type.
- `token` is **optional**. Absent or empty = no Basic Auth. When present it is `username:password` (rules in the `token` row of the validation table below). The frontend builds it from two inputs; the user never types the colon.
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

**Re-entry on host change (S4).** If credentials are stored, none are sent, `clear_basic_auth` is false, and the **effective origin** of the Base URL changes, the update fails with `400 PROVIDER_VALIDATION_FAILED`, `field: "token"`, `error: "Enter the Basic Auth credentials again, or remove them, when changing the server URL"`. A stored config that cannot be parsed counts as a change. With no stored credentials, changing the URL needs nothing extra.

S4 (settled), with the comparison refined by D3:

- **Keyed on the Base URL only.** The rule protects a secret the admin cannot see (write-only) from being sent somewhere it was not entered for. Basic Auth on Apprise is per server, not per key, so a new config key on the same server sends the credentials to the same place.
- **The config key itself does not need re-entry**, even though it acts like a password when the Apprise server has no auth (§2.3). It is not write-only: admins see it in the form and in the display URL. Re-entering a value that is already on screen protects nothing. It is still treated as sensitive: never logged, redacted for non-admins (§5).
- **Origin, not just host (D3; deliberate difference from Pinglet, which compares `pingletEffectiveHost`):** the comparison is the canonical `scheme://host[:port]` from `urlOrigin` (§3.4.2). Since #2366, plain HTTP to a private Apprise server is a normal **production** setup, and Basic Auth over HTTP is readable on the wire, so moving the same host from `https` to `http` must also ask for the credentials again.
- **Server and browser agree on what "changed" means.** `urlOrigin` canonicalises exactly as the browser's WHATWG `URL` does for the inputs the server accepts: lower-case scheme and host, the scheme's default port dropped (`https://a:443` = `https://a`, `http://a:80` = `http://a`), IPv6 literals canonicalised (`[FD00:0::1]` = `[fd00::1]`), IDN hosts converted to ASCII. One shared vector file pins both sides (§6.1, §6.2). If they ever disagreed, the form would say "leave blank to keep" while the server answered 400 on `token`.

#### Validation errors: `400`

Existing envelope with `field` (`respondProviderValidationError`). Messages are fixed strings and never echo the value.

| `field` | Rule (server-side, create and update) |
| --- | --- |
| `apprise` | object present for type `apprise` |
| `apprise.base_url` | **required**. Shared `normalizeProviderBaseURL` (§3.4.2) with `s.addressPolicyFor(appriseProviderType)`: parses, has a host, no userinfo, query or fragment; scheme `https`, or `http` when the policy makes HTTP possible (`envAllowHTTP` or `privateNetworks`); then `validateAppriseBaseURLFunc` (default `validateNotifyDestination`: DNS, private/loopback rules, private-only HTTP). Trailing `/` trimmed. Messages: the shared private-network message (`This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.`) when the address fails only because the opt-in is off; otherwise "Server URL must be an HTTPS address with a host and no username, query or fragment" (or the http-or-https variant when HTTP is possible), or "Server URL could not be resolved or is not allowed" |
| `apprise.config_key` | trimmed, `^[A-Za-z0-9_-]{1,128}$` (Hermes and Apprise API's own rule, nothing stricter or looser) |
| `apprise.tag` | optional, trimmed, at most 256 characters, no control characters. Otherwise passed verbatim, never parsed. (Hermes has no limit; 256 is Charon's own cap for a stored display value, far above real tag expressions) |
| `apprise.notify_type` | `""` or info/success/warning/failure, case-insensitive, stored lower-case |
| `apprise.format` | `""` or text/markdown/html, case-insensitive, stored lower-case |
| `token` | optional. When present: contains `:`; username (before the first `:`) is 1-128 characters; password (after it) is 1-256 characters; neither has control characters; username does not end with, and password does not start with, whitespace (the handler trims the whole string, so edge whitespace elsewhere cannot survive; the UI rejects it up front). On update: required by the host-change rule above. With `clear_basic_auth`: must be empty |
| `template` | **Defense in depth (Apprise only).** Trimmed and lower-cased. Blank → `custom` when `config` is non-blank after trimming, otherwise `minimal` (exactly `NotificationProvider.BeforeCreate`'s rule, and Hermes's outcome for every config except whitespace-only; a whitespace-only config with a blank selector is stored as `minimal`, so Hermes then uses its built-in instead of failing on the whitespace). Trimming is right here because this rule rewrites what is stored; the send-time guard instead mirrors Hermes's exact `!= ""` test, because it must match what Hermes does with whatever is stored. `minimal`, `detailed`, `custom` → stored in that canonical form. Anything else → "Template must be minimal, detailed or custom". This only gives a legitimate admin a clear error; it does **not** replace the mirrored check below or the send-time guard, because rows restored from a backup, edited in the database or written by any other path that skips the save rules never pass through it |
| `config` (whenever Hermes would use it) | **Save-time check (early feedback only).** Runs when `hermesUsesCustomTemplate(template, config)` is true (§3.4.5), the same helper the send-time guard uses, so save and send cannot disagree on which rows are checked. After the `template` rule above this means `custom` with a non-empty template; `custom` with a blank or whitespace-only template is "Custom template is required when the template is custom". Rendered once with the fixed preview message (`Title: "Preview", Body: "Preview", EventType: "preview"`). The result must be valid JSON (existing check) **and** a JSON object with a non-empty string `body`, any `type`/`format` key a string exactly matching an allowed value (case-sensitive, as Hermes `checkPayloadEnum`), and **every key in `{body, title, type, format, tag}`**. Anything else, in particular `urls` or `attach`, is rejected with "Custom template may only set body, title, type, format and tag". This check cannot see what a template renders for a real event; the same rules are enforced again on every send, whatever selector the stored row has (§3.4.5) |

Why both username and password are required when credentials are used (D5): Hermes sends the header when either is set, and RFC 7617 allows an empty user id, but both Apprise auth options (`APPRISE_USER`/`APPRISE_PASSWORD`, nginx `htpasswd`) expect both. Requiring both gives an inline error instead of a 401 at test time. Why split on the **first** `:`: RFC 7617 forbids `:` in the user id, so the split is unambiguous and the password may contain `:`.

Why a custom-template key allowlist (D4), and why it is enforced at send time: Hermes does not strip or reject a template-rendered `urls` or `attach` key in stateful mode (§2.2). `urls` would re-introduce the stateless mode ruled out in S1; `attach` makes the user's Apprise server fetch an arbitrary URL and forward the content to every destination under the key. A save-time check alone is not enough. The save render never sees a real message, and the save path never sees rows written another way:

- **Conditional templates.** `{ {{if eq .EventType "security_waf"}}"attach": "http://x/y", {{end}}"body": {{toJSON .Message}} }` renders cleanly for `EventType: "preview"` and adds `attach` on a real WAF event.
- **Unescaped interpolation.** `"body": "{{.Message}}"` (no `toJSON`) lets quotes inside a real event's text close the string and add keys. Event text can carry attacker-influenced content (a blocked request's path in a WAF or ACL notice).
- **An odd selector.** A row whose `template` is `""`, `"bogus"` or any value other than `minimal`/`detailed` still makes Hermes use its custom template (§2.2), while an exact `== "custom"` test would skip it. Such a row can arrive from a backup restore or a database edit, never seeing the save path. Both the save check and the guard therefore decide with the mirrored `hermesUsesCustomTemplate`, never with an exact match.

The send-time guard (§3.4.5) closes all three. An allowlist is simpler to reason about than a denylist, and it also refuses aliases or keys Apprise may add later.

#### `POST /api/v1/notifications/providers/test` and `/preview` (admin)

Contracts unchanged. The type-agnostic `TOKEN_WRITE_ONLY` guard already covers Apprise. A test send to a private Apprise server while the opt-in is off answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` (existing code, via `providerDestinationURL`, §3.4.4). A test send whose custom template renders a disallowed payload for the test message answers `PROVIDER_TEST_VALIDATION_FAILED` with the template message (§3.4.5, §3.4.6). Preview reads defaults from the request body's `apprise` object, never from `service_config` (§3.4.7).

### 3.4 Backend component design

#### 3.4.1 Type-aware test-failure classification (Commit 2: `fix`, F4)

Today `classifyProviderTestFailure(err error)` sends any error starting with `invalid json payload` to `isPingletSettingsError`, so a webhook, Gotify or Ntfy row whose template renders invalid JSON gets "Pinglet settings are invalid…". That is a user-visible bug, fixed in its own commit before the refactor.

- Signature becomes `classifyProviderTestFailure(providerType string, err error) (code, category, message string)`. Both callers in `Test` pass a type: the email branch passes `"email"`, the main branch passes the stored row's `provider.Type`.
- The `ErrPrivateDestinationDisabled` and `ErrProviderCredentialUnreadable` branches stay first and type-agnostic.
- The Pinglet branch becomes a table keyed by provider type:

```go
// providerSettingsErrorRule maps a provider's own settings or template errors (raised by Hermes before any
// request is sent) to a fixed, value-free message.
type providerSettingsErrorRule struct{ prefix, message string }
var providerSettingsErrorRules = map[string]providerSettingsErrorRule{
    "pinglet": {"pinglet ", "Pinglet settings are invalid. Edit the provider and check the namespace, topic, server URL and template"},
}
```

- A rule matches when `strings.HasPrefix(errText, rule.prefix) || strings.HasPrefix(errText, "invalid json payload")`, **only for the row's type**. Same position in the chain as today (after the URL, status and outbound branches), same code `PROVIDER_TEST_VALIDATION_FAILED`. `isPingletSettingsError` is deleted.
- Behaviour change (the fix): an `invalid json payload` error on a non-Pinglet row no longer gets the Pinglet message. It falls to `PROVIDER_TEST_FAILED`, which is what it got before Pinglet existed. Every Pinglet answer is unchanged.

Files: `api/handlers/notification_provider_handler.go`; call-site updates (argument added, inputs and expected answers unchanged) in `api/handlers/notification_coverage_test.go` (15 calls), `api/handlers/notification_provider_pinglet_classify_test.go` (3 calls, `"pinglet"`), `api/handlers/notification_provider_private_destination_test.go` (1 call); new cases in `api/handlers/notification_provider_handler_test.go`.

#### 3.4.2 Shared typed-settings helpers (Commit 3: `refactor`, no behaviour change)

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

`pinglet` gets both new fields set. `UpdateProvider`'s `updates["service_config"]` and `resolveTemplateFields` use the helpers instead of `== pingletProviderType`. Any later type whose entry sets `NativeDetailedTemplate` gets the passthrough with no further code.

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
// urlOrigin returns the canonical origin "scheme://host[:port]" the way a browser's URL.origin does:
// scheme and host lower-cased, IDN host converted with idna.Lookup.ToASCII (as forward_auth_service.go
// already does), IPv6 literal canonicalised via netip, and the scheme's default port (http 80, https 443)
// dropped. Returns "" when raw cannot be parsed or has no host. New, unused by Pinglet.
func urlOrigin(raw string) string
// parseTypedServiceConfig decodes stored JSON into T. Fails closed on empty or invalid JSON.
func parseTypedServiceConfig[T any](raw, providerType string) (T, error)
```

`hasNonEmptyStringField` and `previewStringField` move to the same file unchanged. Commit 4 adds one more shared helper to this file, `hermesUsesCustomTemplate` (defined in §3.4.5), when its first caller arrives. It lives here, not in `notify_apprise.go`, because it mirrors Hermes's shared `render` package that every Hermes provider uses, and F9's Pinglet opt-in reuses it as is. Pinglet keeps its own required/blank handling (blank base URL = default server) by calling `normalizeProviderBaseURL(raw, policy, "pinglet.base_url", validatePingletBaseURLFunc)` and treating `""` as default. `isPrivateDisabledDiagnosis` folds into `normalizeProviderBaseURL`. `pingletPrivateDisabledMessage` is renamed to `privateDestinationDisabledMessage` (same text). Its only test reference (`notify_pinglet_private_test.go`) changes the identifier and nothing else. `notify_pinglet_test.go` is unmodified.

New test fixture `backend/internal/services/testdata/url_origin_vectors.json`: an array of `{"input": "...", "origin": "..."}` rows, read by both `notify_typed_settings_test.go` (`urlOrigin`) and the frontend `providerUrl.test.ts` (`effectiveOrigin`). Rows: lower-casing of scheme and host; `https://a:443` → `https://a`; `http://a:80` → `http://a`; `https://a:8443` kept; `http://a:443` kept (443 is not http's default); path, trailing slash ignored; `http://[FD00:0::1]:8000` → `http://[fd00::1]:8000`; `http://192.168.1.5:8000`; an IDN host → its `xn--` form; unparseable and host-less inputs → `""`. A row may only be added when both implementations agree on it.

Handler (`notification_provider_handler.go`):

- `toModel()` copies a typed object only when the request type owns it: `pinglet` → `Pinglet`, `apprise` → `Apprise` (Commit 4 adds the second line). Factor the type check into one `strings.ToLower(strings.TrimSpace(r.Type))` local.
- `presentProvider` uses a `switch p.Type` for the views.
- `notificationProviderRedactedFields` stays a literal list (it is one line); Commit 4 appends `"apprise"`.

Frontend:

- `notificationProviderMeta.ts`: add `dedicatedFields?: boolean` to `ProviderTypeMeta` ("the type renders its own settings component; hide the generic URL and token blocks") and `providerHasDedicatedFields(type)`. Set it for `pinglet`. `ProviderForm` in `Notifications.tsx` uses it instead of `!isPinglet` for the generic URL and token blocks.
- New `frontend/src/components/notifications/providerUrl.ts`: `effectiveOrigin(url)` (`new URL(url).origin` lower-cased, `""` when unparseable or when the origin is `"null"`), `isPlainHttpUrl(url)`, and `isHttpUrl(url, { allowPrivateHttp })` (https always; http only when `allowPrivateHttp`; host required; no userinfo, query or fragment). `pingletSettings.ts` keeps its exports (`isValidPingletBaseUrl`, `isPlainHttpPingletBaseUrl`, `pingletEffectiveHost`) as thin wrappers so Pinglet tests do not change.
- i18n (SF6): new shared key `notificationProviders.providerBaseUrlPrivateNetworkOff` with the current text of `pingletBaseUrlPrivateNetworkOff`, in all 28 locales (each locale keeps its existing translation). `PingletProviderFields.tsx` uses it; `pingletBaseUrlPrivateNetworkOff` is removed from all 28 locales. `PingletProviderFields.test.tsx` changes that one expected key string and nothing else. `pingletLocales.test.ts` gains the new key in its list. The rendered text a user sees is unchanged.

#### 3.4.3 Apprise settings (Commit 4): `backend/internal/services/notify_apprise.go`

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
// appriseTemplateKeys are the only keys a rendered Apprise payload may contain, checked at save and on
// every send (D4).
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
// validateApprisePayload decodes rendered with encoding/json into map[string]any (the same decoding Hermes
// uses, so escaped keys such as "\u0075rls" are seen as "urls") and applies the §3.3 rules: JSON object,
// non-empty string body, exact type/format values, every key in appriseTemplateKeys. Used at save
// (validateCustomProviderTemplate), on every send (§3.4.5) and by the preview.
func validateApprisePayload(rendered string) error
func parseApprisePayload(rendered string) (map[string]any, error)
// validateAppriseTemplate is the Apprise branch of validateCustomProviderTemplate (save time only). It
// canonicalises provider.Template in place (the `template` rule in §3.3; unknown selector → field
// "template"), requires a non-blank config for "custom", and, when hermesUsesCustomTemplate(provider.Template,
// provider.Config) is true, renders the config with the fixed preview message and runs validateApprisePayload.
func validateAppriseTemplate(provider *models.NotificationProvider) error
func storeAppriseSettings(provider *models.NotificationProvider, cfg appriseServiceConfig) error
func prepareAppriseUpdate(provider *models.NotificationProvider, existing models.NotificationProvider,
    replaceCredential bool, credential string, policy notifyAddressPolicy) (clearCredential bool, err error)
```

`normalizeAppriseSettings` calls `normalizeProviderBaseURL(s.BaseURL, policy, "apprise.base_url", validateAppriseBaseURLFunc)` and treats `""` as a `field: "apprise.base_url"` "Server URL is required" error (no default server).

**Provider-type table entry (Commit 4), with the private-network integration:**

```go
"apprise": {JSONTemplates: true, HasToken: true, FlagKey: FlagAppriseServiceEnabled, FlagDefault: true,
    SelfHostedServer: true, TypedSettings: true, NativeDetailedTemplate: true},
```

`SelfHostedServer: true` is what lets `addressPolicyFor("apprise")` return `privateNetworks: true` when the setting is on. It applies on save, test send and dispatch. Without it, the setting does nothing for Apprise and every LAN/Docker Apprise server is refused with no way out, which is the failure #2366 exists to prevent. `NativeDetailedTemplate: true` makes the detailed passthrough live from this commit, through the helper Commit 3 introduced; Commit 5 adds its test.

Service rules (`CreateProvider` / `UpdateProvider`), next to the Pinglet branches:

1. Non-typed-settings types: `ServiceConfig` untouched (existing rule, now via `providerHasTypedSettings`).
2. Create: `normalizeAppriseSettings(provider.Apprise, s.addressPolicyFor(appriseProviderType))`; if `provider.Token != ""`, `parseAppriseBasicAuth` must pass; `ClearBasicAuth` on create is ignored; `storeAppriseSettings`.
3. Update: `prepareAppriseUpdate(…, s.addressPolicyFor(appriseProviderType))` validates settings; if `ClearBasicAuth`, a non-empty token is an error, otherwise it returns `clearCredential = true`; if a replacement token is sent, it is validated; otherwise, when `existing.HasStoredToken()`, compare `urlOrigin` of the stored and new Base URL (unparseable stored config = changed) and apply the re-entry rule.
4. `clearCredential` makes `UpdateProvider` write `token = ""`, `token_enc = ""`, `token_key_version = 0` into `updates` (a new branch next to `replaceCredential`), and clears `provider.LegacyToken`/`TokenEnc`/`TokenKeyVersion` on the returned struct, so `has_token` becomes false. Only Apprise can request it.
5. Templates: `validateCustomProviderTemplate` dispatches Apprise rows (`normalizeProviderType(provider.Type) == appriseProviderType`) to `validateAppriseTemplate` **before** its existing `!= "custom"` early return, so the exact-match gate never applies to Apprise. `validateAppriseTemplate` (a) canonicalises the selector or rejects it (`field: "template"`, defense in depth); (b) rejects `custom` with a blank or whitespace-only config ("Custom template is required when the template is custom", as Pinglet); (c) decides whether to check the payload with `hermesUsesCustomTemplate(provider.Template, provider.Config)`, the same helper the send-time guard uses, and if so renders with the fixed preview message and runs `validateApprisePayload`. Because both CreateProvider and UpdateProvider call it before writing, the canonical selector is what is stored (UpdateProvider's `updates` map takes `provider.Template` after the call). Doc comments state that this is a save-time check with a fixed message, that step (a) is defense in depth for API callers only, and that Apprise's real enforcement is the send-time guard (§3.4.5), which also covers rows that never passed through this code. Every non-Apprise path through `validateCustomProviderTemplate` is unchanged (F9 tracks Pinglet).

`ProviderTypeHasToken("apprise")` is true, so the existing "type without a credential clears it" logic leaves the token alone.

Turning the private-network setting **off** later does not touch saved providers (same as Gotify, Ntfy, webhook and Pinglet today). Their sends are refused at dispatch, and a test send answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`.

#### 3.4.4 Dispatch wiring (Commit 5)

- Already in Commit 4 (so the allowlist and the registry consistency test agree): blank import `_ "github.com/styxworks/hermes/providers/apprise"`, `FlagAppriseServiceEnabled = "feature.notifications.service.apprise.enabled"`, and the table entry above. Between Commits 4 and 5 a saved Apprise provider fails closed in Hermes ("apprise base URL is not configured", logged, nothing sent), so the missing send-time guard has nothing to guard. The commits never ship separately.
- `registryTypeForProvider("apprise")` returns `"apprise"` unchanged (S7, no alias); a test pins it.
- `providerConfigMap` `case appriseProviderType`: parse `ServiceConfig` (error → no send), set `base_url`, `config_key`, `tag`, `notify_type`, `format`; split `provider.Token` with `parseAppriseBasicAuth` into `basic_auth_user`/`basic_auth_password` (an unparseable stored credential is an error, so nothing is sent with half a credential). **`urls` is never set.** Doc comment gains the Apprise line.
- `providerDestinationURL` `case appriseProviderType`: return the stored `base_url` (unreadable config → `"", false`, as Pinglet). The test-send diagnosis then checks the server Apprise actually sends to, not the display column. Doc comment lists Apprise.
- `buildNotifySender` wraps the Apprise sender with the send-time custom-template guard (§3.4.5).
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
  func notifyClientOptions(policy notifyAddressPolicy, guard network.DialGuard, maxRedirects int, timeout time.Duration) []network.Option
  ```

  `wrapperFor` passes `notifyTransportProfileFor(providerType)`. `notifyClientFactoryFor` passes its `timeout` to `notifyClientOptions` (which replaces `network.WithTimeout(notifyClientTimeout)` with `network.WithTimeout(timeout)`) and uses it for the private-only plain-HTTP `http.Client`. Otherwise Apprise over plain HTTP to a LAN server, now the most common setup, would keep the 10 s timeout. `WithNotifyTransportWrapper` keeps overriding every type in tests; no new option is added. Every other type keeps 10 s / 3 attempts byte for byte. Reason and trade-off: see D2.

  Existing test callers updated for the new signatures, assertions unchanged (they pass `defaultNotifyTransportProfile` or `notifyClientTimeout`): `notify_send_e2e_test.go`, `notify_private_policy_test.go`, `notify_reserved_guard_test.go`, `outbound_policy_wiring_test.go`, `notify_address_policy_test.go`, `notify_pinglet_dispatch_test.go`, `notify_client_adapter_test.go`, `outbound_policy_refusals_test.go` (all under `backend/internal/services/`).
- Logging unchanged: provider name only. Never log `ServiceConfig`, the config map, the display URL (it contains the config key) or a rendered payload.

#### 3.4.5 Send-time custom-template guard (Commit 5, the B1 fix)

**Problem.** `validateCustomProviderTemplate` renders a custom template once, at save, with `EventType: "preview"` and a fixed body. Hermes then renders the template again for every real send and, in stateful mode, sends whatever keys come out (§2.2). A conditional template or an unescaped `{{.Message}}` can therefore add `attach` or `urls` to a real send even though the save check passed (§3.3). And a row whose stored selector is neither `minimal` nor `detailed` makes Hermes use its custom template whatever the selector says (§2.2), so a guard that tested for `custom` exactly would let it through (B1-R).

**Fix.** Re-render and re-validate the custom template with the **real** message, immediately before every Apprise send whose payload Hermes would build from that template (the condition below), and refuse the send if the result is not an allowed payload. New file `backend/internal/services/notify_template_guard.go`:

```go
// ErrCustomTemplatePayloadRefused is returned, and nothing is sent, when a custom template renders a
// payload the provider type does not allow for the message being sent. The text is fixed and carries no
// part of the template, the message or the rendered payload.
var ErrCustomTemplatePayloadRefused = errors.New("custom template rendered a payload that is not allowed")

// sendTimeTemplateValidators lists the provider types whose custom templates are re-validated on every
// send, with the payload check to run. Keyed by normalized type; looked up with
// normalizeProviderType(provider.Type). Apprise only in this PR (F9 covers Pinglet).
var sendTimeTemplateValidators = map[string]func(rendered string) error{
    appriseProviderType: validateApprisePayload,
}

// guardedTemplateSender renders the custom template with the real message, runs validate, and only then
// hands the same message to inner.
type guardedTemplateSender struct {
    inner    notify.Sender
    template string
    validate func(rendered string) error
}

func (g guardedTemplateSender) Send(ctx context.Context, msg notify.Message) error
```

`guardedTemplateSender.Send`:

1. `msg = msg.Normalized()`. Hermes's `render.TemplateData` fills a zero `Timestamp` with `time.Now()`; normalising once here and passing the **same** `msg` to `inner.Send` makes the guard's render and Hermes's render byte-identical.
2. `rendered, _, err := webhook.RenderPreview(g.template, msg)`. `RenderPreview` is Hermes's exported wrapper around the same `render.Render(tmpl, render.TemplateData(msg))` call the apprise sender makes (verified in `providers/webhook/preview.go` and `providers/apprise/apprise.go` at `v0.6.0`), so the guard checks exactly what Hermes would send.
3. Any render error, JSON error or `g.validate(rendered)` error → return `ErrCustomTemplatePayloadRefused` (bare, never wrapping the underlying error, which could quote template or message text). Nothing is sent.
4. Otherwise return `g.inner.Send(ctx, msg)`.

**The on/off condition (B1-R).** Whether to wrap is decided by one shared helper that mirrors Hermes's `render.SelectTemplate` (§2.2) exactly. It lives in `backend/internal/services/notify_typed_settings.go` (added in Commit 4, tested in `notify_typed_settings_test.go`) and is the **only** place Charon answers "will Hermes use this custom template?":

```go
// hermesUsesCustomTemplate reports whether Hermes's render.SelectTemplate (providers/internal/render,
// v0.6.0) would use customTemplate for this selector: any selector other than "minimal"/"detailed"
// (trimmed, case-insensitive), with customTemplate != "" (exactly; a whitespace-only template counts as
// present, as in Hermes). Mirrors render.SelectTemplate line for line; keep both in sync if Hermes's
// logic ever changes (pinned by the selector drift test in notify_template_guard_test.go).
func hermesUsesCustomTemplate(selector, customTemplate string) bool {
    s := strings.ToLower(strings.TrimSpace(selector))
    return s != "minimal" && s != "detailed" && customTemplate != ""
}
```

Callers, all using it unchanged: the send-time guard (here), the Apprise save-time check (`validateAppriseTemplate`, §3.4.3) and the Apprise preview's template choice (§3.4.7). No caller tests `== "custom"`.

`buildNotifySender` applies the guard after `notify.New`, using the `(template, customTemplate)` pair from `resolveTemplateFields`, which is exactly the pair handed to Hermes in the config map:

- only when `sendTimeTemplateValidators[normalizeProviderType(provider.Type)]` exists (normalised, as `providerConfigMap` and `registryTypeForProvider` are, so a stored `"Apprise"` row cannot build a working but unguarded sender), and
- only when `hermesUsesCustomTemplate(template, customTemplate)` is true. The guard's `template` field is `customTemplate`.

Consequences, spelled out so nothing is left to interpretation:

| Stored `template` | Stored `config` | Hermes uses | Guard |
| --- | --- | --- | --- |
| `minimal` / `detailed` (any case or spacing) | anything | built-in | not applied |
| `custom`, `""`, `"bogus"`, `" Custom "` … | `""` | built-in `minimal` | not applied |
| `custom`, `""`, `"bogus"`, `" Custom "` … | whitespace only (`"   "`) | the whitespace string | applied: the render is not JSON, so the send is refused (Hermes itself would also fail with `invalid JSON payload`; fails closed either way) |
| `custom`, `""`, `"bogus"`, `" Custom "` … | any other non-empty string | that template | applied |

Built-in templates are fixed Hermes constants that use `toJSON` for every value and render only `body`/`title`; the preview drift guard (§3.4.7) pins them. The selector drift test (§6.1, guard test 15) runs the **unwrapped** Hermes apprise sender for each selector shape and asserts that Hermes used the custom template exactly when `hermesUsesCustomTemplate` says so, so a change to `SelectTemplate` in a later Hermes fails a test instead of silently opening the gap.

Both send paths go through `buildNotifySender` (`dispatchViaNotify` for events, `testProviderViaNotify` for test sends), and the guard's condition is the same rule Hermes uses to pick the template. So every Apprise send whose payload comes from a custom template is checked, whatever selector or type spelling the stored row has and whether or not the row ever passed the save path (backup restore, direct database edits, or any future write path that skips `validateAppriseTemplate`). There is no other Apprise send path.

What callers see:

- **Event dispatch:** the existing `Failed to send notification via notify module` error log, with the provider name and the fixed sentinel text. No payload, template, message or config key is logged.
- **Test send:** the handler maps `errors.Is(err, ErrCustomTemplatePayloadRefused)` to `PROVIDER_TEST_VALIDATION_FAILED` with the template message (§3.4.6). Because the guard runs before Hermes, a refused template never reaches Hermes's own `invalid JSON payload` / `apprise payload …` errors, so the answer is never the generic Apprise settings message.

Residual exposure after the guard: a custom template can still set an **allowed** key from event text when it skips `toJSON` (for example `tag`, which picks which of the user's own destinations on that key receive the message, or `type`/`format`, which Hermes re-checks). None of these makes the Apprise server contact a new address. Docs and help text require `toJSON` for every inserted value (§4.3, §7), and R11 records the residual risk.

Cost: one extra template render and JSON decode per Apprise send with a custom template. Negligible next to the HTTP request.

Upstream: `styxworks/hermes#132` asks Hermes to refuse a rendered `urls`/`attach` key in stateful mode, as defense-in-depth for every Hermes consumer. Charon's guard does not depend on it and stays after it lands (it also enforces the full allowlist, which #132 does not ask for).

#### 3.4.6 Test-failure classification for Apprise (Commit 5)

- `providerSettingsErrorRules["apprise"] = {"apprise ", "Apprise settings are invalid. Edit the provider and check the server URL, config key, type, format and template"}`. Covers `apprise base url …`, `apprise config key …`, `apprise type/format … is not supported`, `apprise payload …`, and the shared `invalid json payload`. `failed to send apprise notification: …` does not start with `apprise` followed by a space and keeps its transport code. `apprise: URLs must …` (the stateless-mode guard) cannot happen because Charon never sets `urls`. If it ever did, it starts with `apprise:` (colon, no space), so it does not match the prefix and falls through to `PROVIDER_TEST_FAILED`, which is correct for an internal error.
- `ErrCustomTemplatePayloadRefused` → `PROVIDER_TEST_VALIDATION_FAILED`, "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format and tag". Checked with `errors.Is` right after the `ErrPrivateDestinationDisabled` and `ErrProviderCredentialUnreadable` branches, type-agnostic (only Apprise can produce it today), and **before** the `providerSettingsErrorRules` branch. So when an Apprise custom template fails the guard at test time, for any stored selector that makes Hermes use it (§3.4.5), including a whitespace-only template that is not JSON, the admin gets this template message, never "Apprise settings are invalid…". The guard returns before Hermes runs, so Hermes's `invalid JSON payload` text cannot reach the classifier for a guarded row.
- `ErrPrivateDestinationDisabled` keeps priority over everything Apprise-specific: a private Apprise server with the opt-in off answers `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`, never a URL, template or settings message. (`diagnosePrivateTestDestination` runs before `buildNotifySender`.)
- Apprise status hints, applied only when the row's type is `apprise` (a small `providerStatusMessages` map keyed by type and status, checked before the generic status switch):
  - 404 → `PROVIDER_TEST_ENDPOINT_NOT_FOUND`, "Your Apprise server has no configuration saved under this key. Check the config key"
  - 424 → `PROVIDER_TEST_REMOTE_REJECTED`, "Your Apprise server could not deliver to at least one destination, or no destination matched the tag. Check the Apprise server's logs and the tag"
  - 401/403 keep the generic auth message.

#### 3.4.7 Preview (Commit 5)

Decision: **reuse the Pinglet preview machinery; do not invent a simpler path.** Apprise's minimal and detailed templates are identical, which removes one local template copy, but the preview still has to apply defaults (`type`, `format`, `tag`), validate custom templates and re-marshal with sorted keys exactly as Hermes does. Dropping that would make Apprise the one typed provider whose preview differs from the real request, which is the bug tracked in #2336.

`renderApprisePreview(p models.NotificationProvider, data map[string]any) (string, any, error)`:

1. Data source: `p.Apprise` from the request body (unsaved form). Never `ServiceConfig`.
2. `notify.Message` from the flat payload (shared builder extracted from `renderPingletPreview` into `notify_typed_settings.go` in Commit 5: `previewMessageFor(providerType, data)`).
3. Template: `p.Config` when `hermesUsesCustomTemplate(p.Template, p.Config)` is true (§3.4.5, the same helper as save and send), otherwise `apprisePreviewTemplate` (one local copy of the Hermes built-in, used for both `minimal` and `detailed`). No `== "custom"` test.
4. `webhook.RenderPreview`, `parseApprisePayload` (the same allowlist as save and send), then add lower-cased `type`/`format` and trimmed `tag` when absent, `json.Marshal`.

Preview never makes a network request, so the address policy does not apply to it.

**Drift guard:** a unit test sends the same message and settings through the real Hermes apprise sender to an `httptest.Server` and compares the captured body with the preview as parsed JSON. Cases: minimal with and without title, **detailed equals minimal**, custom with and without template `type`, defaults for type, format and tag.

#### 3.4.8 Security events, backup, downgrade, key rotation

Identical to Pinglet (its §3.4.4 and §3.4.5): `providerReceives` is type-agnostic; backup carries `service_config` and `token_enc`; on a build without Apprise, reconciled rows stay `enabled` but are never dispatched and resume on re-upgrade, never-reconciled rows are disabled; `crypto/stores.go` re-seals the Basic Auth credential on key rotation. A cleared credential (`token_enc = ""`) is skipped by rotation as any empty row is. The private-network setting is a `settings` row and travels with backups like any other setting. A restored row never passes through the save path, so neither the selector rule nor the save-time payload check runs for it. The send-time guard (§3.4.5) still does: its condition is `hermesUsesCustomTemplate` on the stored selector and template, the same rule Hermes uses to pick the template, and its type lookup is normalised. So a restored row with any selector (`""`, `"bogus"`, `" Custom "`) or type spelling (`"Apprise"`) whose custom template Hermes would use is checked against the allowlist on every send, and a backup cannot bypass it.

### 3.5 Error handling

| Scenario | Behaviour |
| --- | --- |
| Stored `service_config` corrupt or empty at dispatch | `buildNotifySender` errors, warning logged (name only), nothing sent; test returns `PROVIDER_TEST_FAILED` |
| Stored credential not `user:pass` (corrupt) at dispatch | Same as above |
| Custom template renders a disallowed payload for the real message (extra key such as `attach`/`urls`, no `body`, bad `type`/`format`, not JSON, including a whitespace-only template) on a row where `hermesUsesCustomTemplate` is true, whatever its stored selector | `ErrCustomTemplatePayloadRefused`; nothing sent. Event: error log with provider name and the fixed text only. Test send: `PROVIDER_TEST_VALIDATION_FAILED` with the template message (§3.4.6), never the generic "Apprise settings are invalid" message |
| Apprise save with a `template` other than blank/`minimal`/`detailed`/`custom` (any case or spacing) | `400`, `field: "template"`, "Template must be minimal, detailed or custom" (defense in depth, §3.3). Blank is canonicalised, not rejected |
| Stored `service_config` corrupt on update with stored credentials | Treated as an origin change: credentials must be re-entered or cleared |
| Credentials cannot be opened (rotated key missing) | Existing `PROVIDER_CREDENTIAL_UNREADABLE` |
| Base URL on a LAN or Docker network, opt-in **off** | Rejected at save, `apprise.base_url`, the shared private-network message naming the setting. Test send of an already-saved row: `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`. Event dispatch: refused, logged by name |
| Base URL on a LAN or Docker network, opt-in **on** | Accepted (HTTP or HTTPS). Rechecked at dispatch by the wrapper, and plain HTTP is re-checked at connect time (private-only dial guard) |
| Plain `http://` to a public address in production | Rejected at save, `apprise.base_url`, whatever the opt-in says: opt-in off → structural "must be an HTTPS address" message; opt-in on → "Server URL could not be resolved or is not allowed" (the private-only HTTP check fails). Never the private-network message |
| Loopback, link-local or metadata address in production | Rejected at save, "Server URL could not be resolved or is not allowed", whatever the opt-in says |
| Apprise 401/403 | `PROVIDER_TEST_AUTH_REJECTED`; dispatch logs an error; no retry |
| Apprise 404 / 424 | Apprise-specific messages (§3.4.6); no retry |
| Apprise 5xx, timeout, dial error | Not retried with D2 (one attempt, 30 s); otherwise the wrapper retries up to 3 times |
| Flag `feature.notifications.service.apprise.enabled=false` | Not dispatched; CRUD still works |

---

## 4. Frontend Design

### 4.1 Types and API (Commit 6)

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

Meta entry: `apprise: { userEntersToken: true, jsonTemplates: true, dedicatedFields: true, urlPlaceholder: { literal: '' } }`. `userEntersToken` stays true so the sanitizer keeps `token`. No `tokenLabelKey`/`tokenPlaceholderKey`: both are optional in `ProviderTypeMeta`, the generic token block that reads them is hidden by `dedicatedFields`, and `AppriseProviderFields` uses its own `appriseBasicAuth*` keys.

Form-only fields (never sent): `apprise_auth: { username: string; password: string }` on the form values type. Pure helper in `appriseSettings.ts`:

```ts
/** "" when both are blank (no auth or keep stored); otherwise "username:password". */
export const packAppriseBasicAuth = (username: string, password: string): string;
```

`ProviderForm`'s submit handler, for Apprise only, sets `gotify_token = packAppriseBasicAuth(...)` and deletes `apprise_auth` before calling `onSubmit`. The sanitizer then handles `token` as for any type.

### 4.2 `frontend/src/components/notifications/appriseSettings.ts` (new)

Client mirror of §3.3, server authoritative: `EMPTY_APPRISE_SETTINGS`, `isValidAppriseConfigKey` (same regex), `isValidAppriseTag` (≤ 256, no control characters), `isValidAppriseBaseUrl(value, allowPrivateHttp)` (required; wraps the shared `isHttpUrl`: `https:` always, `http:` only when `allowPrivateHttp`; host, no userinfo, query or fragment), `isPlainHttpAppriseBaseUrl` (wraps `isPlainHttpUrl`), `isValidAppriseUsername` (1-128, no `:`, no control characters, no leading or trailing whitespace), `isValidApprisePassword` (1-256, no control characters, no leading or trailing whitespace), `appriseEffectiveOrigin` (wraps the shared `effectiveOrigin`, which matches the server's `urlOrigin` by the shared vectors), `APPRISE_TEMPLATE_PRESETS` (`minimal` and `detailed` both `{"body": {{toJSON .Message}}, "title": {{toJSON .Title}}}`). The presets are a **starting point for a custom template** that the admin edits in the form, not a copy of Hermes's built-in: the real built-in adds `title` only when `.Title` is non-empty (§2.2), the preset always emits it. The difference is deliberate and harmless (an empty `title` is an allowed key). The backend preview drift guard (§3.4.7) compares against the real Hermes built-in and must never be changed to match this preset.

**Plain `http:` follows the private-network setting, exactly as Pinglet.** `AppriseProviderFields` reads `useNotificationNetworkSettings()` (`GET /api/v1/notifications/settings/network` is open to admins and users) and passes `allow_private_destinations` as `allowPrivateHttp`. With the setting off, an `http://` URL shows the shared `providerBaseUrlPrivateNetworkOff` message, which names the setting, instead of the generic invalid message. With it on, `http://` passes the browser check, and the server still decides whether the host is actually private (a public `http://` address gets the server's field error). The browser cannot see the `CHARON_ENV` dev override, so in a development build with the setting off, an `http://` loopback URL is refused in the browser. Turning the setting on fixes that, as for Pinglet. This is dev-only and accepted.

### 4.3 Component: `frontend/src/components/notifications/AppriseProviderFields.tsx` (new)

Same props and structure as `PingletProviderFields`.

| Element | `data-testid` | Notes |
| --- | --- | --- |
| Intro line | `provider-apprise-intro` | "Sends to an Apprise API server you already run. Add destinations and tags on your Apprise server, then enter its address and config key here." Links to the docs section. Sets the expectation that Apprise is not built in |
| Server URL (required) | `provider-apprise-base-url` | `isValidAppriseBaseUrl(value, allowPrivateHttp)`. Placeholder `https://apprise.example.com`. Help (`appriseBaseUrlHelp`): "Your Apprise server's address, such as `https://apprise.example.com`. If the server is on your own network (for example `http://192.168.1.20:8000` or `http://apprise:8000`), an admin must first turn on \"Allow notification servers on my private network\" on the Notifications page." Error when `http:` and the setting is off: the shared `providerBaseUrlPrivateNetworkOff`. Other invalid values: `appriseBaseUrlInvalid` ("Enter an HTTPS address, such as `https://apprise.example.com`.") |
| Config key (required) | `provider-apprise-config-key` | Help: "The key your destinations are saved under on your Apprise server (letters, numbers, - or _)." |
| Advanced `<details>` (closed) | `provider-apprise-advanced` | |
| Tag | `provider-apprise-tag` | Help: "Only notify destinations with this tag. Use a comma for OR and a space for AND. Leave blank to notify destinations that have no tag." |
| Message type select | `provider-apprise-notify-type` | Default, Info, Success, Warning, Failure |
| Format select | `provider-apprise-format` | Default, Text, Markdown, HTML |
| Basic Auth username | `provider-apprise-auth-username` | `autoComplete="off"` |
| Basic Auth password | `provider-apprise-auth-password` | `type="password"`, `autoComplete="new-password"`. Help (`appriseBasicAuthHelp`) adds: "Over plain http:// these are sent unencrypted across your network." |
| Stored-credentials hint | `provider-apprise-auth-stored` | Shown when `has_token` and the origin is unchanged: "Credentials are saved. Leave blank to keep them." |
| Remove credentials checkbox | `provider-apprise-auth-clear` | Shown only when `has_token`. Checked: disables both inputs, sets `apprise.clear_basic_auth` |
| Re-enter hint | `provider-apprise-auth-reenter-hint` | Shown when `has_token` and the origin changed (including https→http on the same host; not for an added or removed default port, which the server also treats as unchanged); Advanced opens automatically so the inputs are visible |

Validation of the pair: both blank is fine (no auth, or keep stored) unless the origin changed with stored credentials and Remove is unchecked; then both are required. One filled and the other blank is an inline error ("Enter both username and password").

`ProviderForm` changes: `<option value="apprise">`; `providerHasDedicatedFields` hides the generic URL and token blocks; render `AppriseProviderFields` when `type === 'apprise'`; template presets from `APPRISE_TEMPLATE_PRESETS`; custom-template help text (`appriseTemplateHelp`): "Custom templates must include \"body\" and may set only \"title\", \"type\", \"format\" and \"tag\". Insert every value with toJSON, for example \"body\": {{toJSON .Message}}, never \"{{.Message}}\" in quotes. A send whose template produces anything else is refused."; no Detailed warning beyond a note that Detailed looks the same as Minimal for Apprise; preview request carries the form's `apprise`; reset merges `EMPTY_APPRISE_SETTINGS` with `initialData.apprise` and blanks `apprise_auth`.

`PrivateNetworkCard` needs no change: its description names providers as examples ("like Gotify, ntfy or a webhook receiver"), and Pinglet is not listed there either.

### 4.4 i18n

New keys under `notificationProviders.` (Commit 6): `apprise`, `appriseIntro`, `appriseDocsLink`, `appriseBaseUrl`, `appriseBaseUrlHelp`, `appriseBaseUrlInvalid`, `appriseConfigKey`, `appriseConfigKeyHelp`, `appriseConfigKeyInvalid`, `appriseAdvanced`, `appriseTag`, `appriseTagHelp`, `appriseTagInvalid`, `appriseNotifyType`, `appriseNotifyTypeInfo|Success|Warning|Failure`, `appriseFormat`, `appriseFormatText|Markdown|Html`, `appriseDefaultOption`, `appriseBasicAuthUsername`, `appriseBasicAuthPassword`, `appriseBasicAuthPasswordPlaceholder`, `appriseBasicAuthHelp`, `appriseBasicAuthStored`, `appriseBasicAuthClear`, `appriseBasicAuthReenterHint`, `appriseBasicAuthReenterError`, `appriseBasicAuthPairError`, `appriseBasicAuthInvalid`, `appriseTemplateHelp`, `appriseDetailedSameAsMinimal`. All 28 locales (English text where untranslated, existing practice). `frontend/src/__tests__/appriseLocales.test.ts` mirrors `pingletLocales.test.ts` and also lists the shared `providerBaseUrlPrivateNetworkOff`.

There is **no** `appriseBaseUrlPrivateNetworkOff`: the shared `providerBaseUrlPrivateNetworkOff` comes from Commit 3 (§3.4.2). `appriseBaseUrlInvalid` is its own key because `pingletBaseUrlInvalid` names `pinglet.dev` and the blank-means-default rule, which do not apply to Apprise.

---

## 5. Security Considerations

| Concern | Mitigation |
| --- | --- |
| Secret storage | Basic Auth goes through `sealProviderToken` (ciphertext with a key configured); `BeforeSave` fails closed on an unsealed in-memory token; key rotation covers it |
| Secret exposure | `Token json:"-"`; only `has_token` returned; credentials travel only in `token`, so the type-agnostic `TOKEN_WRITE_ONLY` guard on `/test` and `/preview` covers them; `presentProvider` overwrites `apprise` with the stored view. Unit test: marshalled response contains neither username nor password. Playwright: GET body and DOM never contain them |
| Credentials sent to a new destination | Origin-change re-entry rule (§3.3), with server and browser using the same canonical origin |
| Config key as a capability | Never logged; redacted for non-admins (`apprise`, `url`, `service_config`); docs advise turning on Apprise auth. Not write-only, because admins must see and edit it |
| Cleartext Basic Auth | HTTPS required for public addresses under every production policy. Plain HTTP is possible in production **only** to RFC 1918/ULA/CGNAT addresses and only after an admin turns on the audited private-network setting (#2366), with the private-only dial guard re-checking at connect time. A scheme downgrade forces re-entry. Form help and docs say credentials over `http://` cross the LAN unencrypted |
| SSRF (Base URL) | Checked at save (`validateAppriseBaseURLFunc` → `validateNotifyDestination` under `addressPolicyFor("apprise")`) and on every send (wrapper validator + `SafeHTTPClient` dial checks + reserved-port guard). Userinfo, query, fragment rejected. Marking Apprise `SelfHostedServer` widens its reach to private ranges only when the admin-only, audited, default-off setting is on, the same trust decision already made for Gotify, Ntfy, webhook and Pinglet. Loopback, link-local and metadata stay blocked. The Base URL is admin-entered only |
| SSRF and data exfiltration through the payload (`attach`, `urls`) | Charon never sets the Hermes `urls` config key. A custom template's output is checked against the key allowlist `{body, title, type, format, tag}` **on every send, with the real message** (§3.4.5), in addition to the save-time check. Whether a send is checked is decided by `hermesUsesCustomTemplate`, a line-for-line mirror of Hermes's own template choice (any selector other than `minimal`/`detailed` with a non-empty template), with a normalised type lookup; a drift test pins the mirror against the real Hermes sender. So every send whose payload Hermes builds from a custom template is checked, whatever the row's stored selector and whether or not it came through the save path (backup, database edit). A conditional template, unescaped interpolation or odd selector that produces `attach`, `urls` or any other key is refused before any request leaves Charon. The save path's selector rule (§3.3) is defense in depth only. Built-in templates are fixed Hermes constants that render only `body`/`title` (drift guard). Hermes itself does not check this in stateful mode (`styxworks/hermes#132`, not relied on). Residual: allowed keys can still be set from event text by a template that skips `toJSON` (R11). Destinations behind the Apprise server are that server's responsibility |
| Log redaction | Name only. Test captures logs during a failed send (401 from httptest) and during a guard refusal, and asserts no username, password, `Basic` auth header, config key, template text or rendered payload |
| Error echo | Hermes enum errors echo values; Charon returns fixed messages. `ErrCustomTemplatePayloadRefused` never wraps the underlying render or validation error |
| Header injection | No control characters in credentials; `net/http` rejects bad header values |
| Redirects | Existing policy: redirects default to 0. If a redirect is ever followed, Go's `net/http` drops `Authorization` only when the **host** changes; a same-host `https`→`http` redirect keeps it. With redirects at 0 this does not arise today; any future change that enables redirects for Apprise must drop `Authorization` on a scheme change too. Pinglet's redirect test is extended to the Apprise sender |
| Authorisation | Create, update, delete, test, preview stay admin-only. The private-network setting stays admin-only to write. Custom templates are admin-authored only |
| **GORM security scan** | **Required**: `backend/internal/models/**` changes (new `Apprise` field) and `UpdateProvider` gains the clear-credential `updates` keys. `./scripts/scan-gorm-security.sh --check` must report zero CRITICAL/HIGH (Commit 4 gate and QA) |
| Commit scope | Not a fix to released code: `feat(notifications):`, never `(security)`. The send-time guard is part of the new feature's design; no shipped version is affected |

---

## 6. Test Plan

All commands run in the **foreground** and block until done (`CLAUDE.md` Execution Discipline). Dev agents run scoped tests only; QA runs the full DoD once.

### 6.1 Backend (`go test ./internal/services/... ./internal/api/handlers/... ./internal/models/...`)

| File | Cases |
| --- | --- |
| `handlers/notification_provider_handler_test.go` | **Commit 2:** `invalid json payload` on a webhook, gotify and ntfy row → `PROVIDER_TEST_FAILED` (not the Pinglet message); on a pinglet row → Pinglet message; `ErrPrivateDestinationDisabled` and `ErrProviderCredentialUnreadable` still win for every type. **Commit 4:** Apprise create/update happy path, `has_token`, no secret in body; 400 with `field` (including the private-network message on `apprise.base_url`); non-admin redacts `apprise`/`url`/`service_config`; `apprise` ignored for Discord; `clear_basic_auth` never echoed. **Commit 5:** every Hermes Apprise message in §2.2 → `PROVIDER_TEST_VALIDATION_FAILED` with the Apprise message; wrapped `ErrCustomTemplatePayloadRefused` → `PROVIDER_TEST_VALIDATION_FAILED` with the template message; `failed to send apprise notification: provider returned status 401` → AUTH_REJECTED; 404 and 424 → Apprise messages; 404 on a Gotify row keeps the generic message; DNS failure → DNS_FAILED; wrapped `ErrPrivateDestinationDisabled` on an Apprise row → `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` |
| `handlers/notification_coverage_test.go`, `notification_provider_pinglet_classify_test.go`, `notification_provider_private_destination_test.go` | **Commit 2:** argument added at every call (15, 3 and 1 calls); inputs and expected answers unchanged |
| `services/notification_provider_types_test.go` | Commit 3: `TypedSettings`/`NativeDetailedTemplate` true for pinglet only, false for the rest; `TestNotificationProviderTypes_PinsCurrentPolicy` unchanged otherwise. Commit 4: apprise row (allowlist, token, JSON templates, flag default true, flag off → not dispatchable, `SelfHostedServer` true, both new fields true); `TestSupportedNotificationProviderTypes_ListsTenSortedTypes` becomes `…ListsElevenSortedTypes` with `apprise`. Consistency: `SupportedNotificationProviderTypes()` ⊆ `notify.RegisteredTypes()` |
| `services/notify_address_policy_test.go` | **Commit 4:** `TestProviderTypeSelfHostedServerFlag` positive list becomes `{"gotify", "ntfy", "webhook", "pinglet", "apprise"}` (negative list unchanged). **Commit 5:** `newNotifyTransportWrapper` call updated for the profile argument |
| `services/notify_private_destinations_test.go` | **Commit 4:** `TestAddressPolicyFor_SettingCountsOnlyForSelfHostedTypes` positive list gains `"apprise"` (setting on → `privateNetworks` true). **Commit 5:** `TestProviderDestinationURL` gains Apprise rows (stored `base_url` returned, not the display URL; corrupt config → `false`); a `TestTestProviderViaNotify_…` case for an Apprise row on `https://192.168.1.5` with the setting off → `ErrPrivateDestinationDisabled`, nothing sent |
| `services/notify_typed_settings_test.go` (new, Commit 3) | `normalizeProviderBaseURL` (moved Pinglet cases plus a custom field name; private address with policy off → `privateDestinationDisabledMessage`; private http with `privateNetworks` → accepted; public http with `privateNetworks` → "could not be resolved or is not allowed", not the private message; link-local with `privateNetworks` → refused), `normalizeConfiguredEnum`, `payloadEnumValid`, `urlOrigin` over every row of `testdata/url_origin_vectors.json`, `parseTypedServiceConfig`. **Commit 4 adds** a table test for `hermesUsesCustomTemplate`: selectors `minimal`, `detailed`, `" Minimal "`, `"DETAILED"` → false for any template; `custom`, `""`, `"bogus"`, `" Custom "` → true with `"{}"`, false with `""`, true with `"   "` |
| `services/notify_pinglet_test.go` | **Unmodified in Commit 3** (proves no behaviour change) |
| `services/notify_pinglet_private_test.go` | Commit 3: identifier rename only (`pingletPrivateDisabledMessage` → `privateDestinationDisabledMessage`); inputs and assertions unchanged |
| `services/notify_apprise_test.go` (new, Commit 4) | `validateAppriseBaseURLFunc` stubbed except named IP-literal cases. `normalizeAppriseSettings`: valid; base URL empty, userinfo, query, fragment, `http` under the strict policy / env policy / private policy, trailing slash, stub error; config key empty, 129 chars, `a b`, `a.b`, `a/b`, `A_b-9`; tag 257 chars, control char, `dev, qa` kept verbatim; notify_type/format `"WARNING"` → `warning`, bad values. `appriseDisplayURL` (escaping). `parseAppriseBasicAuth`: `""`, `u:p`, `u:p:q` → password `p:q`, `:p`, `u:`, no colon, control chars, length limits, `u :p`, `u: p`. `validateApprisePayload`: missing body, non-string body, `"type":"failure"` ok, `"type":"Failure"` rejected, `urls` key rejected, `attach` rejected, escaped key `"\u0075rls"` rejected, `Attach` (other case) rejected, unknown key `x` rejected, `tag` allowed. `validateCustomProviderTemplate` for Apprise (via `validateAppriseTemplate`): `custom` with `""` or `"   "` config → `config` "required" error; `urls` → error; a conditional `attach` that only renders when `EventType != "preview"` **passes** (documents that the save check is not the enforcement point; the send-time tests below cover it). **Selector cases (B1-R):** `template: ""` with an `attach`-injecting config (`{"body": {{toJSON .Message}}, "attach": "http://127.0.0.1:1/x"}`) → canonicalised to `custom`, then rejected by the mirrored check with the allowlist message on `config`; `template: ""` with no config → stored `minimal`; `template: " Custom "` with the same `attach` config → rejected (mirrored check, not an exact match); `template: " Custom "` with a valid template → accepted, stored `custom`; `template: "bogus"` → `field: "template"` error; `template: "DETAILED"` → stored `detailed`. A Pinglet row with `template: "bogus"` still passes untouched (non-Apprise paths unchanged, F9) |
| `services/notify_apprise_private_test.go` (new, Commit 4, mirrors `notify_pinglet_private_test.go`, real validator, IP literals so no DNS) | Setting off: `https://192.168.1.5`, `http://192.168.1.5:8000`, `http://[fd00::1]:8000` → `apprise.base_url` with `privateDestinationDisabledMessage`. Setting on: `http://192.168.1.5:8000/` accepted and stored without the slash. Setting on: `http://1.1.1.1` refused, not the private message. Setting off: `http://1.1.1.1` keeps the structural HTTPS message. Setting on: `https://169.254.1.2` refused, not the private message. Through the service: `CreateProvider` with the setting stored on accepts `http://192.168.1.5:8000`; with it off returns the private message (proves `addressPolicyFor("apprise")` is wired) |
| `services/notification_service_test.go` (Commit 4) | Create: settings stored, URL derived, client URL ignored, no token → `has_token` false, token sealed, nil `Apprise` → `apprise` error. Update: empty token keeps credentials on same origin; config key or tag change keeps them; `https://a:443` → `https://a` with stored creds and no token → ok (same origin); origin change with stored creds and no token → `field: token`; origin change with no stored creds → ok; scheme change https→http on the same private host (setting on) → `token` error; new creds + new origin → ok; `clear_basic_auth` → token columns empty, `has_token` false; clear + token → error; corrupt stored config with creds → `token` error. Selector through the service (B1-R): `CreateProvider` and `UpdateProvider` with `template: ""` plus an `attach`-injecting config → `config` allowlist error, nothing written (the update case matters because `BeforeCreate` does not run on `Updates`); `UpdateProvider` with `template: "Custom"` stores `custom`. Regressions: Web Push and Pinglet `service_config` untouched by Apprise paths |
| `services/notify_template_guard_test.go` (new, Commit 5, the B1 tests) | With a counting `httptest.Server` behind a real wrapper (`notifyTestExactAllow` = `127.0.0.1`) and `buildNotifySender` for an Apprise row: (1) **conditional injection**: `{ {{if ne .EventType "preview"}}"attach": "http://127.0.0.1:1/x", {{end}}"body": {{toJSON .Message}} }` passes `validateCustomProviderTemplate`, then a send with `EventType: "security_waf"` returns `ErrCustomTemplatePayloadRefused` and the server receives **zero** requests; the same template with `EventType: "preview"` sends normally. (2) **unescaped interpolation**: template `{"body": "{{.Message}}"}` with `Message: "x\", \"attach\": \"http://127.0.0.1:1/x"` → refused, zero requests; with an ordinary message → sent. (3) Same injection producing `urls` → refused. (4) Template that renders no `body` for one event type → refused. (5) Allowed template using `toJSON` with hostile message text (quotes, braces) → sent, and the captured body has only allowed keys. (6) Built-in `minimal`/`detailed` and blank custom template on a `custom` row → no guard applied, sent. (7) A Gotify or webhook row with a custom template is not wrapped (unchanged behaviour). (8) Guard render equals Hermes's render: for a template using `.Time`, the captured body's time equals the guard's render (same normalised message). (9) Test send through `testProviderViaNotify` with a template that injects only when `EventType == "test"` → `ErrCustomTemplatePayloadRefused`, zero requests. (10) The returned error does not contain template text, message text or the injected URL. **Selector cases (B1-R), each on a `models.NotificationProvider` value built directly in the test and never passed through `CreateProvider`/`UpdateProvider` or a GORM create (whose `BeforeCreate` would rewrite a blank selector), so the save path never runs:** (11) `template: ""`, (12) `template: "bogus"`, (13) `template: " Custom "`, each with the config `{"body": {{toJSON .Message}}, "attach": "http://127.0.0.1:1/x"}` → `ErrCustomTemplatePayloadRefused`, server receives **zero** requests, for both an event send and a test send. (14) `template: ""` with a whitespace-only config `"   "` → refused, zero requests (fails closed; the test send answers the template message, not the Apprise settings message). (15) **Selector drift test:** for each selector in `{"minimal", "detailed", "custom", "", "bogus", " Custom ", "MINIMAL"}` and each config in `{"", "   ", "{\"body\":\"custom-marker\"}"}`, build the **unwrapped** Hermes apprise sender with `notify.New` and send to the counting server; assert that the captured body is the custom render exactly when `hermesUsesCustomTemplate(selector, config)` is true. The `"   "` column pins the helper's `customTemplate != ""` half, not just the selector half: Hermes's own check is also an exact, non-trimmed emptiness test (`if custom == ""`), so a whitespace-only config is "present" to Hermes too — the drift test would catch a future Hermes version that trimmed before that check, not just one that changed the selector switch. (16) Type lookup: a row stored with `Type: "Apprise"` and an `attach`-injecting custom template is wrapped and refused (normalised lookup) |
| `services/notify_provider_adapter_test.go` (Commit 5) | `providerConfigMap` keys for Apprise, no `urls` key, Basic Auth split, empty token → no auth keys, corrupt config/credential → error. `resolveTemplateFields("detailed")` passes through for Apprise. `registryTypeForProvider("apprise") == "apprise"`. End to end via `buildNotifySender` + a real wrapper + `httptest.Server` (`notifyTestExactAllow` set to `127.0.0.1`, as the #2366 tests do): path `/notify/charon`, `Authorization: Basic …` present only with creds, body for minimal, detailed, custom, defaults vs template override, tag. Dispatch ignores the `url` column |
| `services/notify_client_adapter_test.go` (Commit 5) | D2: `notifyTransportProfileFor("apprise")` is 30 s / 1 attempt, every other type 10 s / 3; `notifyClientFactoryFor(policy, nil, 30*time.Second)` returns a client with `Timeout == 30s` under both the strict and the private policy (the latter covers the private-only plain-HTTP client); a wrapper built from `wrapperFor("apprise")` does one attempt on 503 (server counts requests) while `wrapperFor("gotify")` does three. Redirect from `127.0.0.1` to `localhost` drops `Authorization` for Apprise. Existing callers updated for the new signatures; their assertions unchanged |
| Other transport test callers (Commit 5) | `notify_send_e2e_test.go`, `notify_private_policy_test.go`, `notify_reserved_guard_test.go`, `outbound_policy_wiring_test.go`, `notify_pinglet_dispatch_test.go`, `outbound_policy_refusals_test.go`: signature updates only |
| `services/notification_service_template_test.go` (Commit 5) | Apprise preview drift guard (§3.4.7), compared against the real Hermes built-in, never `APPRISE_TEMPLATE_PRESETS`; preview ignores `ServiceConfig`; preview of a custom template with `attach` → validation error, also with `template: ""` (preview picks the template with `hermesUsesCustomTemplate`) |
| `services/security_event_notifier_test.go` (Commit 5) | Apprise subscribed to WAF → summary true, event reaches httptest; flag off → not sent; an Apprise custom template that injects `attach` only for security events → nothing reaches httptest |
| log-capture test (new or `notification_service_send_context_test.go`, Commit 5) | Failed Apprise send (401) and a guard refusal log no username, password, `Basic` auth prefix, config key, template text or injected URL |
| `models/notification_provider_test.go` (Commit 4) | `Apprise` is `gorm:"-"`, JSON tag `apprise` |

**Live smoke test (merge gate, not CI):** `backend/internal/services/apprise_live_test.go`, build tag `//go:build apprise_live`, reading `APPRISE_BASE_URL`, `APPRISE_CONFIG_KEY`, optional `APPRISE_USER`/`APPRISE_PASSWORD`/`APPRISE_TAG`, and `APPRISE_ALLOW_PRIVATE=true` to build the wrapper with the private policy (`resolveNotifyAddressPolicy(resolveNotifyAllowHTTP(), true, true)`) for a LAN address. It sends minimal, custom with `type`, and a tag case through `buildNotifySender` and `newNotifyTransportWrapper(…, appriseTransportProfile)`. Gate: `go vet -tags apprise_live ./internal/services/`.

### 6.2 Frontend (`npx vitest run <files>`)

| File | Cases |
| --- | --- |
| `src/api/__tests__/notificationProviderMeta.test.ts` | `dedicatedFields` for pinglet (Commit 3) and apprise (Commit 6); Apprise entry has no `tokenLabelKey`/`tokenPlaceholderKey` |
| `src/api/__tests__/notifications.test.ts` | Sanitizer keeps `apprise` and `token`, drops `url` for Apprise; drops `apprise` for Discord |
| `src/components/notifications/__tests__/providerUrl.test.ts` (new, Commit 3) | `effectiveOrigin` over every row of `backend/internal/services/testdata/url_origin_vectors.json` (read with `fs` relative to the repo root, so Go and TS assert the same table; if the Vitest environment cannot read outside `frontend/`, the fallback is a verbatim copy of the rows with a comment naming the Go fixture, and Supervisor is told); `isPlainHttpUrl`; `isHttpUrl` with and without `allowPrivateHttp` |
| `src/components/notifications/__tests__/PingletProviderFields.test.tsx` | Commit 3: the one expected key string becomes `notificationProviders.providerBaseUrlPrivateNetworkOff`; nothing else changes |
| `src/__tests__/pingletLocales.test.ts` | Commit 3: key list gains `providerBaseUrlPrivateNetworkOff` |
| `src/components/notifications/__tests__/appriseSettings.test.ts` (new) | Every validator, including `isValidAppriseBaseUrl` with `allowPrivateHttp` false (http refused) and true (http accepted), blank refused; `packAppriseBasicAuth` (both blank → `""`, `u`/`p:q` → `u:p:q`) |
| `src/components/notifications/__tests__/AppriseProviderFields.test.tsx` (new) | Required fields; Advanced closed; key/tag/URL errors; `http://192.168.1.20:8000` with the network-settings query mocked off → `providerBaseUrlPrivateNetworkOff`, mocked on → valid; pair error; stored hint; Remove disables inputs and sets the flag; origin change (including https→http) shows the re-enter hint and requires creds; `https://a` → `https://a:443` does **not** show the re-enter hint |
| `src/pages/__tests__/Notifications.apprise.test.tsx` (new, shape of `Notifications.pinglet.test.tsx`) | Choosing Apprise hides URL/token blocks; submit payload (`apprise`, packed `token`, no `apprise_auth`, no `url`); edit prefill; preview carries `apprise`; custom-template help mentions `toJSON`; switching to Discord clears it |
| `src/pages/__tests__/Notifications.roles.test.tsx` | Non-admin row for Apprise |
| `src/__tests__/appriseLocales.test.ts` (new) | All 28 locales have every key, including the shared `providerBaseUrlPrivateNetworkOff` |

### 6.3 Playwright (`--project=firefox` only)

`tests/settings/apprise-notification-provider.spec.ts` (new, modelled on `pinglet-notification-provider.spec.ts`, `page.route` mocks, `test.describe.configure({ mode: 'serial' })` as in `notifications-private-destinations.spec.ts`):

- Form: Apprise option; intro text; base URL and config key visible; generic URL and token blocks hidden; Advanced closed, opening it shows tag, type, format, username, password.
- CRUD: create (body `type=apprise`, `apprise{…}`, `token="user:pass"`, no `url`); create without auth (no `token`); edit keeping creds (no `token`); edit changing base URL with stored creds requires creds; remove creds (`clear_basic_auth: true`, no `token`); test; delete.
- Private network: with `GET /api/v1/notifications/settings/network` mocked to `{"allow_private_destinations": false}`, `http://192.168.1.20:8000` shows the private-network inline error and blocks submit; mocked to `true`, the same URL submits. A mocked test-send answer `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` shows its message.
- Templates: a mocked test-send answer `PROVIDER_TEST_VALIDATION_FAILED` with the template message shows it; the custom-template help text mentions `toJSON`.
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
13. **Send-time template guard:** save a custom template that adds `"attach": "http://<receiver-host>/canary"` only when `.EventType` is `"test"`. It saves. A test send answers `PROVIDER_TEST_VALIDATION_FAILED` with the template message, the Apprise server logs no request, and the canary URL is never fetched. The Charon log line names only the provider.

---

## 7. Documentation Updates (Commit 8)

| File | Change |
| --- | --- |
| `docs/features/notifications.md` | Apprise in "Supported Services"; new `### Apprise` after Pinglet: "Apprise is not built into Charon; you need your own Apprise API server", setup steps, what lives on the Apprise server vs. in Charon (§1.1 table), tag syntax, Basic Auth (and that it is unencrypted over `http://`), the config key acting like a password when auth is off, reachability (point to the existing "Notification Servers on Your Own Network" section in that same file for LAN/Docker servers), troubleshooting for 401, 404, 424, the private-network refusal and the template refusal, downgrade note, kill-switch note. **Templates subsection:** `body` required; only `body`, `title`, `type`, `format`, `tag` allowed; **every inserted value must use `toJSON`**, with a right/wrong example (`"body": {{toJSON .Message}}` vs `"body": "{{.Message}}"`), and a plain sentence that Charon checks each message before sending and refuses a send whose template produces anything else. Add "a self-hosted Apprise server" to the provider list in the "Notification Servers on Your Own Network" section. **"Planned Provider Expansion" (~line 498):** reword so it tells users that a service Charon does not support directly can usually be reached through their own Apprise server (link to the new section), keeping the sentence that more providers may come later |
| `docs/features.md` (~line 423) | Add Apprise to the provider sentence, phrased as "your own Apprise server" |
| `ARCHITECTURE.md` | Lines 134 and 388: Hermes `v0.5.0` → `v0.6.0` (F8, stale since #2367). Line 388: "all nine provider types" → "all ten" with Apprise in the list; replace "remains independently hardcoded and is not derived from the registry" with "is derived from Charon's own provider-type table (`notificationProviderTypes` via `lookupProviderType`), not from the Hermes registry" (N6). Apprise in the provider lists (134, 388, 2389), the blank-import list (388) and the self-hosted types that the private-network setting covers (~1118). Typed-settings types (`TypedSettings`), Apprise's credential packing, the send-time custom-template guard (`notify_template_guard.go`), and the Apprise transport profile (if D2) |
| `docs/issues/apprise-notification-provider-manual-testing.md` (new) | §6.4 checklist plus UI checks |
| `docs-site/zensical.toml` | No nav change. Verify with `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict` |
| `README.md` | Only if it lists providers |

---

## 8. Implementation Plan (phases)

1. **Phase 1, Playwright specs** (Commit 1, `test.fixme`).
2. **Phase 2, Backend** (Commits 2-5): F4 fix, typed-settings refactor (incl. the shared private-network save diagnosis and `urlOrigin`), persistence and API (incl. `SelfHostedServer: true`), dispatch, send-time template guard, preview and transport profile.
3. **Phase 3, Frontend** (Commit 3 frontend part, Commit 6).
4. **Phase 4, Integration and testing** (Commit 7 + live smoke test + QA DoD: GORM scan, patch coverage, CodeQL, Trivy, `make lint-backend`, coverage ≥ 85%).
5. **Phase 5, Docs** (Commit 8).

No dependency phase: Hermes `v0.6.0` is already on `development` (#2367).

Complexity: F4 fix **S**, refactor **M**, persistence/API **M** (three-state credential handling is the subtle part), dispatch/guard/preview/transport profile **M**, frontend **M**, i18n **S**, E2E **M**, docs **S**. Overall **M/L**, 8 commits.

---

## 9. Commit Slicing Strategy

**Decision: one PR (`feat/apprise-provider` → `development`) with ordered logical commits.** Each commit builds and passes its own gate. The PR merges only when the feature is complete and the live smoke test has passed.

| # | Commit message | Scope / files | Depends on | Validation gate |
| --- | --- | --- | --- | --- |
| 1 | `test(e2e): add Apprise notification provider specs as fixme` | `tests/settings/apprise-notification-provider.spec.ts` (all `test.fixme`, including the private-network and template cases); Apprise scenario in `tests/settings/notifications-payload.spec.ts` as `test.fixme` | none | `npx playwright test <both> --project=firefox --list` lists them; a run shows them skipped, the rest passing |
| 2 | `fix(notifications): classify provider test failures by provider type` | §3.4.1 (F4): `backend/internal/api/handlers/notification_provider_handler.go` (`classifyProviderTestFailure(providerType, err)`, `providerSettingsErrorRules`, `isPingletSettingsError` deleted, both callers in `Test`); call sites in `notification_coverage_test.go` (15), `notification_provider_pinglet_classify_test.go` (3), `notification_provider_private_destination_test.go` (1); new cases in `notification_provider_handler_test.go` | none | Scoped `go test ./internal/api/handlers/...` |
| 3 | `refactor(notifications): share typed provider settings helpers` | §3.4.2. Backend: `notify_typed_settings.go` (+`notify_typed_settings_test.go`) incl. `normalizeProviderBaseURL(raw, policy, field, validate)`, `privateDestinationDisabledMessage`, `urlOrigin`; `testdata/url_origin_vectors.json`; `notify_pinglet.go` (helpers moved out); `notification_provider_types.go` (+test) `TypedSettings`/`NativeDetailedTemplate`; `notification_service.go` (`UpdateProvider` via helper); `notify_provider_adapter.go` (`resolveTemplateFields` via helper); `notify_pinglet_private_test.go` (one identifier); handler `toModel`/`presentProvider` tidy. Frontend: `notificationProviderMeta.ts` (+test) `dedicatedFields`; `providerUrl.ts` (+`providerUrl.test.ts`); `pingletSettings.ts` (thin wrappers); `Notifications.tsx` (`providerHasDedicatedFields`); `PingletProviderFields.tsx` and its test (shared i18n key); 28 locale files (`providerBaseUrlPrivateNetworkOff` added, `pingletBaseUrlPrivateNetworkOff` removed); `pingletLocales.test.ts`. **No behaviour change: `notify_pinglet_test.go` and `Notifications.pinglet.test.tsx` are unmodified; `PingletProviderFields.test.tsx` changes one expected key string; the Pinglet text users see is identical** | 2 | Scoped `go test ./internal/services/... ./internal/api/handlers/...`; `npx vitest run src/api src/components/notifications src/pages/__tests__/Notifications*.test.tsx src/__tests__/pingletLocales.test.ts`; `npm run type-check` |
| 4 | `feat(notifications): store and validate Apprise provider settings` | §3.4.3: `models/notification_provider.go` (`AppriseSettings`, `Apprise`) (+test); `services/notify_apprise.go` (+`notify_apprise_test.go`); `notify_apprise_private_test.go`; table entry **with `SelfHostedServer: true`** + flag (`notification_feature_flags.go`) + blank import (`notify_providers_import.go`); `notification_provider_types_test.go`, `notify_address_policy_test.go` and `notify_private_destinations_test.go` lists gain `apprise`; `notification_service.go` Create/Update branches incl. three-state credential, using `s.addressPolicyFor(appriseProviderType)`, and the Apprise dispatch in `validateCustomProviderTemplate` to `validateAppriseTemplate` (selector canonicalisation, mirrored payload check); `notify_typed_settings.go` gains `hermesUsesCustomTemplate` (+ its table test in `notify_typed_settings_test.go`); `notification_service_test.go`; handler request field, redaction, view (+tests) | 3 | Scoped `go test` (services, handlers, models); `./scripts/scan-gorm-security.sh --check` |
| 5 | `feat(notifications): dispatch Apprise notifications through Hermes` | §3.4.4-§3.4.7. **Source** (all under `backend/internal/`): `services/notify_provider_adapter.go` (`providerConfigMap` and `providerDestinationURL` Apprise cases; `buildNotifySender` wraps with the guard, gated by `hermesUsesCustomTemplate` and a `normalizeProviderType` lookup; `resolveTemplateFields` doc comment points at the helper); `services/notify_template_guard.go` (new: `ErrCustomTemplatePayloadRefused`, `sendTimeTemplateValidators`, `guardedTemplateSender`); `services/notify_typed_settings.go` (`hermesUsesCustomTemplate` reused unchanged from Commit 4; gains `previewMessageFor`, extracted from `renderPingletPreview` in `services/notify_pinglet.go`, which now calls it); `services/notify_client_adapter.go` (transport profile, D2: `notifyTransportProfile`, `notifyTransportProfileFor`, `newNotifyTransportWrapper`, `notifyClientFactoryFor` and `notifyClientOptions` timeout, both timeout sites); `services/notification_service.go` (`wrapperFor` passes the profile; `RenderTemplate` routes Apprise to `renderApprisePreview`); `services/notify_apprise.go` (`renderApprisePreview`, `apprisePreviewTemplate`); `api/handlers/notification_provider_handler.go` (Apprise classification rule, `ErrCustomTemplatePayloadRefused` mapping, `providerStatusMessages`). **Tests:** `services/notify_template_guard_test.go` (new, cases 1-16); `services/notify_provider_adapter_test.go` (config map, detailed passthrough live since Commit 4, end-to-end body); `services/notify_client_adapter_test.go` (profile, redirect); `services/notification_service_template_test.go` (preview + drift guard); `services/security_event_notifier_test.go`; `services/notify_private_destinations_test.go` (`providerDestinationURL`, test-send diagnosis); `services/notification_service_send_context_test.go` (log capture); `services/notify_address_policy_test.go` (wrapper signature); the other transport test callers from §3.4.4 (`notify_send_e2e_test.go`, `notify_private_policy_test.go`, `notify_reserved_guard_test.go`, `outbound_policy_wiring_test.go`, `notify_pinglet_dispatch_test.go`, `outbound_policy_refusals_test.go`); `api/handlers/notification_provider_handler_test.go`; `services/apprise_live_test.go` (new, build tag `apprise_live`) | 4 | Scoped `go test ./internal/services/... ./internal/api/handlers/...`; `go vet -tags apprise_live ./internal/services/` |
| 6 | `feat(notifications): add Apprise provider form` | `api/notifications.ts`, `notificationProviderMeta.ts`, `appriseSettings.ts` (+test), `AppriseProviderFields.tsx` (+test, reads `useNotificationNetworkSettings`), `Notifications.tsx` (incl. the `toJSON` template help), 28 locales, `appriseLocales.test.ts`, page/roles tests | 4 (API contract) | `npx vitest run <touched tests>`; `npm run type-check`; `npm run build` |
| 7 | `test(e2e): enable Apprise notification provider specs` | Remove `test.fixme`, align selectors | 5, 6 | `npx playwright test tests/settings/apprise-notification-provider.spec.ts tests/settings/notifications-payload.spec.ts --project=firefox`, zero skipped |
| 8 | `docs: document the Apprise notification provider` | §7 (incl. F8 Hermes version, N6 `ARCHITECTURE.md` corrections, N7 "Planned Provider Expansion", the `toJSON` rule) | 7 | `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict` |

**Before merge (no commit):** §6.4 smoke test, recorded by `qa-security` in `docs/reports/qa_report.md`. Code changes it calls for land as extra `fix(notifications): …` commits in this PR, with tests.

**Rollback and contingency (whole PR):**

- No schema change, so reverting the merge commit is clean. Apprise rows behave as described in §3.4.8 (reconciled rows stop sending and resume on re-apply; never-reconciled rows stay disabled). The private-network setting and its behaviour for the other four self-hosted types are unaffected by a revert. Reverting also reverts the F4 fix (Commit 2), which only restores the old misleading message.
- Kill switch without redeploy: `POST /api/v1/settings {"key":"feature.notifications.service.apprise.enabled","value":"false"}` (admin) or a settings-table edit. No UI (#2333).
- If the smoke test shows a Hermes bug, the PR waits for a Hermes patch (`v0.6.x`), which lands as its own `deps:` bump on `development` (Renovate or by hand) before this PR merges. No workarounds in Charon. (The send-time template guard is not a workaround: it is Charon's own enforcement of a Charon rule and stays whatever Hermes does, §3.4.5.)
- Commits 2 (F4 fix) and 3 (pure refactor) stand alone; they could be cherry-picked only on the user's explicit call. Default stays one PR.

Commit messages and the PR description contain no session IDs or `claude.ai/code/session_…` links.

---

## 10. Priorities & Ordering

This is our own feature work (user-requested, not a user-submitted issue). No critical or high finding in **shipped** code, so nothing preempts it. Per `CLAUDE.md`, bug fixes go before the `feat` commits (F4 is Commit 2, ahead of the refactor and the feature); out-of-scope findings are filed as issues, not rolled in.

B1 from Supervisor's Rev 2 review (custom-template allowlist checked only at save) is a flaw in this feature's own design, not in released code. No shipped Charon version has an Apprise provider, so nothing is exposed today and no separate fix PR applies. It is fixed in the design here (§3.4.5, Commit 5) and must be in place before the feature merges. B1-R from the Rev 3 re-review (the guard's on/off condition narrower than Hermes's template choice) is the same flaw one level deeper and is handled the same way: fixed in this design (`hermesUsesCustomTemplate`, Commits 4 and 5), no separate PR.

| ID | Finding | Severity | Disposition |
| --- | --- | --- | --- |
| F1 | `docs/features/notifications.md:119` told users to target a LAN IP or Docker hostname, both blocked | Low (docs bug) | **Resolved by PR #2366** (merged to `development` 2026-12-21): line 119 now says these are blocked by default and links to the new switch. Nothing left for this PR |
| F2 | Notification destinations on RFC 1918 / Docker networks could not be reached in production. Blocked the common self-hosted Apprise, Gotify and Ntfy setups (#2360) | Medium (usability) | **Resolved by PR #2366**, merged to `development` 2026-12-21 (`0de4b38fd`), closing #2360. This PR plugs Apprise into it (`SelfHostedServer: true`, Commit 4) |
| F3 | Optional credentials (Gotify, Ntfy tokens) can never be removed once saved: empty means "keep" and no clear path exists | Low | **Filed: `StyxWorks/charon#2368`.** Apprise gets a scoped `clear_basic_auth` here because its credentials are optional by design (D6); the issue can generalise it |
| F4 | `classifyProviderTestFailure` gives any `invalid json payload` error the Pinglet message regardless of provider type (`isPingletSettingsError` matches it for every type) | Low | **In this PR, Commit 2**, its own `fix(notifications):` commit ahead of the refactor that builds on it |
| F5 | Hermes `docs/providers/apprise.md` and the `Config.Tag` doc comment give the tag example `"devops and not urgent"`, which is not Apprise syntax (comma = OR, space = AND) | Low | **Filed: `styxworks/hermes#131`** |
| F6 | Hermes `providers/apprise` exports no validator or preview helper, so Charon mirrors its rules and template (as Pinglet does, Pinglet spec F5). Related: in stateful mode Hermes never inspects a rendered payload for `urls`/`attach` (the B1 gap, §2.2) | Low (for Charon, which enforces its own allowlist) | **Filed: `styxworks/hermes#132`** (covers both, as defense-in-depth for other Hermes consumers). Charon does not depend on it |
| F7 | Hermes transport retries timeouts and 5xx, which duplicates Apprise fan-outs; there is no per-status retry control | Low | Mitigated in Charon by D2. **Filed: `styxworks/hermes#133`** ("no retry after the request was sent" option) |
| F8 | `ARCHITECTURE.md` lines 134 and 388 still say Hermes `v0.5.0`; Renovate's #2367 bumped `go.mod` only | Low (docs drift) | **In this PR, Commit 8** (a one-word fix in a file Commit 8 already edits), together with the N6 corrections on line 388 |
| F9 | Pinglet custom templates are also validated only at save with the fixed preview message (`validateCustomProviderTemplate`). A conditional or unescaped template can render a payload at send time that the save check would refuse. Hermes's Pinglet sender re-checks `priority`/`level` but forwards unknown keys. No known Pinglet key makes the server fetch a URL. **Rev 4 addition (found tracing B1-R):** Pinglet's save check is gated on the selector being exactly `custom`, while Hermes uses the custom template for any selector other than `minimal`/`detailed`. A Pinglet create with `template: ""` and a template skips the check, and `NotificationProvider.BeforeCreate` then stores the row as `custom` with the unchecked template; an update with `""` or `"bogus"` stores it as is | Low | **Filed as `StyxWorks/charon#2369`**; the Rev 4 addition is to be added to that issue by the orchestrating session. Not widened into this PR: opting Pinglet into the guard changes Pinglet send behaviour. The guard is built so Pinglet opts in with one `sendTimeTemplateValidators` entry, and its save check can switch to the same `hermesUsesCustomTemplate` helper |
| — | Feature-flags API omits provider flags | Low | Already tracked: #2333, #2137 (both open, re-checked 2026-12-22). Not widened |
| — | Preview shows a generic payload for most providers | Low | Already tracked: #2336, #2143 (both open, re-checked 2026-12-22). Apprise gets a correct preview here |

Order: Commit 1 (specs) → Commit 2 (F4 fix) → Commit 3 (refactor) → Commits 4-8 (feature incl. `hermesUsesCustomTemplate` and the save-side selector rule in Commit 4, the B1 guard in Commit 5, F8/N6 in Commit 8) → smoke test → QA → merge. F9 is already filed. Nothing is waiting on another PR: the private-network opt-in (#2366) and Hermes `v0.6.0` (#2367) are both on `development`, and no Hermes issue (#131-#133) blocks this PR.

---

## 11. Risks

| ID | Risk | Likelihood | Mitigation |
| --- | --- | --- | --- |
| R1 | Users cannot reach their LAN/Docker Apprise server and conclude Charon is broken | **Low** (was High in Rev 1) | Mitigated by the shipped opt-in (#2366), as for Gotify, Ntfy and Pinglet. With the setting off, the save error and the test-send code name the setting. Form help points to it, and the docs reachability section links to it. Residual: the admin must find and turn on one switch |
| R2 | Duplicate notifications from retried fan-outs | Medium | D2 (one attempt, 30 s, on both the HTTPS and the private plain-HTTP client); smoke step 7 |
| R3 | A typo'd key or a tag matching nothing looks like a vague failure | Medium | Apprise-specific 404/424 messages; tag help text explains blank-tag behaviour |
| R4 | Charon's mirrors drift from Hermes on a later bump (rules, built-in template, the renderer the guard reuses, or `render.SelectTemplate`, which `hermesUsesCustomTemplate` mirrors) | Medium | Drift guard and end-to-end payload tests; guard test (8) pins that the guard's render equals what Hermes sends; guard test (15) pins `hermesUsesCustomTemplate` against the unwrapped Hermes sender for every selector shape; F6 |
| R5 | Three-state credential logic clears or keeps credentials wrongly | Medium (high impact) | Table-driven service tests for every row in §3.3; E2E remove-credentials case |
| R6 | `service_config` written for a non-typed type | Low | `providerHasTypedSettings`; Web Push and Pinglet regression tests |
| R7 | Config key exposure (it acts like a password when Apprise auth is off) | Low | Admin-only fields, no logging, docs advise enabling auth |
| R8 | Downgrade/revert behaviour | Expected | As Pinglet; documented |
| R9 | Apprise's table entry lacks `SelfHostedServer: true` (or a later refactor drops it), so the opt-in silently does not apply | Low | Pinned by `TestProviderTypeSelfHostedServerFlag`, `TestAddressPolicyFor_SettingCountsOnlyForSelfHostedTypes` and the service-level `CreateProvider` case in `notify_apprise_private_test.go`; smoke step 12 |
| R10 | Basic Auth sent in clear over a LAN once plain HTTP is allowed | Medium (operator choice) | HTTP only to private addresses after an audited admin opt-in; scheme downgrade forces re-entry (D3); form help and docs say so |
| R11 | A malicious or careless custom template. An admin writes one, or is tricked into pasting one, that adds `attach`/`urls` for some events, or interpolates event text without `toJSON` so attacker-influenced text (a WAF or ACL notice) can add keys. Impact without the guard: server-side request forgery from the user's own Apprise host and forwarding of the fetched content to every destination under the key | Low (custom templates are admin-only and opt-in) | Send-time guard refuses any payload outside the allowlist, for every send and test send whose payload Hermes builds from the custom template (decided by the mirrored `hermesUsesCustomTemplate`, so an odd stored selector cannot skip it), before a request leaves Charon (§3.4.5); save-time check gives early feedback; docs and help text require `toJSON`; smoke step 13. **Residual:** a template that skips `toJSON` can still let event text set an allowed key (`tag`, `type`, `format`, `title`), which can change which of the user's own destinations receive a message but cannot make the Apprise server contact a new address |

---

## 12. Decisions

### 12.1 Settled with the user (not reopened)

- **S1.** Stateful `ConfigKey` mode only. No stateless `URLs` mode, no `urls` field, and no `urls`/`attach` from custom templates (§1.3, §3.4.5).
- **S2.** Fields: BaseURL (required, no default server), ConfigKey, Tag, NotifyType, Format.
- **S3.** Optional Basic Auth, packed as `username:password` in the sealed `token`.
- **S4.** Re-entry of stored credentials when the server address changes (comparison refined by D3).
- **S5.** No new HTTP/HTTPS or address-policy code. This still holds after #2366: marking Apprise `SelfHostedServer: true` is a table entry, not new policy code. The D2 transport profile changes timeout and retry, not address policy, and the send-time template guard checks payload keys, not addresses.
- **S6.** Flag `feature.notifications.service.apprise.enabled`, default on. Default on only makes Apprise **selectable**. Nothing is sent until an admin saves a provider with a reachable server and key, so default on is appropriate (as Ntfy, Pinglet, webhook).
- **S7.** Registry name `apprise`, with no alias.
- **S8.** Hermes `v0.6.0` bump in the foundation. Satisfied: it landed on `development` as #2367 before this branch, so the PR carries no bump commit.

Resolved by PR #2366 (no user decision needed):

- **D1, private-network reachability: RESOLVED.** Option B shipped as PR #2366 (merged to `development` 2026-12-21, closing #2360). It adds an admin-only, audited, default-off setting `notifications.allow_private_destinations` that lets only `SelfHostedServer` types reach RFC 1918 / ULA / CGNAT addresses, with plain HTTP only to those addresses. Loopback, link-local and metadata stay blocked. This spec marks Apprise `SelfHostedServer: true` (Commit 4).

### 12.2 Need the user's sign-off

The send-time custom-template guard (§3.4.5) is **not** on this list: it fixes a flaw in this feature's design (B1) and is required. D4 decides only what it enforces.

- **D2, Apprise transport.** Recommended: a per-type transport profile giving Apprise a 30 s timeout and one attempt (no retries) to avoid duplicate fan-outs. It applies to both the HTTPS client and the private plain-HTTP client (§3.4.4). Premise re-verified: every notify wrapper is still 10 s / `MaxAttempts: 3`, and `notificationSendTimeout` is still 60 s. **Trade-off, accepted:** one attempt also drops the retry for failures where the request never reached the server (connection refused, DNS failure, dial timeout), where a retry would have been safe. Hermes's retry policy cannot tell these apart today; `styxworks/hermes#133` tracks a finer control upstream. A lost notification after one failed attempt is judged better than duplicates to every destination. Alternative: keep the default profile (10 s, 3 attempts) and document the duplicate risk.
- **D3, origin vs host for re-entry.** Recommended: compare the canonical scheme+host+port (`urlOrigin`, stricter than Pinglet's `pingletEffectiveHost`) so an https→http change also asks for credentials, while an added or removed default port does not. This matters more after #2366, because plain HTTP to a private Apprise server is now a normal production setup. Alternative: host only, as Pinglet.
- **D4, custom template key allowlist** (`body`, `title`, `type`, `format`, `tag`), checked at save and enforced on every send whose payload Hermes builds from the custom template (`hermesUsesCustomTemplate`, §3.4.5). Recommended, because it keeps `urls`, `attach` and any future fetch-capable key out. Premise re-verified: Hermes `v0.6.0` neither strips nor rejects a rendered `urls`/`attach` key in stateful mode. Alternative: denylist only `urls` and `attach` (also enforced on every send), which would let any key Apprise adds later through.
- **D5, both username and password required** when Basic Auth is used. Recommended. Premise re-verified: Hermes sends the header when either is non-empty. Alternative: allow an empty username, as RFC 7617 and Hermes do.
- **D6, `clear_basic_auth`.** Recommended as an Apprise-scoped request flag now; F3 (`StyxWorks/charon#2368`) tracks generalising it. Premise re-verified: `UpdateProvider` still treats an empty token as "keep" for every type, with no clear path. Alternative: no way to remove credentials (matching Gotify/Ntfy today).
- **D7, smoke-test setup.** Recommended: a throwaway `caronc/apprise` container run by QA, attached to Charon's Docker network with the private-network setting on (§6.4). Nothing is committed to compose files. Confirm that is acceptable, since the user does not run Apprise.
