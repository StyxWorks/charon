# QA Report: Private Network Notification Servers

- **Branch:** `feat/notify-private-network-destinations` (13 commits on top of `development`, `735ffe396..d76541266`)
- **Spec:** `docs/plans/current_spec.md` (approved Rev 2, committed as `9390376e5`)
- **Date:** 2026-12-21
- **Verdict:** **Pass on every Definition of Done gate.** One item is blocking under the suppression-hygiene rule: this branch changes `SECURITY.md`, which triggers the mandatory audit, and that audit found one stale suppression (`CVE-2026-38755`). The stale entry comes from a base-image update, not from this feature's code. See Findings F1.

## Definition of Done results

| # | Gate | Result | Numbers / notes |
| --- | --- | --- | --- |
| 1 | Playwright E2E (targeted, firefox) | **Pass** | Rebuilt the E2E image first: the running image (21:53:09Z) predated the commit times of `8e226dbf6` and `775edcf77`. `notifications-private-destinations.spec.ts`: **14/14 passed** (43.5s). Neighbouring specs (`notifications`, `notifications-payload`, `pinglet-notification-provider`, `ntfy-notification-provider`): **69/69 passed**. |
| 1.5 | GORM security scan | **Pass** | 0 critical, 0 high, 0 medium, 3 info (existing suggestions), 1 suppressed. |
| 2 | Local patch coverage | **Pass** | The first run read stale coverage files dated 2026-12-18, so it was invalid. Re-run after fresh coverage: overall **95.2%** (339/356), backend **94.7%** (303/320), frontend **100%** (36/36). |
| 3 | CodeQL Go + JS | **Pass** | `lefthook run codeql` (CLI 2.27.5): Go has 1 result, the existing `go/cookie-secure-not-set` at `auth_handler.go:210`. This branch does not touch that file and it is already suppressed. JS: 0 results. Findings gate and parity check pass. |
| 3 | Trivy container scan | **Pass** | Trivy 0.77.0 on `charon:local` (built from HEAD) with **ignores disabled**: 1 HIGH and 2 MEDIUM, all `go-jose/v3 v3.0.5` in the bundled Caddy binary, all suppressed and documented, with no upstream fix. Nothing new. Grype (DB built 2026-12-21) with an empty ignore list reports the same go-jose set (GHSA aliases plus `GO-2026-6813`) and nothing else. |
| 4 | `lefthook run pre-commit --all-files` | **Pass** | 23/23 hooks pass (semgrep, golangci-lint-fast, frontend lint, locales lint, e2e-lint, current-spec citation guard, and the rest). The working tree was unchanged afterwards. |
| 5 | `make lint-fast` | **Pass** | 0 issues (backend and agent). |
| 5 | `make lint-backend` (full gosec, run last) | **Pass** | 0 issues. |
| 6 | Backend coverage | **Pass** | `scripts/go-test-coverage.sh` (`-race`): **94.6% statements, 93.6% lines** (gate 87%). `internal/network` 97.4%, `internal/services` 93.4%, `internal/api/handlers` 94.0%, `internal/api/routes` 96.1%. |
| 6 | Frontend coverage | **Pass** | `scripts/frontend-test-coverage.sh`: 437 files, 5471 passed, 2 todo, 0 failed. Statements 92.3%, branches 87.62%, functions 89.42%, **lines 93.46%**. |
| 7 | Type safety | **Pass** | `npm run type-check` clean. |
| 8 | Builds | **Pass** | `go build ./...` and `npm run build` (initial chunk check passes). |
| 9 | All tests green | **Pass** | 0 failures in the full backend suite and the full frontend suite. No pre-existing failures found. |
| 10 | Clean-up | **Pass** | The diff adds no `fmt.Print*`, `console.log`, `debugger`, `.only` or `.skip`, and no commented-out code. |

### Uncovered changed lines (defensive, not blocking)

- `backend/internal/network/dial_guard.go:76-77, 80-81`: invalid resolved address or port in `checkResolvedGuards`. The resolver cannot normally produce these.
- `backend/internal/api/handlers/notification_settings_handler.go:70-71, 89-90, 99-100`: error branches.
- `backend/internal/network/private_network.go:30-31`: one branch.
- `backend/internal/services/notify_client_adapter.go:155-156, 188-189, 196`: error and default branches.

## Security review

### Admin-only write (`PUT /api/v1/notifications/settings/network`)

Verified at three layers:

- **Live:** an unauthenticated PUT or GET returns 401. The E2E test with a real `user`-role token returns 403, and the value stays off.
- **Routing:** the route sits inside the `management` group, so `passthrough` users are refused by `RequireManagementAccess`. It also has `RequireRole(models.RoleAdmin)` (`routes.go:750`), the handler checks the role again, and the route is `CredentialSessionOnly`, so an API key cannot write it.
- **Generic writers:** both writers in `settings_handler.go` refuse the key, with case- and whitespace-normalised matching: the single update at line 436 and the patch-config path at line 665.

### Shared `safeDialer` hardening (all-resolved-address guard check)

`safeclient.go:632-638` now runs dial guards against every resolved address. The only guard users are:

- notifications: the reserved-port guard and `RequirePrivateNetwork`
- `ProbeHTTPOptions` in `probe_policy.go:350`: `ReservedListenerGuard`, used for uptime and forward-target probes

For probes, the only change is stricter behaviour. A hostname with several addresses is now refused if any one of them is this machine on a Charon-reserved port. Before, only the address that was picked got checked. If the reserved-port set cannot be read, the probe now fails closed for any this-machine address in the resolution set. `NewProbeDialer` (raw TCP) does not use `safeDialer` and is unchanged. Literal `localhost` keeps its shortcut through the guarded dialer. The full `internal/services` suite passed under `-race`, including the uptime and probe tests. Nothing unexpected found.

### Production-only path (no `CHARON_ENV=test` override)

Playwright cannot reach this path in CI. Unit tests cover it well with `envAllowHTTP=false`:

- `notify_private_policy_test.go`: literal matrix; plain HTTP to a public address refused under the private policy; mixed public/private and private/link-local resolutions refused; empty and failed lookups refused.
- `notify_address_policy_test.go`: truth table, `requiresPrivateForHTTP`, validation and client options, and a check that the test-only exact-allow seam is nil in production.
- `notify_client_adapter_test.go`: `TestNewNotifyTransportWrapperBlocksExternalHTTPOutsideTestEnv`, and localhost blocked when HTTP is not allowed.
- `private_network_test.go`: `RequirePrivateNetwork` with mixed resolution.
- `notify_reserved_guard_test.go`, `notify_private_destinations_test.go`: reserved-port refusal, and the setting applying only to self-hosted types, with fail-closed reads.

Assessment: adequate.

### Other checks

- **Gotify and other tokens:** no tokens in the diff, in URL query strings, or in the E2E container logs.
- **Suppression audit:** see F1. npm audit, root and `frontend/`: 0 vulnerabilities, and both `audit-ci.json` allowlists are empty. The go-jose entries are still present and valid. The two arm64-only entries (`CVE-2026-119586`, `CVE-2026-38753`) could not be re-scanned locally on amd64; CI's multi-arch scan covers them.

## Findings

### F1: Stale `CVE-2026-38755` suppression (blocking under suppression-hygiene policy; not a code defect)

- **Severity:** Low (housekeeping). It blocks approval because CLAUDE.md requires the audit whenever `SECURITY.md` changes, and this branch changes `SECURITY.md`.
- **Evidence:** the shipped image now carries `busybox`, `busybox-binsh` and `busybox-extras` at **1.38.0-r13**. The suppression was written for r10. Neither Trivy 0.77.0 nor Grype (DB built 2026-12-21) matches `CVE-2026-38755` with all ignores disabled. The `.grype.yaml` note says to "remove once a rebuild scans clean in Grype too", and it now does.
- **Remediation:** delete the entry from all three places in one change:
  - `SECURITY.md:96` (the whole `### [HIGH] CVE-2026-38755 · BusyBox ash DoS` section, lines 96-137, through the `---` that ends it)
  - `.trivyignore` lines 23-31 (comment block plus ID)
  - `.grype.yaml` lines 64-88 (comment block plus entry)
- **Scope:** a `chore:` commit in this PR. It does not affect the feature code.

### Informational (not blocking)

- `ProbeHTTPOptions` probes are now stricter for multi-address hostnames (see above). This is the intended hardening, so no action is needed.
- No `make trivy` target exists, though CLAUDE.md refers to one. This run used `aquasec/trivy` directly against the rootless Docker socket.
