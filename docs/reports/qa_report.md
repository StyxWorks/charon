# QA Report: DNS Provider Configuration Fixes (`fix/dns-provider-caddy-config`)
# QA Report: DNS Provider Configuration Fixes (`fix/dns-provider-caddy-config`)

- **Date:** 2026-12-27
- **Branch:** `fix/dns-provider-caddy-config`, 16 commits, `e7613ad6e` to `09eb82d32`, compared with `origin/development`
- **Issues:** GitHub #2488 to #2499, #2501
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") and a review against `SECURITY.md`
- **Branch:** `fix/dns-provider-caddy-config`, 16 commits, `e7613ad6e` to `09eb82d32`, compared with `origin/development`
- **Issues:** GitHub #2488 to #2499, #2501
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") and a review against `SECURITY.md`
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every gate that was run passed. No code was changed during QA. The open points in section 4 do not block the pull request.
Every gate that was run passed. No code was changed during QA. The open points in section 4 do not block the pull request.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Backend tests with `-race` and coverage | PASS | 95.0% statements, 94.1% lines. Some unchanged packages came from the Go test cache |
| `plugins/powerdns` tests | PASS | |
| Frontend tests and coverage | PASS | 451 files, 5772 passed, 2 todo. 94.13% lines, 88.62% branches |
| Patch coverage | PASS | 99.6% (1578 of 1585). Backend 99.5%, frontend 100% |
| GORM security scan | PASS | 0 critical, high or medium |
| Lefthook pre-commit on all changed files | PASS | No files modified |
| `make lint-backend`, `make lint-plugins` | PASS | 0 issues |
| `go build ./...`, frontend type check and build | PASS | |
| Contract test against `charon:local` | PASS | Every provider with ACME, ZeroSSL and multi-credential configs |
| CodeQL Go and JavaScript | PASS | 0 blocking. JavaScript: 0 results. Go: 1 result already suppressed before this branch |
| Trivy, repository (vulnerabilities and secrets) | PASS | 0 high or critical |
| Trivy, built image (`.trivyignore` applied) | PASS | 0 high or critical |
| Playwright (Firefox, targeted) | PASS | Run before this QA pass: 7 DNS and proxy specs, and `authorization-rbac` under `security-tests`. Not repeated |

The documentation site strict build was not run, because `zensical` is not installed on this host.

The contract test used the image built from the branch. Only tests and documentation changed after that build.

### Uncovered changed lines

| File | Lines | Notes |
| --- | --- | --- |
| `backend/pkg/dnsprovider/plugin.go` | 80-82 | Called only from another package's tests, so the per-package profile does not count it |
| `backend/internal/services/dns_multi_credential.go` | 105-106 | Warning when the audit log write fails |
| `backend/internal/services/dns_provider_service.go` | 124, 128 | New response fields, filled through the API handlers |

## 2. Security review

- **Key files on disk:** written with mode `0600` in a `0700` folder, under a name made from a content hash, through a temporary file and rename. A link in place of the folder is refused. Older files are removed only after Caddy has loaded the new config.
- **Backups:** the new key file folder is left out.
- **Credential paths:** the reserved path keys cannot be set by a user and are removed from stored values before use.
- **Google key:** the file is rebuilt from known fields only, and `token_uri` is limited to HTTPS on `googleapis.com`.
- **Error messages:** new validation and URL errors do not repeat submitted values. Caddy's refusal text is redacted for DNS provider values before it is shown or stored.
- **Authorization:** no new routes. Changes to providers and credentials stay admin-only.
- **Gotify:** the change does not touch Gotify code or tokens.

## 3. Suppression audit

The image was scanned again with suppressions turned off (Grype with an empty ignore list, Trivy without the ignore file).

- The three go-jose findings are still present in the bundled Caddy. The entries are not stale.
- The two SQLite findings are still present. The entries are not stale.
- Both `audit-ci.json` allowlists are empty.
- No suppression file changed on this branch.

## 4. Open points

| Severity | Point | Suggested action |
| --- | --- | --- |
| Medium | The go-jose suppressions and several CodeQL suppression reviews are dated 2027-01-01, five days after this report | Re-verify and re-date in a `chore:` commit before that date |
| Low | Trivy now rates CVE-2026-116585 and CVE-2026-116586 as medium, while `SECURITY.md` lists the group as high | Correct the entry at the next review |

One further hardening point, which predates this branch, was passed to the maintainer privately.
