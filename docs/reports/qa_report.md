# QA Report: Access Log Watcher Across Log Rolls (`fix/log-watcher-rotation`)

- **Date:** 2026-12-26
- **Branch:** `fix/log-watcher-rotation`, 7 commits, `943c76345` to `45959fd1a`
- **Issues:** GitHub #2455, closes #2138
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for a `fix:` change to the backend log watcher, plus a reproduction on an image built from the branch
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every check that was run passed, and no code was changed during QA. One low-severity point that predates this branch is open (section 4). It does not block the pull request.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Backend tests with `-race` and coverage | PASS | 0 failed, no data race reported. 94.7% statements, 93.8% lines (minimum 87%) |
| Patch coverage, from `943c76345` | PASS | 91.3% (178 of 195 changed lines), all backend |
| `make lint-backend` | PASS | 0 issues |
| `go build ./...` | PASS | |
| Lefthook pre-commit on all changed files | PASS | No findings, no files modified |
| Playwright, `real-time-logs` (security-tests project, Firefox) | PASS | 26 passed (24 tests and 2 setup steps) |
| Playwright, `stats` (Firefox) | PASS | 12 passed, including the sign-in step |
| Documentation site, strict build | PASS | No issues found |
| Citation guard for plan files | PASS | |

- Both Playwright runs used a throwaway container from an image of this branch, on loopback ports 18456 and 18457. The first attempt failed because the required Firefox build was not installed; it was installed in a temporary directory and the run was repeated.
- Uncovered changed lines: 16 in `file_follower.go` (93-95, 114-117, 238-241, 250-252, 281-282) and 1 in `log_watcher.go` (177). They are error paths and the blank-line skip.
- The patch report also reads frontend and agent coverage files. Existing files were used; the branch changes no frontend or agent code.
- The base commit `943c76345` matched the local `origin/development` during this run.

## 2. Reproduction on the built image

Throwaway containers on their own network with no published ports. Requests went through a proxy host; a log roll was then forced with a procedure kept outside the repository. A live security log socket stayed open throughout. v0.56.0 was run the same way for comparison.

| Check | This branch | v0.56.0 |
| --- | --- | --- |
| Before the roll: stats total | Rises (1 to 22) | Rises (1 to 32) |
| Before the roll: live log entries for 20 requests | 20 | 20 |
| Roll happened (compressed backup and new `access.log`) | Yes | Yes |
| File held open after the roll (`/proc/<pid>/fd`) | Current `access.log` only | Deleted rolled file |
| After the roll: stats total | Rises (2222 to 2242) | Frozen at 1544 |
| After the roll: live log entries for 20 requests | 20 | 0 |
| About a minute later: stats total | Rises (2242 to 2262) | Frozen at 1544 |
| About a minute later: live log entries for 20 requests | 20 | 0 |
| Live log socket | Stayed open | Stayed open, no new entries |

On this branch the total includes all 2,200 requests used to force the roll (22 to 2222), so none were lost or counted twice in this run.

## 3. Security review

- No model, query or migration changes, so the GORM scan was not triggered.
- No suppression files changed, so no suppression audit was needed.
- The follower reads one configured path. It bounds line length at 1 MiB, logs repeated open and read failures once, and adds no new endpoint.

## 4. Open points

| Severity | Point | Suggested action |
| --- | --- | --- |
| Low, predates this branch | `Registered.WaitBackground` is not called by `backend/cmd/api/main.go`, so process shutdown does not wait for background loops, the log watcher included. `ARCHITECTURE.md` states this correctly for the watcher. The watcher now does stop when the application context ends, which is what #2138 asks | Track as a separate issue |

The known limits of the follower (several rolls between two checks, and truncation with refill within one poll) are documented in `ARCHITECTURE.md`.

## 5. Not run

- CodeQL, Trivy, Grype and `npm audit`: deferred to CI for a `fix:` change.
- Frontend tests, coverage, type check and build: no frontend changes (the image build compiles the frontend).
- `make lint-agent` and `make lint-plugins`: those directories are unchanged.
- The rest of the Playwright suite, including `live-stream-limit` and `websocket-connection-token`, and other browsers: left to CI.
- The `docker-rebuild-e2e` skill: it needs port 8080, which is in use. The image was built with `docker build`.

## 6. Clean-up

All test containers, networks and the test image were removed. Nothing was pruned, so the Docker build cache remains. The Playwright runs rewrote the git-ignored sign-in state in `playwright/.auth/`.
