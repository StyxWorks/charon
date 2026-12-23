# QA Report: Notification Templates (`fix/notification-templates`)

- **Date:** 2026-12-23
- **Branch / HEAD:** `fix/notification-templates` @ `cf4bddbbc` (21 commits on top of `development` `0a24b5829`), plus the test-only changes listed below
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for the notification template fixes: preview, starter texts, template checks, saved templates, start-up warning, form fixes, Pinglet service names, docs, and two small test and runtime reliability fixes

## Verdict: PASS

No blocking findings. No test failed, in any suite. QA changed no application code and added three tests.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| F1 | Medium (user interface) | Open, not blocking, older than this branch | The Template list can show the wrong choice when a provider is opened for editing |
| F2 | Low (coverage) | Partly fixed | 38 changed lines were uncovered. Two real gaps now have tests; the rest are listed in section 3 |

### F1: The Template list can show Minimal for a provider that uses Detailed

- **Where:** `frontend/src/pages/Notifications.tsx`, the `provider-template` select.
- **Steps:** Save a webhook provider with the Detailed template. Reload the page and click **Edit**.
- **Result:** The list shows **Minimal**. The form still holds `detailed`, so saving keeps the right value and nothing is lost. The user is told the wrong thing, and cannot pick Minimal directly because it already looks selected. Reproduced in Firefox and in a unit test.
- **Cause:** The built-in names load after the form is filled in. The browser then selects the first option, and the form library does not set the value again. `development` has the same code.
- **Fix:** Add `value={template}` to the select. QA tried this locally with a new unit test and the 52 existing `Notifications` page tests, and all passed. The change was then removed, because it is application code.
- **Related:** A provider with an old, unknown template name also shows Minimal. The fix above does not change that.

## 1. Definition of Done

| Step | Command | Result | Numbers / notes |
| --- | --- | --- | --- |
| 0 | `skill-runner.sh docker-rebuild-e2e` | PASS | Built from the branch and healthy. Stopped and removed afterwards |
| 1 | Playwright, 15 spec files, one at a time | PASS | **313 passed**, 0 failed, 0 flaky. See section 2 |
| 1.5 | `scan-gorm-security.sh --check` | PASS | 0 critical, high or medium. 3 informational suggestions |
| 2 | `scripts/local-patch-report.sh` | PASS | **93.5%** overall (543 of 581), backend 93.3%, frontend 100%. Both artifacts written |
| 3 | CodeQL and Trivy | Deferred to CI | Every commit is a fix, test, refactor or docs change with no new feature surface. No suppression file changed |
| 4 | `lefthook run pre-commit` | PASS | See the note below |
| 5 | `make lint-backend` (full config with gosec) | PASS | **0 issues.** Run after the last code edit |
| 6 | `scripts/go-test-coverage.sh` (`-race`) | PASS | 0 failures, 0 data races. Lines **93.6%**, statements 94.6% (gate 87%) |
| 6 | `scripts/frontend-test-coverage.sh` | PASS | Lines **93.57%**, statements 92.43%, branches 87.81%, functions 89.65%. 446 files, 5612 tests passed, 2 todo |
| 7 | `npm run type-check` | PASS | |
| 8 | `go build ./...` and `npm run build` | PASS | The initial-chunk check passes |

**Note on step 4:** The plain command exits 0 but skips every hook when nothing is staged. So the hooks were also run with `--force` on every file the branch changes. 22 hooks passed. `shellcheck` stopped only because the branch has no `.sh` file to give it.

**Note on steps 2 and 6:** The two tests in `notification_template_review_test.go` were added after these runs. They pass under `-race` with the other notification tests in the package, and they cover 5 more of the changed lines.

## 2. Playwright

Counts include the sign-in setup test that each run starts with.

| Spec | Project | Passed |
| --- | --- | --- |
| `notification-templates` | firefox | 7 |
| `notifications` | firefox | 32 |
| `notifications-payload` | firefox | 12 |
| `notifications-provider-save` | firefox | 5 |
| `notifications-private-destinations` | firefox | 14 |
| `apprise-notification-provider` | firefox | 24 |
| `pinglet-notification-provider` | firefox | 17 |
| `ntfy-notification-provider` | firefox | 12 |
| `email-notification-provider` | firefox | 12 |
| `pushover-notification-provider` | firefox | 11 |
| `slack-notification-provider` | firefox | 10 |
| `telegram-notification-provider` | firefox | 9 |
| `notifications-webpush` | firefox | 7 |
| `notifications.a11y` | firefox | 3 |
| `authorization-rbac` | security-tests | 138 |

The full suite and the other browsers are left to CI.

## 3. Patch coverage

Uncovered changed lines at the time of the report:

| File | Lines | Path | Matters? |
| --- | --- | --- | --- |
| `notification_startup_template_check.go` | 49-51 | The start-up check stops between two providers | Yes. **Test added** |
| `notification_service.go` | 889-890 | The delete fails after email rows were reset | Yes. **Test added**: the reset is undone |
| `notification_service.go` | 614-615, 724-725, 777-778, 867, 884-885 | Database errors | No. Each one only wraps or returns the error |
| `notification_service.go` | 829, 1246 | Second check of a payload that was already checked | No. Safety net |
| `notify_preview.go` | 47-48, 68-69, 102-103, 108-109, 122-123 | Fallbacks for a type with no sample address, a body that cannot be read, or a send with no body | No. Not reachable with the current provider types |
| `notify_webpush_adapter.go` | 252-253, 273-274, 277-278 | The system cannot create random keys | No |
| `notification_provider_handler.go` | 576-577, 588 | Preview fails after its check passed | No. Fixed message |
| `notification_template_handler.go` | 154-155, 159 | The same, for saved templates | No. Fixed message |

## 4. Extra checks

| Area | Result | Evidence |
| --- | --- | --- |
| Upgrade: rows with a blank, mixed-case, unknown, custom, saved or deleted template | PASS | New test, 10 cases. Each row still sends the expected text and can still be renamed |
| Upgrade: custom text that would now be refused | PASS | Can be renamed or turned off. Start-up warns and changes nothing |
| Saved template in use | PASS | Delete gives 409 and names the providers. An edit that breaks a provider is refused |
| Access to the template and preview endpoints | PASS | Against the running container: a standard user gets 403 on create, edit, delete, preview and test. With no sign-in, every endpoint gives 401 |
| Template text in error answers | PASS | Refusals and preview errors use fixed messages |
| Template text in send and start-up logs | PASS | Code review and unit tests. The container log held no template text after the first 14 specs |
| No live DNS in tests | PASS | The notification tests in `services`, `handlers` and `routes` pass in a container with no network |

## 5. Files changed by QA

- `backend/internal/services/notification_template_upgrade_test.go` (new): one test for provider rows saved by an earlier version
- `backend/internal/services/notification_template_review_test.go`: two tests, for the stopped start-up check and the failed delete
- `docs/reports/qa_report.md`: this report
