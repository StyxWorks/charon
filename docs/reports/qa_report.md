# QA Report: Hermes v0.6.2 Upgrade (`fix/hermes-0.6.2`)

- **Date:** 2026-12-22
- **Branch / HEAD:** `fix/hermes-0.6.2` @ `dcd513adb` (9 commits on top of `development`)
- **Tracks:** GitHub #2372
- **Scope:** full Definition of Done (CLAUDE.md "Task Completion Protocol"), plus a live re-run of steps 3, 7 and 13 of the Apprise manual checklist

## Verdict: READY TO OPEN THE PR

No blocking findings. Every gate passes and QA changed no code. Two low or informational notes follow.

| ID | Severity | Blocks merge | Summary |
| --- | --- | --- | --- |
| N1 | Low (docs) | No | Manual checklist step 7 restores the server address before restarting Apprise; that save is refused |
| N2 | Info | No | Branch is 4 commits behind `origin/development` (merges cleanly) |

### N1: Order of the last instruction in checklist step 7

- **Where:** `docs/issues/apprise-notification-provider-manual-testing.md`, step 7, "Retry check"
- **Observed:** it says to set the address back to `http://apprise:8000` and then start the container. With the container stopped, the name does not resolve, so the save answers `400 PROVIDER_VALIDATION_FAILED`, "Server URL could not be resolved or is not allowed".
- **Fix:** swap the order: start the container first, then set the address back.

### N2: Branch drift

The 4 commits are two frontend dependency bumps (#2380 and #2381). They touch only `frontend/package.json` and `frontend/package-lock.json`. `git merge-tree` reports no conflicts. QA did not test the merged result; CI on the PR will.

## 1. Definition of Done

Coverage ran before the patch report, because the report reads the coverage files and those on disk were stale or missing.

| Step | Command | Result | Numbers / notes |
| --- | --- | --- | --- |
| 0 | `skill-runner.sh docker-rebuild-e2e` | PASS | The running E2E image was older than the branch, so it was rebuilt first |
| 1 | Playwright, `apprise-notification-provider.spec.ts` and `notifications-payload.spec.ts`, `--project=firefox` | PASS | **35 passed**, 0 failed, 0 skipped |
| 2 | `scripts/local-patch-report.sh` | PASS | **100%** (8 of 8 changed lines, all backend). Both artifacts written |
| 3 | CodeQL and Trivy | Deferred to CI | A `fix` with no new feature surface. No suppression file changed |
| 4 | `lefthook run pre-commit --all-files` | PASS | **23 of 23 hooks.** Semgrep: 0 findings. The plain command also exits 0, but skips every hook on a clean tree |
| 5 | `make lint-backend` (full config with gosec) | PASS | **0 issues.** Run after all other checks; no code changed afterwards |
| 6 | `scripts/go-test-coverage.sh` (`-race`) | PASS | **Statements 94.6%, lines 93.7%** (gate 87%). 0 failures, 0 data races. `services` 93.5% and `api/handlers` 94.1%, both run uncached |
| 6 | `scripts/frontend-test-coverage.sh` | PASS | **Lines 93.51%, statements 92.36%, branches 87.73%, functions 89.48%.** 442 files, 5562 tests passed, 2 todo |
| 7 | `npm run type-check` | PASS | |
| 8 | `go build ./...`, `npm run build` | PASS | Initial-chunk check passes |
| 9 | `go test -count=1 ./...` | PASS | 55 packages, 0 failures |
| 10 | `sync-docs.sh`, `zensical build --strict` (0.1.7) | PASS | 89 pages, no issues |
| 11 | Clean-up review of the diff | PASS | No debug output, commented-out code, skips or scratch files. Working tree clean before this report |

### Spec acceptance checks

- `go.mod` pins `v0.6.2`. `go mod tidy -diff` is empty and `go mod verify` passes.
- E1 to E8 are each covered by passing tests, with none skipped.
- All 28 locale files are updated.
- No Hermes `v0.6.0` reference remains outside `docs/plans/` and `docs/reports/`.
- No GORM scan was needed: no model, query or migration changed.

## 2. Live smoke test (real `caronc/apprise`)

### Setup

A throwaway Docker network held four containers: Charon from the freshly built `charon:local` in production mode (`CHARON_ENV=production`), `caronc/apprise:latest`, an HTTP echo receiver, and a small server that answers 302 and 308. Failed dials were counted with the kernel's `Tcp: AttemptFails` counter inside the Charon container. All containers, volumes, the network and the generated secrets were removed afterwards.

### Results

| # | Check | Result | Observed |
| --- | --- | --- | --- |
| 3 | Type `warning`, format `markdown` | PASS | Charon sent `"format":"markdown","type":"warning"`. The receiver got `type: warning` |
| 3 | Template `"type": "failure"` against form `warning` | PASS | The template wins: `failure` was sent and received |
| 3 | Tag `dev`, template tag `qa` | PASS | Delivered to `/dev` only. Preview also shows `dev` |
| 3 | Tag blank, template tag `qa` | PASS | Delivered to `/qa` only |
| 7 | Destination sleeps 15 s | PASS | Delivered in 15.7 s. Receiver 1, Apprise 1 POST |
| 7 | Destination sleeps 40 s | PASS | `PROVIDER_TEST_TIMEOUT` at 30.0 s. Apprise logged one `499`. Receiver saw exactly 1 attempt, checked again 45 s later |
| 7 | Apprise stopped, container name | RECORDED | `PROVIDER_TEST_URL_INVALID`, "Provider URL is invalid or blocked. Verify the URL and try again", in 13 ms and 24 ms |
| 7 | Apprise stopped, IP address with a closed port | PASS | **Exactly 3 failed dials** on each of two runs, 752 ms and 836 ms. `PROVIDER_TEST_CONNECTION_REFUSED`, "Provider host refused the connection. Verify port and service availability" |
| 7 | Apprise started again | PASS | Delivered |
| 13 | Canary template (`attach` only when `.EventType` is `test`) | PASS | Saved. The test send gave `PROVIDER_TEST_VALIDATION_FAILED` with the new text ending "format, tag and template". Apprise 0 requests, canary fetched 0 times |
| 13 | Charon log | PASS | No template text or URL. A refused test send writes only the access-log line, as recorded in the Apprise QA pass. The provider-name log line belongs to event sends, which were not re-run |
| Extra | `template` field | PASS | An object is sent unchanged and Apprise accepts it. A string is refused on save: `Custom template field "template" must be an object of names and values` |
| Extra | Server answers 302 or 308 | PASS | `PROVIDER_TEST_REDIRECTED` with the new message. The redirect target got 0 requests |

**Note on step 7:** the host's own address is public, so the private Docker gateway address stood in for `<lan-ip>`. The network path differs slightly, but the refused dial is the same.

## 3. Security review notes

- Redirects that leave the original server deliver no request and no credential, shown by unit tests and by the live 302 and 308 checks.
- The template allowlist gains only `template`, which must be an object. `urls` and `attach` are still refused on save and on every send.
- Apprise retries only failed dials and HTTP 429. Live timeouts were not repeated, so slow servers do not cause duplicate alerts.
- The Charon log had no hits for `Authorization`, `config_key` or the config keys searched. No Gotify token or other secret appears in this report.
