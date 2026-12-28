# QA Report: Local certificates for home-network names (`fix/dns-followups`)

- **Date:** 2026-12-27
- **Branch:** `fix/dns-followups`, `3aa63a0b2`, compared with `origin/development` (`ded04115b`)
- **Issue:** GitHub #2523
- **Spec:** `docs/plans/archive/2026-12-27_dns-followups_spec.md`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol"), backend and documentation change
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every required gate that was run passed. No code or test was changed during QA.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Image built from this tree (`make build-offline`) | PASS | Caddy 2.11.9 |
| Contract test against that image | PASS | 158 passing tests and subtests, 0 failed, 0 skipped |
| Playwright, Firefox, targeted | PASS | 131 passed in 5 spec files, 0 failed |
| Backend tests with `-race` and coverage | PASS | 95.1% statements, 94.2% lines. Unchanged packages partly from the Go test cache |
| Frontend tests and coverage | PASS | 457 files, 5840 passed, 2 todo. 94.28% lines, 88.78% branches |
| Patch coverage | PASS | 100% (15 of 15 changed lines) |
| GORM security scan | PASS | 0 critical, high or medium. Not required for this change |
| `lefthook run pre-commit --all-files` | PASS | No files modified |
| `make lint-backend` | PASS | 0 issues |
| `go build ./...`, `go vet -tags=integration ./integration/`, `go mod tidy -diff` | PASS | |
| Frontend type check and build | PASS | |
| Documentation sync and strict site build | PASS | `zensical` 0.1.8, the pinned version |

Playwright specs: `core/certificates`, `core/proxy-hosts`, `core/proxy-host-save-path`,
`integration/proxy-certificate` and `integration/wildcard-dns01-certificate-save-regression`.

## 2. Documentation claim checked in a running container

The container was built from this tree, had no network and was set up through the API with an email
address, so an ACME email was set.

| Check | Result |
| --- | --- |
| `root.crt` before any host | Absent |
| `root.crt` after a `nas.local` host | Present at `/app/data/caddy/data/pki/authorities/local/root.crt` |
| `docker cp` command from the documentation | Copies the file |
| Certificate for `nas.local` | Issued by Caddy's local authority, verifies against the copied `root.crt`, valid 12 hours |
| Certificate list | Shows the certificate as `expiring` and `letsencrypt`, as the documentation says |
| Requests to Let's Encrypt or ZeroSSL in the log | None |

## 3. Security review

- The change only removes internal names from public certificate policies, so those names are no
  longer sent to a public certificate authority.
- A provider left with only internal names gets no policy. The unit tests require that a policy
  without subjects is never combined with another one.
- Domain names are normalized before the suffix check, so letter case does not bypass it.
- The documentation tells users not to copy or share `root.key`.
- No Gotify code or token is touched.

## 4. Findings

No new finding from this change.

| Finding | Severity | Status |
| --- | --- | --- |
| Full lint with the `integration` build tag reports 49 issues. CI does not use the tag. Those in the contract test are `gosec` G101 and G204 on fake credentials and `docker` commands, one of them in a command this branch adds | Low | Tracked in GitHub #2517 |
| Local certificates are labelled Let's Encrypt | Low | Tracked in GitHub #2522 |
| Healthy short-lived certificates show as Expiring Soon | Low | Tracked in GitHub #2461 |
| Playwright teardown warning: a DNS provider still used by a host could not be deleted | Low | Tracked in GitHub #2520 |

## 5. Not run

- Chromium, WebKit and the full Playwright suite. CI runs them.
- The `security-tests` project. No spec there covers this change.
- CodeQL and Trivy. Deferred to CI for a fix-scoped change.
- `govulncheck`. No dependency changed.
- `make lint-agent` and `make lint-plugins`. Neither folder changed.
- Suppression audit. No suppression file changed.
- Issuance against a real certificate authority.

## 6. Before merge

GitHub #2527 (no documented way to get the local root certificate) is answered by the documentation
on this branch. The pull request can close it together with #2523.
