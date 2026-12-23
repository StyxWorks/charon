# QA Report: Notification Type Switches (`fix/notification-type-switches`)

- **Date:** 2026-12-23
- **Branch / HEAD:** `fix/notification-type-switches` @ `e87645a78` (14 commits on top of `development`), plus the QA changes listed in section 6
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for: one shared list of provider types, feature flags that report the switches sending uses, Send Test refusing switched-off types, Send Test for Web Push, the failure counting fix, docs, and test reliability fixes

## Verdict: PASS

No blocking findings. QA found one flaky browser test that this branch did not cause, and fixed it.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| F1 | Medium (flaky test) | Fixed | `crowdsec-console-enrollment` failed in two of its first two runs, on different tests. It lost clicks to an overlay that opens by itself |
| F2 | Low (UX) | Open, not from this branch | The overlay behind F1 also affects users. Filed as GitHub #2408 |
| F3 | Low (docs) | Fixed | The terminal steps for the switches fail with `Authorization header required` when Charon is opened by name over plain HTTP. The docs now say what to do |
| F4 | Low (dead code) | Fixed | `NotificationService.DispatchEnabled` was used only by tests. It is removed, and the tests read the same switch through `CheckProviderTypeSwitch` |

### F1 and F2: The CrowdSec page covers itself on load

- **Cause:** The page fetches the first preset by itself, and shows the full-screen loading overlay while it does. In a recorded run the mouse went down on "Rotate Key" and came up on the overlay, so the button got no click.
- **Fix in the test:** The spec does not use presets, so it now gives the page an empty preset list. No overlay opens. The full spec passed (37), and the tests that had failed passed again in a run of six repeats (32).
- **Not checked:** Other CrowdSec specs that open the same page have the same risk. They were not changed.
- **Fix in the product:** Show the loading state in the preset panel. This is tracked in #2408.

### F3: Signing in from a terminal by name

- **Cause:** Over plain HTTP, Charon marks the sign-in cookie as secure unless the address is `localhost` or a private IP address. `curl` then does not send it back. This is the intended behaviour, but the docs told readers to use whatever address they open Charon with.
- **Fix:** Both the Mac/Linux and the Windows steps now explain the message and say to use the HTTPS address or the private IP address.

## 1. Definition of Done

| Step | Command | Result | Numbers / notes |
| --- | --- | --- | --- |
| 0 | `skill-runner.sh docker-rebuild-e2e` | PASS | Built from the branch and healthy. Stopped and removed afterwards |
| 1 | Playwright, 24 spec files | PASS | **461 passed**, 1 skipped, 0 failed after the F1 fix. See section 2 |
| 1.5 | `scan-gorm-security.sh --check` | PASS | 0 critical, high or medium. 3 informational suggestions |
| 2 | `scripts/local-patch-report.sh` | PASS | **97.3%** (218 of 224 lines): backend 97.3%, frontend 100%. First run: 92.3%. Both artifacts written |
| 3 | CodeQL and Trivy | Deferred to CI | Not run locally. The branch has only fix, refactor, test and docs commits, and no suppression file changed |
| 4 | `lefthook run pre-commit` | PASS | Run with `--force` on every changed file, because the plain command skips the hooks when nothing is staged. 22 hooks passed. `shellcheck` stopped only because the branch has no `.sh` file to give it |
| 5 | `make lint-backend` (full config with gosec) | PASS | **0 issues.** Run last, after every code and test edit |
| 6 | `scripts/go-test-coverage.sh` (`-race`) | PASS | 0 failures, 0 data races. Lines **93.7%**, statements 94.6% (gate 87%). Run again in full after the QA tests were added |
| 6 | `scripts/frontend-test-coverage.sh` | PASS | Lines **93.58%**, statements 92.44%, branches 87.81%, functions 89.68%. 446 files, 5618 tests passed, 2 todo |
| 7 | `npm run type-check` | PASS | |
| 8 | `go build ./...`, `npm run build` | PASS | |

## 2. Playwright

Counts include the setup tests that each run starts with.

| Spec | Project | Passed |
| --- | --- | --- |
| `notifications-webpush` | firefox | 9 |
| `notifications` | firefox | 32 |
| `notifications-payload` | firefox | 12 |
| `notifications-provider-save` | firefox | 5 |
| `notifications-private-destinations` | firefox | 14 |
| `notification-templates` | firefox | 7 |
| `ntfy-notification-provider` | firefox | 13 |
| `apprise-notification-provider` | firefox | 24 |
| `pinglet-notification-provider` | firefox | 17 |
| `email-notification-provider` | firefox | 12 |
| `pushover-notification-provider` | firefox | 11 |
| `slack-notification-provider` | firefox | 10 |
| `telegram-notification-provider` | firefox | 9 |
| `notifications.a11y` | firefox | 3 |
| `cerberus-navigation` | firefox | 4 |
| `proxy-host-uptime-option` | firefox | 5 |
| `database-maintenance` | firefox | 26 |
| `uptime-monitoring` | firefox | 24 |
| `uptime-monitoring-scale` | firefox | 9 |
| `system-settings-feature-toggles` | security-tests | 10, 1 skipped |
| `system-security-settings` | security-tests | 20 |
| `security-dashboard` | security-tests | 10 |
| `authorization-rbac` | security-tests | 138 |
| `crowdsec-console-enrollment` | security-tests | 37, see F1 |

The skipped test was already marked as skipped before this branch. It looks for an overlay that is on screen too briefly to check.

The full suite and the other browsers are left to CI.

## 3. Patch coverage

These changed lines in `notify_webpush_adapter.go` are still uncovered:

| Lines | Path |
| --- | --- |
| 190-191 | The saved template disappears between two checks in the same request |
| 324-325 | The time limit ends between starting a device's send and its first step |
| 417-418 | The first of the two failure-count writes fails. The second one failing is tested |

## 4. Parallel sends and failure counting

New tests, all under the race detector. The Web Push service tests passed 20 times in a row on one core and on four cores. After the last tests in section 6 were added, they passed 15 more times.

| Case | Result |
| --- | --- |
| 30 devices with mixed answers, on a real database file | Each device is sent to once. Four sends run at the same time, never more. Passes reset the count, failures add one, and devices reported gone are removed |
| The caller goes away in the middle of a test | The test stops. The answer that had arrived is stored, no new device is started, and no other device is blamed |
| Failures recorded in parallel through two database connections | None is lost, and the device that reaches the limit is removed |
| The database is locked by another writer | The count waits for the lock and is then stored |
| The removal step fails | The count is not changed either, so the two are stored together or not at all |
| Provider key cannot be opened, signing keys do not match, or device list cannot be read | Nothing is sent, and the answer is not "no device" |

## 5. Checks against the running container

| Area | Result | Evidence |
| --- | --- | --- |
| Mac/Linux steps in `docs/features/notifications.md` | PASS on `localhost` | The switch turns off and on. A misspelt name answers `ok` and changes nothing, as the docs say. See F3 for other addresses |
| Windows steps | PASS in PowerShell 7 | Same result. Windows PowerShell 5.1 was not available to test |
| Switch list | PASS | The 10 names in the docs are the 10 provider switches the endpoint returns |
| Send Test on a switched-off type | PASS | Email and Web Push answer `PROVIDER_TYPE_DISABLED` and say how to switch the type on |
| Web Push test with no device | PASS | `WEBPUSH_NO_DEVICE`, also when the request claims another type |
| Web Push test through a real push service | PASS | A made-up subscription was refused by the push service. Charon removed it and said so, in 0.2 seconds |
| No live DNS in tests | PASS | The notification, credential, DNS provider, whitelist and ruleset tests in `services` and `handlers` pass in a container with no network. |

A real browser subscription receiving a test message was not checked.

## 6. Files changed by QA

- `backend/internal/services/notification_service.go`: removes the unused method (F4)
- `backend/internal/api/handlers/feature_flags_notifications_test.go`: uses `CheckProviderTypeSwitch` instead (F4)
- `backend/internal/services/notify_webpush_concurrency_test.go` (new): five tests, see section 4
- `backend/internal/services/notify_webpush_test_send_test.go`: one test with three cases, for provider and database problems
- `backend/internal/api/handlers/notification_provider_webpush_test_send_test.go`: one test, for a request with no signed-in user
- `tests/utils/crowdsec-stubs.ts`, `tests/security/crowdsec-console-enrollment.spec.ts`: empty preset list (F1)
- `docs/features/notifications.md`: two notes about the sign-in address (F3)
- `docs/reports/qa_report.md`: this report
