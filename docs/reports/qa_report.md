# QA Report: Visitor Address Behind a Proxy (`fix/visitor-address-behind-proxy`)

- **Date:** 2026-12-26
- **Branch:** `fix/visitor-address-behind-proxy`, 5 commits, `06bc7426a` to `bccf4aa39` (base `43bcbe61b`)
- **Scope:** Definition of Done (CLAUDE.md "Task Completion Protocol") for PR 1 of GitHub #2456
- **Tested by:** The automated QA agent (Claude Code)

## Verdict: PASS

Every check that was run passed, and no code was changed during QA.

## 1. Definition of Done

| Step | Result | Numbers / notes |
| --- | --- | --- |
| Playwright, `tests/security/trusted-proxies.spec.ts` | PASS | 11 passed (`security-tests` project, Firefox), on an image built from this branch |
| Backend tests and coverage | PASS | 94.7% statements, 93.8% lines (minimum 87%) |
| Frontend tests and coverage | PASS | 5,683 passed, 2 existing `todo` entries; 93.72% lines |
| Patch coverage, `43bcbe61b...HEAD` | PASS | 99.3%: 149 of 150 changed backend lines |
| `go build ./...` | PASS | |
| Lefthook pre-commit on the changed files | PASS | 0 Semgrep findings, 0 fast lint issues |
| `make lint-backend` (full lint with gosec) | PASS | 0 issues |

The frontend did not change. Its coverage was run only because the patch report needs that input.

The one uncovered changed line is `backend/internal/caddy/caddymatchtest/path.go:113`, a test support package: the
return for a terminal route that matches but names no upstream. It does not block.

## 2. Client address integration script

`scripts/client_address_integration.sh` passed 57 of 57 on an image built from this tree. It was run before this QA
pass and was not repeated here.

## 3. Not run

| Check | Reason |
| --- | --- |
| CodeQL and Trivy | Fix-scoped change; left to CI |
| GORM scan | No model, query or migration changes |
| `make lint-agent`, `make lint-plugins` | No changes there |
| Frontend type check and build on the host | No frontend changes (the image build includes the frontend) |
| Other Playwright specs and browsers | Left to CI |

## 4. Environment notes

- The end-to-end container was a single temporary container on free loopback ports, with generated credentials. The
  Docker socket was not mounted. The container and its image tag were removed afterwards.
- Agent coverage used the existing `agent/coverage.txt`; no agent code changed.
