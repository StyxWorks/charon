# QA Report: Notification Engine v0.11.0 (`fix/hermes-v0.11`)

- **Date:** 2026-12-24
- **Branch:** `fix/hermes-v0.11`, commits `a00fbc83b` and `aefa47253`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for the update of `github.com/styxworks/hermes` from v0.7.2 to v0.11.0 and the matching Charon changes
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every check that was run passed. CodeQL, Trivy, the full browser suite and the other browsers were not run here and are left to CI.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Playwright, targeted (Firefox, one worker) | PASS | 193 passed |
| Playwright, `security-tests` (one worker) | PASS | 138 passed |
| GORM scan | Not triggered | No model, query or migration changed |
| Backend tests with `-race` | PASS | 0 failed, no data race reported |
| Backend coverage | PASS | 94.7% statements, 93.7% lines (minimum 87%) |
| Patch coverage, from `origin/development` | PASS | 100%, 11 of 11 lines |
| Go vulnerability check | PASS | No vulnerabilities found |
| Frontend tests, types and build | Not run | No frontend file changed |
| Lefthook pre-commit on the 19 changed files | PASS | 10 passed, 13 had no matching files |
| `go build ./...` | PASS | |
| `make lint-backend` (run last) | PASS | 0 issues |
| CodeQL and Trivy | Left to CI | Fix with no new feature |

The Firefox specs are the five `settings/notification*` specs, the seven provider specs (Slack, Pushover, Pinglet, Telegram, ntfy, Apprise, email), `settings/smtp-settings`, `e2e/notifications-webpush` and `a11y/notifications`. They ran in eight groups, and the count includes the sign-in setup step of each group. A first attempt was stopped because two groups ran at the same time by mistake. All groups were then run again one after the other, and the numbers are from that run.

The `security-tests` spec is `security-enforcement/authorization-rbac`, which uses the notification and SMTP settings API.

## 2. Checks on a running server

The server ran from an image built from this branch. Small local programs stood in for each service over HTTPS, on a separate Docker network. No message reached a real service. The same data was used first with a build of `origin/development` (v0.7.2) and then with this branch, and the requests from both were compared.

The only differences between the two builds were the Gotify address and the first line of the Discord, Slack and Telegram text.

### Gotify

| Saved address | Request before | Request on this branch |
| --- | --- | --- |
| Server only | `/` | `/message` |
| Server and `/` | `/` | `/message` |
| `/message` | `/message` | `/message` |
| `/message/` | `/message/` | `/message` |
| `/sub/path` | `/sub/path` | `/sub/path/message` |
| `/sub/path/message` | `/sub/path/message` | `/sub/path/message` |

- The `X-Gotify-Key` header was sent in every case.
- These providers were saved with the older build and sent on this branch without being edited. The saved addresses did not change.
- Send Test for a stored address with a username, with a fragment, or without a scheme answered 400 `PROVIDER_TEST_URL_INVALID` ("Provider URL is invalid or blocked"), and nothing was sent. The older build gave the same answer. Charon refuses to save such an address, so these rows were written directly to the test database.

### Discord, Slack and Telegram

| Check | Result |
| --- | --- |
| Preview, minimal and detailed: the title is on the first line of the text, once | PASS for all three |
| Send, minimal and detailed: the same first line reaches the receiver | PASS for all three |
| Custom template with its own text: preview and send are the same as before | PASS for all three |
| Uptime alert with several lines: title first, message lines kept | PASS for all three |

### Email

Uptime alerts were sent for a service whose name holds HTML markup, a line with only `.` and a line that starts with `.`.

| Check | None | STARTTLS | SSL |
| --- | --- | --- | --- |
| Test email and email provider test arrive | PASS | PASS | PASS |
| `<br>` between the lines of an alert | PASS | PASS | PASS |
| Markup in the message stays escaped | PASS | PASS | PASS |
| The `.` line gains no dot and does not end the message | PASS | PASS | PASS |

Raw bytes on the wire (part of one alert):

```text
&lt;script&gt;x&lt;/script&gt;<br>.<br>.dotline<br>Status: UP<br>
```

- The finished HTML is sent as one line, so a `.` line in a message is never a line of its own on the wire.
- Because of that, a temporary test (not kept in the repository) gave each of the three send paths a body with real `.` lines. On all three, the lines were sent as `..` and `..two`. That is the one added dot the mail standard asks for, and the receiving server removes it. The message ended only at its real end.
- There are three send paths: `smtp.SendMail`, `sendSTARTTLS` and `sendSSL`, all in `backend/internal/services/mail_service.go`. Each one writes the body through the `DATA` writer in `net/smtp`. No other backend code sends email.

### Other providers

| Provider | Test send, compared with v0.7.2 | Preview, compared with v0.7.2 |
| --- | --- | --- |
| Webhook | Same | Same |
| ntfy | Same | Same |
| Pinglet | Same | Same |
| Apprise | Same | Same |
| Pushover | Same | Same |
| Web Push | Delivered; the body is encrypted, so only its size and headers were compared | Same |

## 3. Notes

- A Gotify address that points to something other than the message endpoint, such as a relay with its own path, now gets `/message` added. `docs/features/notifications.md` explains this.
- Discord, Slack and Telegram custom templates do not get a title unless the template writes one. This is also in the documentation.
