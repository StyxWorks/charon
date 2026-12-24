# QA Report: Notification Engine Update (`fix/notification-engine-update`)

- **Date:** 2026-12-24
- **Branch:** `fix/notification-engine-update`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for the update of the notification library to v0.7.2, the template limits that come with it, and the matching docs

## Verdict: PASS

Nothing that worked before was found to be broken, and every gate passes. The first run found a test gap (F1) and three low items (F2 to F4). All four are fixed. After the fixes, the Go tests of the two changed packages, patch coverage (**100%**, 88 of 88 lines), `make lint-backend` (**0 issues**) and the provider and template browser tests in Firefox (**42 passed**) were run again. The tables below show the first run.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| F1 | Medium (tests) | Fixed | No test fails when the shared time limit of the template check is removed |
| F2 | Low | Fixed | Editing a saved template can take longer than the page waits, if the template is very slow and several services use it |
| F3 | Low (wording) | Fixed | The limit message does not mention the shared time limit of the check |
| F4 | Low (docs) | Fixed | The new address section does not list Gotify, which behaves the same way |

### F1: The shared time limit has no test that protects it

- **What:** A template check renders the template 34 times and stops after 10 seconds in total. The limit works on a running server. When it is taken out of the code, all tests still pass.
- **Where:** `backend/internal/services/notification_service.go`, `checkCustomTemplateText`. The same area holds the only changed lines without a test: 1318-1319 (stop between renders) and 1379-1380 (the limit message for a sample event).
- **Fix:** Make the limit adjustable in tests and check that a slow template stops at a short limit. Add a template that goes over a limit for one event type only.
- **Status:** Fixed. The budget is a variable that tests shrink. Tests now fail when the budget is removed, when the stop between renders is removed, and when the limit message is removed for a sample event. A template that goes over the limit for one event type only is covered.

### F2: Editing a saved template that several services use

- **What:** The 10 second limit applies to each type of service, not to the whole edit. A very slow template linked to four types took 43 seconds to be refused. The page stops waiting after 30 seconds.
- **Fix:** Share one time limit across all types, or stop at the first type that is over it.
- **Status:** Fixed. One 10 second budget covers the whole save, and every type of service is checked inside it. A save whose time runs out or whose request ends stores nothing. With four linked types, the slow template is now refused after about 11 seconds, not 43.

### F3: The limit message

- **What:** A template that needs more than about 0.3 seconds for each render is refused, although the message says that 5 seconds are allowed.
- **Fix:** Mention the 10 second limit of the whole check in the message and in the docs.
- **Status:** Fixed. The limit message now names the 5 second limit for one render and the 10 second limit for the whole check. The docs list both.

## 1. Definition of Done

| Step | Command | Result | Numbers / notes |
| --- | --- | --- | --- |
| 0 | `skill-runner.sh docker-rebuild-e2e` | PASS | Built from the branch and healthy. Removed afterwards |
| 1 | Playwright, 14 spec files, Firefox, 1 worker | PASS | **165 passed**, 0 failed, 0 skipped, 0 flaky |
| 1.5 | GORM scan | Not needed | No model, query or migration changed |
| 2 | `scripts/local-patch-report.sh` | PASS | **95.5%** (85 of 89 lines). The 4 other lines are in F1 |
| 3 | CodeQL and Trivy | Deferred to CI | Not run locally. This is a fix, and no suppression file changed |
| 4 | `lefthook run pre-commit --force` on the changed files | PASS | 22 hooks passed. `shellcheck` stopped only because the branch has no `.sh` file to give it |
| 5 | `make lint-backend` (full config with gosec) | PASS | **0 issues.** Run last. QA changed no code or tests |
| 6 | `scripts/go-test-coverage.sh` (`-race`) | PASS | 0 failures, 0 data races. Lines **93.7%**, statements 94.6% (gate 87%) |
| 6 | `scripts/frontend-test-coverage.sh` | PASS | Lines **93.58%**, statements 92.44%, branches 87.81%, functions 89.68%. 447 files, 5621 tests passed, 2 todo |
| 7 | `npm run type-check` | PASS | |
| 8 | `go build ./...`, `npm run build` | PASS | |

The browser tests cover all notification specs: providers, templates, Web Push, private servers and accessibility. The full suite and the other browsers are left to CI.

## 2. Comparison with the previous version

The same 2400 messages were built with the previous version and with this branch, and the requests were compared. They cover ten provider types, 20 templates (built-in, starter and custom), four messages and three sets of event data, up to 1500 services.

| Check | Result |
| --- | --- |
| Messages, headers and error texts | Identical in all 2400 cases |
| Addresses without special characters | Identical |
| Addresses with `%` codes | Sent exactly as typed, as the docs now say |

Webhook, ntfy and Apprise addresses with `%` codes were also saved and tested on a running server, and the receiver got the address as typed. For Pinglet and Gotify this was checked in tests only.

## 3. Template limits

| Case | Result |
| --- | --- |
| Save, preview, saved template and its preview, for seven kinds of over-limit template | All refused with the limit message. Nothing was sent |
| Send Test and a real alert with a stored over-limit template | Refused, nothing sent, a fixed reason in the log |
| Renaming a provider with such a template | Still works |
| Start-up check | Names each affected provider and does not warn about a good one |

Time for a full check on the test machine:

| Template | Time |
| --- | --- |
| Built-in, or a list of services | Under 5 ms |
| 10 KB of text with many conditions or values | 0.03 to 0.4 s |
| A loop of 1,000 steps | 0.1 s |
| A loop of 10,000 steps | 0.8 s |
| A loop of 99,000 steps with little work in it | 5 to 6 s |

No realistic template comes close to the 10 second limit, even on a machine ten times slower. Only loops of many thousands of steps can reach it.

## 4. Do the new tests protect the fixes?

Each fix was taken out in a temporary copy, and the tests were run again.

| Fix | Tests fail without it |
| --- | --- |
| A reply from another server is never taken for a template limit | Yes |
| A template limit is not counted against a Web Push device | Yes |
| A check that was ended is not reported as a broken template | Yes |
| An ended send does not start a render | Yes |
| Shared time limit of the check | **No** in the first run. Yes since F1 was fixed |

## 5. Files changed by QA

- `docs/reports/qa_report.md`: this report
