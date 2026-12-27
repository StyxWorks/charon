# QA Report: Tencent Cloud DNSPod Provider (`feat/tencentcloud-dnspod`)

- **Date:** 2026-12-27
- **Branch:** `feat/tencentcloud-dnspod`, `b59d9bafa`, compared with `origin/development` (`b06c471b5`)
- **Issue:** GitHub #2438
- **Spec:** `docs/plans/archive/2026-12-27_tencentcloud-dnspod_spec.md`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") and a review against `SECURITY.md`
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every gate that was run passed. No code was changed during QA. Live certificate issuance against
Tencent Cloud is not confirmed, because no test may contact Tencent.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Image built from source (`make build-offline`) | PASS | Caddy lists 28 DNS modules, including `dns.providers.tencentcloud` |
| Contract test against that image | PASS | Every provider with ACME, ZeroSSL and multi-credential configs, including Tencent Cloud with a saved region |
| Playwright, Firefox, targeted | PASS | 100 passed in 9 spec files, 0 failed |
| Backend tests with `-race` and coverage | PASS | 95.1% statements, 94.2% lines. Some unchanged packages came from the Go test cache |
| Frontend tests and coverage | PASS | 457 files, 5840 passed, 2 todo. 94.28% lines, 88.78% branches |
| Patch coverage | PASS | 99.0% (104 of 105 changed lines, all backend) |
| GORM security scan | PASS | 0 critical, high or medium. Not required for this change |
| `lefthook run pre-commit --all-files` | PASS | No files modified |
| `make lint-backend` | PASS | 0 issues |
| `go build ./...`, `go mod tidy -diff`, frontend type check and build | PASS | |
| CodeQL Go and JavaScript | PASS | 0 blocking. JavaScript: 0 results. Go: 1 result already suppressed before this branch |
| Trivy, built image (`.trivyignore` applied) | PASS | 0 high or critical, including the Charon and Caddy binaries |
| Trivy, repository | PASS | 0 vulnerabilities and secrets. See section 3 for two results outside this change |
| `govulncheck` | PASS | No vulnerabilities |
| Documentation sync and strict site build | PASS | The local `zensical` is 0.1.7, the pinned version is 0.1.8 |

The one uncovered changed line is `backend/pkg/dnsprovider/builtin/tencentcloud.go:122`, which
starts the live connection test. Covering it would contact Tencent. The request, signing and answer
handling behind it are tested with a stub transport.

## 2. Security review

- **Credentials:** both keys are limited to letters, digits, hyphens and underscores, so Caddy
  placeholders cannot be saved.
- **Connection test:** one signed, read-only request to a fixed HTTPS address through `safehttp`,
  with a timeout and a size limit on the answer.
- **Region:** a stored region is not sent to Caddy and is not used in the test.
- **Error messages:** fixed texts. An unknown error code is shown only if it has the form of a code
  and does not repeat a submitted value. Tencent's message is never shown.
- **Redaction:** the new key names are covered by the redaction of Caddy error text.
- **Dependencies:** `libdns/tencentcloud` and `libdns/libdns` are new in `backend/go.mod`. The scans
  above report nothing for them.
- **Gotify:** the change does not touch Gotify code or tokens.

## 3. Results outside this change

| Result | Assessment |
| --- | --- |
| Trivy secret rule matches in `docs-site/site/` (2) | Generated, git-ignored pages built from the service account guides. The matches are in example text |
| Trivy DS-0002 on `agent/Dockerfile` | Intended and documented in that file: the agent drops privileges itself. GitHub #1775 |
| Teardown warning in the Playwright run | A fixture tried to delete a DNS provider still used by a host and was refused. The tests passed. Test cleanup order, not a product fault |

## 4. Not run

- Chromium and WebKit, and the full Playwright suite. CI runs them.
- The `security-tests` project. No spec there covers this change.
- Test Connection and certificate issuance against Tencent Cloud.
- `make lint-agent` and `make lint-plugins`. Neither folder changed.
- Suppression audit. No suppression file changed. The entries that expire on 2027-01-01 are tracked
  in GitHub #2510.

## 5. Before merge

| Point | Note |
| --- | --- |
| Toolchain pin | `scripts/verify-toolchain-pin.sh` reports drift, as expected, until the toolchain image with the Tencent module is pinned |
| Spec | Archive `docs/plans/archive/2026-12-27_tencentcloud-dnspod_spec.md` |
| Pull request text | State that live issuance is not confirmed, and use `Refs #2438` |
