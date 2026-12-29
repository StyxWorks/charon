# QA Report: Matrix end-to-end encryption (`feature/matrix-e2ee`)

- **Date:** 2026-12-29
- **Branch:** `feature/matrix-e2ee`, `2a26c28ae` plus the tests added during QA, compared with `origin/development`
- **Spec:** `docs/plans/current_spec.md`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") and a security audit against `SECURITY.md`
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

No new critical, high or medium finding. No application code was changed during QA. Four tests were added.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Backend tests with `-race` and coverage | PASS | 95.1% statements, 94.1% lines. `internal/services` 94.3%, `internal/api/handlers` 94.4% statements |
| Frontend tests and coverage | PASS | 463 files, 5920 passed, 2 todo. 94.42% lines, 88.94% branches |
| Patch coverage | PASS | 92.1% (1233 of 1339 changed lines). Backend 90.8% (1040 of 1145), frontend 99.5% (193 of 194). Measured before the added tests |
| GORM security scan | PASS | 0 critical, high or medium. 3 suggestions, 1 existing suppression |
| CodeQL Go and JavaScript (`lefthook run codeql --all-files`, CLI 2.27.6) | PASS | JavaScript 0 results. Go 1 result, existing and suppressed, in `auth_handler.go`, which this branch does not change |
| Trivy filesystem scan, critical and high | PASS | 0 vulnerabilities, 0 secrets. 1 existing misconfiguration (section 3) |
| Trivy image scan (`charon:local`), medium and up | PASS | 0 vulnerabilities, 0 secrets |
| Grype image scan, suppressions off | PASS | No finding in a Go module. 2 existing high CVEs in the Alpine SQLite packages, documented in `SECURITY.md` |
| `govulncheck` (`scripts/security-scan.sh`, v1.11.0) | PASS | 0 known vulnerabilities in all three modules |
| Image content and user | PASS | `/app/THIRD_PARTY_NOTICES.md` matches the repository. All processes run as `charon` (uid 1000) |
| Frontend type check, lint, build | PASS | |
| `go build ./...`, `go mod tidy -diff`, `go mod verify` | PASS | No difference |
| `lefthook run pre-commit --all-files` | PASS | 23 hooks, no files modified. Ran before the added tests |
| Documentation sync and strict site build | PASS | No issues found |
| `make lint-backend`, after the last edit | PASS | 0 issues. The 4 earlier findings are gone |

Run earlier on the same application code, not repeated: the Firefox specs for this feature (16 tests, twice),
63 related notification specs, and the Supervisor review.

## 2. Security audit

Real requests against the E2E container, with a stand-in homeserver on the E2E network that answered with
errors, redirects, an endless body or nothing.

| Area | Result |
| --- | --- |
| No session, an invalid token, a token in the query string | 401 on all three endpoints |
| Normal user | 403 on all three endpoints, and on save, delete and test. The provider list leaves `encryption` out |
| Administrator's API key | Status answers 200. Setup, reset user and save answer 403 `session_required` |
| Session cookie from another origin | 403 `cross_origin_refused` |
| Bad input: broken JSON, wrong types, oversized body or key, unknown IDs, injection strings | 400, 404 or 413. No 500 and no panic |
| Recovery key and access token | Not in the logs, the data folder, an answer or the audit log. The token is stored encrypted |
| Text supplied by the homeserver | Not in an answer or the logs |
| Redirect to another server, or to the metadata address | Not followed. No request reached the other server |
| Endless answer | Reading stops at the size limit |
| Private network switch turned off after saving | Setup, reset user and test are refused, and no request is made |
| Fallback choices | `skip` posts nothing. `notice` posts only the fixed text. `plain` without confirmed setup posts only the notice. `plain` needs the acknowledgment |
| Test request that claims encryption is off | Still treated as encrypted |
| Security alert records | Visible to the administrator only. A normal user can neither see nor mark them read, directly or with "read all" |
| Deleting a provider | The encryption data is deleted with it |

The request for the bot's user ID (`services/matrix_e2ee_bot.go`) uses the guarded transport: address policy
at each request, one origin, capped answer. It only runs after a successful setup, which the stand-in server
cannot provide, so a new test covers its redirect handling.

Tests added for uncovered lines with security meaning:

- A repeated "plain" save does not overwrite a newer, stricter choice (`matrix_e2ee_save_test.go`).
- No plain text fallback when the settings change while an alert is being encrypted (`matrix_e2ee_manager_test.go`).
- The request for the bot's user ID keeps the token on its server, for 302 and 307 (`matrix_e2ee_setup_test.go`).
- "Start over" on a confirmed setup answers 409 and changes nothing (`notification_provider_encryption_handler_test.go`).

The first two were confirmed to fail when the check they cover is removed.

## 3. Findings

| # | Finding | Severity | Status |
| --- | --- | --- | --- |
| 1 | A homeserver that accepts the connection but never answers gives `E2EE_FAILED` ("Could not talk to the server. Check the address and try again.") after about 45 seconds, not `E2EE_TIMEOUT` | Low | New |
| 2 | `scripts/pre-commit-hooks/codeql-js-scan.sh:28` deletes `frontend/coverage` and `test-results`, so the patch report fails when CodeQL runs after coverage | Low | Existing |
| 3 | Trivy DS-0002: `agent/Dockerfile` has no non-root user | High (scanner rating) | Existing, file not changed. The agent drops root at startup (`SECURITY.md`) |
| 4 | CVE-2026-154739 and CVE-2026-154740 in Alpine `sqlite` and `sqlite-libs` | High | Existing, no fixed package. Review 2027-01-23 |

Finding 1 detail: each request has a 15 second limit (`matrix_e2ee_send.go:23`) and is tried three times. The
encryption module reports "no usable answer" without wrapping the timeout, so
`ClassifyMatrixEncryptionError` (`matrix_e2ee_errors.go:69`) cannot recognize it. Only the 60 second limit on
the whole setup gives `E2EE_TIMEOUT`. Suggested fix: say in `docs/api.md` that `E2EE_FAILED` also covers a
server that does not answer, or have the module report timeouts.

Finding 2 workaround: run CodeQL before the coverage scripts. Suggested fix: scan a staged copy, as the Go
script does.

The remaining uncovered changed lines are mostly database and random source error returns.

## 4. Not verified

- Chromium, WebKit and the full Playwright suite. CI runs them.
- A real homeserver. Setup and encryption with real keys are covered only by the Go tests with a fake
  homeserver. A successful setup through the HTTP endpoint is not covered by any test.
- GitHub's own CodeQL check. The local results contain no new alert.
- The full backend suite and coverage were not run again after the tests were added. The new tests and the
  Matrix and notification tests passed with `-race`.

## 5. Before merge

- `origin/development` has 2 commits that this branch does not (one workflow action update).
- Archive the spec, then CI must pass.
