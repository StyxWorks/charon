# QA Report: certificate authority settings (`fix/certificate-authority-settings`)

- **Date:** 2026-12-28
- **Branch:** `fix/certificate-authority-settings`, `ce5b50fad`, compared with `origin/development`
- **Issues:** GitHub #2500, #2503, #2504, #2530, #2532
- **Spec:** `docs/plans/archive/2026-12-27_dns-followups_spec.md`, section 4.3
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol"), backend, frontend and documentation
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every required gate that was run passed. No code or test was changed during QA.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Image built from this tree (`make build-offline`) | PASS | |
| Contract test against that image | PASS | 182 passing tests and subtests, 0 failed, 0 skipped |
| Playwright, Firefox, certificates, settings and import | PASS | 139 tests. First run 134 passed, 2 failed, 2 skipped, 1 did not run. The two affected files then passed with one worker, 62 of 62 (finding 1) |
| Playwright, Firefox, proxy and redirection hosts, import, onboarding, accessibility, users | PASS | 160 passed, 1 skipped, 0 failed |
| Playwright, `security-tests`, 3 spec files | PASS | 164 passed, 1 skipped, 0 failed |
| GORM security scan | PASS | 0 critical, high or medium. 3 suggestions, 1 existing suppression |
| Backend tests with `-race` and coverage | PASS | 95.1% statements, 94.2% lines. `internal/caddy` 98.6%, `internal/api/handlers` 94.4% statements |
| Frontend tests and coverage | PASS | 458 files, 5862 passed, 2 todo. 94.32% lines, 88.82% branches |
| Patch coverage | PASS | 100% (219 of 219 changed lines: backend 169, frontend 50) |
| Frontend type check and build | PASS | |
| `go build ./...`, `go vet -tags=integration ./integration/`, `go mod tidy -diff` | PASS | |
| `lefthook run pre-commit --all-files` | PASS | No files modified |
| `make lint-backend` | PASS | 0 issues |
| Lint of new code in `backend/integration` (`integration` build tag) | PASS | 0 new issues |
| CodeQL Go and JavaScript (`lefthook run codeql`) | PASS | 0 blocking. Go has 1 result, covered by an existing suppression in a file this branch does not change. JavaScript has 0 |
| Trivy image scan, critical and high | PASS | 0 vulnerabilities |
| Trivy filesystem scan, critical and high | PASS | 0 dependency vulnerabilities. See section 3 for the other hits |
| Documentation sync and strict site build | PASS | `zensical` 0.1.8, the pinned version. No issues found |

Firefox specs, certificates, settings and import: `settings/certificate-settings`, `core/certificates`,
`certificate-delete`, `certificate-export`, `certificate-bulk-delete`,
`integration/import-save-route-regression`, `integration/import-to-production`,
`integration/proxy-certificate`, `integration/proxy-dns-integration` and
`integration/wildcard-dns01-certificate-save-regression`.

Firefox specs, hosts and the rest: `core/proxy-hosts`, `core/proxy-host-save-path`,
`core/proxy-host-duplicate`, `redirection-hosts`, `core/caddy-import`, `core/admin-onboarding`,
`a11y/settings.a11y` and `settings/user-management`.

`security-tests` specs: `zzz-security-ui/system-security-settings`, `authorization-rbac` and
`system-settings-feature-toggles`.

### Test environment

- The E2E stack used its own Compose project on ports 8180, 28080 and 22020, with the image built by
  `make build-offline`. It was removed afterwards.
- The E2E environment (`CHARON_ENV=e2e`) issues from Caddy's local authority only. The Playwright runs
  cover the settings page, the API and regressions, not issuance. The contract test and the unit tests
  cover the issuer configuration.
- The host names of Let's Encrypt and ZeroSSL pointed at the loopback address inside the E2E container,
  and its log holds no request to them.
- The machine restarted during QA. Steps without a complete result were run again.

## 2. Security review

- A saved ACME email that is not one plain address, or that contains braces, is left out of the Caddy
  configuration. The settings API refuses such an address, and the warnings do not log it.
- A refused apply restores the earlier values of the settings that change the proxy configuration.
- Public IP addresses get a certificate from Caddy's local authority, so no address is sent to a public
  certificate authority.
- No Gotify or token handling changed. No dependency or suppression file changed.

## 3. Findings

No finding that blocks this change.

| # | Finding | Severity | Status |
| --- | --- | --- | --- |
| 1 | E2E specs interfere through backups when run with parallel workers | Low | Not caused by this change. No open issue found; file one |
| 2 | Trivy DS-0002: `agent/Dockerfile` has no non-root user | High (scanner rating) | Existing, file not changed. GitHub #1775 is closed |
| 3 | Trivy reports a Google service account secret in two pages under `docs-site/site/` | False positive | Local, git-ignored build output of documentation text |

Finding 1 detail: the cleanup in `tests/core/certificates.spec.ts` (line 902) deletes every backup made
since its group started, including one another spec is still creating. That failed
`import-save-route-regression`. A certificate delete also answers 409 while another test's backup runs,
which failed `should create backup before deletion`. CI uses one worker. Suggested fix: each spec deletes
only the backups it created.

## 4. Not run

- Chromium, WebKit and the full Playwright suite. CI runs them.
- `govulncheck`. No dependency changed.
- `make lint-agent` and `make lint-plugins`. Neither folder changed.
- Suppression audit. No suppression file changed.
- Issuance against a real certificate authority. Live issuance is unverified.
- ZeroSSL's free plan limits stated in the interface and documentation were not checked against ZeroSSL's
  site.

## 5. Before merge

- `origin/development` has 3 commits that this branch does not (ESLint plugin tooling). The gates ran on
  the branch head, not on the merged result.
- Behaviour change for the release notes: an install with staging selected (or `CHARON_ACME_STAGING=true`
  and no choice saved) and no ACME email now gets staging certificates, which browsers do not trust.
- CI must pass, including CodeQL, Trivy and the cross-browser Playwright runs.
