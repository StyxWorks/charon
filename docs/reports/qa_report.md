# QA Report: Notification Delivery Hardening (`fix/notification-delivery-hardening`)

- **Date:** 2026-12-24
- **Branch / HEAD:** `fix/notification-delivery-hardening` @ `dd4bf4aad` (3 commits on top of `development`)
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for keeping Web Push delivery in step with user accounts, and the matching docs

## Verdict: PASS

No blocking findings. The first QA pass found changed lines without a test. Tests were added, and every changed line is now covered.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| F1 | Blocking (gate) | Fixed | Patch coverage was 73.9% in the first pass. It is now 100% |
| F2 | Low (test isolation) | Open, not from this branch | A browser test that restores a backup can break a test that runs beside it. This affects local runs only, because CI uses one worker |

### F1: Changed lines without a test

- **What was missing:** 12 of 46 changed lines were not covered. Most were paths where the database refuses a change.
- **Fix:** Six new tests in three files. They check that a failed user deletion changes nothing, that a failed start-up cleanup is logged and does not stop Charon, and that a removal affects only the right user.

### F2: A backup restore during another test

- **What happened:** In the first run, with two workers, one test in `notifications-webpush` failed. The server log shows that a backup was restored in the other worker at that moment. This replaced the database, so the user that the failing test had just created was gone and its sign-in was refused.
- **Check:** The same five files passed with one worker. The Web Push file alone passed 8 times in a row with two workers.
- **Next step:** Tests that restore a backup should not run beside others. This needs a change to the Playwright configuration, which is waiting for a decision.

## 1. Definition of Done

Steps 2, 4, 5 and the backend part of step 6 were run again on `dd4bf4aad`. The other results are from the first pass. Only test files were added since then.

| Step | Command | Result | Numbers / notes |
| --- | --- | --- | --- |
| 0 | `skill-runner.sh docker-rebuild-e2e` | PASS | Built from the branch and healthy. Removed afterwards |
| 1 | Playwright, 10 spec files, Firefox | PASS with one worker for the first group | **128 passed**, 1 skipped, 0 failed. The first run with two workers had 1 failure, see F2 |
| 1.5 | `scan-gorm-security.sh --check` | PASS | 0 critical, high or medium. 3 informational suggestions |
| 2 | `scripts/local-patch-report.sh` | PASS | **100%** (46 of 46 lines). Both artifacts written |
| 3 | CodeQL and Trivy | Deferred to CI | Not run locally. This is a fix, and no suppression file changed |
| 4 | `lefthook run pre-commit` | PASS | Run with `--force` on every changed file, and again on the new test files. 22 hooks passed. `shellcheck` stopped only because the branch has no `.sh` file to give it |
| 5 | `make lint-backend` (full config with gosec) | PASS | **0 issues.** Run last, after the new tests |
| 6 | `scripts/go-test-coverage.sh` (`-race`) | PASS | 0 failures, 0 data races. Lines **93.7%**, statements 94.6% (gate 87%) |
| 6 | `scripts/frontend-test-coverage.sh` | PASS | Lines **93.58%**, statements 92.44%, branches 87.81%, functions 89.68%. 446 files, 5618 tests passed, 2 todo |
| 7 | `npm run type-check` | PASS | |
| 8 | `go build ./...`, `npm run build` | PASS | |

## 2. Playwright

Counts include the setup tests that each run starts with.

| Specs | Workers | Result |
| --- | --- | --- |
| `user-management`, `user-lifecycle`, `notifications-webpush`, `data-consistency`, `multi-component-workflows` | 1 | 62 passed, 1 skipped |
| `notifications`, `notifications-payload`, `notifications-provider-save`, `notifications-private-destinations`, `notification-templates` | 2 | 66 passed |

The skipped test, keyboard navigation in `user-management`, was already marked as skipped before this branch. The full suite and the other browsers are left to CI. No security specs were run, because none of them covers the changed code.

## 3. Checks with a running server

The previous version created an account for each case and registered its devices. This branch then opened the same database.

| Case | Result |
| --- | --- |
| Upgrade | Devices of every current account are kept |
| Second start | Changes nothing |
| An alert is sent | It goes only to active accounts that can manage Charon. A temporary sign-in lockout does not stop it |
| An account is turned off and on again | Its devices are kept |
| A user is deleted | The user's devices are removed, and other users keep theirs |

The test addresses were invalid on purpose, so an attempted delivery shows up as a counted failure. A real browser receiving a message was not checked.

## 4. Files changed by QA

- `docs/reports/qa_report.md`: this report
