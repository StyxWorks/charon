# QA Report: What a Backup Restore Keeps (`fix/restore-account-settings`)

- **Date:** 2026-12-24 (second run)
- **Branch:** `fix/restore-account-settings`, commits `8ad326fb9`, `987afb4f0`, `a04f5e15d` and `6ba98b502`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for what a restore keeps for accounts, the emergency token and remote agents

## Verdict: PASS

The restore changes pass every check on a running server, and all blocking items are fixed. One backend test outside this change failed in the full run because it depended on timing (F7). It was fixed afterwards in `6ba98b502`, which changes test code only.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| F1 | High | Fixed | A live restore with a stored emergency token is applied at once |
| F2 | High (blocks CI) | Fixed | Patch coverage is now 98.9% (was 86.0%) |
| F3 | Medium (tests) | Fixed | `tests/uptime-orthrus.spec.ts` passes and is in the CI list |
| F4 | Medium | Fixed | Both kinds of restore treat a backup without some tables the same way |
| F5 | Low | Fixed | Every agent is shown as offline after a restore until it connects again |
| F6 | Medium | Tracked in #2424, not from this branch | The emergency token management API answers 403 to a signed-in administrator |
| F7 | Medium (blocks CI at times) | Fixed, not from this branch | One audit log test depended on timing |

### F7: Audit log test that depended on timing

- **What:** `TestSecurityService_LogAudit_ChannelFullFallsBackToSyncWrite` failed once in the full run with `Condition never satisfied`.
- **Where:** `backend/internal/services/security_service_test.go:801`. This branch does not change that file or `security_service.go`.
- **Cause:** The test fills the audit queue and expects it to be full, but the background worker is already emptying it. The test's own record then waits behind 99 others. The test allows 1 second. In a measurement under load the record was stored after 3.7 seconds. No record was lost, so the application is not at fault.
- **Also:** In 6 of 8 measurements without load the queue was not full, so the test often does not reach the code it is named after.
- **Fix:** The test now uses a service without a running worker, so the queue stays full, and reads the stored record directly after `LogAudit` returns. Two other tests in the same file now wait for the queue to drain instead of pausing for a fixed time.
- **After the fix:** The three tests passed 50 times in a row with `-race`, and 10 times under processor load. The whole services package passed without `-race`, and `make lint-backend` reported 0 issues. The full `-race` coverage run was not repeated.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Playwright, targeted (Firefox, one worker, one group at a time) | PASS | 184 passed, 0 failed, 0 skipped |
| GORM scan | PASS | 0 critical, 0 high, 0 medium |
| Backend tests with `-race` | PASS after fix | 1 test failed (F7), no data race reported; see F7 for the re-run |
| Backend coverage | PASS | 94.7% statements, 93.7% lines (minimum 87%) |
| Patch coverage, from `origin/development` | PASS | 98.9%, 356 of 360 lines |
| Frontend tests, types and build | Not run | No frontend file changed |
| Lefthook pre-commit on the 24 changed files | PASS | 13 passed, 10 had no matching files |
| `go build ./...` | PASS | |
| `make lint-backend` (run last) | PASS | 0 issues |
| CodeQL and Trivy | Left to CI | Fix with no new feature |

Lines without a test: `backend/internal/orthrus/restore_fixup.go` 21-22 and `backend/internal/database/account_sessions.go` 244-245.

Playwright specs in this run: the five `orthrus-*` specs and `uptime-orthrus` (79 tests), the six `tasks/backups-*` specs and `integration/backup-restore-e2e` (105 tests). The sign-in, user management and `security-tests` specs passed in the first run, on the earlier commits, and were not run again.

The slow services test package is tracked in #2425, and other browser tests that CI does not run in #2426.

## 2. Checks on a running server

The agent was the real agent program. The restart-time restores used backups with an older layout.

### Same server

| Check | Live restore | Restart-time restore |
| --- | --- | --- |
| Applied without a restart, with a current emergency token stored | PASS | - |
| The current emergency token is kept | PASS | PASS |
| A disabled account stays disabled, and the administrator stays signed in | PASS | PASS |
| Permitted hosts stay as they are now, in both permission modes | PASS | PASS |
| An agent keeps its current write access and external proxy port, with write access on and off | PASS | PASS |
| An agent deleted since the backup comes back offline, with both settings off | PASS | PASS |
| All agents are offline first, and a connected agent is online again after it reconnects | PASS | PASS |
| The current write access is in force after the agent reconnects | PASS | PASS |

### Backups without some tables

| Missing in the backup | Live restore | Restart-time restore |
| --- | --- | --- |
| Emergency tokens | PASS, current token kept | PASS, current token kept |
| Permitted hosts | PASS, current lists kept | PASS, current lists kept |
| Agents | PASS, no agents afterwards, as documented | PASS, no agents afterwards, as documented |
| All three | Not tried | PASS |
| Several account, token and agent columns | - | PASS, filled in |

After each restart-time restore the server was started once more. It started without errors, the tables, columns and indexes were the same as in a normal database, and the database integrity check passed.

### Rebuilt server

| Check | Live restore | Restart-time restore |
| --- | --- | --- |
| Agents take the key, write access and external proxy port from the backup | PASS | PASS |
| An agent connects with the key from the backup, and its write access is in force | PASS | PASS |
| Without a current emergency token, the backup's token works | PASS | PASS |
| With a current emergency token, the current one is kept | PASS | First run only |

### Checked in the first run only, on the earlier commits

Upgrade from the previous version, an account whose role changed, an account removed since the backup, a host that comes back, the case where no enabled administrator would be left, and closing the connection of a deleted agent. All passed.

**Documentation:** `docs/features/backup-restore.md` and `ARCHITECTURE.md` match what was seen.

## 3. Not tested

- Other browsers and the full Playwright suite (CI).
- The restore through the page on the separate test server: those checks used the API.
- Encrypted and remote backups.
- A current database that cannot be read at the restart (unit test only).
