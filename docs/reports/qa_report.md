# QA Report: ZeroSSL through its ACME service (`fix/zerossl-acme`)

- **Date:** 2026-12-27
- **Branch:** `fix/zerossl-acme`, `e7a212a05`, compared with `origin/development` (`244d1a5b8`)
- **Issue:** GitHub #2521
- **Spec:** `docs/plans/archive/2026-12-27_dns-followups_spec.md`, section 4.2
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol"), backend and documentation change
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every required gate that was run passed. No code or test was changed during QA.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Image built from this tree (`make build-offline`) | PASS | Caddy 2.11.9 |
| Contract test against that image | PASS | 158 passing tests and subtests, 0 failed, 0 skipped. Containers run without network access |
| Playwright, Firefox, targeted | PASS | 169 passed, 2 skipped, 0 failed, 9 spec files |
| Playwright, `security-tests`, system settings toggles | PASS | 10 passed, 1 skipped, 0 failed |
| Backend tests with `-race` and coverage | PASS | 95.1% statements, 94.2% lines. `internal/caddy` 98.6% statements |
| Frontend tests and coverage | PASS | 457 files, 5840 passed, 2 todo. 94.28% lines, 88.78% branches |
| Patch coverage | PASS | 100% (15 of 15 changed lines) |
| GORM security scan | PASS | 0 critical, high or medium. Not required for this change |
| `lefthook run pre-commit --all-files` | PASS | No files modified |
| `make lint-backend` | PASS | 0 issues |
| Lint of new code in `backend/integration` (`integration` build tag) | PASS | 0 new issues |
| `go build ./...`, `go vet -tags=integration ./integration/`, `go mod tidy -diff` | PASS | |
| Frontend type check and build | PASS | |
| Documentation sync and strict site build | PASS | `zensical` 0.1.8, the pinned version |

Playwright Firefox specs: `core/certificates`, `core/proxy-hosts`, `core/proxy-host-save-path`,
`integration/proxy-certificate`, `integration/proxy-dns-integration`,
`integration/wildcard-dns01-certificate-save-regression`, `certificate-delete`, `certificate-export` and
`certificate-bulk-delete`. The `security-tests` spec was `security/system-settings-feature-toggles`.

The two skipped Firefox tests need a valid Let's Encrypt production certificate, which the test
environment does not have.

### Test environment

- The E2E stack used its own Compose project and container names, on ports 8180, 28080 and 22020, with
  the image built by `make build-offline`. It was removed afterwards.
- The E2E environment (`CHARON_ENV=e2e`) issues from Caddy's local authority only. The Playwright runs
  therefore check for regressions, not the ZeroSSL issuer. The contract test and the unit tests cover
  the issuer.
- The host names of Let's Encrypt and ZeroSSL pointed at the loopback address inside the E2E
  container, and its log holds no request to either.
- The first backend coverage run failed `TestLoad_EmergencyConfig` because the tester's shell had
  exported `.env`. The test passed in a clean shell, and the whole script then passed on a second run.

## 2. Security review

- "Auto" with staging has no ZeroSSL fallback, so a test system does not get trusted certificates.
- "Auto" now reaches ZeroSSL when Let's Encrypt fails. This sends the ACME email and the domain name to
  a second certificate authority, which the documentation says, with the way to opt out.
- Caddy 2.11.9 creates the ZeroSSL account credentials from the email for this directory URL
  (checked in the module source). Charon stores no ZeroSSL key.
- The storage folder name matches CertMagic 0.25.6, which lowercases storage keys (checked in the
  module source).
- No API, database, Gotify or token code changed.

## 3. Findings

No new finding from this change.

| Finding | Severity | Status |
| --- | --- | --- |
| ZeroSSL certificates are labelled as Let's Encrypt | Low | Tracked in GitHub #2522 |
| Certificate authority settings are ignored without an email | Medium | Tracked in GitHub #2500 |
| Playwright teardown warning: a DNS provider still used by a host could not be deleted | Low | Tracked in GitHub #2520 |

## 4. Not run

- Chromium, WebKit and the full Playwright suite. CI runs them.
- CodeQL and Trivy. Deferred to CI for a fix-scoped change.
- `govulncheck`. No dependency changed.
- `make lint-agent` and `make lint-plugins`. Neither folder changed.
- Suppression audit. No suppression file changed.
- Issuance against a real certificate authority. Live ZeroSSL issuance is unverified.
- ZeroSSL's free plan limits stated in the documentation were not checked against ZeroSSL's site.

## 5. Before merge

- CI must pass, including CodeQL, Trivy and the cross-browser Playwright runs.
