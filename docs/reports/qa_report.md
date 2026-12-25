# QA Report: Per-Agent Write Request Limit for Orthrus (`feat/orthrus-write-rate-limit`)

- **Date:** 2026-12-25
- **Branch:** `feat/orthrus-write-rate-limit`, 8 commits, `387d09395` to `18aebc56c`
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for the per-agent write burst and per-minute limit, the new `429` message, the restore handling and the corrected write-access documentation
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every check that was run passed, and no code was changed during QA. Two low-severity documentation points are open (section 4). Neither blocks the pull request. The full browser suite and the other browsers are left to CI.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Playwright, `orthrus-write-mode` (Firefox) | PASS | 13 passed (12 tests and the sign-in step), on an image rebuilt after the last commit |
| GORM scan | PASS | 0 critical, high or medium |
| Backend tests with `-race` | PASS | 0 failed, no data race reported |
| Backend coverage | PASS | 94.7% statements, 93.7% lines (minimum 87%) |
| Frontend tests | PASS | 5,684 passed, 2 existing `todo` entries in an unrelated file |
| Frontend coverage | PASS | 93.72% lines (minimum 87%) |
| Patch coverage, from `origin/development` | PASS | 96.9%: backend 95.9%, frontend 100% |
| Lefthook pre-commit on all changed files | PASS | 15 passed, 8 had no matching files |
| CodeQL, Go and JavaScript | PASS | 0 blocking; 1 existing finding with a documented suppression |
| Trivy, image built from this branch | PASS | 0 critical or high with the repository's ignore file |
| Grype and `npm audit` (root and frontend) | PASS | 0 critical or high with the repository's ignore file; `npm audit` found 0 |
| Frontend types and build, `go build ./...` | PASS | |
| Documentation site, strict build | PASS | No issues found |
| `make lint-backend` (run last) | PASS | 0 issues |
| `make lint-agent` | Not run | Only `agent/README.md` changed |
| Clean-up check | PASS | No debug output, skipped tests or commented-out code |

- CodeQL is not part of `lefthook run pre-commit`. It was run with `lefthook run codeql`. The Makefile has no `trivy` target, so Trivy was run directly on the image.
- The 8 uncovered changed lines are early returns: no audit service, and a JSON encoding error that cannot occur with these types.
- The branch merges into the current `development` without conflicts. The commits it lacks are two dependency updates, which these results do not cover.

## 2. Checks on a running server

A real Orthrus agent container connected to the test Charon. A small local program stood in for Docker, so no real Docker daemon received a write.

### Refused writes

The agent had a burst of 7 and 60 per minute. Nine writes were sent through the external proxy: 7 were forwarded, and the last 2 got `429`.

| Check | Result |
| --- | --- |
| Valid JSON with one key, `message`, sent as `application/json` | PASS |
| `>` is a literal character in the raw response, with no `\u003e` | PASS |
| Agent UUID, agent name or request path in the body | Not found |
| Numbers in the message match the live limit (7 and 60, later 2 and 60) | PASS |
| 30 reads sent right after the limit was hit | All answered 200 |

### Settings and audit

| Check | Result |
| --- | --- |
| Burst 101, per minute 0 | 400 with `orthrus_write_rate_invalid` |
| A valid name sent with an invalid burst | 400, and the name is not saved |
| Burst 2.5 | 400 |
| Unknown agent with an invalid burst | 404 |
| New agent | 5 and 30 |
| Limit changed on a connected agent | The live limit stays the same until the agent reconnects |
| Audit entries | One for each change, with old and new values and the admin; one for each refused write |
| Agent key in the server log | Not found |

## 3. Backup restore

The limit columns are kept in their own list, apart from the columns that decide write access.

| Same install | Write access and proxy port | Limit |
| --- | --- | --- |
| Agent in both databases | Current values | Current values |
| Current database has no limit columns | Current values | 5 and 30 |
| Agent deleted since the backup | Off | 5 and 30 |

A different install keeps the backup's values, and a backup from before this change gets 5 and 30. The live and start-up restore tests both passed.

To confirm that the tests protect this rule, the limit columns were added to the access list in a separate copy of the code. The test for a database without the limit columns then failed, as it should.

## 4. Open points

| Severity | Where | Finding | Suggested change |
| --- | --- | --- | --- |
| Low | `docs/features/orthrus.md:367` | The External Docker Proxy introduction still says a tool's access is "read-only, same as everything else in this guide". That is true only while write access is off. | "read-only, unless you turn on write access for that agent" |
| Low | `SECURITY.md`, Infrastructure Security | It says that write access is an opt-in for each agent, but not that it gives full control of Docker on that machine, or that the external proxy port has no password. Nothing there is wrong. | Add one bullet with both facts and a link to the Orthrus guide |

`SECURITY.md` needs no vulnerability entry for this feature.

**Suppressions.** Scans with the ignore files turned off still find every suppressed vulnerability, so none can be removed. Two of the three go-jose entries (CVE-2026-116585 and CVE-2026-116586) are now rated medium, while `SECURITY.md` lists all three as high. All three are due for review on 2027-01-01.

## 5. Known items, still described correctly

- **Audit entries for refused writes:** each refused write still adds an audit entry, whatever the burst size. When the queue is full, the entry is written directly instead of being dropped. The issue is to be filed after this pull request merges.
- **GitHub #2449:** turning write access off on a connected agent shows no restart message. Open, and not caused by this change.
- **GitHub #2426:** the Playwright file for this feature is not run by any CI job. Open, so the local run above is its only run.
