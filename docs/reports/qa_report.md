# QA Report: Notification Providers Drawn From Hermes Descriptions (`feat/described-notification-providers`)

- **Date:** 2026-12-27
- **Branch:** `feat/described-notification-providers`, 11 commits, `0a1e1353a` to `f69cbcecc` (HEAD), diffed against `origin/development`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for the backend catalogue/encryption/migration, the frontend generated forms and admin provider-types screen, E2E specs, and docs — GitHub #2439
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS, with two test-only fixes made during this gate

Every Definition of Done check passed. Two frontend/E2E test defects were found and fixed as part of this QA pass (both are test-only — no application code was changed). No blocking issues remain. The full browser suite and the other browsers are left to CI, per policy.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| E2E image rebuild | DONE | Backend/frontend changed substantially across 11 commits; rebuilt rather than reused the pre-existing 52-minute-old container |
| Playwright, new specs (Firefox) | PASS | `notification-provider-types.spec.ts` + `notification-generated-form.spec.ts`: 15/15 passed |
| Playwright, updated existing specs (Firefox) | PASS after fix | `slack/telegram/ntfy/pushover/notifications/notifications-payload/notifications-provider-save/notification-templates`: 91 passed, 1 failed on first run; fixed and reverified passing (see §2) |
| Playwright, dedicated-type regression specs (Firefox) | PASS | `email/pinglet/apprise-notification-provider.spec.ts` + `notifications-webpush.spec.ts`: 59/59 passed — confirms email/webpush/apprise/pinglet are untouched |
| GORM security scan | PASS | `./scripts/scan-gorm-security.sh --check`: 0 critical/high (3 pre-existing INFO-level index suggestions, unrelated to this feature) |
| Backend tests (`-race`) | PASS | 0 failed across all packages |
| Backend coverage | PASS | 94.7% statements, 93.8% lines (minimum 87%) |
| Frontend tests | PASS after fix | 455/455 files, 5751 passed + 2 todo, after fixing one pre-existing test file broken by this feature (see §2) |
| Frontend coverage | PASS | 93.88% lines, 92.78% statements (minimum 87%) |
| Local patch coverage preflight | PASS | Overall 97.8% (≥90%), backend 97.5% (≥85%), frontend 98.8% (≥85%), agent 100% (no changes) — `test-results/local-patch-report.md` / `.json` |
| Lefthook pre-commit (staged diff) | PASS | 10 passed, 13 skipped (no matching files); e2e-lint warnings are pre-existing (`.skip()`/`waitForTimeout` in unrelated files), 0 errors; semgrep 0 findings; frontend-lint 0 warnings |
| CodeQL, Go and JavaScript (`lefthook run codeql`) | PASS | 0 blocking; 1 pre-existing Go finding with a documented, dated suppression (`go/cookie-secure-not-set`, unrelated to this feature) |
| Trivy, image built from this branch | PASS | 1 HIGH (`CVE-2026-116587`, go-jose v3 DoS in bundled Caddy) — already tracked in `SECURITY.md` and `.trivyignore`; not introduced by this feature; 0 new findings |
| `go build ./...` | PASS | |
| `npm run build` | PASS | Chunk-size check passed |
| `npm run type-check` | PASS | |
| `make lint-backend` (run last, after QA's own test edits) | PASS | 0 issues, full `backend/.golangci.yml` (gosec included, all files) |
| Debug/dead-code sweep of the full diff | PASS | No `fmt.Println`/`console.log`/`debugger`/`TODO`/`FIXME` introduced; `go vet ./...` clean |

## 2. Defects found and fixed during this QA pass (test-only)

Both are pre-existing test files that assumed a fixed, smaller catalogue of provider types and a static set of form field test-ids — assumptions this feature's catalogue-driven design broke. Both fixes are test-only; no application code changed.

1. **`tests/settings/notifications.spec.ts`** — `should offer supported provider type options in form` asserted exactly 10 `<option>` elements. The new catalogue adds `matrix` and `notifiarr` (both default off), but other specs in the suite (`notification-provider-types.spec.ts`, `notification-generated-form.spec.ts`) deliberately leave them switched on for the rest of their own run (by design — see the comments in `notification-provider-types.spec.ts`), and those flags are global, unscoped settings shared across the whole E2E container. When those specs ran first, this assertion's fixed-count check failed under real cross-spec execution order.
   - **Fix:** added a step that explicitly PUTs `matrix` and `notifiarr` back to `enabled: false` via the API before asserting the option list, so the test is self-contained regardless of run order. File: `tests/settings/notifications.spec.ts`, around the test at line 282.

2. **`frontend/src/components/__tests__/SecurityNotificationSettingsModal.test.tsx`** — mocked `../../api/notifications` but not the new `../../api/notificationProviderTypes` module that `ProviderForm` now depends on via `useNotificationProviderTypes`. With no mock, the real `getProviderTypes()` ran against an unmocked HTTP client, so the query's data stayed effectively unusable and the form never progressed past its loading state — causing `shows provider security event checkboxes in add-provider flow` to fail with "Unable to find element `notify-security-waf-blocks`". A second test in the same file (`defaults to Discord webhook flow...`) also had two stale assumptions: the pre-catalogue hardcoded option order/list, and a reference to a `provider-url` test-id that only exists on the dedicated Email form now (Discord's webhook URL field is generated and carries `provider-setting-webhook_url`), plus a page-wide `queryByRole('link')` check that now also matches the always-present "Manage provider types" header link added by this same feature.
   - **Fix:** mocked `getProviderTypes` to resolve `providerTypesFixture` (the same fixture `Notifications.test.tsx` already uses), updated the expected option list to the alphabetical 10-type list, updated the field reference to `provider-setting-webhook_url`, and scoped the "no external link" assertion to `within(screen.getByTestId('provider-form'))` so it checks what it originally meant (Discord's generated form has no doc link, unlike Apprise) rather than the whole page. File: `frontend/src/components/__tests__/SecurityNotificationSettingsModal.test.tsx`.

Both fixes were verified by rerunning the affected test files individually (pass), then rerunning the full targeted E2E batch and the full frontend coverage suite (pass, see §1).

## 3. `SECURITY.md` audit

- Reviewed `SECURITY.md`'s "Known Vulnerabilities" section against this feature. Nothing in it needs a new entry: the one Trivy HIGH surfaced (go-jose v3 DoS) is pre-existing, unrelated to notifications, and already tracked with a 2027-01-01 review date.
- Checked whether this feature's new encryption work (commit `e14aca41a`, "encrypt more notification provider settings at rest") incidentally closes the open Apprise config-key-in-plaintext gap (GHSA-g8qc-3mfg-vq4g) referenced in this session's prior work. **It does not.** The commit message and the code both confirm Apprise is explicitly excluded: `AppriseSettings.ConfigKey` (`backend/internal/models/notification_provider.go`) is still carried in the plaintext `service_config` JSON column, not through the new sealed-credential path — only the seven *generated*-type providers (slack, telegram, ntfy, pushover, discord, webhook, gotify, plus new matrix/notifiarr) move to encrypted storage. Apprise, email, webpush and pinglet (the four "dedicated" types) are unaffected by design, per the commit body: *"Dedicated types (email, webpush, apprise, pinglet) are unaffected."* If GHSA-g8qc-3mfg-vq4g is still open, it remains open after this PR and should not be marked resolved by it.

## 4. Advisory note

- This PR's last commit (`f69cbcecc`) is `docs!:` with a `BREAKING CHANGE:` footer (user-approved per prior session context): `url` is now always empty in API responses for the seven pre-existing generated provider types. No action needed from QA; flagging only so the orchestrator remembers it when drafting the PR description/changelog entry.

## 5. Artifacts

- `test-results/local-patch-report.md`, `test-results/local-patch-report.json`
- `backend/coverage.txt`, `frontend/coverage/lcov.info`, `frontend/coverage/coverage-summary.json`
- `codeql-results-go.sarif`, `codeql-results-js.sarif` (from `lefthook run codeql`)

## 6. Files changed by QA (uncommitted, left for orchestrator review)

- `tests/settings/notifications.spec.ts` — see §2.1
- `frontend/src/components/__tests__/SecurityNotificationSettingsModal.test.tsx` — see §2.2
