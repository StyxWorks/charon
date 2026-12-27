# QA Report: Untrusted Proxy Notice (`feat/detect-untrusted-proxy`)

- **Date:** 2026-12-26
- **Branch:** `feat/detect-untrusted-proxy`, 10 commits, `c819edf1e` to `e5e1e5c36`, compared with `f5edbb9a6`
- **Issue:** GitHub #2456 (PR 3)
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for a `feat:` change to the backend and frontend, plus a check on an image built from the branch
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every check that was run passed, and no code was changed during QA. The open points in section 4 are low severity and do not block the pull request.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Backend tests with `-race` and coverage | PASS | 0 failed, no data race reported. 94.7% statements, 93.8% lines (minimum 87%) |
| Frontend tests and coverage | PASS | 448 files, 5711 passed, 2 todo. 93.74% lines, 87.88% branches |
| Patch coverage, baseline `f5edbb9a6...HEAD` | PASS | 99.4% (483 of 486). Backend 99.3%, frontend 100% |
| `make lint-backend` | PASS | 0 issues |
| `go build ./...`, frontend type check and build | PASS | |
| Lefthook pre-commit on all changed files | PASS | Semgrep 0 findings, no files modified. ESLint shows existing `no-skipped-test` warnings in the E2E tests |
| Playwright, `trusted-proxies` (security-tests project, Firefox) | PASS | 18 passed, including 2 setup steps |
| Playwright, `auth-rate-limit` (Firefox) | PASS | 8 passed, including the sign-in step |
| CodeQL Go and JavaScript | PASS | 0 blocking. JavaScript: 0 results. Go: 1 result that was already suppressed before this branch |
| Trivy, repository (vulnerabilities and secrets) | PASS | 0 high or critical |
| Trivy, built image (vulnerabilities and secrets, `.trivyignore` applied) | PASS | 0 high or critical |
| Documentation site, strict build | PASS | No issues found |

- Backend tests ran in three runs, split with `scripts/ci/shard-go-packages.sh` as CI does. The profiles were merged with `scripts/ci/merge-go-coverage.sh` and checked with `scripts/ci/go-coverage-gate.sh`.
- Uncovered changed lines: `interface_driver_linux.go` 14-15 and `host_networks.go` 191.
- Playwright ran against a throwaway container from an image of this branch, on loopback ports 18456 to 18458, because port 8080 is in use. The matching Firefox build was installed first.

## 2. Behaviour check on the built image

Throwaway containers on their own network. A second nginx container, not on the trusted list, forwarded requests with `X-Forwarded-For` to a proxy host.

| Step | Detected proxies | Bell alert |
| --- | --- | --- |
| Start | None | None |
| 10 requests through the proxy (below the threshold of 20) | None | None |
| 40 requests in total | Proxy address, kind `proxy`, attached, 40 of 40 forwarded | `untrusted_proxy`, warning, with no address |
| 30 more requests from the host through the published port | The proxy, then the network gateway, kind `gateway` | Unchanged |
| Proxy address saved as trusted | Gateway only | Cleared |
| 25 more requests through the trusted proxy | Gateway only | None |
| Gateway also saved as trusted | None; `trusted_gateways` lists it | Not checked |

After the proxy was trusted, the access log showed the visitor's address as `client_ip` and the proxy as `remote_ip`.

## 3. Security review

- No model, query or migration changes, so the GORM scan was not triggered.
- No suppression files changed, so no suppression audit was needed.
- Charon never adds an address to the trusted list on its own. Saving remains an administrator action.
- `detected_proxies` and `trusted_gateways` are removed from replies to non-administrators. The bell alert carries no address or count.
- The observer keeps at most 64 addresses in memory, only private ones, and drops them after 24 hours without a forwarded request.
- No Gotify token handling is touched.

## 4. Open points

| Severity | Point | Suggested action |
| --- | --- | --- |
| Low, predates this branch | Three entries in `.github/codeql/codeql-suppressions.yml` have a review date of 2027-01-01, six days after this run (one of them is the `go/cookie-secure-not-set` result above) | Re-review and re-date them before that day |
| Low, accepted design | Established entries are not evicted, so 64 private addresses that each send forwarded requests would fill the observer and hide a real proxy until they expire. The list is only a notice, and the documentation says it may not show every proxy | None required |

`origin/development` has moved past `f5edbb9a6` with dependency and image pin updates that only change the `Dockerfile`. This run did not include them.

## 5. Not run

- Chromium, WebKit and the rest of the Playwright suite: left to CI.
- The `docker-rebuild-e2e` skill: it needs port 8080. The image was built with `docker build`.
- `make lint-agent`, `make lint-plugins` and agent tests: those directories are unchanged.
- Grype, `govulncheck` and `npm audit`.
- The behaviour check did not cover Podman, host networking, a proxy on a network that is not attached, or the 24-hour expiry.

## 6. Clean-up

All test containers, networks and the test image were removed. Nothing was pruned, so the Docker build cache remains. The test runs rewrote git-ignored files: coverage output, `test-results/`, CodeQL databases and results, `docs-site/docs/` and the sign-in state in `playwright/.auth/`.
