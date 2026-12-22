# QA Report: Apprise Notification Provider (`feat/apprise-provider`)

- **Date:** 2026-12-22
- **Branch / HEAD:** `feat/apprise-provider` @ `229434acd` (8 implementation commits on top of `development`)
- **Scope:** live smoke test against a real Apprise API server, plus the full Definition of Done (CLAUDE.md "Task Completion Protocol")

## Verdict: BLOCKED WITH FINDINGS

Two CI-blocking issues (F1, F2) must be fixed first. Each is a one-line, test-only change. All 13 live checks behave as designed. Apart from F1 and F2, every DoD gate passes. F3 is a low-severity mismatch between the docs and the code and needs a decision. It does not block.

| ID | Severity | Blocks merge | Summary |
| --- | --- | --- | --- |
| F1 | High (CI red) | Yes | Frontend unit test still expects 9 provider types; Apprise makes 10 |
| F2 | High (CI red) | Yes | Full golangci-lint: gosec G101 false positive in a new Apprise test |
| F3 | Low | No | Kill switch does not stop **Send Test Notification**; docs say "before every send" |
| F4 | Info | No | Test-path template-guard refusal writes no Charon warn log line (event path does) |
| F5 | Info | No | Branch is 1 commit behind `origin/development` (merges cleanly) |

### F1: `SecurityNotificationSettingsModal.test.tsx` provider list is out of date (CI-blocking)

- **Where:** `frontend/src/components/__tests__/SecurityNotificationSettingsModal.test.tsx:93`
- **Evidence:** `AssertionError: expected [ Array(10) ] to deeply equal [ Array(9) ]`. Received has an extra `"apprise"` after `"pinglet"`. Vitest: `Test Files 1 failed | 441 passed (442)`, `Tests 1 failed | 5559 passed | 2 todo (5562)`. It fails the same way on two separate runs.
- **Cause:** commit `a830d30ca` added `apprise` to the provider type select but did not update this assertion. The Pinglet commit `fd70330cd` did update it.
- **Fix:** append `'apprise'` to the expected array on line 93. QA did not change this, because the file is under `frontend/src/`.

### F2: gosec G101 in a new Apprise test (CI-blocking)

- **Where:** `backend/internal/services/notification_apprise_provider_test.go:178`
- **Evidence:** `make lint-backend`: `G101: Potential hardcoded credentials (gosec)` on the fixture `Token: "new:credential"`. `1 issues: gosec: 1`, exit 2. The fast pre-commit linter skips `_test.go` files, so only the full config catches this. CI runs the full config.
- **Fix:** use the repo's convention, for example `// #nosec G101 -- test fixture with a non-functional credential` on that line. See `internal/caddy/client_admin_error_test.go:73`. QA did not change this, because the file is under `backend/`.

### F3: Kill switch and test sends (low; needs a decision)

- **Observed:** with `feature.notifications.service.apprise.enabled=false`, **Send Test Notification** still returned 200 and delivered (receiver +1, Apprise +1). Real security events were correctly suppressed: two ACL 403s sent nothing, and the first block after re-enabling delivered.
- **Cause:** `NotificationService.TestProvider` (`backend/internal/services/notification_service.go:552`) never calls `isDispatchEnabled`. Only `providerReceives` (event dispatch) does. This applies to every flagged provider type. It is not new with Apprise.
- **Conflict:** `docs/features/notifications.md:584` says "Charon checks this setting before every send". The manual checklist's item 11 ("Send a test or trigger an event") assumes the same.
- **Options:** (a) reword the doc to "before every alert; the Send Test Notification button still sends". This is docs-only and fits this PR. (b) Gate test sends on the flag too. That changes behaviour for every provider type, so it should be its own issue.

### F4: No warn log line on test-path guard refusal (info)

On a test send, the template-guard refusal reaches the admin as `PROVIDER_TEST_VALIDATION_FAILED`, but Charon logs only the access line. On the event path it logs `{"error":"custom template rendered a payload that is not allowed","msg":"Failed to send notification via notify module","provider":"apprise-qa"}`, which holds only the provider name and the fixed text. That is what checklist item 13 asks for. No change is needed unless a log line for test sends is wanted.

### F5: Branch drift (info)

`HEAD..origin/development` is 1 commit. `git merge-tree` reports no conflicts.

## 1. Live smoke test (real `caronc/apprise`, not mocked)

### Setup

- A throwaway Docker network `apprise-qa` held three containers:
  - `charon-qa`: Charon from `charon:local`, which was built at 03:26 after the last code commit at 03:23. It ran in production mode: `CHARON_ENV` was the image default `production`, with no override. The `charon-e2e` container was not used, because it runs `CHARON_ENV=e2e`.
  - `qa-apprise`: `caronc/apprise:latest`, alias `apprise`.
  - `qa-receiver`: `mendhak/http-https-echo`, alias `receiver`. It logged every request, and its `x-set-response-delay-ms` header simulated slow destinations.
- Apprise config `charon` was `dev=json://receiver:8080/dev` plus untagged `json://receiver:8080/untagged`. Config `tagged` had only `dev`-tagged destinations.
- A second, disabled provider (`wire-probe`) pointed straight at the echo server, so the exact JSON Charon posts to `/notify/<key>` could be read.
- All secrets (admin password, setup code, encryption key, Apprise password) were generated into session scratch files, never printed, and deleted afterwards.
- **Cleanup:** all three containers and the network were removed, and the scratch secrets deleted. Verified with `docker ps -a` and `docker network ls`.

### Results

| # | Check | Result | Observed |
| --- | --- | --- | --- |
| 1 | Minimal send | PASS | Charon `200 {"message":"Test notification sent"}`. Apprise `POST /notify/charon 200`. Receiver got 1 delivery on `/untagged`, title "Test Notification". |
| 2 | Detailed matches Minimal | PASS | Same title, message and type on the receiver as step 1. |
| 3 | Type, format, template override | PASS | Wire payload: `{"body":…,"format":"markdown","tag":"dev","title":"Test Notification","type":"warning"}`. The receiver got `type: warning`. A custom template with `"type": "failure"` beat the form's `warning` on the wire and at the receiver. The form's `format` default was still applied. |
| 4a | Tag `dev` | PASS | Delivered to `/dev` only. |
| 4b | Tag `nomatch` | PASS | Apprise `424`. Charon `400 PROVIDER_TEST_REMOTE_REJECTED`: "Your Apprise server could not deliver to at least one destination, or no destination matched the tag. Check the Apprise server's logs and the tag". Receiver +0. |
| 4c | Blank tag | RECORDED | Only tagged destinations (key `tagged`): Apprise `424`, same 424 message, receiver +0. Mixed config: only `/untagged` got the message, so untagged destinations only. |
| 5 | Wrong key `does-not-exist` | PASS | Apprise `404`. Charon `PROVIDER_TEST_ENDPOINT_NOT_FOUND`: "Your Apprise server has no configuration saved under this key. Check the config key". |
| 6 | Basic Auth (`APPRISE_AUTH_REQUIRED=yes`) | PASS | **No credentials:** Apprise `401`, Charon `PROVIDER_TEST_AUTH_REJECTED` "Provider rejected authentication. Verify your credentials". **Correct credentials:** Apprise logged user `qauser`, `200`, delivered. **Wrong password:** `401`, same message. **Password containing `:`** (shape `pa:ss…:x`): `200`, delivered. An update without a token kept the stored credential, and the send still succeeded. Changing the origin without re-entering credentials was refused: "Enter the Basic Auth credentials again, or remove them, when changing the server URL". GET returns `has_token:true` and never the token. |
| 7 | Slow fan-out (30 s, one attempt) | PASS | **15 s destination:** delivered in 15 s, receiver 1 hit, Apprise 1 POST. **40 s destination:** Charon gave up at exactly 30 s with `PROVIDER_TEST_TIMEOUT` "Provider request timed out. Verify network route and provider responsiveness". Apprise logged one `499`, and the receiver saw exactly 1 attempt, so no retry. Apprise's own `json://` `rto` was raised to 60 s so that only Charon's timeout was under test. |
| 8 | Security event end to end | PASS | Cerberus and ACL were on, with a blacklist on the network CIDR attached to proxy host `qa.test` → receiver. A request from a busybox container got `403 Forbidden`. The receiver got "Access list refused a request" / "An access list refused a request from 172.21.0.5 to qa.test." through Apprise. |
| 9 | Log redaction | PASS | Searched all 2,787 Charon log lines. These had 0 hits: the Basic Auth password (whole and the part after the first colon), the wrong password, the username, `Basic`, the base64 credential, `Authorization`, `notify/<key>` for every key used, `config_key`, the key literals (`does-not-exist`, `slow15`, `slow40`, `tagged`), and `canary`. Every Apprise error line names only the provider. |
| 10 | Backup and restore | PASS | After the backup (`completed`, 34 MB, format v2), one Apprise provider was deleted. After the restore (`completed`), all 3 providers were back, including the deleted one and its typed settings. The encrypted Basic Auth survived: the test send was `200` and Apprise logged `qauser`. Sessions are invalidated on restore, as expected. |
| 11 | Kill switch | PASS for events; test sends: see F3 | Flag `false`: 2 real ACL blocks gave receiver +0 and Apprise +0. Flag `true`: the next block delivered with no provider change (`updated_at` unchanged). **Send Test Notification still delivered while the flag was false** (F3). |
| 12 | Private-network opt-in | PASS | **Default** is `allow_private_destinations:false`. **Off, save** on `http://apprise:8000`: `400 PROVIDER_VALIDATION_FAILED`, field `apprise.base_url`, "This server is on a private network. Turn on \"Allow notification servers on my private network\" on the Notifications page to use it." **On:** `http://apprise:8000` and `http://172.21.0.3:8000` (a private IP literal) both save, test and deliver. **Off, test on saved providers** (alias and IP literal): `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED`, Apprise +0. **Off, event:** refused and logged as `{"error":"failed to send apprise notification: destination URL validation failed","provider":"apprise-qa"}`, which names only the provider. Receiver +0. **Back on:** test and event delivered with no provider edit. **On, public `http://`:** `http://1.1.1.1:8000`, `http://217.15.170.144:18000` and `http://apprise.example.com:8000` were refused: "Server URL could not be resolved or is not allowed". |
| 13 | Send-time template guard (canary) | PASS | The template `{"body": {{toJSON .Message}}{{if eq .EventType "test"}}, "attach": "http://receiver:8080/canary"{{end}}}` **saved**. **Test send:** `400 PROVIDER_TEST_VALIDATION_FAILED` "The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format and tag". Apprise +0 requests, canary fetched 0 times (receiver and Apprise logs). **Event-path canary** (`eq .EventType "security_acl"`): a real ACL block gave Apprise +0 and canary 0. Log line: `"error":"custom template rendered a payload that is not allowed","provider":"apprise-qa"`, with no template text and no URL. A static `attach`/`urls` key is still refused on save: "Custom template may only set body, title, type, format and tag". |

**Note on 12:** the host's primary address is public (217.15.170.144, a VPS), so it served as the "public `http://` refused" case. The private Docker bridge IP literal stood in for `<lan-ip>`.

## 2. Definition of Done

| Step | Command | Result | Numbers / notes |
| ---- | ------- | ------ | --------------- |
| 1 | `npx playwright test tests/settings/apprise-notification-provider.spec.ts tests/settings/notifications-payload.spec.ts --project=firefox` | PASS | **35 passed, 0 failed, 0 skipped** (1.7 m). No `fixme`, `skip` or `.only` left in either spec. |
| 1.5 | `./scripts/scan-gorm-security.sh --check` | PASS | Required, because `models/notification_provider.go` changed (new `gorm:"-"` field). 99 files: **0 CRITICAL, 0 HIGH, 0 MEDIUM**, 3 INFO (pre-existing index hints), exit 0. |
| 2 | `bash scripts/local-patch-report.sh` | PASS | **Overall 95.6%** (517 of 541 changed lines). **Backend 94.6%** (404 of 427). **Frontend 99.1%** (113 of 114). Both artifacts written. Uncovered lines are mostly 2-line error returns in `notify_typed_settings.go`, `notify_apprise.go` and `notification_service.go:783-784`, plus `AppriseProviderFields.tsx:82`. |
| 3 | CodeQL `lefthook run codeql --all-files` (CLI 2.27.5) | PASS | Go and JS scans, 5/5 stages. **JS: 0 results. Go: 1 result**, `go/cookie-secure-not-set` (severity 4.0, medium) at `auth_handler.go:210`. That file is not in this diff, the line carries an intentional `codeql[...]` annotation, and the behaviour is tracked in #1159. 0 high or critical. |
| 3 | Trivy, `charon:local` (this branch's code), CRITICAL and HIGH | PASS | 6 targets scanned (alpine 3.25.1, charon, caddy, crowdsec, cscli, gosu). **0 with `.trivyignore`.** Without it, 1 HIGH (`CVE-2026-116587`, go-jose/v3), already suppressed. No suppression file changed in this diff, and the `suppression-expiry` hook passes. |
| 4 | `lefthook run pre-commit --all-files` | PASS | **23/23 hooks passed**, exit 0. These include golangci-lint-fast, go-vet (backend, agent, plugins), frontend type-check, lint and locales-lint, e2e-lint, semgrep, markdownlint, shellcheck, actionlint and the current-spec citation guard. |
| 5 | `make lint-backend` (full golangci-lint with gosec) | **FAIL** | **1 issue: gosec G101** (F2). Run time 4 m 37 s. |
| 6 | `scripts/go-test-coverage.sh` | PASS | **Statement 94.6%, line 93.6%** (gate 87%). 0 FAIL or panic. `services` 93.5%, `api/handlers` 94.0%, `models` 97.5%. |
| 6 | Frontend coverage (vitest v8) | **FAIL** (1 test) | **Lines 93.51%, Statements 92.36%, Branches 87.73%, Functions 89.48%.** 5559 passed, **1 failed** (F1), 2 todo, across 442 files. The coverage numbers are above the gate, but the failing test fails the script. |
| 7 | `cd frontend && npm run type-check` | PASS | exit 0 |
| 8 | `cd backend && go build ./...` | PASS | |
| 8 | `cd frontend && npm run build` | PASS | Initial-chunk check: 18 files, 1,292,946 bytes, PASS. |
| 10 | Clean-up review of `git diff development...HEAD` | PASS | Scanned 6,775 added lines under `backend/`, `frontend/src/` and `tests/`: 0 `console.log`/`debug`/`info`, 0 `fmt.Print*`, 0 `debugger` or `.only`, 0 TODO/FIXME/XXX/HACK, 0 `current_spec` citations (`check-no-current-spec-refs.sh --all` passes). The two commented-code hits are prose comments. `apprise_live_test.go` is behind the `apprise_live` build tag and skips without `APPRISE_BASE_URL`, so it never runs in CI. |

### Security review notes

- **Basic Auth** is never returned by the API (`has_token` only). It is stored encrypted, survives backup and restore, and is never sent to a new origin unless re-entered.
- **Template guard:** the allowlist (body, title, type, format, tag) runs on save and on every send against the real message, and refuses before any network I/O. An escaped key such as `\u0075rls` decodes as `urls`, because it uses the same `encoding/json` decoding as Hermes.
- **Private-network policy** is enforced on save, on test and on event dispatch. Public `http://` stays refused even with the setting on.
- **Error classification** uses the stored row's type, never the client-supplied `req.Type`.
- **Gotify token / secret review:** no secrets appear in logs, test artifacts or this report.

## 3. Process notes

- The host memory spike interrupted the run partway through. The live smoke test had already finished and been cleaned up. Backend coverage, Playwright, GORM, type-check and the Go build finished before the spike and were not redone. Frontend coverage, the patch report, lint, lefthook, CodeQL and Trivy were run (or re-run) afterwards, one heavy job at a time.
- After the spike, a second `lefthook run pre-commit` and a Vitest run were found working in the same tree. They wrote to this QA session's scratch logs, so they were likely an orphaned copy of this QA run. The duplicate lefthook started by QA was stopped. The surviving run completed and its result (23/23) is the one reported. `node_modules` was damaged by the overlap and was restored with `npm ci` before the final Vitest run.
