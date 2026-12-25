# QA Report: Notification Engine v0.12.0 (`fix/hermes-v0.12`)

- **Date:** 2026-12-25
- **Branch:** `fix/hermes-v0.12`, commits `344f9d9ea` and `378c3a60d`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for the update of `github.com/styxworks/hermes` from v0.11.0 to v0.12.0 and the matching Charon changes
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every check that was run passed. The first `make lint-backend` run failed on two test files and passed after the fix (section 3). CodeQL, Trivy, the full browser suite and the other browsers were not run here and are left to CI.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Playwright, targeted (Firefox, one worker) | PASS | 193 passed |
| Playwright, `security-tests` (one worker) | PASS | 138 passed |
| GORM scan | Not triggered | No model, query or migration changed |
| Backend tests with `-race` | PASS | 0 failed, no data race reported |
| Backend coverage | PASS | 94.7% statements, 93.7% lines (minimum 87%) |
| Patch coverage, from `origin/development` | PASS | 100%, 21 of 21 lines |
| Go vulnerability check | PASS | No vulnerabilities found |
| Frontend tests, types and build | Not run | No frontend file changed |
| Lefthook pre-commit on the 10 changed files | PASS | 10 passed, 13 had no matching files |
| `go build ./...` | PASS | |
| `make lint-backend` (run last) | PASS | 0 issues, after the fix in section 3 |
| CodeQL and Trivy | Left to CI | Fix with no new feature |

The Firefox specs are the five `settings/notification*` specs, the seven provider specs (Slack, Pushover, Pinglet, Telegram, ntfy, Apprise, email), `settings/smtp-settings`, `e2e/notifications-webpush` and `a11y/notifications`. The count includes the sign-in setup step of each group. The `security-tests` spec is `security-enforcement/authorization-rbac`.

Some Playwright groups first ran at the same time by mistake. Those results were discarded, the affected groups were run again one after the other, and the numbers are from the separate runs. A first backend run was stopped by a time limit set for this check that was too short, with no failed test, and was then run again to the end.

## 2. Checks on a running server

The backend was built from `origin/development` (v0.11.0) and from this branch (v0.12.0), and both ran against copies of the same database. A small local program stood in for every service on a Docker network with no route to the internet. No message reached a real service.

### Saved providers keep delivering

The database held 44 providers: 27 saved through the API of the older build, and 17 written directly to the database to cover older or unusual rows. They cover all eleven types: Discord, Slack, Gotify, ntfy, webhook, Telegram, Pushover, Pinglet, Apprise, Web Push and email, with minimal, detailed and custom templates.

| Check | Result |
| --- | --- |
| Real alert: requests received from both builds | 42 and 42, the same except for one Telegram row (below) |
| Send Test: requests received from both builds | 40 and 40, the same except for the same Telegram row |
| Send Test: answers from both builds | The same for all 44 providers |
| Email Send Test with its recipients, this branch | Delivered to both recipients |

- A Telegram chat ID with spaces around it is delivered as before.
- A Telegram token with spaces around it is now sent without them. The older build kept them in the request address.
- Three rows did not deliver with either build, for reasons in the test data: a host name the test network did not have, a certificate that did not cover an IP address, and a Discord address stored with spaces around it.

### Stored settings that v0.12.0 refuses

90 rows with unusable settings were written directly to the test database next to 6 working providers. Charon refuses most of them on save.

| Check | Result |
| --- | --- |
| Send Test answers 400 with a fixed message | PASS for all 90 |
| Dispatch logs a line for each | PASS for all 90 |
| The 6 working providers still get the alert | PASS, including both email recipients |
| Nothing is sent for a refused row | PASS |

- Telegram, Pushover, Slack, ntfy, Pinglet and Apprise settings that got the general "Provider test failed", or a "could not reach" answer, on the older build now get an answer that names what to check.
- Three Pinglet rows and one Apprise row whose stored settings are not readable JSON still get "Provider test failed", as before. A blank email recipient list does too.
- Five kinds of unusable Web Push settings and four unusable subscriptions were also tried. Each answered with the Web Push settings message, and a repaired provider delivered again.

### Logs and answers

The refused rows, the Web Push rows, and 144 save and preview requests carried a marker in place of each token, key, password and address part. The requests covered addresses that cannot be parsed.

| Check | Result |
| --- | --- |
| Marker in the server log, with debug logging on | Not found |
| Marker in a Send Test answer or an in-app notification | Not found |
| Marker in an error answer from save or preview | Not found |

### ntfy topic

| Check | URL with no topic | Template sets the topic |
| --- | --- | --- |
| Save | Refused (400) | Saved |
| Preview | Refused (400) | Rendered |
| Send Test | Refused (400) | Delivered to the template's topic |
| Edit of a linked saved template | Refused (400) when the edit removes the topic | Saved when the edit changes the topic |
| Start-up check | Warning logged | No warning |

Save and preview were checked with `https://host`, `https://host/` and an address with an invalid topic, each with the minimal, detailed and custom templates.

## 3. Fixed after the first run

`make lint-backend` first reported sample values in two new tests as possible hardcoded credentials (gosec G101). Both are made-up test values, and each is now marked with a `#nosec G101` comment and a reason. The same commit adds the API key to the list in the Pinglet settings message and in the matching line of the notifications guide.

After that commit, `make lint-backend` reported 0 issues and the pre-commit hooks passed. The Playwright, coverage and running-server results above come from the first commit.
