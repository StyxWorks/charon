# Hermes v0.6.2 Upgrade: Implementation Spec

Date: 2026-12-22. Status: **Rev 2, approved by Supervisor (targeted re-check, 4 optional nits applied) and by the user. Ready for implementation.**
Tracks: `StyxWorks/charon#2372`.
Branch: `fix/hermes-0.6.2`, cut from `development` **after PR #2374 (Apprise provider) has merged**, then one PR into `development`. Nothing on `feat/apprise-provider` changes.
Upstream: `github.com/styxworks/hermes` `v0.6.0` to `v0.6.2` (Hermes PRs #136 and #146).

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the PR number, or `GitHub #2372`.

Labels: **S** = settled, **D** = decided by the user (§10), **F** = finding (§8), **R** = risk (§9).

---

## 0. Change log: Rev 1 to Rev 2

| Item | Change |
| --- | --- |
| B1 | The redirect message and docs no longer send users to a sign-in page. They cover login redirects, secrets in webhook addresses, and re-entering Basic Auth (§3.5, §5) |
| B2 | Tests now pin each of Charon's own per-redirect checks, under the private-network client that self-hosted Apprise uses (§4.2). Each was shown to fail when its check is removed (§4.3) |
| B3 | The per-type profile test now checks the timeout, the only value that still differs (§4.2) |
| B4 | The exceptions to "3xx is never retried" and to the new error code are stated in E1, E2, §2.2, §3.7 and R2, and recorded as F6 |
| N1 | Commit 5's subject now tells users that redirected notifications are reported as failed. Commit 1 keeps the dependency subject (§7) |
| N2 | R5 lists its mitigations, and a test records the accepted behaviour |
| N3 | The new message covers 301, 302, 303, 307 and 308 only |
| N4 | "does not follow" is now "did not follow" |
| N5 | Docs are cited by section heading, not line number |
| N6 | Backoff and the next Hermes release are covered (§2.4, F7) |
| N7 | `appriseTagHelp` is corrected in the same 28-locale pass (§3.6) |
| N8 | The manual checklist's step 7 loses its old "D2" label (§5) |

Post-Rev-2, Supervisor's targeted re-check added four optional nits, applied directly: the Apprise/Pinglet credential re-entry wording in §5, a blank line that split a markdown table (none remains), commit-placement clarity for the 503/attempt-count tests in §4.2 and §7, and R2's "covered in the docs" wording narrowed to the common case only.

---

## 1. Introduction

### 1.1 Goal

Move Charon to Hermes `v0.6.2` and bring Charon's own code, tests and docs in line with what changed upstream.

### 1.2 What changes for users

| Situation | Before | After |
| --- | --- | --- |
| A notification server answers with a redirect (any provider except email) | Charon counted it as delivered, although it does not follow redirects by default | The send fails, and **Send Test** says why and what to do |
| An Apprise server refuses the connection, cannot be reached, or answers 429 | One attempt, then the alert is lost | Up to three attempts |
| An Apprise server times out or answers 5xx | One attempt | Still one attempt, so no duplicate alerts |
| An Apprise provider has a Tag and its custom template also sets `tag` | The template's tag won | The provider's Tag wins, and **Preview** shows that |
| A custom Apprise template sets `template` (values for `${NAME}` markers saved on the Apprise server) | Refused | Allowed (D1) |

### 1.3 Non-goals

- Turning redirects on by default, or documenting `CHARON_NOTIFY_MAX_REDIRECTS` for users.
- Fixing the redirect limit's off-by-one in `internal/network/safeclient.go` (F1, already filed).
- Send-time template checks for Pinglet (`StyxWorks/charon#2369`).
- No API route, database schema or migration changes.

---

## 2. Research Findings

### 2.1 How this was checked

The full `v0.6.0..v0.6.2` diff was read. Non-test Go changes are limited to `providers/apprise/apprise.go`, `transport/retry.go` and `transport/wrapper.go`. No exported symbol was removed or changed signature. The only API addition is `transport.Request.RetryOnlyIfUnsent`.

Charon at `7f2245ba5` was then built and tested against `v0.6.2` using a temporary mod file outside the repo:

- `go build` and `go vet` need no source changes in the two affected packages (`internal/services`, `internal/api/handlers`).
- `go mod tidy` changes exactly one line in `go.mod` and the two Hermes lines in `go.sum`. No indirect dependency moves. `go.work.sum` has no Hermes entry.
- The notification-related tests in both packages were run. **Three tests fail, not the two named in #2372:**

| Test | File | Why it fails |
| --- | --- | --- |
| `TestPingletRedirect_DoesNotForwardAuthorization` | `notify_pinglet_dispatch_test.go:316` | Cross-host redirect is now refused |
| `TestAppriseRedirect_DoesNotForwardAuthorization` | `notify_apprise_security_routing_test.go:146` | Same |
| `TestNotifyTransportWrapper_AppriseDoesOneAttemptOnServerError` | `notify_transport_profile_test.go` | It expects an Apprise send under the *default* profile to try a 503 three times. Hermes now stops after one |

The full backend suite was not run. QA does that (§6).

### 2.2 Redirects, observed through Charon's production wrapper

`CHARON_NOTIFY_MAX_REDIRECTS` defaults to `0`. At `0`, `NewSafeHTTPClient` returns `http.ErrUseLastResponse`, so the 3xx reaches Hermes as the final response. Hermes used to treat anything below 400 as success. **That makes the new failure the default behaviour for every user, not only for those who set the variable.**

| Limit | Status | Target | Result with v0.6.2 | Requests at target |
| --- | --- | --- | --- | --- |
| unset (0) | any of 301, 302, 303, 307, 308 | any | `provider returned status 30x` | 0 |
| 1 | any | any | `outbound request failed: connection failed` (F1) | 0 |
| 2 | 301, 302, 303 | any | `provider returned status 30x: redirect would change the request method and was not followed` | 0 |
| 2 | 307, 308 | same origin | Delivered as `POST`, with body and `Authorization` intact | 1 |
| 2 | 307, 308 | other host or port | `provider returned status 30x: redirect to another host was not followed` | 0 |

None of the rows above is retried.

**Exception: a malformed `Location` header.** If a 301, 302, 303, 307 or 308 carries a `Location` that cannot be parsed, `net/http` returns an error before any redirect check runs, at every limit. Hermes's `INTEGRATION.md` documents this. Observed through Charon's wrapper with `Location: http://[bad`:

| Provider | Requests sent | Error |
| --- | --- | --- |
| Webhook, Gotify (default retry rule) | 3 | `outbound request failed: connection failed` |
| Apprise (`RetryOnlyIfUnsent`) | 1 | same |

This is upstream behaviour. Charon cannot correct it, because the error text no longer mentions a redirect. It is recorded as F6 and not patched here.

**A failed redirect does not always mean "not delivered".** Some webhook endpoints process the `POST` and then answer 302 or 303. Those were reported as delivered and are now reported as failed. The docs must say so (§5).

### 2.3 Charon's address checks still run on every redirect

This was checked and is **not a regression**. `applyRedirectGuard` runs in this order: the client's own `CheckRedirect` (Charon's limit and `validateRedirectTarget`), then `validateDestination` (Charon's `notifyURLValidatorFor`), then the redirect status, then the same-origin rule. Hermes adds a check on top of Charon's and removes none. Hermes now guards a copy of the client, which does not affect Charon because the factory builds a new client per send. The dial guard still applies to every connection. Two tests pin this, one for each of Charon's two checks (§4.2).

### 2.4 Retries: the single-attempt workaround can go

`retryAllowed` in Hermes `transport/retry.go`, with `RetryOnlyIfUnsent` set, permits a retry only when the send context is live, no redirect was attempted, and either the response was 429, or the error is a `*net.OpError` with `Op == "dial"` and no request headers were written.

Hermes states two conditions for this to be safe. Charon meets both:

| Hermes's condition | Charon |
| --- | --- |
| The transport does not retry or follow redirects itself | `NewSafeHTTPClient` sets `DisableKeepAlives: true`, so `net/http` never replays a request on a reused connection. `notifySchemeRouter` only forwards |
| `Op: "dial"` is reported only before any byte is sent | `safeDialer` returns the `net.Dialer` error unchanged for connection failures |

Observed with a 30 s, three-attempt profile: refused port, 3 dials; 429 twice then 200, 3 requests and success; 503, 1 request; client timeout, 1 request.

**Precise limit of the improvement:** a DNS failure is still not retried. The URL check looks the host up before the first attempt, and `safeDialer`'s own lookup error is not a dial error. Docs must not promise a retry for it.

**Time budget:** three failed dials take about 16 s (3 x 5 s plus backoff), which is inside the 60 s send limit and the browser's 30 s API timeout. Slow 429 answers could reach the 60 s limit. The send context then ends the send, and `retryAllowed` checks that context.

**Backoff in v0.6.2** uses `time.Sleep`, so a cancelled send (for example at shutdown) is noticed only after the current wait. With Charon's settings (200 ms base, three attempts) there are at most two waits, of up to 300 ms and 600 ms. The 2 s `MaxDelay` cap is never reached. This is acceptable. The next Hermes release makes the wait cancellable and adds a new error text (F7).

### 2.5 Tag precedence and a silent preview drift

Hermes now overwrites a rendered `tag` whenever `Config.Tag` is non-empty. `providerConfigMap` already passes `Tag` through, so dispatch needs no change.

**Preview does.** `applyAppriseDefaults` (`notify_apprise.go:331`) still sets the tag only when the template did not. Observed for a template `tag` of `fromtemplate` and a provider tag of `ops`: preview shows `fromtemplate`, the real send carries `ops`. The existing drift test (`TestRenderApprisePreview_MatchesTheRealSenderPayload`) has no case with both, so **it stays green while preview is wrong**. `type` and `format` are unchanged: a template value still wins.

### 2.6 Allowed template keys

| | Hermes v0.6.0 | Hermes v0.6.2 | Charon today |
| --- | --- | --- | --- |
| Allowed keys | anything | `body`, `title`, `type`, `format`, `tag`, `template` | `body`, `title`, `type`, `format`, `tag` |

Charon's list is a subset of Hermes's, so **no saved template that works today starts to fail**.

`template` is an Apprise API field: a JSON object of values for `${NAME}` markers in a saved configuration. The Apprise API rejects any other JSON shape with a 400.

**Charon's guard stays.** Hermes's new check does not replace it:

- It also checks the body, `type` and `format` before Hermes runs, and gives save-time and preview feedback.
- It returns a fixed message. Hermes's error quotes the offending key, which can come from event text and would then be logged.

### 2.7 Test-failure message

`classifyProviderTestFailure` (`notification_provider_handler.go:161`) turns a 3xx into `Provider rejected the test request (HTTP 301)`. That does not tell the user what to do. The UI shows the server's message as is, so a clear message needs a backend change only and no translation keys.

### 2.8 Version strings

| Where | Action |
| --- | --- |
| `backend/go.mod`, `backend/go.sum` | Bump |
| `ARCHITECTURE.md:134` and `:388` | Update version |
| `backend/internal/services/notify_apprise.go:28,31,295` (comments naming v0.6.0) | Update version. The mirrored pattern, enums and built-in template are unchanged upstream |
| Pinglet comments naming v0.5.0 | Leave. They record where the values came from, and Hermes's Pinglet code has not changed |

---

## 3. Technical Specifications

### 3.1 Requirements (EARS)

- **E1** WHEN a notification server's final answer is a 3xx, Charon SHALL treat the send as failed and SHALL NOT retry it. *Exception (F6):* a redirect with an unparseable `Location` SHALL still fail, but providers other than Apprise may retry it up to the attempt limit.
- **E2** WHEN a test send fails with an error that reports status 301, 302, 303, 307 or 308, the API SHALL answer `PROVIDER_TEST_REDIRECTED` with a message telling the user to enter an address that answers directly. *Exceptions:* the error reports no status, so the answer stays `PROVIDER_TEST_UNREACHABLE`, when the `Location` is unparseable (F6), or when Charon's own check refuses the redirect (over a non-zero limit, or a blocked target). The last two need `CHARON_NOTIFY_MAX_REDIRECTS` to be set, so they never occur by default.
- **E3** WHEN a redirect leaves the origin of the request, no request and no credential SHALL reach the redirect target.
- **E4** WHEN an Apprise connection cannot be dialled or the server answers 429, Charon SHALL make up to three attempts within the send time limit.
- **E5** WHEN an Apprise request may have been delivered (timeout, 5xx), Charon SHALL NOT repeat it.
- **E6** WHEN an Apprise provider has a Tag, preview and send SHALL both use it in place of a template `tag`. WHEN the Tag is blank, both SHALL keep the template's `tag`.
- **E7** WHERE a custom Apprise template renders `template` as a JSON object, Charon SHALL accept it on save, preview and send. Any other shape SHALL be refused.
- **E8** Any key outside the six allowed SHALL still be refused before a request is made.

### 3.2 Retry profile: `notify_client_adapter.go`

- Add `const notifyMaxAttempts = 3`, used by both profiles.
- `appriseTransportProfile` becomes `{timeout: appriseClientTimeout, maxAttempts: notifyMaxAttempts}`.
- Rewrite its comment: the longer timeout is needed because the server answers only after its whole fan-out, and Hermes limits Apprise retries to failed dials and 429.
- Keep the `notifyTransportProfile` type. The timeout still differs per provider, and removing one field would touch many call sites for no gain here.

### 3.3 Preview: `applyAppriseDefaults` in `notify_apprise.go`

A non-empty trimmed `settings.Tag` is always written to `payload["tag"]`. `type` and `format` keep their "only if unset" rule. Update the function comment to state both rules.

### 3.4 Template keys: `notify_apprise.go`

- Add `"template": true` to `appriseTemplateKeys`.
- In `parseApprisePayload`, when `template` is present it must decode to a JSON object (`map[string]any`). `null`, strings, arrays and numbers are refused with field `config`. Values are not inspected.
- Messages:

| Case | Message |
| --- | --- |
| Key not allowed | `Custom template may only set body, title, type, format, tag and template` |
| `template` is not an object | `Custom template field "template" must be an object of names and values` |

`notify_template_guard.go` needs no logic change, because it calls `validateApprisePayload`. Only correct its map comment if it still refers to an earlier PR or spec label.

### 3.5 Test-failure classification: `notification_provider_handler.go`

- After the per-type `providerStatusMessages` lookup, status 301, 302, 303, 307 or 308 returns:

| Field | Value |
| --- | --- |
| code | `PROVIDER_TEST_REDIRECTED` |
| category | `dispatch` |
| message | `The server answered with a redirect (HTTP 301), which Charon did not follow. Enter the address that answers directly, not a sign-in page, then test again` (with the real status) |

- Never append Hermes's hint to this message. It adds nothing useful for the user.
- Other 3xx statuses, such as 300 and 304, keep the generic `PROVIDER_TEST_REMOTE_REJECTED` message. They do not point to a new address, so the advice would be wrong.
- `ErrCustomTemplatePayloadRefused` message becomes: `The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format, tag and template`.

HTTP status and response shape of the test endpoint do not change.

### 3.6 Frontend

`notificationProviders.appriseTemplateHelp` in **all 28** `frontend/src/locales/*/translation.json` files. All 28 currently hold the same English text, so they all get the same new text:

> Custom templates must include "body" and may set only "title", "type", "format", "tag" and "template". If you fill in the Tag field under Advanced, it replaces a "tag" set here. Insert every value with toJSON, for example "body": {{toJSON .Message}}, never "{{.Message}}" in quotes. A send whose template produces anything else is refused.

`notificationProviders.appriseTagHelp` is updated in the same pass. Today's text says a blank tag notifies untagged destinations, which is not true when a custom template sets a tag. All 28 files hold the same English text and get:

> Only notify destinations with this tag. Use a comma for OR and a space for AND. Leave blank to notify destinations that have no tag, unless your custom template sets a tag.

The Tag field sits in the collapsed Advanced section (`AppriseProviderFields.tsx`), so the text says where to find it. No component changes.

### 3.7 Error handling and edge cases

| Case | Outcome |
| --- | --- |
| 301, 302, 303, 307, 308 | Failure, `PROVIDER_TEST_REDIRECTED` |
| 300, 304 or any other 3xx | Failure, `PROVIDER_TEST_REMOTE_REJECTED` with the status |
| Redirect with an unparseable `Location` | Failure, `PROVIDER_TEST_UNREACHABLE`. Up to 3 requests, or 1 for Apprise (F6) |
| Redirect refused by Charon's own check, with a non-zero limit | Failure, `PROVIDER_TEST_UNREACHABLE`. Not retried |
| Web Push endpoint answers 3xx | Counts as a failed send. It is not treated as "subscription gone", which matches only 404 and 410 |
| Event send meets a 3xx | One error log line with provider name and status. No `Location` value is logged |
| Provider Tag is only spaces | Treated as blank, so the template's tag is kept |
| Template renders `"template": {}` | Accepted |
| Template renders `urls`, `attach` or an escaped form of them | Refused, nothing sent |

---

## 4. Test Plan

### 4.1 The two redirect tests: rewrite as refusals

**Decision: option (a) for both tests, plus one shared test for the redirects Hermes still follows.** The old tests relied on Go dropping `Authorization` across hosts. That can no longer be reached. The refusal is the stronger guarantee, because the target now receives nothing at all.

Rename to `TestPingletRedirect_ToAnotherHostIsRefused` and `TestAppriseRedirect_ToAnotherHostIsRefused`. Keep the setup, including the limit of `2`: it proves that the origin rule refuses the redirect and not the default limit of `0`. Each asserts:

- `Send` returns an error containing `provider returned status 307` and `redirect to another host`.
- The first server received exactly one request, with `Authorization` present. The Pinglet test must record the first hop, which it does not do today.
- The target received **0** requests.
- The error text contains neither the credential nor the target URL.

### 4.2 New and changed tests

| File (under `backend/internal/`) | Test |
| --- | --- |
| `services/notify_client_adapter_test.go` | New `TestNotifyTransportWrapper_RedirectPolicy`, a table over the wrapper built by `newNotifyTransportWrapper` with `CHARON_ENV=test`: limit unset with 301, 302, 307 fails; limit 2 with 307 and 308 to another path on the same server is delivered as `POST` with the same body and `Authorization`; limit 2 with 302 fails; limit 2 with 307 to another port fails. Every failing row asserts 0 requests at the target |
| `services/notify_private_policy_test.go` | New, all under `notifyAddressPolicy{privateNetworks: true}` (no `CHARON_ENV`), limit 2, same-origin 307, Apprise sender. This is the `notifySchemeRouter` client that self-hosted Apprise uses in production. |
| same: followed | Server listens on `127.0.0.2`, and `notifyTestExactAllow` allows that address. The redirect is delivered once as `POST` with body and `Authorization` |
| same: **Charon's URL validator refuses the hop** | Same server. `notifyLookupHost` is stubbed to answer `127.0.0.2` until the first request arrives, then a public address. Expect an error, exactly 1 request in total, and 0 at the redirect's path |
| same: **Charon's client hook refuses the hop** | Server listens on `127.0.0.1`, with that exact address allowed. The first request passes, but `validateRedirectTarget` refuses a redirect to a loopback literal. Same expectations |
| `services/notify_transport_profile_test.go` | Rewrite the 503 test **in Commit 1 only**: Apprise makes 1 attempt under both profiles, and Gotify makes 3 — true already at the bump alone, since `RetryOnlyIfUnsent` blocks a 503 retry regardless of `maxAttempts`. Leave this assertion at 1 attempt through Commit 1. **Only in Commit 2**, once `appriseTransportProfile.maxAttempts` actually changes from 1 to 3, rename the test and change its expectation to 3 attempts and 30 s. The comments in both commits must say Hermes is the reason, and Commit 2's commit message must note that this is where the attempt count changes, not Commit 1 |
| same | **Replace** `TestNotificationService_WrapperForAppliesTheTypeProfile`. Counting attempts on a 503 no longer tells the profiles apart. The new test shortens `appriseTransportProfile.timeout` to 100 ms (restored in cleanup) and uses a server that answers after 400 ms. Through one service's `wrapperFor`, the Apprise send must fail with `request timed out` and the Gotify send must succeed. Must not run in parallel |
| same | New: Apprise with 429, 429, 200 succeeds after 3 requests |
| same | New: Apprise to a closed local port dials 3 times. Count calls to a `network.DialGuard`, and compare with a one-attempt profile rather than a fixed number, because the guard can run more than once per dial |
| same | New: Apprise with a server slower than a short test timeout receives exactly 1 request |
| `services/notification_service_template_test.go` | Add drift cases: provider tag plus template tag; blank provider tag plus template tag; template with a `template` object. The first must fail before §3.3 is applied |
| `services/notify_apprise_test.go` | Accept `template` objects, including `{}`. Refuse `null`, string, array and number. Update the expected message |
| `services/notify_template_guard_test.go` | Allow `template` in case 5. New key-drift test: for each of the six keys, and for `urls`, `attach`, `attachment` and `tags`, Charon's `validateApprisePayload` and the unwrapped Hermes sender agree on accept or refuse. New accepted-behaviour test (R5): a template written as `"{{.Message}}"`, with event text that injects a `template` object, is sent with that object; the same template with text that injects `urls` or `attach` is refused; and with `toJSON` the first text arrives as plain body text |
| `services/notification_apprise_provider_test.go` | Update the expected message (`:130`) |
| `api/handlers/notification_provider_apprise_classify_test.go` | Refusal text names `template`. `apprise payload key "x" is not allowed (allowed: ...)` gives the settings message and does not echo the key |
| `api/handlers/` (existing general classifier test file) | New table: 301, 302, 303, 307, 308 for `webhook`, `pinglet` and `apprise`, with and without a Hermes hint, all give `PROVIDER_TEST_REDIRECTED`. 300, 304 and 400 give `PROVIDER_TEST_REMOTE_REJECTED`. `outbound request failed: connection failed` stays `PROVIDER_TEST_UNREACHABLE`, which records the E2 exceptions |
| `frontend/src/__tests__/appriseLocales.test.ts` | Every locale's `appriseTemplateHelp` contains `"template"` and `toJSON`, and every `appriseTagHelp` mentions the custom template |

The malformed-`Location` retry (F6) gets no test. It is upstream behaviour we want changed, and a test would lock it in.

### 4.3 Proof that the new safety tests can fail

Drafts of these tests were run against `v0.6.2` outside the repo, first unmodified (all pass), then with one check removed at a time:

| Check removed | Test that failed |
| --- | --- |
| Hermes's call to Charon's URL validator on each redirect | Validator refuses the hop: the target received the request |
| `CheckRedirect` copied onto the `notifySchemeRouter` client | Client hook refuses the hop: the target received the request |
| Per-type profile in `wrapperFor` | Timeout test: the Apprise send succeeded |

In each run only that one test failed. `127.0.0.2` works on Linux, which CI uses. On macOS that address needs an alias, so the two tests using it must skip with a clear reason if they cannot listen there, but only when `runtime.GOOS` is not `linux`.

### 4.4 Playwright

`tests/settings/apprise-notification-provider.spec.ts:697`: update the mocked refusal text. No new spec is planned: the UI shows whatever message the API returns, no component changes, and that path is already covered. Run:

```bash
npx playwright test tests/settings/apprise-notification-provider.spec.ts tests/settings/notifications-payload.spec.ts --project=firefox
```

---

## 5. Documentation

| File | Change |
| --- | --- |
| `ARCHITECTURE.md`, technology table (Notifications row) and Service Layer (NotificationService) | Version `v0.6.2`. Add `template` to the guard's key list. Replace "30 s timeout, one attempt, no retries" with "30 s timeout; Hermes retries only failed connections and 429". Add one sentence: a 3xx is a failure, and redirects are off by default and never cross origins |
| `docs/features/notifications.md`, "Tags for Apprise" | A tag entered in Charon replaces any `tag` in a custom template. Leave it blank to let the template choose. Qualify the "No tag means only untagged destinations" bullet: this holds unless a custom template sets a tag |
| same, "Message templates for Apprise" | Add `"template"`, with one sentence: it fills in `${NAME}` markers in a configuration saved on the Apprise server, and most people do not need it |
| same, "Apprise troubleshooting" | New refusal message text |
| same, "Apprise notes for administrators" | Charon waits up to 30 seconds. It tries again, up to three times in total, only if it could not connect or the server said it was too busy. It does not repeat a send that timed out or failed on the server, because that could deliver the alert twice |
| same, "Troubleshooting" | New "Server Answered With a Redirect" section, see below |
| `docs/issues/apprise-notification-provider-manual-testing.md` | Step 3: provider Tag replaces a template tag. Step 7: rename the heading to "Slow fan-out timing (30 s timeout)", which removes the older Apprise spec's "D2" label; keep the exactly-once checks; add a stopped-server check that expects retries. Step 13: new message text |

The troubleshooting section covers, in plain words:

- **Message:** the exact text from §3.5.
- **Why:** the address in the provider points somewhere that forwards to another address, for example `http://` to `https://`, or an old name to a new one. Earlier versions of Charon marked these alerts as sent even though they usually never arrived.
- **Fix, if the server moved:** enter the address the server really uses, for example the `https://` form or the new name. Check the server's own settings or documentation for it.
- **Fix, if the server is behind a login page:** a single sign-on or login page in front of the server redirects Charon to sign in. **Do not enter the sign-in page's address.** Use the server's direct address on your own network, or tell the login tool to let the notification path through without a sign-in. The direct address may need the switch in "Notification Servers on Your Own Network".
- **Do not paste a webhook address into a browser to test it.** Many of them contain a secret, which would stay in the browser's history.
- **Apprise and Pinglet:** changing the server address, even from `http://` to `https://`, counts as a new address, so the saved credential must be entered again (Basic Auth for Apprise, the API key for Pinglet — `notify_pinglet.go:351`) when the form asks for it.
- **Exception:** a few custom webhook services accept the alert and then redirect. If alerts arrive but Charon reports a failure, use an address that answers directly.

**Release notes.** The public changelog shows commit subjects word for word, so the subjects in §7 are written for users. Commit 5 carries the redirect change for users. The PR description must include the table in §1.2 and the redirect explanation, including the login-page case.

---

## 6. Implementation Plan and Acceptance Criteria

| Phase | Work | Size |
| --- | --- | --- |
| 1 Tests | Failing tests first within each commit | Small |
| 2 Backend | Commits 1 to 5 | Small to medium |
| 3 Frontend | Locale text, in Commit 4 | Small |
| 4 QA | Definition of Done | Medium |
| 5 Docs | Commit 6 | Small |

Accepted when:

- [ ] `go.mod` pins `v0.6.2`, and `go mod tidy` leaves no further diff.
- [ ] E1 to E8 are each covered by a passing test.
- [ ] No cross-origin redirect target receives a request in any test.
- [ ] Preview and send match for every drift case.
- [ ] All 28 locales are updated.
- [ ] No reference to Hermes `v0.6.0` remains outside `docs/plans/` and `docs/reports/`.
- [ ] Definition of Done passes: targeted Playwright, patch report, backend and frontend coverage of at least 85%, `make lint-backend`, type-check, both builds. CodeQL and Trivy run in CI, because this is a `fix` with no new feature surface. No GORM scan is needed, because no model or query changes.
- [ ] Manual checklist steps 3, 7 and 13 are re-run against a throwaway Apprise container.

---

## 7. Commit Slicing Strategy

**Decision: one branch, one PR, six ordered commits.** This is too broad for a direct commit to `development`: it changes behaviour, tests, UI text and docs. Every commit builds and passes its gate.

| # | Subject | Files | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `fix(deps): update module github.com/styxworks/hermes to v0.6.2` | `backend/go.mod`, `backend/go.sum`, version strings (§2.8), the two redirect tests (§4.1), the 503 test (still 1 attempt — §4.2), the private-network redirect tests | PR #2374 merged | `go build ./...`; `go test ./internal/services/... ./internal/api/handlers/...` |
| 2 | `fix(notifications): retry Apprise sends that could not reach the server` | `notify_client_adapter.go`, `notify_transport_profile_test.go` (attempt count changes to 3 here, per §4.2) | 1 | `go test ./internal/services/...` |
| 3 | `fix(notifications): show the tag Apprise will really use in the preview` | `notify_apprise.go`, `notification_service_template_test.go` | 1 | same |
| 4 | `fix(notifications): allow the template field in custom Apprise templates` | `notify_apprise.go`, `notify_template_guard.go` (comment only), guard text in `notification_provider_handler.go`, their tests, 28 locale files, `appriseLocales.test.ts`, the Playwright mock text | 1, D1 | Backend tests above; `npx vitest run src/__tests__/appriseLocales.test.ts src/pages/__tests__/Notifications.apprise.test.tsx`; type-check; targeted Playwright |
| 5 | `fix(notifications): report redirected notifications as failed and explain why` | `notification_provider_handler.go`, classifier tests | 1, D2 | `go test ./internal/api/handlers/...` |
| 6 | `docs: describe notification redirect failures and Apprise retries` | §5 files | 1 to 5 | `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict` |

Notes:

- Commit 1 uses `fix(deps):` because that is what `renovate.json` and recent history use. It triggers a release, as `deps:` does. The visible effect of the bump, redirects now failing, is announced by Commit 5's subject instead, so the dependency entry stays easy to find.
- The three broken tests are fixed **in** Commit 1, so no commit is red.
- No commit uses the `(security)` scope.

**Rollback:** revert the whole PR. There is no migration. After a rollback, an Apprise template that uses `template` is refused at send time and must be edited. Commits 2 and 3 must never be kept without Commit 1: on `v0.6.0`, three attempts could deliver duplicate alerts, and the preview would show the wrong tag.

---

## 8. Priorities & Ordering

**Origin:** our own follow-up, not a user-submitted issue. No unrelated `feat` work competes with it. It starts as soon as PR #2374 merges, and should reach `main` together with the Apprise provider so that Apprise's first release already has these fixes.

**Order inside the PR:** the bump and its test repairs come first because everything depends on them. Behaviour fixes follow, then docs.

| ID | Finding | Severity | Disposition |
| --- | --- | --- | --- |
| F1 | The safe client follows one redirect fewer than its limit, so `CHARON_NOTIFY_MAX_REDIRECTS=1` follows none and reports "connection failed" | Low | Already filed as `StyxWorks/charon#2310` and `#2332`, which are duplicates. Suggest closing one. After this PR. The tests here use a limit of 2 and stay valid once it is fixed |
| F2 | Preview shows the wrong tag after the bump, and no existing test notices | Medium | In this PR, Commit 3 |
| F3 | A third test breaks that #2372 does not list | Blocks CI | In this PR, Commit 1 |
| F4 | A redirect test failure gives no useful advice | Low, but every affected user sees it | In this PR, Commit 5 |
| F5 | Pinglet custom templates are not checked at send time | Low | Already filed as `StyxWorks/charon#2369`. After this PR |
| F6 | Hermes retries a redirect whose `Location` cannot be parsed, for every provider except Apprise, and reports it as a connection failure. A server that accepted the alert first could receive it three times | Low: needs a broken server, and v0.6.0 has the same retry | Upstream: `StyxWorks/hermes#154`. Suggested fix: treat it as a final 3xx |
| F7 | The next Hermes release returns `outbound request cancelled: ...` when a send runs out of time. `classifyProviderTestFailure` does not know that text and would show "Provider test failed" | Low, future only. `v0.6.2` never produces it | Not in this PR. Handle it in the bump that brings it in |

No critical or high finding was made. F6 is filed as `StyxWorks/hermes#154`.

---

## 9. Risks

| ID | Risk | Mitigation |
| --- | --- | --- |
| R1 | Users with a redirecting address see new failures after upgrading | Intended: those alerts usually never arrived. Clear message (Commit 5), docs including the login-page case, and PR notes |
| R2 | A webhook that accepts the alert and then redirects is reported as failed although it was delivered | Not retried when the `Location` is valid, so no duplicates. With an unparseable `Location`, providers other than Apprise may send up to three times (F6). The bump does not introduce this and it is upstream behaviour Charon cannot fix on its own (F6, `StyxWorks/hermes#154`). The docs (§5) cover only the common, valid-`Location` case; the rare up-to-three-sends case is not called out there, by design — it needs a broken server's malformed `Location` header to trigger |
| R3 | A reviewer reads the redirect change as losing Charon's private-address checks | It does not. See §2.3 |
| R4 | Restored retries deliver duplicate Apprise alerts | Only failed dials and 429 are retried. Tests pin one request for 503 and for a timeout. A proxy that answers 429 *after* forwarding the request could still cause a duplicate. This is accepted as very unlikely |
| R5 | Allowing `template` gives unescaped event text a new field to set | Accepted with D1. Limits: the form and docs both require `toJSON`, which prevents it; `template` must be an object; `urls` and `attach` are still refused on every send; and it has an effect only if the saved Apprise configuration uses `${NAME}` markers. A test records the behaviour |
| R6 | A saved Apprise provider with both a Tag and a template `tag` changes audience | Docs and help text. Exposure is small, because Apprise has not reached `main` yet |
| R7 | Renovate opens its own `v0.6.2` PR | Its CI would fail on the three tests. Close it in favour of this PR |
| R8 | A future Hermes release changes the allowed keys | The key-drift test fails on that bump |

---

## 10. Decisions

### 10.1 Settled

- **S1** One separate PR after #2374, which stays on `v0.6.0`.
- **S2** Target `v0.6.2` directly, not `v0.6.1`.
- **S3** Restore the default attempt count for Apprise and keep the 30 s timeout, as the Hermes notes suggest. Verified in §2.4.
- **S4** Redirect tests assert refusal (§4.1), and separate tests pin Charon's own checks (§4.2).
- **S5** Charon's send-time guard stays (§2.6).

### 10.2 Approved by the user (2026-12-22)

- **D1, allow Apprise's `template` field in custom templates. Approved: yes.**
  It matches Hermes and makes a real Apprise feature usable. The cost: if an admin ignores the `toJSON` rule and writes `"{{.Message}}"`, crafted event text could add a `template` object, which Charon refuses today. That matters only if the Apprise server's saved configuration uses `${NAME}` markers, where such a value could change part of a destination address. The same mistake can already change `tag`, `type` and `title`. The docs and the form both warn against it.

- **D2, a specific redirect message and the new code `PROVIDER_TEST_REDIRECTED`. Approved: yes.**
  This goes slightly beyond #2372, which asks only for release notes. Without it, affected users see only "Provider rejected the test request (HTTP 301)". Commit 5 proceeds as specified.
