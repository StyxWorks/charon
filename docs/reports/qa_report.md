# QA Report: Saving Notification Providers (`fix/notification-provider-save`)

- **Date:** 2026-12-23
- **Branch / HEAD:** `fix/notification-provider-save` @ `6a9b2eb70` (11 commits on top of `development` `2ae7c0f9d`)
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for PR 2 of the notifications backlog, E2.1 to E2.7, plus validation when saving providers and a size limit on notification write requests

## Verdict: PASS

No blocking findings. The first run, at `b0a6a24e3`, failed on one unit test. Two commits followed (`aee38282c`, `6a9b2eb70`), and QA re-ran every check they affect. QA changed no code.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| B1 | High (test regression) | **Fixed** | `TestRegister_ProvidersCreatedAtRuntimeStayEnabledAfterRestart` looked up a name that does not exist |
| N1 | Medium (test reliability) | **Fixed** | Four more unit tests passed only when live DNS answered |
| N2 | Low (coverage) | Open, not blocking | 12 changed lines count as uncovered, and 6 of them are in fact tested |

### B1 and N1: Tests that needed DNS

Providers are now checked for a valid address on save (E2.3), and these tests saved providers under names that need a DNS lookup. They now use a public IP address. The full `-race` run passes. The notification tests in `services`, `api/handlers` and `api/routes` also pass in a container with no network.

### N2: Lines reported as uncovered

| File | Lines | Path |
| --- | --- | --- |
| `backend/internal/api/handlers/webpush_handler.go` | 71-72, 122-123 | Web Push request over the size limit. **Tested** |
| `backend/internal/api/handlers/notification_provider_handler.go` | 278-279 | Update, test or preview request over the size limit. **Tested** |
| `backend/internal/api/handlers/notification_provider_handler.go` | 302-304 | Second decode of the body fails. Looks unreachable |
| `backend/internal/api/handlers/notification_provider_handler.go` | 337-339 | Column lookup fails |

The tested lines are exercised by `TestNotificationWriteRoutes_OversizedBodyIsRefused413` in the `routes` package. Go counts coverage per package, so they show as uncovered in `handlers`.

## 1. Definition of Done

"Re-run" rows are results at `6a9b2eb70`. "First run" rows are results at `b0a6a24e3`; the later commits change only backend Go files outside the models, so those results still apply.

| Step | Command | Run | Result | Numbers / notes |
| --- | --- | --- | --- | --- |
| 0 | `skill-runner.sh docker-rebuild-e2e` | Re-run | PASS | Rebuilt from HEAD and healthy |
| 1 | Playwright, 5 affected spec files | Re-run | PASS | **194 passed**, 0 failed. See section 2 |
| 1 | Playwright, 8 other spec files | First run | PASS | **109 passed**, 0 failed |
| 1.5 | `scan-gorm-security.sh --check` | First run | PASS | 0 critical, high or medium. 3 informational suggestions |
| 2 | `scripts/local-patch-report.sh` | Re-run | PASS | **93.7%** overall (177 of 189), backend 93.1%, frontend 100%. Both artifacts written |
| 3 | CodeQL and Trivy | None | Deferred to CI | A `fix` with no new feature surface. No suppression file changed |
| 4 | `lefthook run pre-commit` on the changed files | Both | PASS | See the note below |
| 5 | `make lint-backend` (full config with gosec) | Re-run | PASS | **0 issues.** No code changed afterwards |
| 6 | `scripts/go-test-coverage.sh` (`-race`) | Re-run | PASS | **0 failures, 0 data races.** Lines 93.6%, statements 94.6% (gate 87%) |
| 6 | `scripts/frontend-test-coverage.sh` | First run | PASS | Lines 93.51%, statements 92.37%, branches 87.76%, functions 89.48%. 444 files, 5575 tests passed, 2 todo |
| 7 | `npm run type-check` | First run | PASS | |
| 8 | `go build ./...` | Re-run | PASS | |
| 8 | `npm run build` | First run | PASS | Initial-chunk check passes |

**Note on step 4:** the plain command skips every hook when nothing is staged, so the changed files were passed to it. The first run covered the whole branch with `--force`: 22 hooks passed, and shellcheck stopped only because the branch has no `.sh` file. The re-run covered the new commits: 9 hooks passed and the other 14 did not apply.

## 2. Playwright

| Spec | Project | Run | Passed |
| --- | --- | --- | --- |
| `notifications` | firefox | Re-run | 32 |
| `notifications-payload` | firefox | Re-run | 12 |
| `notifications-provider-save` | firefox | Re-run | 5 |
| `notifications-webpush` | firefox | Re-run | 7 |
| `authorization-rbac` | security-tests | Re-run | 138 |
| `notifications-private-destinations` | firefox | First run | 14 |
| `apprise-notification-provider` | firefox | First run | 24 |
| `ntfy-notification-provider` | firefox | First run | 12 |
| `pinglet-notification-provider` | firefox | First run | 17 |
| `email-notification-provider` | firefox | First run | 12 |
| `pushover-notification-provider` | firefox | First run | 11 |
| `slack-notification-provider` | firefox | First run | 10 |
| `telegram-notification-provider` | firefox | First run | 9 |

The re-run specs ran one at a time with no overlap. They include both specs that use saved templates (`notifications` and `authorization-rbac`). In the first run, ntfy, Pinglet, Slack and Telegram overlapped with another spec on the shared container and still passed.

## 3. Requirement checks

| Requirement | Result | Evidence |
| --- | --- | --- |
| E2.1 Event boxes keep the sent value | PASS | E2E through the form and a reload, plus unit tests |
| E2.2 Missing credential gives 400 on `token` | PASS | E2E for Slack, unit tests for all three types |
| E2.3 Address checked on create and change | PASS | E2E for an unresolvable name and a metadata address |
| E2.4 Unchanged address is not checked | PASS | Code review and unit tests |
| E2.5 Message names the private-network setting | PASS | Unit tests. E2E confirms the metadata refusal does not name it |
| E2.6 `clear_token` removes the credential | PASS | E2E for Gotify with the server state checked |
| E2.7 `clear_token` conflicts give 400 on `token` | PASS | Code review and unit tests |
| Validation when saving providers | PASS | Code review and unit tests |
| Request size limit (64 KiB) | PASS | All 9 notification write routes that read JSON answer 413 through the real router. A small request is not refused |

`clear_basic_auth` is gone from product code; only tests that assert its absence mention it. The new text exists in all 28 locales, in English like the neighbouring notification strings.
