# Notifications Backlog: Implementation Spec

Date: 2026-12-22, revised 2026-12-23. Status: **Rev 4.** Adds the gated ntfy slice (PR 8), #2390 and N13, and records progress. D1 to D6 are settled (§8.2). One question is open for the user (§8.3), and nothing waits for it.

Progress: **PR 1** (#2391), **PR 2** (#2392), **PR 3** (#2395) and **PR 8** (#2401) are **merged**. **PR 4** (#2409) and **PR 10** (#2413) are **merged**. **PR 9 is in progress** on `fix/notification-engine-update`. PRs 5 to 7 have not started.
Base: researched at `ebc2238f4`. `development` has since gained Hermes v0.6.3 (#2387) and PR 1 (#2391).
Scope: 19 GitHub issues (the original 18 and #2390), 13 new notification findings, one private hardening item and the Hermes ntfy change, in **8 PRs** into `development`. Two new findings are high: N1 shipped first, N12 is in PR 3.
Previous spec: archived at `docs/plans/archive/2026-12-22_hermes-v0.6.2_spec.md`.

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the GitHub issue or PR number.

Labels: **N** = new finding (§2.3), **D** = decision settled by the user (§8.2), **R** = risk (§9).

---

## 1. Summary

| PR | Theme | Closes | Highest severity | Commits |
| --- | --- | --- | --- | --- |
| 1 (merged, #2391) | Email event alerts are never sent | N1 | **High** | 1 |
| 2 | Saving a provider: values, URL and credential checks | #2334, #2363, #2368, N3, N4, private advisory | Medium | 7 |
| 3 | Templates: what you preview and save is what is sent | #2143, #2335, #2336, #2369, N2, N5, N12 | **High** (N12) | 11 |
| 4 | Provider type switches and Send Test | #2133, #2137, #2333, #2373, #2390, N6 | Low to medium | 5 |
| 5 | Outbound delivery | #2310, #2332 (duplicate), #2362, N7 | Low | 3 |
| 6 | Notifications page polish | #2140, #2365, #2370, N8, N9, N13 | Low | 6 |
| 7 | E2E route-capture helper (tests only) | #2176 | Low | 3 |
| **8 (gated)** | ntfy: publish the way ntfy expects | Hermes #165 / PR #167 | Medium | 3 |
| **9 (gated)** | Hermes patch update with hardening (detail is private) | Private advisory | Low | To be decided |
| **10 (to be scheduled)** | Hardening (detail is private) | Private advisory | Medium | To be decided |

N10 and N11 are parts of PR 3 (§2.3). `notification_service.go` and `Notifications.tsx` are touched by several PRs, so they merge **in order, one at a time**. PR 5 is independent. Its only overlap is the test-failure classifier in `notification_provider_handler.go`, which PRs 3 and 4 also edit, so it may run beside another PR and rebase.

---

## 2. Research

### 2.1 How this was checked

Every issue was read in full and checked against the code at `ebc2238f4`. Items marked *reproduced* were run with a throwaway Go test applied through `go test -overlay`, so nothing was added to the repo. PR 8 was checked the same way against the merged Hermes commit, with a temporary modfile outside the repo.

### 2.2 The issues

None of the original 18 was fixed at the start. **#2133 is mostly fixed**, and parts of others have moved. The `security` label on #2140, #2362, #2363, #2365 and #2370 does not match their content; no commit for them uses the `(security)` scope.

| Issue | What it is | State today | Severity |
| --- | --- | --- | --- |
| #2133 | Provider type lists kept by hand in several places | **Mostly done.** The backend has one table (`services/notification_provider_types.go`) and so does the frontend (`api/notificationProviderMeta.ts`). The cited lines no longer exist. Missing: a test that keeps the two in step; each side only pins its own copy | Low |
| #2137 | `/feature-flags` reports defaults that sending does not use, and lists two keys nothing reads | Open. `feature_flags_handler.go:36-58` is unchanged. Gotify, Webhook and Telegram are reported off but send. Also, the endpoint falls back to environment variables, which sending never reads, so an env value is reported but has no effect | Low |
| #2333 | The same endpoint omits Slack, Pushover, Ntfy, Web Push, Pinglet and now **Apprise**, and `PUT` silently ignores them | Open. Same root cause and fix as #2137 | Low |
| #2140 | Event checkboxes have labels that are not linked to them | Open. All eight checkboxes except CrowdSec, plus the **Enabled** checkbox, the template selector and the template editor (`Notifications.tsx`) | Low |
| #2143 | Preview and the starter text use different variables from sending | Open, *reproduced*. `{{index .Data "HostName"}}`, which the docs recommend, fails in Preview with "index of untyped nil". The Detailed starter text cannot be saved as custom | Medium |
| #2335 | Generic starter texts do not escape values | Open, *reproduced*. With `template: custom`, a message containing a quote is **not sent** ("invalid JSON payload"). Saving gives no warning, because the check renders a fixed quote-free message. The built-in Minimal and Detailed choices are not affected; they ignore the editor text | Low to medium |
| #2336 | Preview shows one generic shape for every provider | Open for eight types. Pinglet and Apprise have their own previews with drift tests. Hermes adds `content` for Discord and `text` for Slack and Telegram, which Preview does not show | Low |
| #2176 | About 100 copies of the E2E route-capture setup | Open. `page.route` appears 120 times across ten specs | Low |
| #2310, #2332 | The safe client follows one redirect fewer than its limit | Open. `network/safeclient.go:754` still uses `len(via) >= cfg.MaxRedirects`. **Duplicates.** `update_service.go` works around it with `+1` | Low |
| #2334 | Creating a Slack provider without a webhook URL returns 500 | Open. `CreateProvider` still returns a plain error. See also N4 | Low |
| #2362 | Notifications refuse `198.18.0.0/15`, used by fake-IP DNS tools | Open. #2374 and #2384 did not touch it. `notifyAddressPolicy` sets no benchmarking option, and tests in three files pin the refusal | Low |
| #2363 | Gotify, ntfy and webhook URLs are checked only at send | Open. Pinglet and Apprise already check on save | Low |
| #2365 | `common.saved` is missing | Open. Missing in all 28 locales; the raw key shows after every provider update | Low |
| #2368 | A saved Gotify or ntfy token can never be removed | Open. Apprise shipped a scoped `apprise.clear_basic_auth` | Low |
| #2369 | Pinglet templates are checked only on save | Open. `sendTimeTemplateValidators` holds Apprise only. A blank or unknown selector still skips the save check for every type except Apprise | Low |
| #2370 | Row "Send test" uses `alert()` | Open (`Notifications.tsx:879-883`) | Low |
| #2390 | `/feature-flags` reports an environment value that sending never reads | Open, filed during PR 1 QA. `GetFlags` tries `FEATURE_...` and the same name without `FEATURE_`; no other code reads either for notification keys. The same root cause as #2137, already noted there | Low |
| #2373 | Send Test ignores the per-type kill switch | Open. Neither `TestProvider` nor `TestEmailProvider` checks it. See the interaction with N1 | Low |

### 2.3 New findings, folded in at the user's request

| ID | Finding | Evidence | Severity | PR |
| --- | --- | --- | --- | --- |
| **N1** | **Email providers never receive event alerts unless an administrator sets a hidden API setting.** The type's flag defaults to off (`notification_provider_types.go`, `FlagDefault: false`), nothing in the UI or docs mentions it, nothing is logged, and **Send Test succeeds**, so email looks healthy. The default dates from a commit that added the flag before any email sending existed | `isDispatchEnabled`, `TestEmailProvider`; commit `5a58404e1` | **High**: a documented channel silently drops every alert, including security and uptime | 1 |
| N2 | **Saved ("external") templates are never used when sending.** Picking one stores its ID in `template`. Sending does not look it up and uses the built-in Minimal, or whatever text is in the editor. Preview does show the saved template. For Apprise the save fails with "Template must be minimal, detailed or custom" | *Reproduced*. `GetTemplate` has one caller, the preview handler | Medium | 3 |
| N3 | **Unticked event boxes come back ticked when a provider is created.** GORM replaces `false` with the column default `true` for proxy hosts, sources, domains, certificates and uptime. Editing afterwards works. This is the notification part of #1963, which stays open for its other models | *Reproduced*: sent four `false`, stored four `true` | Medium | 2 |
| N4 | Telegram and Pushover can be created without their required token, and then every send fails | `CreateProvider`; Hermes `pushover.go` | Low | 2 |
| N5 | **Editing one saved template and then clicking Edit on another keeps the first one's text**, so Save overwrites the second template. The form has no `key` and reads its defaults once | `TemplateForm` use in `Notifications.tsx` | Medium: overwrites user data | 3 |
| N6 | **Send Test always fails for Web Push.** The handler refuses it because the row has no URL, and the test path has no Web Push support behind that | *Reproduced* at the service: "VAPID public key is not configured" | Low to medium | 4 |
| N7 | Hermes v0.6.3 (merged, #2387) reports a refused redirect as `outbound request failed: redirect was not followed`. Send Test then says "Could not reach provider endpoint", which is wrong: the server was reached | `transport/wrapper.go` in v0.6.3; the generic branch of `classifyProviderTestFailure` | Low | 5 |
| N8 | Deleting a provider, and creating, updating or deleting a saved template, show nothing when they fail. A template form also stays open after a successful save | Mutations without `onError` | Low | 3 (templates), 6 (provider delete) |
| N9 | The Web Push card's text is hard-coded English | `WebPushCard` | Low | 6 |
| N10 | The help line lists variables that do not exist (`.Status`, `.Name`, `.Latency`) and mentions a retired "Discord payload only" rollout. The Pinglet Detailed starter text always sends an empty host | All 28 locales; *reproduced* for Pinglet | Low | 3, with #2143 |
| N11 | Saved templates are stored without any check, and updating an unknown ID creates a new row | `UpdateTemplate` uses `DB.Save` | Low | 3, with N2 |
| N12 | A custom template that inserts a value without `toJSON` passes the save check and Send Test, then fails on real alerts with quotes or line breaks. Every uptime "down" alert has line breaks, so it is lost | Both checks render one clean line ("Preview", "This is a test notification from Charon"). The log says only "invalid JSON payload". *Reproduced* by Supervisor | **High** | 3 |
| N13 | When saving fails, the server names the bad `field`, but the form shows only a toast and marks nothing. The value does reach the page, in `error.response.data.field`; the API client only copies the message, and the page never reads the field | `createMutation` and `updateMutation` in `Notifications.tsx` | Low | 6 |
| N14 | Pinglet alerts for a service that is down never listed the service names: the list is passed as monitor records, which the Pinglet path did not read | `joinPingletServices` | Low | 3 |
| N15 | A template that cannot be rendered counted as a failed delivery for every browser, so ten alerts removed the push subscriptions | Web Push fan-out | Medium | 3 |
| N16 | Send Test on an old ntfy address carrying a refused parameter such as `auth` says the server could not be reached, instead of naming the parameter. Same wrong branch as N7 | `classifyProviderTestFailure` | Low | 5, with N7 |
| N17 | The template list describes Detailed as the full payload with all data, which is not true for ntfy and Apprise | template list endpoint | Low | 6 |
| N18 | Hermes escaped an already-escaped path a second time, for webhook and ntfy addresses (Hermes #166, fixed in v0.6.5) | Hermes | Medium | 9, with its update |
| N19 | Since Hermes v0.6.4, `actions`, `attach`, `filename`, `delay`, `email` and `call` in an ntfy template are not sent. They did work for a root address with a template `topic`. Documented and in the release note; forwarding them needs a Hermes change and is not scheduled | Hermes | Low | Not scheduled |
| N20 | Two sends at the same time can remove a working browser subscription, because the failure count is written from a value read earlier | Web Push failure counting | Low | 4 |
| N21 | Deleting a Web Push provider leaves its devices looking subscribed, and they may not be able to subscribe again | provider delete | Low | 6, with N8 |

One further hardening item is **not described here**, because repo rules keep security-sensitive detail out of public files. The user approved it for PR 2 (**D5**). Its detail lives in the private advisory.

Considered and left out: an overall time limit for test sends (each attempt already has its own limit).

---

## 3. Specification by PR

Conventions: validation errors are `*ProviderValidationError` with a fixed, value-free message. New UI text is added to all 28 locales and checked with `missingLocaleKeys`.

### PR 1: Email event alerts (N1, D1) — merged (#2391)

- **E1.1** WHEN an event fires AND an enabled email provider has that event ticked, Charon SHALL send the email, unless an administrator stored `feature.notifications.service.email.enabled` as off.
- **E1.2** A stored value, on or off, SHALL keep its effect.
- **E1.3** WHEN an enabled provider with the event ticked is skipped because its type is switched off, Charon SHALL log a warning with the provider type and the switch's name, at most once per type per hour.

Change: `email` gets `FlagDefault: true` in `notificationProviderTypes`, and the endpoint's default for the same key changes to match. No migration: the default applies only when no row exists. `defaultFeatureFlags` in `tests/fixtures/settings.ts` changes to `true` for this key. No UI writes this key (System Settings sends one key at a time, from its own list).

For E1.3, `providerReceives` logs when `isDispatchEnabled` is false, using one `ratelimit.WarnBudget` per type. Logging there also covers security events, which are dropped before `SendExternal` when no provider receives them. The notification settings summary calls the same helper, so opening that page can also log the line; the hourly limit covers both.

User-visible effect: installs with an enabled email provider start sending the emails they were set up to send. The release note must say so and how to turn it off.

Tests: a default install sends an `uptime` and a `security_waf` email; a stored `false` sends none and logs one warning for repeated events; an unticked box logs nothing; update the two tests that pin the old default (`notification_provider_types_test.go`, `feature_flags_handler_coverage_test.go`).

### PR 2: Saving a provider

**Event boxes (N3)**

- **E2.1** WHEN a create request contains an event box value, Charon SHALL store and return that value. WHEN it omits one, the current default SHALL apply.

`CreateProvider(provider *models.NotificationProvider, sentColumns ...string) error` replaces its final `DB.Create` with `CreateKeepingSent(tx, provider, sentColumns)` inside a transaction. The handler collects the keys the client sent and calls `SentDefaultColumns(tx, &models.NotificationProvider{}, keys, reflect.Bool)`, as proxy hosts do. The variadic argument leaves existing callers unchanged. Comment on #1963 that its notification part is done.

**Required credentials (#2334, N4)**

- **E2.2** WHEN a Slack, Telegram or Pushover provider is created without its credential, Charon SHALL answer 400 `PROVIDER_VALIDATION_FAILED` with field `token`.

`providerTypeSpec` gains `TokenOptional bool` (gotify, ntfy, apprise). Required means `HasToken && !TokenOptional`, except Web Push, whose key the server creates. Pinglet keeps its own message. Updates are unchanged: a blank token keeps the stored one.

**Destination address (#2363, D3)**

- **E2.3** WHEN a Gotify, ntfy or webhook provider is created, or updated with a **different** URL, Charon SHALL check the URL with the same policy as sending, and answer 400 with field `url` when it fails.
- **E2.4** WHEN an update leaves the URL unchanged, Charon SHALL NOT check it, so a provider with a now-refused address can still be renamed or switched off.
- **E2.5** WHEN the address is refused only because the private-network setting is off, the message SHALL name that setting.

New `validateProviderDestination(raw string, policy notifyAddressPolicy) error` in `notify_typed_settings.go`, reached through a package-level test hook like `validatePingletBaseURLFunc`. It reuses `validateNotifyDestination` and `isPrivateDisabledDiagnosis`. It must **not** use `normalizeProviderBaseURL`, which refuses query strings that are legitimate here. It also refuses the query keys Hermes always refuses at send (`token`, `auth`, `apikey`, `api_key`) and URLs with a fragment, with a message that says why. Webhook, Gotify and ntfy require a non-blank URL.

**Removing a stored token (#2368, D4)**

- **E2.6** WHEN an update sends `clear_token: true` for Gotify, ntfy or Apprise, Charon SHALL remove the stored credential.
- **E2.7** WHEN `clear_token` arrives with a non-blank `token`, or for a type whose credential is required, Charon SHALL answer 400 with field `token`. On create it is ignored.

`clear_token` is a top-level request field and an unstored model field (`gorm:"-" json:"-"`). It **replaces** `apprise.clear_basic_auth`, which has not reached `main` or any release, so there is one mechanism. The form shows "Remove the saved token" for Gotify and ntfy when a token is stored; ticking it disables the token input. Apprise keeps its checkbox and wording. Pinglet has no such option today and gets none: its key is required, so E2.7 applies.

**Private hardening item (D5)**

The requirement, the affected paths and the tests are in the private advisory, and the implementer gets them from the main session, not from this file. Rules for this commit:

- The advisory is already filed as a private draft and is not published.
- The commit subject, PR text, test names, comments and docs stay general. No advisory detail is copied into them.
- It is commit 6. Keep that order.
- Publish the advisory only once the fix has reached `main` and a release.

**E2E specs that must change with #2363**, because they save unreachable or refused addresses in the real backend:

- `tests/settings/notifications.spec.ts` (`gotify.test.local`)
- `tests/security-enforcement/authorization-rbac.spec.ts` (`hooks.example.test`)
- `tests/settings/notifications-private-destinations.spec.ts`: create with the setting on, then turn it off before testing; the metadata-address case now asserts the refusal on save.

### PR 3: Templates (D2: linked)

**One preview for everything (#2143, #2336)**

- **E3.1** WHEN a preview is requested, Charon SHALL show the JSON body that sending would post for that provider type, with sample host details, and SHALL make no network request.

`RenderTemplate` stops using its own templates and flat data map. For every JSON type except Pinglet and Apprise it builds the real sender with `buildNotifySender` and a **capturing wrapper**: a `transport.Wrapper` whose client returns 200 and keeps the body, and whose URL check accepts the placeholder. The captured body is the preview, so it cannot drift from Hermes. This was tried for all seven HTTP types and works. Details:

- Destinations and credentials are fixed placeholders. The ntfy one must end in a topic (`https://ntfy.example/my-topic`), so PR 8 needs no rework. The preview never reads a stored credential, and Telegram's chat ID and Pushover's keys show readable placeholder text.
- Web Push renders as `webhook`, because its real body is encrypted. A blank type (saved-template preview) also renders as `webhook`.
- Email has no JSON body: the endpoint answers 400 and the form hides **Preview**.
- Pinglet and Apprise keep their existing previews and drift tests, which give field-level errors on unfinished forms.
- Both preview handlers share one helper for sample data (`Title`, `Message`, `HostName`, `HostIP`, `ServiceCount`, `Services`).

**One realistic check for every custom template (N12)**

- **E3.13** Every template check SHALL render the template with sample text that contains quotes, a backslash and line breaks, once with event data and once without, and SHALL refuse it if either result is not valid JSON or not a payload the provider type accepts.
- **E3.14** Send Test and Preview SHALL run the same check first. WHEN it fails they SHALL answer 400 with field `config` (or `template` for a saved template), send nothing, and not fall back to another template.
- **E3.15** WHEN a provider is updated without a change to its template selection or custom text, Charon SHALL skip the check, so a provider whose template is already broken can still be renamed or switched off.
- **E3.16** WHEN Charon starts, it SHALL log one warning for each enabled provider whose custom or saved template fails the check or no longer exists. It SHALL NOT change the provider or delay start-up on failure.

New `checkCustomTemplate(providerType, text string) error` is the only template check. It replaces the "Preview" message in `validateCustomProviderTemplate` and `validateAppriseTemplate`, and is used by provider save, saved-template save and edit, Send Test, Preview and the start-up check.

- Sample title and message: `It's line "one" C:\temp`, a line break, then `Line two`. The apostrophe matters: `"{{js .Message}}"` passes with quotes and line breaks and fails on "it's down" (*reproduced*). Sample `HostName` and service names contain the same text: with a plain host name, an unescaped `{{index .Data "HostName"}}` would pass. Data goes through `notifyMessageDataFor`, as in a real send.
- It runs only when `hermesUsesCustomTemplate` is true for the row. A built-in selection with leftover editor text is not checked, because that text is never sent.
- It repeats both renders for each real event type and for `test`, so a template that branches on `.EventType` is covered. All rendering is in memory.
- The payload check is Apprise's or Pinglet's own validator, and the capturing sender for every other type. A saved template that no provider uses is checked for valid JSON only.
- The message says to wrap inserted values in `toJSON` and remove the quotes around them. It never includes template text.
- Preview still **shows** the readable sample. The check runs before it.
- Web Push tests use it too, once PR 4 makes them work.
- The start-up check runs after `EnsureNotifyOnlyProviderMigration` in `routes.go`, and logs the provider's name and the fixed reason only.

This was tried with Hermes's own renderer: `"{{.Message}}"` and an unescaped host name are refused, and the `toJSON` forms and `legacyDetailedTemplate` pass. What Send Test then guarantees is that the template survives quotes, line breaks and missing event data. It cannot cover limits the receiving service applies, such as message length.

A template that inserts a bare number, such as `{{index .Data "ServiceCount"}}`, is refused too, because events without that value would produce invalid JSON.

Tests and E2E specs that save `"{{.Message}}"` without `toJSON` must change: `notifications.spec.ts`, `notifications-payload.spec.ts`, `apprise-notification-provider.spec.ts`, and the Go tests that save such a config. The two `template-config` cases in `notifications.spec.ts` save or preview **saved templates**, so they change with commit 7, not 6. Tests that build a sender directly to pin send-time behaviour stay.

**Starter texts (#2335, #2143, N10)**

- **E3.2** Every starter text SHALL save as a custom template and SHALL produce valid JSON for a message containing quotes and line breaks.

`GENERIC_TEMPLATE_PRESETS` use `toJSON`, and `{{toJSON (index .Data "HostName")}}` for host details, matching `legacyDetailedTemplate`. The Pinglet Detailed text gets the same correction. The editor placeholder and `availableVariables` text name only real variables. Move the presets to `components/notifications/genericTemplates.ts`.

**Saved templates (N2, N11)**

- **E3.3** WHEN a provider's `template` is the ID of a saved template, Charon SHALL use that template's current text for sending, testing, previewing and checks.
- **E3.4** IF that template no longer exists at send time, **or reading it from the database fails**, Charon SHALL send the Minimal template and log a warning with the provider's name, so the alert still arrives. Send Test and Preview SHALL report the problem instead: 400 with field `template` when it is missing, 500 when the read fails.
- **E3.5** WHEN a provider is created, or updated with a **different** template selection, and the ID is unknown, Charon SHALL answer 400 with field `template`.
- **E3.6** WHEN a saved template is still used by a provider, deleting it SHALL answer 409 and name the providers.
- **E3.7** WHEN a saved template is created, or its **text changes**, and it fails the E3.13 check, Charon SHALL answer 400. A rename or new description alone is not checked. Updating an unknown ID SHALL answer 404.
- **E3.10** WHEN an edit changes a saved template's text so that it would render a payload that a linked provider's service does not accept, Charon SHALL refuse the edit with 400 and name those providers. Creating a provider, or changing its template selection, SHALL run the same check. E3.15 covers all other updates.
- **E3.11** WHEN a linked template exists but still fails for a real message, Charon SHALL log the failure with the provider's name and SHALL NOT fall back to Minimal. This is the accepted risk R2.
- **E3.12** The provider form SHALL preview a saved template as the selected provider type, not as a generic webhook.

New `resolveSavedTemplate(p models.NotificationProvider) (models.NotificationProvider, error)` returns a copy with `Template: "custom"` and `Config` set to the saved text. It is called in `dispatchViaNotify`, the Web Push fan-out, `testProviderViaNotify`, `RenderTemplate` and the save check, always before `resolveTemplateFields`. The send-time guard then covers saved templates for Apprise and Pinglet without change. For E3.10, `checkCustomTemplate` runs once per type that uses the template. For E3.12 the form calls the provider preview with the template ID instead of `previewExternalTemplate`. The template manager keeps that endpoint. The form hides the editor while a saved template is selected and says where its text comes from.

**Same check on save and send (#2369)**

- **E3.8** WHEN a Pinglet custom template renders a payload Pinglet does not accept for the actual message, Charon SHALL NOT send it.
- **E3.9** Save SHALL treat a blank selector as custom when there is template text and as minimal otherwise, for every type. It SHALL refuse an unknown selector on create, or when the selection changes, but not when the stored value is sent back unchanged. A selector that is not a built-in name is looked up as a saved template first, so E3.5 gives the answer.

Move Apprise's selector handling out of `validateAppriseTemplate` into a shared `canonicalizeTemplateSelector`. Moving it changes nothing: other types keep accepting unknown selectors until saved-template IDs resolve (commit 8), or saving any provider with a saved template would fail in between. Apprise's existing refusal gets the same "only when changed" rule. Use `hermesUsesCustomTemplate` for all types. Add Pinglet to `sendTimeTemplateValidators`. Hermes already applies the same rules to Pinglet, so no send that works today stops. The test-failure message for `ErrCustomTemplatePayloadRefused` lists Apprise's fields, so it becomes per type.

**Template form (N5, part of N8)**: give `TemplateForm` `key={editingTemplateId}`. Show an error toast when creating, updating or deleting a template fails, and close the form after a successful save. This belongs here, not in PR 6, because the new 400 and 409 answers would otherwise be invisible.

### PR 4: Provider type switches and Send Test

**One source for flags (#2137, #2333, #2390)**

- **E4.1** `GET /feature-flags` SHALL list every provider type's switch with the value sending uses.
- **E4.2** `PUT /feature-flags` SHALL store any listed provider type switch.

`services.NotificationFeatureFlagDefaults() map[string]bool` is built from `notificationProviderTypes`. The handler merges it with its three other flags. Notification keys skip **both** environment fallbacks (`FEATURE_NOTIFICATIONS_...` and `NOTIFICATIONS_...`), because sending does not read them. That **closes #2390**: the reported value is then always the one sending uses. Making sending read the variables instead would change what is sent on existing installs, so it is not done. An administrator who set such a variable sees the switch reported as on, which is what sending already did; the release note says to store the switch instead. Test: with each variable set to `false` and no row, the endpoint and `isDispatchEnabled` agree for every type. Remove `feature.notifications.engine.notify_v1.enabled` and `...discord.enabled` from the endpoint, and delete their constants. Discord has no switch today, and this PR does not add one.

**Lists in step (#2133)**: commit `backend/internal/services/testdata/notification_provider_types.json` (type, JSON templates, user enters token, dedicated fields, token optional). A Go test compares it with the table and a Vitest test compares it with `PROVIDER_TYPE_META`. A new type then fails both sides until both are updated.

**Kill switch on tests (#2373)** — after PR 1

- **E4.3** WHEN a type is switched off, Send Test SHALL answer 400 `PROVIDER_TYPE_DISABLED` and send nothing, for every type including email and Web Push.

New `ErrProviderTypeDisabled`, checked first in all test paths. Without PR 1, this would make every email test fail on a default install.

**Web Push test (N6)**

- **E4.4** WHEN an administrator tests Web Push, Charon SHALL send only to that administrator's own subscribed devices.
- **E4.5** WHEN they have none, Charon SHALL answer 400 `WEBPUSH_NO_DEVICE` and say how to subscribe one.

Split the per-subscription loop out of `dispatchWebPushViaNotify` and reuse it from `TestWebPushProvider(ctx context.Context, provider models.NotificationProvider, userID string) error`. It succeeds when at least one device accepts, and failures go through `recordWebPushSendResult`. The handler's "URL missing" check uses the **stored** type and exempts Slack and Web Push.

### PR 5: Outbound delivery

**Refused redirects (N7)**: the v0.6.3 bump is already merged (#2387), so only the message is left. In `classifyProviderTestFailure`, `redirect was not followed` maps to `PROVIDER_TEST_REDIRECTED`. It must be matched **before or inside** the `outbound request failed` branch, which catches it today. The existing redirect message formats an HTTP status, so this case needs text without one. Update the four "v0.6.2" comments in `notify_client_adapter.go` and `notify_apprise.go`.

The other half of N7 is **dropped**: `outbound request cancelled` appears only when the send's context ends, and Send Test uses `context.Background()`. A slow server is still reported as "request timed out", which is already classified. If PR 4 gives the Web Push test the request's context, a cancelled request has no one left to read the answer.

**Redirect limit (#2310, #2332)**

- **E5.1** A limit of N SHALL follow exactly N redirects. 0 SHALL follow none.

Change `>=` to `>` in `NewSafeHTTPClient` and drop the `+1` in `newGitHubAPIClient`. The only other callers pass 0 or `CHARON_NOTIFY_MAX_REDIRECTS`. Anyone who set that variable gets one more redirect, which still passes every address check and Hermes's same-server rule. Add a test for limits 0 to 3 counting real hops; existing tests that use 2 for one redirect stay valid, and the notify table gains a limit-1 row.

**Fake-IP range (#2362)**

- **E5.2** Notifications SHALL allow HTTPS to `198.18.0.0/15` for every provider type. Plain HTTP to it SHALL stay refused, unless the test/development environment setting allows HTTP.

Add the existing benchmarking options to **both** `validationOptions` and `clientOptions`; one alone leaves the send blocked. It applies to public services too, because a fake-IP resolver answers with this range for `discord.com` as well. Update the assertions in `notify_address_policy_test.go`, `outbound_policy_wiring_test.go` and `outbound_policy_refusals_test.go`. The last one checks both schemes at dial: with the private-network setting on, plain HTTP is still refused at dial; with it off, the URL check refuses plain HTTP before any dial, so assert it there. See R5.

**Email line length (#2432)**

- **E5.3** WHEN Charon sends email, no line of the message on the wire SHALL exceed 998 characters.

`sanitizeEmailContent` removes every newline from the finished HTML, so an alert body is one long line. Send the body with a `Content-Transfer-Encoding` of quoted-printable. Test all three send paths (none, STARTTLS, SSL), including a long message and lines that start with a dot. The line breaks added for #2423 must still show.

### PR 6: Notifications page polish

- **Labels (#2140):** render the event checkboxes from one list through a small `EventCheckbox` component with `id` and `htmlFor`. Do the same for Enabled, the template selector and the editor. Keep every `data-testid`.
- **Saved text (#2365):** add `common.saved` to all 28 locales. The current page test mocks `t`, so add a real-locale check.
- **Test result (#2370):** both test buttons use the same toast pattern. Update every spec that waits for a `dialog` after a row test: apprise, pinglet, ntfy, slack, telegram, pushover, email, `notifications` and `notifications-private-destinations`.
- **Silent failures (N8):** add an `onError` toast to provider delete. The template half ships in PR 3.
- **Marked fields (N13):** WHEN a save answers 400 with a `field` that the form shows, the form SHALL mark that input with `aria-invalid`, show the server's text beside it and move focus to it, through react-hook-form's `setError`. A small typed helper reads `error.response.data.field`. `url` maps to `url` and `token` to `gotify_token` (the Apprise password for Apprise); `template` and `config` map to their inputs; Pinglet and Apprise names map to their own fields. An unknown or hidden field keeps the toast. Needs PRs 2 and 3, which add most of these errors.
- **Server change hint (N13):** WHEN the Gotify or ntfy URL being edited has a different origin from the stored one and a token is stored, the form SHALL say the token must be entered again or removed, as the Apprise form already does.
- **Web Push text (N9):** move the card to `components/notifications/WebPushCard.tsx` and translate its strings.

The three deletion `confirm()` calls stay; they are used across the app and are not part of #2370.

### PR 7: Test suite (#2176)

`tests/utils/notification-provider-mocks.ts` with one `mockNotificationProviders(page, { initial, onTest, onPreview })` that serves list, create, update, delete and test, and returns captured requests with `waitForRequest`-style helpers. This keeps the race fixed in #1790 and #1795 from returning. No assertion may be dropped: record the number of tests and `expect` calls per spec before and after. Sites that need unusual responses keep their own route. Last, so it does not conflict with PRs 2, 4 and 6.

### PR 8 (gated): ntfy publishing

> **GATE.** Do not start until a **published Hermes release** contains [Hermes PR #167](https://github.com/StyxWorks/hermes/pull/167), and read its release notes first. Never bump to a branch, commit or pseudo-version. **Release gate met** on 2026-12-23: v0.6.4 includes #167. Its notes also list a follow-up ntfy fix (`9e98dc2`, URL parameters and long links), so re-check the behaviour below against the v0.6.4 tag before starting. PR 8 also needs **PR 3 merged**. It blocks nothing: PRs 4 to 7 go ahead without it.

**What is wrong today.** Charon posts JSON to the topic URL, so ntfy shows raw JSON with no title, priority or tags. The fix is in Hermes: it posts JSON to the server root or sub-path with the topic in the body, and sends oversize messages to the topic URL as plain text. `url` and `token` are passed as before, so `providerConfigMap` does not change.

**What PR 3 already gives.** This section is written against the code after PR 3.

| Topic | From PR 3, no further work | Left for PR 8 |
| --- | --- | --- |
| Preview | `RenderTemplate` captures the body Hermes really builds, so dropped keys disappear from the ntfy preview after the bump | Use the form's own URL, so that the topic shown is right (E8.2) |
| Custom template check | `checkCustomTemplate` runs Hermes's own ntfy checks, so a missing, numeric or object `message` is refused on save, Send Test and Preview, and reported at start-up | Nothing. No ntfy-only validator is written |
| Saved templates | Linked ntfy providers get the same check | Nothing |

**Requirements**

- **E8.1** WHEN Charon sends to an ntfy provider at `https://host/path/topic`, it SHALL post JSON to `https://host/path/` with `topic`, `title` and `message`.
- **E8.2** The ntfy preview SHALL use the URL in the form for the captured send, when one is entered, so the `topic` and any problem with it match a real send. Nothing is requested. A message long enough to be sent as plain text is shown as that text.
- **E8.3** (Q3) WHEN an ntfy provider is created, or its URL or template selection changes, and the send could not find a valid topic, Charon SHALL answer 400 with field `url`. A URL without a topic is accepted when the custom or saved template sets a valid one. Unchanged providers are not checked, as in E2.4 and E3.15.
- **E8.4** Send Test SHALL give the same answer for a stored provider with that problem, and the start-up check SHALL log it.

For E8.3, call a new `checkNtfyTopic(provider)` in `notify_typed_settings.go` right after `validateProviderDestination`, which has no provider type or template and stays as it is. It sends once through the capturing sender with the provider's own URL and resolved template, so Hermes decides and no topic rule is copied. It maps Hermes's `ntfy topic` errors to one fixed message: the URL must end in the topic name (letters, digits, `-`, `_`, up to 64), or, if the template sets `topic`, be the server root or end in `/`. When a saved template is edited, the linked-provider check (E3.10) runs this for each linked ntfy provider too.

**What the check cannot catch.** Hermes reads `https://host/topic/publish` as topic `publish` under `/topic/`, and `https://host/push` with a templated topic as topic `push` on the root. Both are valid URLs, so neither is refused. Send Test should show the server's error for the first. The second can appear to work on the wrong topic, so the release note names it.

**Silently dropped fields.** Hermes drops a bad `priority`, `tags`, `icon`, `click` or `markdown` and sends the rest. Charon does not refuse or warn: the alert still arrives, and Preview shows exactly what is left. Some of them did work before for a root address with a template `topic` (N19). The docs list the accepted values.

**"Detailed" (Q2).** Recommended: accept that Detailed sends the same as Minimal for ntfy, as it already does for Apprise, and say so in the docs. No code. `NativeDetailedTemplate` stays unset, because it changes nothing here. If the user wants the details kept, add an ntfy-only template that appends them to `message` only when present, and make it a fourth commit.

**Tests**

- Three tests fail with the bump, not two. `TestNotificationService_TestProvider_NtfyUsesNotifyPath` and `TestNotificationService_SendExternal_NtfyUsesNotifyPath` need a topic in the URL, and assert path `/` and `topic` in the body. `TestBuildNotifySenderNtfySetsBearerHeader` in `notify_provider_adapter_test.go` expects a request to the topic URL; it must expect the root.
- New: a sub-path server; a template `topic` with a root URL; the URL's topic winning over the template's; no topic; an invalid topic; a non-string `message` refused on save; an oversize message sent as plain text to the topic URL, with the token header; the address policy applied to both URLs; preview equal to the sent body; rename and switch-off of a provider with a bad URL.
- Rows that save an ntfy URL without a topic, such as `https://203.0.113.11` in `notification_provider_validation_response_test.go`, need a topic once E8.3 applies.
- Playwright: `ntfy-notification-provider` (a new case for the refused URL) and `notifications-private-destinations`. The latter's upstream answers every path, so it should pass unchanged.
- By hand, against a real ntfy server: title, priority and tags show; a message over 4096 bytes; a sub-path behind a proxy; a token-protected topic.

**Renovate.** The Hermes bump needs Dependency Dashboard approval. Leave it unapproved: PR 8 does the bump itself. If a Hermes release with #167 is needed urgently before PR 3 is done, ship commit 1 alone with a release note, and the rest after PR 3.

---

## 4. API changes

| Endpoint | Change |
| --- | --- |
| `POST /notifications/providers` | Keeps sent event boxes. New 400s: missing required token, refused URL, unknown template, template that fails on quotes or line breaks. PR 8: ntfy URL without a usable topic |
| `PUT /notifications/providers/:id` | New `clear_token`; `apprise.clear_basic_auth` removed. New 400s: changed URL refused; changed template unknown or failing the check. PR 8: as for `POST` |
| `POST /notifications/providers/test` | New codes `PROVIDER_TYPE_DISABLED`, `WEBPUSH_NO_DEVICE`. 400 for a template that fails the check or is missing. Web Push works |
| `POST /notifications/providers/preview`, `/external-templates/preview` | Body matches what is sent. Email answers 400. `{{.HostName}}` now shows `<no value>`, as sending always has |
| `POST`, `PUT`, `DELETE /notifications/external-templates` | 400 for broken templates and for edits a linked provider cannot use, 404 for unknown ID, 409 when in use |
| `GET`, `PUT /feature-flags` | All provider type switches; two dead keys removed |

**Database:** no schema change and no migration. All new model fields are unstored.

---

## 5. Test plan

Each fix starts with a test that fails on the current code. The *reproduced* cases in §2 give the inputs.

| PR | Backend | Frontend | Playwright (firefox unless noted) |
| --- | --- | --- | --- |
| 1 | Default, stored on, stored off; the skip warning and its limit | None | None: sending email is not observable in the E2E stack |
| 2 | Box matrix through the handler, sent and omitted; required tokens; URL table (private on and off, metadata, query token, fragment, unchanged bad URL); clear token; the advisory's cases | Clear checkbox and payload for Gotify, ntfy, Apprise | `notifications`, `ntfy`, `apprise`, `notifications-private-destinations`; `authorization-rbac` under `security-tests` |
| 3 | **Preview equals the sent body for every type**, compared with a real send; quoted and multi-line messages; saved template used, missing, edited (the next send uses the new text), in use; an edit that breaks a linked provider refused; a provider with an older bad template can still be switched off; a linked template that fails at send is logged and not replaced (R2); selector table. **N12:** for every JSON type, an unescaped template is refused on save, and a stored one gets the same 400 from Send Test with no request made; an unescaped host name; a bare number; an event-type branch; a real multi-line uptime alert through an accepted template arrives. **Lock-out:** providers with a deleted template, an unknown selector, or a broken inline or saved template can each be renamed and switched off; renaming a broken saved template works, changing its text does not. Database read failure at send falls back to Minimal; start-up warnings | Starter texts; edit A then B; hidden editor; 400 and 409 toasts | `notifications`, `notifications-payload`, `pinglet`, `apprise`; new tests: pick a saved template, save, reopen; Send Test shows the refusal for an unescaped template |
| 4 | Endpoint defaults equal `isDispatchEnabled` for every type; every type's test refused when off, with no request sent; Web Push own devices only | Shared list file | `notifications-webpush`, `notifications-payload` |
| 5 | Hop table; fake-IP at validator and dialler, HTTP still refused; the refused-redirect message | None | None |
| 6 | None | Accessible names for all boxes; locale checks; toasts; delete failure; server errors marked on the right field, unknown ones as a toast | All specs listed for #2370, plus `tests/a11y/notifications.a11y.spec.ts` |
| 7 | None | None | Every converted spec, one file at a time |
| 8 | See PR 8 in §3 | Refused URL marked, if PR 6 has merged | `ntfy-notification-provider`, `notifications-private-destinations` |

Playwright specs for changed behaviour are written first in each PR, as `test.fixme` until the behaviour exists.

---

## 6. Documentation

| PR | Change |
| --- | --- |
| 1 | `docs/features/notifications.md`: email alerts send once a provider is enabled |
| 2 | Address check on save; removing a saved token |
| 3 | Remove the note that Preview cannot show host details; add a short "Saved templates" section saying that edits apply to every provider using the template at once, and that after this update providers switch from Minimal to their chosen template, so run Send Test once, which now also tries quotes and line breaks. Say plainly that **saved templates, like custom ones, must wrap every inserted value in `toJSON`**, with a right and a wrong example for all services, not only Apprise. List the start-up warning; the Pinglet send-time check |
| 4 | Pinglet and Apprise admin notes: the switch now stops test sends too; one table of all switches; testing Web Push. Update the kill-switch steps in `docs/issues/*-manual-testing.md` |
| 5 | Fake-IP DNS tools are supported over HTTPS |
| 6, 7 | None |
| 8 | Ntfy section of `docs/features/notifications.md`: the URL must end in the topic; the accepted template fields; Detailed equals Minimal (Q2); long messages need attachments on the server; how to shorten one. **Remove the `topic` line from both examples**: the URL's topic wins. Update `docs/issues/ntfy-notification-provider-manual-testing.md` with the hand checks, correct its "silently skipped" line (PR 1 logs it), and drop its link to this file. Release note, below |

**PR 8 release note** must say:

- ntfy alerts now show a title and message instead of raw JSON.
- The URL must end in the topic name. `/topic/publish` no longer works. If the template sets `topic`, the URL must be the server root or end in `/`.
- A proxy or firewall rule must allow POSTs to the server root or sub-path, as well as the topic path.
- Only `title`, `message`, `priority`, `tags`, `click`, `icon` and `markdown` are sent (and `topic`, when the URL names none). `message` must be text. Values of the wrong type are left out; long titles and tags are cut.
- `message`, `template` and `filename` URL parameters, and their short forms, are ignored. With templating on, so is any parameter containing `{{`.
- Messages over 4096 bytes need attachments enabled on the ntfy server. Their title and tags then travel in the URL and can appear in that server's or proxy's access logs.
- Run Send Test on each ntfy provider after updating.

`docs/features.md` and `ARCHITECTURE.md` need no change. No new docs pages, so no `zensical.toml` nav change.

---

## 7. Commit Slicing Strategy

### 7.1 Why eight PRs

These are independent fixes, not one feature, so "One Feature = One PR" does not call for one PR. One PR for everything would be hard to review and would hold the high fix behind translations. One PR per issue would split changes that share a code path (#2137 with #2333, #2143 with #2336). Each PR below is complete by itself and can be reverted by itself.

None goes directly to `development`: each changes behaviour users or API clients can see, except PR 7, which is too large for a direct commit. Every commit builds and passes its own tests. Merge PRs with a merge commit; each subject reaches the public changelog.

### 7.2 Commits

**PR 1** `fix/email-event-alerts` — merged (#2391)

1. `fix(notifications): send event alerts to email providers by default`

**PR 2** `fix/notification-provider-save` — merged (#2392)

1. `test(notifications): cover provider save checks` (fixme specs)
2. `fix(notifications): keep unticked event boxes when adding a provider`
3. `fix(notifications): report a missing provider token as a form error` (#2334, N4)
4. `fix(notifications): check gotify, ntfy and webhook addresses on save` (#2363, with its E2E repairs)
5. `fix(notifications): allow removing a saved gotify or ntfy token` (#2368, backend and frontend together, because the Apprise field is renamed)
6. `fix(security): harden validation when saving notification providers` (D5)
7. `docs: describe address checks and token removal`, with enabled specs

**PR 3** `fix/notification-templates`

1. `test(notifications): cover template preview and saved templates` (fixme specs)
2. `refactor(notifications): share template selector handling across providers` (no behaviour change)
3. `fix(notifications): check pinglet templates before every send` (#2369, E3.8)
4. `fix(notifications): preview the message each provider really receives` (#2143, #2336)
5. `fix(notifications): correct template starter text and variable help` (#2335, N10)
6. `fix(notifications): test custom templates with quotes and line breaks` (N12, E3.13 to E3.15, on provider save, Send Test and Preview, with the test and spec repairs)
7. `fix(notifications): check saved templates when they are stored` (E3.7, with the template error toasts and the two `template-config` repairs in `notifications.spec.ts`)
8. `fix(notifications): use the selected saved template when sending` (N2, E3.3 to E3.5, E3.9, E3.11, E3.12, and the provider half of E3.10; on send, test and preview)
9. `fix(notifications): protect saved templates that providers use` (E3.6, the edit half of E3.10, and the form changes)
10. `fix(notifications): warn at start-up about templates that cannot be sent` (E3.16)
11. `fix(notifications): load the right text when editing a saved template` (N5), with docs and enabled specs

Order matters: the starter texts (5) must be right before the stricter check (6) would refuse them, and unknown selectors are refused only once IDs resolve (8).

**PR 4** `fix/notification-type-switches`

1. `refactor(notifications): check provider type lists against one shared file` (#2133)
2. `fix(notifications): report the provider switches that sending uses` (#2137, #2333, #2390)
3. `fix(notifications): stop test sends for a switched-off provider type` (#2373)
4. `fix(notifications): make Send Test work for web push` (N6)
5. `docs: list the provider type switches`

**PR 5** `fix/notification-delivery`

1. `fix(notifications): explain a refused redirect in Send Test` (N7)
2. `fix: follow the configured number of redirects` (#2310, #2332)
3. `fix(notifications): support fake-IP DNS resolvers` (#2362, with docs)
4. `fix(notifications): keep email lines within the mail limit` (#2432)

**PR 6** `fix/notifications-page-polish`

1. `fix(notifications): link form labels to their inputs` (#2140)
2. `fix(notifications): translate the saved message` (#2365)
3. `fix(notifications): show test results as toasts` (#2370, with spec updates)
4. `fix(notifications): report a failed provider delete` (N8)
5. `fix(notifications): mark the field a failed save names` (N13)
6. `fix(notifications): translate the web push card` (N9)

**PR 7** `test/notification-route-helper`

1. `test: add a shared notification provider mock`
2. `test: use the shared mock in the provider specs`
3. `test: use the shared mock in the main notification specs`

**PR 8** `fix/ntfy-publish` (gated; after PR 3)

| # | Commit | Files | Depends on | Must pass |
| --- | --- | --- | --- | --- |
| 1 | `fix(notifications): show ntfy alerts with their title and message` (Hermes bump, E8.1, E8.2; the version goes in the body) | `backend/go.mod`, `go.sum`, `notification_service.go` (preview URL), `notification_service_test.go`, `notify_provider_adapter_test.go` | The Hermes release, PR 3 | `services` and `handlers` tests; `go mod verify` |
| 2 | `fix(notifications): check the ntfy topic when saving` (E8.3, E8.4; only if Q3 is yes) | `notify_typed_settings.go`, `notification_service.go`, their tests, `ntfy-notification-provider.spec.ts` | 1 | The same, plus both Playwright specs |
| 3 | `docs: describe the new ntfy behaviour` | The two docs in §6 | 1, 2 | markdownlint, docs-site build |

### 7.3 Gates

| PR | On top of the standard Definition of Done |
| --- | --- |
| 2 | Private advisory filed (draft, unpublished); commit 6, its tests and the PR text checked for advisory detail |
| 2, 3 | GORM scan (`./scripts/scan-gorm-security.sh --check`), because models or queries change |
| 5 | `make lint-backend`, and the full `internal/network` and `internal/security` test packages |
| 6 | Type check, frontend build |
| 8 | Release and release notes checked, no pseudo-version in `go.mod`; `grype`/`govulncheck` clean for the new version in CI; the hand checks in §3 done on a real ntfy server; release note written |

CodeQL and Trivy are left to CI: no PR adds a feature surface. PR 5 is worth a local CodeQL Go run because it changes the address policy.

### 7.4 Rollback

No PR changes the schema, so each can be reverted alone. PR 4 commit 3 depends on PR 1: if PR 1 is reverted, email tests are refused until the switch is set. After reverting PR 3, providers with a saved template go back to sending Minimal. Revert PR 2 as a whole, not single commits. Reverting PR 8 brings back raw JSON in ntfy; providers saved meanwhile keep working.

### 7.5 Closing issues

The default branch is `main`, so closing keywords in PRs into `development` do nothing until promotion. Close issues by hand on merge. Close **#2332 as a duplicate of #2310**, the older one, when PR 5 merges. Close #2390 when PR 4 merges. N1 to N13 need no issues of their own unless a PR is dropped; then file them. The D5 item never gets a public issue.

### 7.6 Complexity

PR 1 S, PR 2 L, PR 3 XL, PR 4 M, PR 5 S to M, PR 6 M (translations), PR 7 M (mechanical), PR 8 S to M.

---

## 8. Priorities & Ordering

### 8.1 Order

**Origin:** our own backlog, plus the ntfy slice the user asked for on 2026-12-23. No feature work is proposed, and these fixes come before any new one.

1. **PR 1 first**, alone: N1 is high. **Done.**
2. **PR 2 and PR 3 next**: PR 3 holds the high N12, and PR 2 the medium items. PR 2 still leads because PR 3 builds on its save path, and because N3 affects every new provider. N12 stays in PR 3 because its check needs the capturing sender and corrected starter texts from the same PR. The user agreed to this placement (D6). The hardening item is low and stays inside PR 2.
3. **PR 4**: needs PR 1 (email tests) and PR 2 (`TokenOptional` in the shared type list). It follows PR 3 because both change the test path, and Web Push tests must use linked templates.
4. **PR 5**: independent, so it can go at any time. #2387 is merged and no longer a reason to hurry.
5. **PR 6**: cosmetic, and settles the page after PRs 2 and 3. N13 needs their errors.
6. **PR 7** last of the ungated PRs.
7. **PR 8** has no fixed place. Once the Hermes release is out **and** PR 3 is merged, it takes the next free slot, ahead of PRs 4 to 7 that have not started, because it is medium (every ntfy alert is hard to read today) and they are mostly low. It never interrupts a PR in progress. It edits `notification_service.go`, so it does not run beside PR 4. If PR 7 has merged first, its new Playwright case uses the shared mock.
8. **PR 9** waits for Hermes **v0.7.2**, and the user says when it is out. v0.7.1 is a transport patch that needs no Charon change (checked 2026-12-23: the error texts Charon matches are unchanged), and it brings the path escaping fix (N18). v0.7.0 adds Notifiarr, which is skipped for now. PR 8 stays on v0.6.4 (user, 2026-12-23), and so does anything before PR 9. New provider types in later Hermes releases, such as Notifiarr, are not part of this plan: fixes come first.

**2026-12-24:** the Hermes v0.11.0 upgrade (PR #2431) goes ahead of PR 5. #2432, found while testing it, joins PR 5.

### 8.2 Decisions settled by the user (2026-12-22)

| ID | Decision | Accepted cost |
| --- | --- | --- |
| **D1** | Email event alerts are **on by default** (PR 1) | Installs with an enabled email provider start receiving mail after the update |
| **D2** | Saved templates are **linked**: providers always use the template's current text (PR 3) | Existing providers with a saved template switch from Minimal to it on update. A bad template can stop alerts that arrive today (R2) |
| **D3** | Gotify, ntfy and webhook addresses are **checked on save**, including the host lookup, as for Pinglet and Apprise (PR 2) | A provider cannot be added while its host name does not resolve, for example a stopped container |
| **D4** | `clear_token` **replaces** Apprise's `clear_basic_auth` now (PR 2) | None for releases. Nightly API clients must change |
| **D5** | The private hardening item ships **in PR 2** as a generally worded `fix(security)` commit, with a private advisory | None |
| **D6** | N12 **stays in PR 3**, an explicit exception to the `CLAUDE.md` rule that a high finding ships first as its own PR. It shares code and context with the other template fixes: the capturing sender, the starter texts and the save check | The N12 fix waits for PR 2 and the rest of PR 3 |

Architect's choices, for Supervisor to check: Web Push tests reach only the tester's own devices; the fake-IP range is allowed for all types; the Web Push translations (N9) are included but are the first thing to drop if PR 6 grows.

### 8.3 Open questions for the user

**Q1:** should a provider whose template fails the check also be marked in the UI, for example with a plain note on its row? PR 3 only logs it at start-up (E3.16) and shows it on Send Test. Nothing in the plan waits for the answer.

**Q2 (settled 2026-12-23: yes):** may "Detailed" send the same as "Minimal" for ntfy? **Recommended: yes.** For a whole-host outage the message already has the host name, address, count and service names, so only monitor IDs and URLs are lost. For a single service, the message has the service name and reason but **not** the host name, so that is lost too. Keeping the details means an ntfy-only template to maintain. A custom template can still add them.

**Q3 (settled 2026-12-23: yes):** should saving refuse an ntfy URL with no usable topic, unless the template sets one? **Recommended: yes.** Such a provider can never deliver, and otherwise only the log says so.

---

## 9. Risks

| ID | Risk | Mitigation |
| --- | --- | --- |
| R1 | PR 1 sends unexpected email | Only enabled providers with ticked events; release note; stored "off" is respected |
| R2 | PR 3: a saved template that lacks a field the service needs stops alerts that arrive today as Minimal | **Accepted by the user (D2).** New edits and saves are checked against each linked provider with realistic text (E3.10, E3.13). Templates saved before the update are not blocked, but each failing one is logged at start-up (E3.16), and Send Test runs the same check (E3.14), so the docs and release note can ask users to run it once |
| R3 | PR 2: automated clients that save unreachable addresses start getting 400 | Unchanged URLs are never re-checked; the message names the field |
| R4 | PR 3: the capturing wrapper is unusual production code | It is small, has no network client behind it, and a test asserts that a preview makes no request and reads no credential |
| R5 | PR 5: behind a fake-IP resolver, Charon sees only the fake address, so the resolver decides the real destination and Charon cannot apply its private-network rule to it | Only affects hosts that run such a resolver; HTTPS only; uptime checks already work this way |
| R6 | Several PRs edit the same two files | Strict merge order; no parallel work on PRs 2, 3, 4, 6 and 8 |
| R7 | PR 7 weakens tests while moving them | Test and assertion counts before and after; last PR; no behaviour change alongside |
| R8 | PR 3: API clients that save unescaped templates start getting 400 | Those templates lose real alerts today; the message says how to fix them; unchanged ones are not refused (E3.15) |
| R9 | PR 8: some ntfy setups stop working after the update: `/topic/publish` URLs, a templated topic without the trailing slash, a proxy that allows only the topic path, a non-text `message` | Release note; Send Test; start-up warnings for a missing topic or refused `message`. Charon cannot detect the first three on its own |
| R10 | The bump is merged by itself through Renovate | It needs Dependency Dashboard approval, so none is opened unless someone ticks it; a lone bump also fails three tests |

---

## 10. Acceptance criteria

- [ ] Every E-requirement above has a test that failed before its fix.
- [ ] A default install with an email provider sends an event email.
- [ ] A provider created with every event box unticked is stored that way.
- [ ] For every JSON provider type, Preview equals the body a real send posts.
- [ ] A provider using a saved template sends its current text, and an edit that would break a linked provider is refused.
- [ ] A template that passes the save check or Send Test also works for a real multi-line alert with quotes.
- [ ] A provider with a deleted or broken template can still be renamed and switched off.
- [ ] No public text repeats the private advisory's detail, and it stays unpublished until the fix is released.
- [ ] `/feature-flags` and sending agree for every provider type, and a switched-off type sends neither events nor tests.
- [ ] No raw translation key or `alert()` remains on the Notifications page.
- [ ] A redirect limit of N follows N redirects, and all address-policy refusal tests still pass, apart from the intended fake-IP change.
- [ ] All 19 issues are closed, with #2332 as a duplicate, and #1963 has a comment about its notification part.
- [ ] A failed save marks the field the server names.
- [ ] PR 8, once ungated: an ntfy alert shows its title and message, and Preview matches what is sent. PRs 2 to 7 can be complete without it.
- [ ] Each PR passes the full Definition of Done in `CLAUDE.md`.
