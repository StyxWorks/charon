# Per-Agent Write Rate Limit for Orthrus: Implementation Spec

Date: 2026-12-25. Status: **Rev 3. Supervisor approved with changes (B1-B4 applied; F1 kept bundled in commit 6 per the user's own call over Supervisor's recommendation); all open questions resolved. Awaiting the user's go-ahead to start implementation.**
Branch: `feat/orthrus-write-rate-limit`, cut from up-to-date `development` (not from `fix/hermes-v0.12`). One PR into `development`.
Previous spec: archived at `docs/plans/archive/2026-12-25_notifications-backlog_spec.md`. Its PRs 5 to 7 have not started.

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the PR number.

---

## 1. Introduction

An admin can set how many Docker write requests one write-enabled Orthrus agent accepts, within fixed bounds. Today every agent shares one hardcoded limit: a burst of 5, then one request every 2 seconds.

**Problem.** Deploying a stack through an agent's External Docker Proxy (reported with Dockhand) uses up the burst after one or two containers. Charon then answers `429` to most of the remaining requests and the stack is left partly deployed. The agent and the remote Docker daemon never see the refused requests, so nothing appears on that side.

**Goals**

- An admin can raise or lower the limit for one agent.
- Existing agents behave exactly as they do now until someone changes the setting.
- The limit always has a ceiling. No value turns it off.
- Changes are validated, audited and kept safe across a backup restore.

**Settled with the user.** The limit is a per-agent setting. Raising the global constants, and detecting bulk deploys automatically, were both considered and rejected.

**Out of scope**

- What write access allows.
- Read requests (GET and HEAD), which are never limited.
- The agent binary. It has no limiter, so no agent upgrade or wire change is needed.
- A global limit, or limits per endpoint.

### Requirements (EARS)

| ID | Requirement |
| --- | --- |
| R1 | The system shall store a write burst and a write rate per minute for every agent, defaulting to 5 and 30. |
| R2 | When a write-enabled agent connects, the system shall build that session's limiter from the agent's stored values. |
| R3 | If a request sets either value outside its bounds, then the system shall reject the whole request with `400`, name the allowed ranges and change nothing. |
| R4 | When either value changes, the system shall write one audit entry with the old and new values. |
| R5 | While a connected agent's session uses values other than the stored ones, the dialog shall say that a reconnect is needed. |
| R6 | When a backup is restored on the same install, the system shall keep the current limits, not the backup's. |
| R7 | If a stored value is somehow outside its bounds, then the session shall use a safe value instead and log a warning. |
| R8 | When the write-path limiter refuses a request, the system shall return a message naming Charon's write-rate limit, the agent's active burst and per-minute values, and where to change them, instead of a bare `429`. |

---

## 2. Research Findings

### 2.1 How it works today

| Step | Where | Behaviour |
| --- | --- | --- |
| Constants | `backend/internal/orthrus/session.go:23-35` | `writeLimiterEvery` = 2 s, `writeLimiterBurst` = 5 |
| Construction | `session.go:140-143`, in `NewAgentSession` | One limiter per session, only when write access is on |
| Caller | `backend/internal/orthrus/server.go:120` | Passes `agent.WriteEnabled` from the row read during the handshake |
| Enforcement | `muzzle.go:405-413`, `forwardWrite` | `Allow()` fails: audit `orthrus_write_rate_limited`, then `429` |
| Update API | `PATCH /api/v1/orthrus/agents/:uuid` (admin group) | `patchAgentRequest`, `services.AgentPatch`, `OrthrusService.Patch` |
| Audit | `OrthrusHandler.Patch` | `orthrus_write_enabled` or `orthrus_write_disabled`, category `orthrus_write` |
| Migration | `backend/internal/api/routes/migrate.go:97` | `models.OrthrusAgent` is already registered |
| UI | `frontend/src/components/hecate/AgentWriteModeDialog.tsx` | Toggle, typed-name confirmation, reconnect notice |

Changes to `write_enabled` apply when the agent next connects. The new setting follows the same rule.

### 2.2 Correction: write access is full Docker access

The request for this work described write access as a narrow, fixed set of operations that never includes networks, volumes, exec or builds. **That is not what the code does.** Since `fa7a534a9` (2026-07-24) a write-enabled agent forwards every Docker API request, with no endpoint or body restriction (`Muzzle` doc comment in `muzzle.go`; `AgentWriteModeDialog` warning text). The old description survives only in `docs/features/orthrus.md`, lines 34, 322-355 and 408.

This matters here in three ways:

1. The limiter is not what contains a hostile client. See the threat model in section 4.
2. Every non-GET request spends a token, including network, volume and exec calls. A deploy can therefore cost more than pull, create and start.
3. The user documentation understates what turning on write access grants (finding F1, section 7).

### 2.3 Backup restore

`backend/internal/database/restore_credentials.go` deliberately keeps an agent's current access settings over the backup's, so a restore cannot bring back access that an admin removed. The new values are access settings of the same kind. Without a change there, restoring an old backup would silently bring back a raised limit.

`agentAccessColumns` is all or nothing: if any listed column is missing from the current database, the agent gets no access at all. The new columns must **not** be added to that list, or restoring over a database from before this change would turn write access off.

### 2.4 Test coverage in CI

`tests/orthrus-write-mode.spec.ts` is not run by any CI job (GitHub #2426). It must be run locally for this PR.

---

## 3. Technical Specification

### 3.1 Values and bounds

| Setting | JSON and column name | Default | Min | Max |
| --- | --- | --- | --- | --- |
| Burst: writes allowed at once | `write_rate_burst` | 5 | 1 | 100 |
| Sustained rate: writes per minute | `write_rate_per_minute` | 30 | 1 | 120 |

**Why requests per minute.** 30 per minute is exactly today's one per 2 seconds. A whole number per minute is easier for an admin to read than an interval, and a bigger number means more requests.

**Why a burst of 100.** Replacing one container is 5 write calls (pull, stop, remove, create, start), so 100 covers replacing about 20 containers at once, or a first deploy (pull, create, start) of about 33.

**Correction (caught in Supervisor review):** the earlier draft claimed the burst of 100 "equals the capacity of the audit queue, so one full burst does not overflow it" — that is not a real protection and the line above drops the claim. `auditRateLimited` (`muzzle.go:407`) runs on every *refused* write too, and refusals are exactly the requests the limiter does **not** slow down — a client that keeps retrying past the burst can enqueue audit entries as fast as it can send requests, independent of burst or per-minute size. The queue (`security_service.go:49`, capacity 100) is also shared across all of Charon's audit sources, not scoped to one agent, so sizing a per-agent burst against it was never meaningful. None of this is new risk from this feature — the same gap exists today with the fixed burst of 5 — and `LogAudit` degrades safely under pressure (synchronous DB write on the caller's goroutine, `security_service.go:296-303`, not data loss), so it does not block this PR. Filed as a separate, low/medium, out-of-scope finding (F2, §7) rather than fixed here.

**Why 120 per minute.** Two per second is four times today's rate. It lets a large deploy continue at a useful pace once the burst is spent, and still caps sustained replacement at about 24 containers a minute.

| Worst case per agent | Today | At both maximums |
| --- | --- | --- |
| Writes in the first minute | 35 | 220 |
| Sustained writes per minute | 30 | 120 |
| Sustained full replacements per minute | 6 | 24 |

**Why the minimum is 1.** A burst of 0 would refuse every write, which is what turning write access off is for. Values below the default are allowed because tightening is safe.

**Known limit.** A tool that sends more than 100 writes without pausing, and does not retry a `429`, can still fail on a very large stack.

### 3.2 Limit type (`backend/internal/orthrus/write_limit.go`, new)

The constants become named defaults and bounds, in one place. `services` already imports `orthrus`, so validation can use them without an import cycle.

```go
const (
	DefaultWriteBurst     = 5
	MinWriteBurst         = 1
	MaxWriteBurst         = 100
	DefaultWritePerMinute = 30
	MinWritePerMinute     = 1
	MaxWritePerMinute     = 120
)

// WriteAccess is the write mode negotiated for one session. The zero value is read-only.
type WriteAccess struct {
	Enabled   bool
	Burst     int
	PerMinute int
}

func ValidWriteBurst(n int) bool
func ValidWritePerMinute(n int) bool

// normalized returns the values to enforce: below the minimum becomes the
// default, above the maximum becomes the maximum. changed reports either case.
func (a WriteAccess) normalized() (out WriteAccess, changed bool)

// limiter returns nil when write access is off.
func (a WriteAccess) limiter() *rate.Limiter
```

- `limiter` uses `rate.Limit(float64(PerMinute) / 60)` and `Burst`.
- `normalized` is defence in depth for rows changed outside the API. The API itself rejects bad values and never clamps (R3).
- Move the sizing explanation from `session.go` here and update the reference to `writeLimiterBurst` in the `Muzzle.ServeHTTP` comment. Remove the statement that per-agent tuning is out of scope.

### 3.3 Session wiring

```go
func NewAgentSession(agentUUID, agentName string, write WriteAccess, auditLogger AuditLogger, conn *websocket.Conn) (*AgentSession, error)
```

- `write` replaces the `writeEnabled bool` parameter. The roughly 30 test callers change from `false` to `WriteAccess{}`.
- `NewAgentSession` normalizes the value, logs a warning with the agent UUID if it changed, and keeps the normalized value on the session.
- `server.go` passes `WriteAccess{Enabled: agent.WriteEnabled, Burst: agent.WriteRateBurst, PerMinute: agent.WriteRatePerMinute}`.
- `NewMuzzle`'s signature does not change (verified: `Muzzle` holds only `writeEnabled bool` and `writeLimiter *rate.Limiter`, `muzzle.go:214-229`, constructed at `279`; it never sees `WriteAccess`). `forwardWrite` does change — see §3.5a, which reads the active numbers straight off `m.writeLimiter` (`Burst()`, `Limit()`) rather than needing `WriteAccess` threaded into `Muzzle`. This avoids touching `NewMuzzle`'s ~25 call sites for a cosmetic field.
- `ExternalProxyStatus` gains `WriteRateBurst` (`write_rate_burst`) and `WriteRatePerMinute` (`write_rate_per_minute`), both 0 for a read-only session.

A reconnect starts with a full burst, as it does now. Only the holder of the agent key can cause one.

### 3.4 Data model and migration

`backend/internal/models/orthrus_agent.go`, after `WriteEnabled`:

```go
WriteRateBurst     int `json:"write_rate_burst" gorm:"not null;default:5"`
WriteRatePerMinute int `json:"write_rate_per_minute" gorm:"not null;default:30"`
```

- `AutoMigrate` adds both columns and fills existing rows with the defaults. The model is already registered in `migrate.go`, so nothing changes there.
- Real values are stored instead of "0 means default", so the API and UI always show the limit in force.
- GORM tags cannot use constants. A test must assert that a new row equals `DefaultWriteBurst` and `DefaultWritePerMinute`, so the two cannot drift apart.
- The values stay stored while write access is off. They have no effect then, and the dialog shows them again before access is turned back on.
- Rolling back to an older version is safe: it ignores the columns and uses its constants.

### 3.5 API

No new endpoint. `PATCH /api/v1/orthrus/agents/:uuid` stays admin-only and accepts two more optional integers.

```json
{ "write_rate_burst": 50, "write_rate_per_minute": 60 }
```

| Case | Response |
| --- | --- |
| Valid | `200` with the agent, including both fields |
| Out of bounds | `400`, see below; no field in the request is saved |
| Not an integer | `400` from the existing `bindJSON` handling |
| Omitted or `null` | That value is unchanged |
| Unknown agent | `404`, `agent not found` |
| Write access off | `200`; the values are stored and have no effect yet |

```json
{
  "error": "Write limits must be whole numbers: burst 1 to 100, and 1 to 120 requests per minute",
  "error_code": "orthrus_write_rate_invalid"
}
```

- **Service.** `AgentPatch` gains `WriteRateBurst *int` and `WriteRatePerMinute *int`. `Patch` checks them before any write and returns a wrapped `ErrInvalidWriteRate`.
- **Handler.** `patchAgentRequest` gains the same two fields. `Patch` maps `ErrInvalidWriteRate` to the response above, the way it maps `ErrInvalidExternalProxyBind`. Build the message from the constants so the numbers cannot drift.
- **Proxy status.** `GET /orthrus/agents/:uuid/proxy-status` gains `configured_write_rate_burst`, `configured_write_rate_per_minute`, `active_write_rate_burst` and `active_write_rate_per_minute`. Active values are 0 when the agent is offline or read-only.

`GET /orthrus/agents` is also readable by `role=user`, and already returns `write_enabled`. The two new values reveal nothing more sensitive.

### 3.5a Self-explanatory refusal (R8)

The user asked for this: the current `429` (`muzzle.go` `forwardWrite`, `http.Error(w, "Too Many Requests", http.StatusTooManyRequests)`) sends only that plain-text status line, with no useful explanation — which is exactly why this bug took a deep-dive to diagnose: the agent and the real Docker daemon never see the refused request, so nothing on the home-server side hints at the cause.

`forwardWrite` changes to write a JSON body, matching the Docker Engine API's own error shape (`{"message": "..."}`) so Docker-aware clients like Dockhand render it the same way they render any other Engine API error, rather than Charon's internal `{"error": ...}` convention used by `patchAgentRequest` (that shape is for Charon's own API, not this Docker-mimicking proxy):

```json
{
  "message": "Charon write-rate limit reached for this agent (burst 5, 30/min). An admin can change it under Hecate > Agent > this agent's write access; a change takes effect on the agent's next reconnect."
}
```

- Burst and per-minute numbers come straight from `m.writeLimiter` — `Burst()` and `Limit()` (×60, rounded) — not a separate `WriteAccess` copy, so the message cannot drift from what is actually enforced (see the §3.3 correction above). Built with `json.Marshal`, never a hand-formatted string, so the numbers can't produce invalid JSON if a future value contains something unexpected.
- "Change" rather than "raise": the agent may already be at the ceiling, in which case there's nothing left to raise.
- ASCII `>` rather than an arrow, since this string round-trips through third-party logs and UIs (e.g. Dockhand's own output) that may not render non-ASCII cleanly.
- States that a change takes effect on the agent's next reconnect (same rule as `write_enabled`, §3.3's last line) — otherwise an admin raises the limit, retries immediately, and gets the same refusal from the still-connected session.
- Content-Type `application/json`; status stays `StatusTooManyRequests`.
- **No `Retry-After` header — verified, not assumed:** this repo's vendored `golang.org/x/time v0.16.0` (`backend/go.mod`) exposes `Limit()`, `Burst()`, `Allow()`, `AllowN()`, `Reserve()`/`ReserveN()`, `Wait()`/`WaitN()`, `SetLimit()`/`SetBurst()` — there is no `Tokens()` accessor in this version to estimate a wait time cheaply. The only way to get a wait estimate is `Reserve()`, which commits a token (restorable via `Cancel()`, but that's an extra operation on every single refusal on the hot proxy path) for a header that's advisory and not what was asked for. Omitting it stays scope discipline, not a shortcut around a cheaper option that doesn't actually exist here.
- This lands in commit 3, alongside the per-agent fields it reports.
- `auditRateLimited` (unchanged) still logs `orthrus_write_rate_limited`; the message is what the caller sees, not a new audit field. See §2.2a for a related, out-of-scope finding about that audit call.

### 3.6 Audit

Changes are audited in the handler, next to the existing write-access entries.

| Field | Value |
| --- | --- |
| Action | `orthrus_write_rate_changed` |
| Category | `orthrus_write` (so the dialog's audit link shows it) |
| Actor | `auditActor(c)` |
| Resource | Agent UUID |
| Details | `agent_name`, `old_burst`, `new_burst`, `old_per_minute`, `new_per_minute` |

- When the request contains either field, the handler reads the agent before patching. It writes the entry only if a value really changed.
- Build the details with `json.Marshal`, not a format string.
- Existing `orthrus_write_enabled` and `orthrus_write_disabled` behaviour stays the same. A request that turns access on and changes the limit writes two entries.

### 3.7 Backup restore

In `restore_credentials.go`, add `agentWriteRateColumns` and a separate `writeRateKnown` flag on `AgentState`.

| Same install | Restored limits |
| --- | --- |
| Agent in both databases, columns present | Current values |
| Agent in both databases, columns missing from the current one | Defaults; write access itself is still carried as today |
| Agent deleted since the backup | Defaults |

A different install keeps the backup's values, like the other access settings. Backups made before this change get the defaults, because `addModelColumn` applies the column default. R7 covers any other value.

### 3.8 Frontend

**API types** (`frontend/src/api/orthrus.ts`): both fields on `OrthrusAgent`, both optional on `PatchAgentRequest`, and the four new status fields. Export the bounds and defaults as one constant. Add `orthrus_write_rate_changed` to `AuditAction` in `auditLogs.ts`.

**Dialog** (`AgentWriteModeDialog.tsx`), shown only while the toggle is on:

```text
Enable write access                                   [on]

Write request limit
  Requests at once      [   5 ]   1 to 100
  Requests per minute   [  30 ]   1 to 120

  Replacing one container takes about 5 requests. If a tool
  stops partway through a large stack, raise the first number:
  10 containers need about 50.
  The limit slows down a faulty or hostile tool. Keep it as low
  as your stacks allow.                      [Reset to defaults]
```

- Put the inputs in a small `AgentWriteRateFields` component so the dialog stays readable.
- Use `type="number"`, a label for each input, `aria-describedby` for the help text and `aria-invalid` with an inline error, as in `AgentExternalProxyDialog`.
- Empty, decimal and out-of-range values show the error and disable Save. The server checks again.
- Two plain inputs, not presets: they match the existing port field, and the help text gives the rule for choosing.
- Changing only the limit needs no typed name. The agent already has full Docker access at that point.
- Send only what changed. In particular, do not send `write_enabled` when the toggle did not change, because that would add a false `orthrus_write_enabled` audit entry. When turning access off, do not send or validate the limits. When nothing changed, Save closes the dialog without a request.
- Extend the re-seeding check to the two stored values, so a changed value from the server appears without losing edits on every refetch.
- Show the existing reconnect notice when the agent is online with write access and the active limits differ from the stored ones. Show the existing restart toast after a limit change on a connected agent.
- If saving fails, keep the dialog open and show the server's message.

**Translations:** add the new `hecate.writeMode` keys to all 28 locale files, with English text where there is no translation, as the existing `writeMode` keys do.

### 3.9 Data flow

```text
Dialog -> PATCH agent -> handler -> service: validate -> SQLite
                              \-> audit: old and new values
Agent reconnects -> server reads row -> WriteAccess -> session limiter -> Muzzle -> 429 or forward
Dialog <- proxy-status: configured and active values
```

---

## 4. Security Review

**This setting is a security control, not a preference.** Raising it weakens a protection for that agent, so it is admin-only, bounded, audited and off the main screen.

**Who is limited.** The limiter sits on the External Docker Proxy. It applies to whoever can reach that port: the intended tool, a compromised tool, or another host on the network. The proxy does not ask for a password.

**What the limiter does.** It slows bulk damage, such as a looping tool or an attacker cycling through containers. It leaves more time to notice, and caps the load on the daemon.

**What it does not do.** It does not contain an attacker. Write access is full Docker access, and a single create and start can take over the host at any limit. The real controls are leaving write access off, the typed confirmation, and restricting who can reach the port. The spec, code comments and help text must not claim more.

| Risk | Mitigation |
| --- | --- |
| Admin weakens the protection | Only for the chosen agent; ceiling of 100 and 120; defaults unchanged |
| Limit removed altogether | No "unlimited" value; the session enforces the ceiling again (R7) |
| Non-admin raises it | Route stays in the admin group |
| Raised without trace | Audit entry with actor, old and new values |
| Old backup brings back a high limit | Current value is kept (3.7) |
| More audit rows during bursts | Not actually bounded by burst size — see the §3.1 correction and F2 (§7). `LogAudit` degrades safely either way: queue overflow falls back to a synchronous DB write, never a dropped entry |
| A lowered limit does not apply yet | Reconnect notice; to stop a tool at once, disable its port at the firewall or revoke the agent, which disconnects it |

**Why this is acceptable.** The admin who can raise the limit can already grant full Docker access to the same agent, so no new authority is created. The default stays strict for everyone else. The alternative is raising the limit for all agents, or leaving admins to give the tool the Docker socket directly, with no limit and no audit trail.

---

## 5. Implementation Plan

| Phase | Work | Complexity |
| --- | --- | --- |
| 1 | Playwright specs for the dialog, as `test.fixme` | Low |
| 2 | Backend: type, session, model, API, audit, restore | Medium |
| 3 | Frontend: types, fields, dialog, translations | Medium |
| 4 | Enable E2E, full Definition of Done | Low |
| 5 | Documentation | Low |

### Tests

| Area | File | Cases |
| --- | --- | --- |
| Limit type | `orthrus/write_limit_test.go` (new) | Bounds at min, max and one beyond each; normalizing zero, negative and too large; defaults give exactly 5 and one per 2 s; no limiter when access is off |
| Session | `orthrus/session_test.go` | Limiter uses the given values; zero value is read-only; out-of-bounds input is normalized; status reports the values |
| Server | `orthrus/server_*_test.go` | A handshake uses the stored values; two agents get independent limits; a stored change applies on reconnect and not before |
| Muzzle | `orthrus/muzzle_test.go` | Extend `TestMuzzle_WriteEndpoints_RateLimited` into a table: burst N allows N writes and refuses the next, for 1, 5 and 100. `TestMuzzle_WriteEnabled_GETNeverRateLimited` still passes. R8 cases (new, since §5's old plan had none): refusal is `429`, `Content-Type: application/json`; body parses as JSON with exactly one key, `message`; message contains the session's real values using non-default numbers (e.g. 50/60) so it can't pass by coincidentally matching the default 5/30; body names no agent name, UUID or request path (nothing proxy-specific leaks into a third-party-visible error); `orthrus_write_rate_limited` is still audited on refusal; after a construction with an out-of-range stored value (R7), the message shows the *normalized* numbers, not the stored ones |
| Migration | `models/orthrus_agent_migration_test.go` | Old rows get 5 and 30 (literal values — this file is `package models`, and `orthrus` imports `models`, so it cannot import `orthrus` to compare against `DefaultWriteBurst`/`DefaultWritePerMinute` without an import cycle); other fields survive; a second run changes nothing |
| Service | `services/orthrus_service_test.go` | Each field alone and together; omitted is unchanged; invalid input saves nothing, including other valid fields. Also the constant-drift check moved here from the migration test (B3): `Provision` on a fresh agent must produce `DefaultWriteBurst`/`DefaultWritePerMinute` exactly, since `services` can import `orthrus` without a cycle |
| Handler | `handlers/orthrus_handler_test.go` | `200`, `400` with error code, `404`; audit entry on change, none when unchanged or rejected; new status fields |
| Restore | `database/restore_credentials_test.go`, `services/backup_restore_kept_credentials_test.go` | Every row of the table in 3.7; missing rate columns do not remove write access; a different install keeps the backup's values |
| Dialog | `AgentWriteModeDialog.test.tsx` | Hidden while off; seeding; validation; reset; only changed fields sent; notice and toast; failed save |
| E2E | `tests/orthrus-write-mode.spec.ts` | Change the limit and check the PATCH body; an invalid value blocks Save; fields hidden while off; reconnect notice |

The existing dialog test "does not fire on a no-op save" expects a request. Change it to expect none. Keep limiter tests independent of real time by using a very slow refill, as the current test does, or `AllowN` with fixed times.

---

## 6. Commit Slicing Strategy

**Decision:** one PR with six ordered commits — **B4 correction:** Rev 1 had five and left the F1 docs correction to an unnumbered post-QA `docs-writer` step, which both had no commit/gate of its own and put a known-stale security-relevant doc description on the far side of QA, when CLAUDE.md's Definition of Done expects QA to run "after every other change has landed." It is now commit 6, landing — and gated — before QA runs, same as every other commit here. Each commit builds and passes its gate. Only the main session commits.

| # | Commit | Scope | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `test(orthrus): add specs for the write request limit` | `tests/orthrus-write-mode.spec.ts`, as `test.fixme` | None | Spec file loads; existing tests pass |
| 2 | `refactor(orthrus): group session write settings in one type` | `write_limit.go` and its test, `session.go`, `server.go`, test callers. The server passes the defaults; behaviour is unchanged | None | `go test ./internal/orthrus/...`, `go build ./...` |
| 3 | `feat(orthrus): support a write request limit for each agent` | Model, session wiring, service, handler, status, audit, restore, `muzzle.go` `forwardWrite`'s self-explanatory `429` body (§3.5a, R8), and tests | 2 | Scoped tests for `orthrus`, `models`, `services`, `handlers`, `database`; GORM security scan; `make lint-fast` |
| 4 | `feat(orthrus): set the write request limit in the write access dialog` | API types, dialog, fields component, 28 locale files, tests | 3 | Scoped Vitest, `npm run type-check`, frontend lint |
| 5 | `test(orthrus): enable the write request limit E2E specs` | Flip `test.fixme` off in `tests/orthrus-write-mode.spec.ts` now that 3 and 4 exist | 4 | Targeted Playwright on Firefox |
| 6 | `docs(orthrus): correct the write-access description and document the write request limit` | `docs/features/orthrus.md` (F1 fix at lines 34, 322-355, 408, including the "checked twice... only available for the fixed list" line at 355; plus the new setting); `ARCHITECTURE.md:584` (drop "read-only" from the Charon-side allow-list description, which is stale since `fa7a534a9`) and `:1180` (the agent restore-keeps bullet gains the two new fields); `docs/features.md` only if its Orthrus entry needs it | 5 | `bash docs-site/scripts/sync-docs.sh && cd docs-site && zensical build --strict`, then the full Definition of Done |

Commit 3 is not split further, because the columns must not exist without the restore handling. Commit 6 is `docs-writer`'s work, run as the last implementation commit, not as a separate step after `qa-security`.

**Rollback.** Reverting the PR restores the fixed limit. The leftover columns are harmless.
**Contingency.** If a problem is found only in the UI, revert commit 4; the API and defaults keep working without it.

---

## 7. Priorities & Ordering

This feature is the only item in scope for implementation, and it comes from a user's report. No critical or high finding blocks it. Research and Supervisor review turned up two findings, neither blocking:

| ID | Finding | Severity | Decision |
| --- | --- | --- | --- |
| F1 | `docs/features/orthrus.md` (lines 34, 322-355, 408) says write access is a narrow fixed set and never allows exec, networks, volumes or builds. It allows everything, since `fa7a534a9` (2026-07-24). The dialog states this correctly, the documentation does not. `ARCHITECTURE.md:584` has the same stale "read-only" framing. | Medium | **Decided:** bundle the correction into this PR's commit 6, as drafted — user's call, over Supervisor's recommendation to ship it standalone first. One PR, one review pass; commit 6 covers both the F1 correction and documenting the new setting. |
| F2 | `auditRateLimited` (`muzzle.go:407`) runs on every refused write, so repeated refusals past the burst can enqueue audit rows at the client's own retry rate — not bounded by the write limiter, and not scoped to one agent (the queue, `security_service.go:49`, capacity 100, is shared across all of Charon's audit sources). Pre-existing since write mode shipped; this PR's §3.1 draft briefly, incorrectly, described the burst as bounding this. Not fixed here — `LogAudit` already degrades safely (synchronous DB write, not dropped) — but worth a coalescing/backpressure look someday. | Low | File a public GitHub issue (not security-sensitive on its own) after this PR merges. Not user-submitted, not a bug this feature introduces or worsens, so it does not block or reorder the current work. |

Order: approve this spec, commits 1 to 6, Supervisor review, QA, merge. The notifications backlog (PRs 5 to 7) resumes in the order its archived spec sets.

---

## 8. Decided with the User

Both were open questions in Rev 1; the user answered both, so the plan above (R8, §3.5a, commit 3) already reflects them.

1. **Ceilings.** Use the recommended 1–100 burst / 1–120 per-minute as-is.
2. **Self-explanatory refusal.** Yes — add the named-limit `429` message (§3.5a), in commit 3.

3. **F1 timing — decided.** Bundle it into commit 6, as drafted, over Supervisor's recommendation to ship it standalone first. One PR, one review pass.

**Resolved by Supervisor review, no further input needed:**

- **R8 message wording** (§3.5a): now says "change" not "raise", uses ASCII `>`, states the setting applies after a reconnect, and sources its numbers from `m.writeLimiter` directly rather than a separate `WriteAccess` copy that `Muzzle` doesn't actually hold (B1).
- **R5 / reconnect notice against an out-of-range stored value:** if a stored value somehow exceeds the ceiling (R7's defensive path — not reachable through ordinary validated writes), comparing the raw stored value against the clamped active one would never match and the "reconnect needed" notice would never clear. §3.8's dialog must compare the *normalized* stored value against the active one, not the raw stored value.
- **Patch error precedence:** `OrthrusService.Patch` already fetches the agent by UUID before applying any field (existing code, confirmed), so `gorm.ErrRecordNotFound` naturally takes precedence over `ErrInvalidWriteRate` when both an unknown agent and an out-of-range value are given in the same request — the handler's existing `if/else if` order (checked: `orthrus_handler.go:180-187`) already resolves `ErrRecordNotFound` before the generic `else` branch that `ErrInvalidWriteRate` would otherwise fall into, as long as the service's new field validation runs after, not before, its existing fetch.
- **Live limit changes vs. reconnect-to-apply:** considered (`rate.Limiter.SetLimit`/`SetBurst` are concurrency-safe and would apply a tightened limit immediately, useful mid-incident) and rejected, to stay consistent with this feature's own existing precedent: `NewMuzzle`'s doc comment already rejects re-reading `write_enabled` per-request for the same reason — it "would both reintroduce a TOCTOU-like inconsistency with [the] reconnect-to-apply guarantee and add a DB round-trip to the hot proxy path." The rate values ride the same guarantee as `write_enabled` rather than inventing a second rule.
- **Working tree:** `current_spec.md` and the archived notifications-backlog file are presently sitting on `fix/hermes-v0.12` (an unrelated branch already merged into `origin/development`); both need to be carried onto `feat/orthrus-write-rate-limit` when it's cut, since they aren't code and won't be picked up by cutting the branch from `development` alone.

---

## 9. Acceptance Criteria

- [ ] An upgraded install behaves the same until a limit is changed: burst 5, 30 per minute.
- [ ] With a burst of 50, 50 immediate writes pass and the next is refused; another agent keeps its own limit.
- [ ] Values outside 1 to 100 and 1 to 120 are refused with the message and code in 3.5, and nothing is saved.
- [ ] No stored value can produce a session above the ceilings or without a limiter.
- [ ] Every change has one audit entry with actor, old and new values.
- [ ] A refused write gets a `429` with a JSON `message` naming Charon's write-rate limit, the agent's active burst/per-minute values, and where to change them (§3.5a, R8), not a bare status line.
- [ ] Restoring a backup on the same install does not change the current limit.
- [ ] The dialog shows, validates, saves and resets the limit, says when a reconnect is needed, and that notice clears correctly even against a normalized (not raw) stored value.
- [ ] GET and HEAD requests are still never limited.
- [ ] `docs/features/orthrus.md` and `ARCHITECTURE.md` describe the setting and what write access really allows, with the stale "narrow set" / "read-only" claims (F1) corrected, in commit 6.
- [ ] The Definition of Done in `CLAUDE.md` passes, including local CodeQL and Trivy scans (this is a `feat`), 85% coverage and `make lint-backend`.
- [ ] F2 (audit rows from repeated refusals not actually bounded) is filed as a public GitHub issue after merge, not fixed in this PR.
