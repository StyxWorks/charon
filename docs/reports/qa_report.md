# QA Report: ntfy Alerts (`fix/ntfy-publish`)

- **Date:** 2026-12-23
- **Branch / HEAD:** `fix/ntfy-publish` @ `039e59de6` (8 commits on top of `development`), plus the test-only changes listed below
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for the ntfy fix: Hermes v0.6.3 to v0.6.4 so alerts arrive with a title and message, preview with the form's URL, a topic check on save, Send Test and start-up, and docs

## Verdict: PASS

No blocking findings. No product test failed. QA changed no application code.

| ID | Severity | Status | Summary |
| --- | --- | --- | --- |
| F1 | Medium (coverage gate) | Fixed | Patch coverage was 87.2%, under the 90% limit. A test for the preview topic check raised it to 93.6% |
| F2 | Low (docs) | Open, not blocking | The "Long Messages" section does not say that a long alert arrives as a text file |
| F3 | Low (tooling) | Open, not from this branch | `govulncheck` cannot read the source with Go 1.27.5. Its binary mode works |

### F2: Long alerts arrive as a file

- **Where:** `docs/features/notifications.md`, "Long Messages".
- **Result:** On a real ntfy server with attachments on, an alert over 4,096 bytes shows its title, the text "You received a file: attachment.txt" and the full alert as a file. In this test the server deleted the file after three hours.
- **Fix:** Add one sentence to the section.

### F3: Source mode of `govulncheck`

- **Result:** The latest release (v1.11.0), built with Go 1.27.5, stops with errors in the Go standard library. The `security-scan-go-vuln` skill runs the same version, so it is expected to fail too.
- **Fix:** Use binary mode in the skill until a release supports Go 1.27.

## 1. Definition of Done

| Step | Command | Result | Numbers / notes |
| --- | --- | --- | --- |
| 0 | `skill-runner.sh docker-rebuild-e2e` | PASS | Built from the branch and healthy. Stopped and removed afterwards |
| 1 | Playwright, 15 spec files, one at a time | PASS | **314 passed**, 0 failed, 0 flaky. See section 2 |
| 1.5 | `scan-gorm-security.sh --check` | PASS | 0 critical, high or medium. 3 informational suggestions |
| 2 | `scripts/local-patch-report.sh` | PASS | **93.6%** (88 of 94 lines), all backend. First run: 87.2%, see F1. Both artifacts written |
| 3 | CodeQL and Trivy | Deferred to CI | Not run locally. Every commit is a fix or docs change, and no suppression file changed |
| 3 | Known vulnerabilities in the new module | PASS | `govulncheck` in binary mode on the built server: none found. The OSV database has no entry for Hermes v0.6.4 |
| 4 | `lefthook run pre-commit` | PASS | See the note below |
| 5 | `make lint-backend` (full config with gosec) | PASS | **0 issues.** Run last, after every code and test edit |
| 6 | `scripts/go-test-coverage.sh` (`-race`) | PASS | 0 failures, 0 data races. Lines **93.6%**, statements 94.6% (gate 87%) |
| 6 | `scripts/frontend-test-coverage.sh` | PASS | Lines **93.58%**, statements 92.44%, branches 87.81%, functions 89.68%. 446 files, 5616 tests passed, 2 todo |
| 7 | `npm run type-check` | PASS | |
| 8 | `go build ./...`, `go mod verify`, `npm run build` | PASS | `go mod tidy` has nothing to change |

**Note on step 4:** The plain command skips every hook when nothing is staged. So the hooks were also run with `--force` on every file the branch changes. 22 hooks passed. `shellcheck` stopped only because the branch has no `.sh` file to give it.

**Note on steps 2 and 6:** The test for F1 was added after the full backend run. The whole `internal/services` package was then run again under `-race` and passed, and its new coverage replaced the old numbers for that package. The other packages were not run again, because nothing in them changed. One earlier try at that second run stopped at Go's default 10-minute limit, because QA left out the script's 30-minute limit. No test had failed.

## 2. Playwright

Counts include the sign-in setup test that each run starts with.

| Spec | Project | Passed |
| --- | --- | --- |
| `ntfy-notification-provider` | firefox | 13 |
| `notifications-private-destinations` | firefox | 14 |
| `notification-templates` | firefox | 7 |
| `notifications` | firefox | 32 |
| `notifications-payload` | firefox | 12 |
| `notifications-provider-save` | firefox | 5 |
| `apprise-notification-provider` | firefox | 24 |
| `pinglet-notification-provider` | firefox | 17 |
| `email-notification-provider` | firefox | 12 |
| `pushover-notification-provider` | firefox | 11 |
| `slack-notification-provider` | firefox | 10 |
| `telegram-notification-provider` | firefox | 9 |
| `notifications-webpush` | firefox | 7 |
| `notifications.a11y` | firefox | 3 |
| `authorization-rbac` | security-tests | 138 |

The full suite and the other browsers are left to CI.

## 3. Patch coverage

These changed lines are still uncovered. None can be reached with the current code:

| File | Lines | Path |
| --- | --- | --- |
| `notify_typed_settings.go` | 326-327 | The ntfy sender cannot be built |
| `notify_preview.go` | 122, 128 | The preview sender cannot be built, or a send succeeds with no body |
| `notification_service.go` | 813-814 | A non-topic error from a check that can only return a topic error |

## 4. Extra checks

| Area | Result | Evidence |
| --- | --- | --- |
| Delivery to a real ntfy server | PASS | A temporary server received four alerts sent through Charon's sender: Minimal, Detailed, a template that sets the topic, priority and tags, and a long alert. Titles, quotes, line breaks and accents were correct |
| Upgrade: stored rows with a topic | PASS | New test, 7 cases: blank template, spaces around the URL, sub-path, options in the URL, topic in the template, saved template. Each still sends and can be renamed |
| Upgrade: a stored row with no topic | PASS | New test. Nothing is sent, start-up warns, and the provider stays on. The log holds no address, token or alert text |
| Address rules for both kinds of request | PASS | New tests. The JSON request and the long-alert request both go through the real checks. Both are refused by the strict policy, on a reserved port, and for loopback, link-local and public plain-HTTP addresses. Both reach a private server when the setting is on |
| Module change | PASS | Between v0.6.3 and v0.6.4 the only Go source changes are in the ntfy package |
| No live DNS in tests | PASS | The ntfy tests in `services` and `handlers` pass in a container with no network |

## 5. Files changed by QA

- `backend/internal/services/notify_ntfy_upgrade_test.go` (new): four tests, for stored rows and for the address rules
- `backend/internal/services/notify_ntfy_topic_test.go`: one test, for the preview topic check
- `docs/reports/qa_report.md`: this report
