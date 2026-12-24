# QA Report: Session Handling and Backup Restore (`fix/session-hardening`)

- **Date:** 2026-12-24
- **Branch:** `fix/session-hardening`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for session handling and what a backup restore keeps

## Verdict: PASS

The behaviour is correct on a running server, for both kinds of restore, and every gate passes. The first run found two test problems that would have blocked CI (F1, F2). Both are fixed. The fix also simplified one file, `backend/internal/database/account_sessions.go`, so the backend tests, coverage, patch coverage, GORM scan, full lint and the restart-time restore on a running server were run again on the fixed code.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| F1 | High (blocked CI) | Fixed | Four new test files broke the rules for opening a test database, so two guard tests failed |
| F2 | High (blocked CI) | Fixed | Patch coverage was 80.2%. It is now 95.6% |
| F3 | Low | Tracked in #2418, not from this branch | The success message always asks for a restart, also when none is needed |
| F4 | Low (tests) | Tracked in #2419, not from this branch | No browser test runs a real restore |

### F1: Test database guards

- **What:** `TestGuard_ModuleTestsFollowTheOpener` (rule G5) and `TestGuard_DriverImportsFollowTheOpener` (rule G9) failed for four new test files in `backend/internal/database` and `backend/internal/services`.
- **Status:** Fixed. The files open their databases with the shared test helpers. No exception was added to the guards, and both pass.

### F2: Patch coverage

- **What:** 52 changed lines had no test. Most were error paths.
- **Status:** Fixed. 238 of 249 changed lines are covered. The 11 lines left are error paths: `pending_restore.go` 175-176, 195-196 and 199-203, and `account_sessions.go` 193-194, both in `backend/internal/database/`.

### F3: Restore message (#2418)

- **What:** After a restore that is complete at once, the page still says "Please restart the container." The server reports that no restart is needed.
- **Where:** `frontend/src/locales/en/translation.json:1531` (`backups.restoreSuccess`), shown by `RestoreDialog.tsx`.
- **Fix:** Remove the restart sentence from this message in every language.

### F4: Browser tests for a real restore (#2419)

- **What:** The restore browser tests do not run a real restore. One was run on a running server for this report (section 2).
- **Fix:** Add one test that takes a backup, restores it and checks that the administrator is still signed in.

## 1. Definition of Done

| Step | Run on | Result | Numbers / notes |
| --- | --- | --- | --- |
| Playwright, targeted (Firefox and `security-tests`, one worker) | First run | PASS | 373 passed, 17 skipped, 0 failed. The skips are in specs this branch does not change |
| GORM scan | Fixed code | PASS | 0 critical, 0 high, 0 medium |
| Backend tests with `-race` | Fixed code | PASS | 0 failed, no data race reported |
| Backend coverage | Fixed code | PASS | 94.6% statements, 93.7% lines (minimum 87%) |
| Patch coverage | Fixed code | PASS | 95.6%, 238 of 249 lines (minimum 87%) |
| Frontend tests, types and build | Not run | Not needed | No frontend file changed |
| Lefthook pre-commit on the changed files | Fixed code | PASS | 10 passed, 13 had no matching files |
| `go build ./...` | Fixed code | PASS | |
| `make lint-backend` (run last) | Fixed code | PASS | 0 issues |
| CodeQL and Trivy | CI | Left to CI | Fix with no new feature |

Playwright specs: `core/authentication`, `core/auth-rate-limit`, `core/account-credentials`, `core/proxy-host-forward-auth`, `core/passthrough-launcher`, `fixtures/api-helper-auth`, `settings/api-key`, `settings/user-management`, `settings/user-lifecycle`, `settings/account-settings`, the six `tasks/backups-*` specs, `integration/backup-restore-e2e`, and with `security-tests`: `auth-api-enforcement`, `auth-middleware-cascade`, `authorization-rbac`, `public-registration-removed`, `security-state-restore`.

The first Playwright run is not counted, because two groups overlapped on one server. All groups were run again one after the other, and only that run is reported.

## 2. Checks on a running server

The previous version was started with several accounts, API keys, two pending invitations and a host behind the sign-in gateway. The branch then ran on the same data.

| Check | Result |
| --- | --- |
| Upgrade | Everyone signs in once. API keys and pending invitations keep working |
| Restore through the page, of a backup made by the previous version | Finishes. The administrator stays signed in and can go on working |
| Accounts that exist and are enabled | Current sessions and gateway access keep working. Ended sessions stay ended |
| Other accounts in the backup | Present again, and sign in once |
| API keys and invitations of accounts that exist now | Stay as they are now |
| Passwords | Come from the backup. An account without a password in the backup keeps its current one |
| Restore that finishes at the next start (backup with an older layout) | Same results, also for a change made between the restore and the restart |
| Live restore after a restore that was waiting for a restart | The waiting file is removed, and the next start changes nothing |
| Accounts without a UUID | Get one at the start, once, and can sign in |

The restart-time restore was run again on the fixed code, with new data and a backup with an older layout. All 28 checks passed. They cover sessions, API keys, invitations, passwords, the missing columns, leftover files and a second restart. The sign-in gateway was not part of the second run.

## 3. Do the new tests protect the change?

In the first run, twelve parts of the change were taken out one at a time, without changing the repository. At least one test failed each time, including for the restart-time restore and the UUID step at start-up. This was not repeated after the fixes.

## 4. Not tested

- Other browsers and the full Playwright suite (CI).
- A current database that cannot be read at restart, on a running server (unit test only).
- An encrypted backup and a remote backup in the real restore check.
