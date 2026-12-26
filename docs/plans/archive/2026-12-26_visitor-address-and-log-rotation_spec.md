# Wrong Visitor Address (#2456) and Frozen Stats and Logs (#2455): Implementation Spec

Date: 2026-12-26. Status: **Rev 2.1. Supervisor approved Rev 2 with text changes, applied here. Section 6 (PR 3) needs a re-check before PR 3 starts. Five decisions in section 2 need the user's answer.**
Issues: [#2456](https://github.com/styxworks/charon/issues/2456) (critical) and [#2455](https://github.com/styxworks/charon/issues/2455) (high), both reported on 2026-12-26 by PixelPusherDE. Latest release: v0.56.0.
Previous spec: archived at `docs/plans/archive/2026-12-25_orthrus-write-rate-limit_spec.md` (merged as PR #2450).

Code, tests and CI must not cite this file (`scripts/ci/check-no-current-spec-refs.sh`). Cite the issue or PR number.

---

## 1. Summary

| | PR 1: address (#2456) | PR 2: logs (#2455) | PR 3: detection (#2456 follow-up) |
| --- | --- | --- | --- |
| Problem | The proxy's address is shown and used for every check | Dashboard numbers and the live security log stop | Nothing tells an admin that their proxy is not trusted |
| Since | v0.51.0 | The access log's first roll after each start | v0.51.0 |
| Fix | Pick the visitor from the forwarded addresses when all of them are trusted. Document the changed default | Follow the file across rolls and truncation; keep half-written lines | Show the untrusted proxy on the Security page and in the bell |
| Branch | `fix/visitor-address-behind-proxy` | `fix/log-watcher-rotation` | `feat/detect-untrusted-proxy` |
| Size | Medium | Small | Medium |

**#2456 has two causes.** (A) v0.51.0 stopped trusting private networks by default, with no notice. (B) If the trust list also covers the visitor's own network, Caddy returns the proxy's address. We do not know which one the reporter hit. PR 1 fixes B and documents A. PR 3 makes A visible in the app.

---

## 2. Decisions for the User

| # | Question | Recommendation |
| --- | --- | --- |
| D1 | Which forwarded address to use when all are trusted | (e): the rightmost one that is not a proxy listed by its exact address |
| D2 | Cause A: the changed default | Keep loopback only. Document it now, detect it in PR 3 |
| D3 | Target branch | `development`, promoted to a release straight away |
| D4 | Tail library or in-house | In-house |
| D5 | Two PRs or three | Three: address, logs, detection |

### D1. Which address, when every forwarded address is trusted

**Decided: (e).** Use the rightmost entry that is not a proxy listed by its exact address. If every entry is such a proxy, use the leftmost.

`X-Forwarded-For` lists addresses from left to right; each proxy adds on the right the address it saw. Trusting a range means every address in it is believed, so a range does not separate the devices inside it. The docs recommend exact proxy addresses and say not to list a network gateway.

### D2. Cause A: private networks are no longer trusted by default

**Decided: keep loopback only, and tell people.** Upgrade note and release note in PR 1, detection in PR 3. Affected users must act once.

### D3. Target branch and release timing

A hotfix into `main` does not reach users sooner. `nightly` holds unreleased fixes older than any new release boundary, and the sequencing guard (`scripts/ci/check-nightly-sequencing.sh`) answers `defer=true` for `main` today. No release would be cut until `nightly` is promoted.

**Recommendation: merge into `development`, then promote.**

| Step | When |
| --- | --- |
| Merge the PRs into `development` | **Before Monday 2026-12-28, 09:00 UTC**, when `development` syncs to `nightly` |
| Promotion PR from `nightly` to `main` | Monday 09:30 UTC |
| If that is missed | Run "Nightly Build & Package" by hand from `nightly`, then "Nightly to Main Promotion" by hand. No need to wait a week |
| Until then | Hold every other release and direct merge to `main` |

**Check the release PR by hand.** Three unreleased commits are dated before the v0.56.0 boundary (2026-12-24 21:14:39 UTC), so release-please may leave them out: `a00fbc83b`, `aefa47253` and `59893d111`. If they are missing, correct the release PR as described in `docs/troubleshooting/release-please-skips.md`.

### D4. Tail library

Checked against the source of `nxadm/tail` v1.4.11, its latest release (October 2023).

| Behaviour we need | `nxadm/tail` |
| --- | --- |
| Read the replaced file to its end before switching | No. It reopens at once, so lines written after its last read are lost |
| Continue after truncation | Yes |
| Hold half-written lines | Yes, with `CompleteLines` |
| Bound memory for an oversized line, and skip it | No. `MaxLineSize` splits the line after reading all of it |
| Start at the end if the file exists, at the beginning if it appears later | Partly. One start position applies to the first open in both cases |
| Survive a failed file check | No. In polling mode it ends the whole process (`os.Exit`) |
| Stop promptly | Yes |

**Recommendation: in-house.** The library misses the behaviours this bug needs, and the poll loop already exists.

### D5. Two PRs or three

**Recommendation: three.** The address fix is urgent and changes how every request on an affected install is judged, so it should be easy to review and to revert. Detection is new behaviour with its own interface text in 28 languages, and it reads the log that PR 2 repairs.

If the user wants detection in the first release, the PRs stay separate and are released together.

---

## 3. Research Findings

### 3.1 How the address is decided

`GenerateConfig` (`backend/internal/caddy/config.go`, near line 952) sets `trusted_proxies`, `trusted_proxies_strict: 1` and `client_ip_headers: ["X-Forwarded-For"]`. Caddy stores one value, the `client_ip` variable, and everything reads it.

| Reader | How |
| --- | --- |
| Access lists, decisions, admin exemption | `client_ip` matcher |
| Rate limit key, `X-Real-IP`, self-proxy hop header | `{http.vars.client_ip}` |
| CrowdSec bouncer v0.12.1, Coraza, caddy-geoip2 v1.4.0 | `ClientIPVarKey`, checked in each module's source |
| Access log, so also the security log and stats | Read when the request ends |

**Cause A.** Commit `de4e683a6` reduced the default from loopback plus three private ranges to loopback only.

**Cause B.** Caddy 2.11.9 `strictUntrustedClientIp` returns the first untrusted address from the right, or the connection's address if there is none. That address is the proxy. `security.StrictClientAddr` copies the rule for the lock-out check. Gin, on Charon's own port, returns the leftmost address in that case and is not changed here.

**By design.** With two proxies and only the last one listed, the middle proxy is shown.

### 3.2 Option (e) tested in real Caddy

Run on 2026-12-26 with the v0.56.0 image's own Caddy binary and the route in section 4.2. Trusted: `10.77.0.0/16`, `fd00:77::/48`, the exact proxies `10.77.9.9` and `fd00:77::9`, and the connecting peer. "Peer" is the connection's address.

| `X-Forwarded-For` | v0.56.0 | With the route |
| --- | --- | --- |
| none | Peer | Peer |
| `10.77.1.10` (the reporter's likely case) | Peer (wrong) | `10.77.1.10` |
| `10.77.1.10, 10.77.9.9` (exact middle proxy) | Peer (wrong) | `10.77.1.10` |
| `10.77.1.10, 10.77.9.8` (middle proxy not listed exactly) | Peer | `10.77.9.8` |
| `10.77.1.10, 10.77.1.50` (first entry forged) | Peer | `10.77.1.50` |
| `10.77.1.10, 10.77.1.50, 10.77.9.9` | Peer | `10.77.1.50` |
| `10.77.1.10, 198.51.100.7` | `198.51.100.7` | `198.51.100.7` |
| `198.51.100.7, 10.77.1.50` | `198.51.100.7` | `198.51.100.7` |
| `10.77.1.10, unknown` | Peer | Peer |
| `10.77.1.10,` | Peer | Peer |
| `bogus, 10.77.1.50` | Peer | `10.77.1.50` |
| `10.77.1.10, bogus, 10.77.1.50` | Peer | `10.77.1.50` |
| `10.77.1.10, [fd00:77::5]` | Peer | `fd00:77::5` |
| `fd00:77::5, fd00:77::9`, also as `FD00:77::9` or `[fd00:77::9]:443` | Peer | `fd00:77::5` |
| `fd00:77::5, fd00:77:0:0::9` (same proxy, longer form) | Peer | `fd00:77:0:0::9` |
| `10.77.1.50:5555` | Peer | `10.77.1.50` |
| `10.77.999.1` | Peer | Peer |
| `127.0.0.1` | Peer | Peer |
| `::1, 10.77.9.9` | Peer | Peer |
| `10.77.1.10, 127.0.0.1` | Peer | Peer |
| `10.77.1.20, 10.77.9.9`, where `10.77.9.9` is a listed gateway and not a proxy (known behaviour) | Peer | `10.77.1.20` |

The value in the access log matched the value used in the request on every row. An access list that allowed only `10.77.1.10` answered 200 exactly on the rows that resolve to it, and 403 on all others. The last two rows came from a later run without the access list. An earlier run showed Coraza and the rate limiter following the same variable. CrowdSec was checked by source only.

**Unusable entries: a deliberate difference from the review.** The review asked that any unusable entry should mean "use the peer". That suits (a), but with (e) only the entries from the chosen one to the right end matter, and the pattern is anchored to that end. An unusable entry there gives the peer. An unusable entry further left is ignored. Otherwise a visitor could send `bogus` and be recorded as the proxy.

**A proxy written in another form.** Exact proxies are compared as text, ignoring case. A longer IPv6 spelling is not recognised, so the middle proxy is shown, as if it were not listed exactly. It never makes a forged entry count. nginx and Go-based proxies write the short form.

### 3.3 HTTP/3 early data

Caddy's `client_ip` and `remote_ip` matchers answer `425 Too Early` for a request that arrives before the TLS handshake ends. A resumed HTTP/3 connection does this. Tested with a real HTTP/3 client, three runs each:

| First route | Resumed early request |
| --- | --- |
| None (today) | 200 |
| The client-address route without protection | 425 |
| Wrapped in a handshake matcher (section 4.2) | 200 |

### 3.4 The log watcher never leaves the old file

`readLoop` (`backend/internal/services/log_watcher.go`) retries forever at the end of the file. Caddy rolls `access.log` by renaming it and creating a new one. Live on v0.56.0: before a roll, new requests moved the summary. After it, `charon` still held the deleted rolled file and the summary stayed frozen until a restart.

Three defects confirmed with a temporary test against the real `LogWatcher`:

| Scenario | Written | Received |
| --- | --- | --- |
| Rename and create | 1, then 2 and 3 in the new file | 1 |
| Truncate in place | 1, 2, then 3 | 1, 2 |
| Line written in two halves | 1 in halves, then 2 | 2 |

**Effect:** the live log, statistics and other consumers of the watcher stop receiving entries. No statistics rows are written meanwhile, so that gap is permanent.

**Not affected:** the protections themselves, CrowdSec (it reads the file itself), **Tasks > Logs**, and the application log stream (`/logs/live`).

### 3.5 The country-list header rewrite

`geoIP2Handlers()` replaces the request's `X-Forwarded-For` with the visitor address and never restores it. Tested live with `1.1.1.1, 8.8.8.8, 172.20.0.55` through a trusted peer: the app received `8.8.8.8, 172.20.0.2`. Without the rewrite it received the whole chain, and the country lookup gave the same answer, because caddy-geoip2 v1.4.0 reads `client_ip` directly.

It is not a cause of #2456. PR 3 removes it, because detection reads that header from the access log.

---

## 4. PR 1: Show the Visitor's Address (#2456)

**As built.** Four points differ from the text below; the code is the authority.

1. The trust check and the forwarded-chain pattern sit in separate, nested routes. Caddy evaluates the matchers of one set in no fixed order, and the pattern must run only for trusted chains.
2. Every configuration also gets a second route that writes an IPv4 address given in IPv6 form as plain IPv4. R6 and "default installs get no new route" therefore hold for the client-address route only.
3. The docs allow one gateway case: a proxy on the server itself, when only the server can reach ports 80 and 443.
4. An unusable entry just left of an exactly listed proxy yields that proxy, not the connection's address. IPv6 ranges that cover IPv4-mapped addresses are refused.

### 4.1 Requirements (EARS)

Written for D1 (e).

| ID | Requirement |
| --- | --- |
| R1 | When a trusted peer forwards an untrusted address, the system shall use the rightmost untrusted address (unchanged). |
| R2 | When every usable forwarded address is trusted, the system shall use the rightmost entry that is not a proxy listed by its exact address. If all entries are such proxies, it shall use the leftmost of them. |
| R3 | If the entry chosen by R2, or any entry to its right, is not a usable address, then the system shall use the connection's address. |
| R4 | If the resulting address is loopback in any form and the connection itself is not loopback, then the system shall use the connection's address, except for requests that arrive before the TLS handshake finishes. |
| R5 | The system shall use the same address in every proxy check, forwarded header, log entry and lock-out check, except that R2 to R4 do not apply to requests that arrive before the TLS handshake finishes. |
| R6 | When only loopback is trusted, the system shall generate the same proxy configuration as before. |
| R7 | The system shall not refuse a request because it arrived before the TLS handshake finished. |

**Why R6 needs no route.** With only loopback trusted, a peer that is not loopback is untrusted, so Caddy uses the connection's address and reads no forwarded entry. A loopback peer is this machine itself, which R4 leaves alone.

### 4.2 The client-address route

New file `backend/internal/caddy/client_address.go`:

```go
// clientAddressRoute returns the non-terminal first route of the server, or nil when only loopback is trusted.
func clientAddressRoute(trusted []string) *Route
```

```json
{
  "match": [{ "not": [{ "tls": { "handshake_complete": false } }] }],
  "handle": [{ "handler": "subroute", "routes": [
    {
      "match": [{
        "client_ip": { "ranges": ["<all trusted ranges>"] },
        "vars_regexp": { "{http.request.header.X-Forwarded-For}": { "name": "charon_chain", "pattern": "<pattern>" } }
      }],
      "handle": [
        { "handler": "vars", "client_ip": "{http.regexp.charon_chain.1}{http.regexp.charon_chain.2}{http.regexp.charon_chain.3}" },
        { "handler": "subroute", "routes": [{
          "match": [{ "not": [{ "client_ip": { "ranges": ["<configured ranges, without loopback>"] } }], "vars_regexp": <peer> }],
          "handle": [{ "handler": "vars", "client_ip": "{http.regexp.charon_peer.1}" }]
        }] }
      ]
    },
    {
      "match": [{ "client_ip": { "ranges": ["<loopback>"] }, "not": [{ "remote_ip": { "ranges": ["<loopback>"] } }], "vars_regexp": <peer> }],
      "handle": [{ "handler": "vars", "client_ip": "{http.regexp.charon_peer.1}" }]
    }
  ] }]
}
```

`<loopback>` is `127.0.0.0/8`, `::1/128` and `::ffff:127.0.0.0/104`.

`<peer>` is the connection's address without an IPv6 zone, as Caddy itself uses it:

```json
{ "{http.request.remote.host}": { "name": "charon_peer", "pattern": "^([^%]+)" } }
```

The zone removal was tested live with a link-local connection (`fe80::...%eth0`).

The pattern, where `<addr>` has one capture group each for bracketed, IPv4 and plain IPv6 forms, and `<exact>` lists the exact proxies:

```text
(?i)(?:^|,)\s*<addr>\s*(?:,\s*(?:<exact>)\s*)*$

<addr>  (?:\[([0-9a-f:.]+)(?:%[^\]]*)?\](?::\d+)?|(\d+\.\d+\.\d+\.\d+)(?::\d+)?|([0-9a-f]*:[0-9a-f:.]*)(?:%[^,\s]*)?)
<exact> for 10.77.9.9:  10\.77\.9\.9(?::\d+)?
        for fd00:77::9: \[fd00:77::9\](?::\d+)?|fd00:77::9
```

- Exact proxies are the configured `/32` and `/128` entries, in canonical text, escaped. Loopback is never one of them. Without any, the repeated group is left out.
- **`client_ip` inside the trust list means Caddy found nothing untrusted.** An untrusted peer or entry is outside the list by definition, so no other condition is needed.
- **The inner route is the validity check.** `10.77.999.1` is in no range, so the peer is restored. Caddy logs one error line for it.
- **The outer matcher prevents the 425 answers** of section 3.3. An early request keeps today's address choice.
- The last route implements R4 and must stay last.

**Address text.** Caddy keeps the text the proxy sent, so `FD00:0077::0005` appears in that form in logs, `X-Real-IP` and the rate limit key. Matchers compare parsed addresses. Caddy cannot rewrite the text here, so this is documented and tests compare parsed values.

### 4.3 The Go side

New file `backend/internal/security/client_address.go`:

```go
// ForwardedChainPattern returns the pattern that picks the visitor when every forwarded address is trusted.
func ForwardedChainPattern(trusted []netip.Prefix) string

// ResolveClientAddr returns the visitor address the proxy decides on.
func ResolveClientAddr(peer netip.Addr, forwardedFor string, trusted []netip.Prefix) netip.Addr
```

- `ResolveClientAddr` replaces `StrictClientAddr`: the existing walk, then the pattern and range check, then the loopback rule.
- Caddy and Go both use `ForwardedChainPattern`, and both use Go's regular expression engine. The rule has one definition.
- The only caller is `callerAddressUnder` in `management_guard.go`.

### 4.4 Other changes

| File | Change |
| --- | --- |
| `config.go` | Prepend the route when it is not nil |
| `placeholder_allowlist_test.go` | Give `featureRichConfig` a trust list. Allow `http.regexp.charon_chain.1` to `.3` and `http.regexp.charon_peer.1`, and update the note on `http.request.remote.host` |
| `docs/configuration/trusted-proxies.md` | The rule, what remains with (e), "Upgrading from v0.50 or older", not listing a gateway, and: "If one of your proxies receives visitors from another program on its own machine over loopback, it records `127.0.0.1`. Charon then shows your proxy's address, unless an address outside your trusted list was also recorded." |
| `docs/troubleshooting/proxy-headers.md`, `ARCHITECTURE.md` | Link; updated description |

Default installs get no new route, so tests that index `Routes[n]` need no change. Rev 1's separate test refactor is dropped.

**Release note for cause A** (added by hand to the release text):

> **Is Charon behind another proxy?** Since v0.51.0 Charon trusts only proxies on its own machine unless you list others. If you see your proxy's address instead of your visitors', open **Security > Trusted proxies** and add your proxy's exact address.

### 4.5 One vector table, checked in Go and in real Caddy

`backend/internal/security/testdata/client_address_vectors.json` holds every row of section 3.2, plus rows for R4 and for a loopback connection. Each row has the header as a **list of lines**, so several header lines can be tested, the expected address or `peer`, and an optional note. The exactly listed gateway row carries the note "known behaviour".

| Consumer | Checks |
| --- | --- |
| `client_address_test.go` | `ResolveClientAddr` |
| `scripts/client_address_integration.sh` (new) | The built image: `X-Real-IP` from an echo app, logged `client_ip`, and two access-controlled hosts |

The script follows `scripts/cerberus_integration.sh`. It saves the test ranges plus the test client's own address through the API, so it does not depend on Docker's subnet.

| Host | Setup | Must hold |
| --- | --- | --- |
| Echo | No access list | `X-Real-IP` and the log equal the expected address |
| Access list | Allows only `10.77.1.10` | 200 on rows that resolve to it, otherwise 403 |
| Admin allow-list | Blocks `10.77.0.0/16`; admin list holds `10.77.1.10` | 200 on rows that resolve to it, 403 on other rows inside the range |

It runs as a job in `.github/workflows/integration-tests.yml` and is added to `scripts/integration-test-all.sh`.

**Unit tests:** no route when only loopback is trusted; route order; the handshake matcher encloses every address matcher in the route; pattern escaping; a list of 64 exact proxies (the maximum) with a long header, checked for the right result and measured with a benchmark; multiple header lines read as one list.

**E2E:** none added. The change has no interface, and the script tests the real image. The existing `tests/security/trusted-proxies.spec.ts` runs as a regression check.

### 4.6 Manual reproduction

Throwaway Docker network, no published ports or host mounts, names prefixed `dbg2456-`: Charon, an echo app, a client, and two nginx proxies that append to `X-Forwarded-For`. After each request read `client_ip` from the last line of `/var/log/caddy/access.log`.

| Trust list | Path | v0.56.0 | After PR 1 |
| --- | --- | --- | --- |
| Nothing saved | client, proxy, Charon | proxy | proxy (documented) |
| Exact proxy | client, proxy, Charon | client | client |
| Whole subnet | client, proxy, Charon | **proxy** | **client** |
| Whole subnet | client, edge, proxy, Charon | proxy | edge |
| Whole subnet and exact edge | client, edge, proxy, Charon | proxy | client |
| Both proxies, exact | client, edge, proxy, Charon | client | client |
| Last proxy only | client, edge, proxy, Charon | edge | edge (by design) |
| Any | client, Charon | client | client |

### 4.7 Risks

| Risk | Handling |
| --- | --- |
| The route breaks sites | Only installs with configured proxies get it. The exact shape was tested on the shipped binary. The script covers it on every PR |
| Resumed HTTP/3 requests are refused with 425 | Handshake matcher, unit test on the shape, and the manual HTTP/3 check in commit 3's gate |
| Early HTTP/3 requests from a proxy still show the proxy's address | Accepted: same as today, and proxies rarely use HTTP/3 towards Charon |
| Someone relied on the proxy's address in an access list | The list now judges the visitor, as documented. Release note |
| A Caddy upgrade changes how the variable is read | The integration script fails |

### 4.8 Commit Slicing Strategy (PR 1)

One PR into `development`. Each commit passes its own gate.

| # | Commit | Files | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `refactor: move the visitor address rule into its own file` | `client_address.go` and `testdata` in `security`, `management_guard.go`. Vectors describe today's results and leave out the R4 rows | none | Scoped Go tests |
| 2 | `fix: show the visitor when every forwarded address is trusted` | `security`, `caddy`, updated vectors including the R4 rows, tests | 1 | Scoped Go tests, `make lint-fast` |
| 3 | `test: compare the visitor address rule with the real proxy` | Script, workflow job, `integration-test-all.sh` | 2 | The script passes on a locally built image and fails on v0.56.0. **Manual HTTP/3 check:** with a proxy configured, a resumed early request gets 200, not 425 |
| 4 | `docs: explain trusted proxies after upgrading from v0.50` | Docs in 4.4 | 3 | Strict docs build, then the Definition of Done including `scripts/local-patch-report.sh` |

As built, one hardening commit uses the `(security)` scope.

**Rollback.** Revert the PR. The next start regenerates the proxy configuration, and nothing is stored. As a user workaround, listing exact proxy addresses works on every version.

---

## 5. PR 2: Keep Stats and Logs Moving (#2455)

### 5.1 Requirements (EARS)

| ID | Requirement |
| --- | --- |
| R1 | When the access log is replaced, the system shall read the open file to its end, then read the current file from its beginning. |
| R2 | When the open file becomes shorter than the position read, the system shall continue from its beginning. |
| R3 | While a line has no newline yet, the system shall keep the partial text and complete it later. |
| R4 | If a line exceeds 1 MiB, then the system shall skip it to its newline, without holding more than that in memory. |
| R5 | When the watcher starts, it shall read only new entries if the file exists, and from the beginning if the file appears later. |
| R6 | If the new file cannot be opened, then the system shall keep the old one, retry, and log the failure once. |
| R7 | When the application stops, the system shall end the read loop promptly and wait for it. |

### 5.2 Design

New file `backend/internal/services/file_follower.go`:

```go
// fileFollower yields complete lines from a file that may be renamed, recreated or truncated.
type fileFollower struct { /* path, poll interval, max line size */ }

func (f *fileFollower) Run(ctx context.Context, onLine func(string))
```

`LogWatcher` runs it with the existing 100 ms poll. `readLoop` goes away. Parsing, `broadcast` and the consumers do not change.

**At the end of the file, in this order:**

| Check | Meaning | Action |
| --- | --- | --- |
| Path does not exist | Between rename and create | Keep the open file, wait |
| `os.SameFile` is false | Replaced | Read the open file to its end once more, open the new file at 0, then close the old one |
| Open file's size is below the read position | Truncated | Drop the partial line, seek to 0 |
| Otherwise | Nothing new | Wait |

**Rules for the implementation**

- Read with `bufio.Reader.ReadSlice` and collect the line up to the limit. Enforce the limit while reading. "Skipping until newline" is part of the follower's state, so it survives an end of file.
- Take the size from the open handle (`file.Stat`), not from the path, which may already be another file.
- Call `reader.Reset(file)` after every seek and every switch, or old buffered text is read again.
- Drop the partial line and the skip state when the file is replaced or truncated.
- Check `ctx` before each line, not only while waiting. A long backlog must not delay shutdown.
- `os.SameFile` compares device and inode. It is safe here because the open handle keeps the old inode in use, so the new file cannot get the same one.

**Known limits.** The replacement check runs only at the end of the open file. A follower that is behind when several rolls happen finishes its file and continues with the current one, so every file in between is skipped. A file truncated and refilled past the old position within one poll is not noticed. Traffic missed before the upgrade cannot be recovered into the statistics.

### 5.3 Shutdown (#2138)

`Start(ctx)` uses its argument, `routes.go` passes the application context, and `Stop` waits for the loop before closing subscriber channels. It must not hold the watcher's lock while waiting, and it must return at once when `Start` was never called. The existing `goTracked` call then makes shutdown wait for it. This completes #2138, so the PR closes it.

### 5.4 Tests and reproduction

**Unit tests** (`file_follower_test.go`, with `-race` and deadlines instead of fixed sleeps): rename and create; lines written just before and just after the switch; several rolls in a row; path missing for a while; new file not readable at first; truncation; a line in two and three parts; an oversized line, also split across an end of file; start with and without a file; stop during a wait and during a backlog. `LogWatcher.Stop` without `Start` returns (with a deadline). One `LogWatcher` test checks that a subscriber, the ingester and the notifier all get an entry written after a roll.

**Reproduction on the built image** (containers as in 4.6)

1. Read `GET /api/v1/stats/summary`, send some requests, wait until the cached reply has expired, and read again. The total rises by the number sent.
2. Force a log roll using the QA procedure.
3. Repeat step 1. v0.56.0: no change. After PR 2: the total rises again, `/proc/<pid>/fd` shows only the current `access.log`, and an open live security log keeps moving.

The QA procedure is kept outside the repository. No Playwright test is added: a real roll is too slow for that suite.

### 5.5 Risks

| Risk | Handling |
| --- | --- |
| Entries counted twice | A file is read from 0 only after a real replacement or truncation |
| A busy roll overfills the ingester's buffer | Existing behaviour: dropped and counted in `dropped_count` |
| Shutdown waits on a slow notification | Bounded by the existing background wait |

### 5.6 Commit Slicing Strategy (PR 2)

One PR into `development`. It does not depend on PR 1.

| # | Commit | Files | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `refactor: move log file following into its own type` | `file_follower.go`, `log_watcher.go`, tests of today's behaviour | none | Scoped Go tests with `-race` |
| 2 | `fix: keep stats and live logs moving after the access log rolls over` | R1 to R6 and tests | 1 | Same, plus `make lint-fast` |
| 3 | `fix: stop the access log watcher with the application` | R7, `routes.go`, tests | 2 | Same, plus `routes` tests |
| 4 | `docs: describe how the log watcher follows the access log` | `ARCHITECTURE.md`; a note in `docs/features/logs.md` that statistics for a frozen period stay missing | 3 | Strict docs build, section 5.4, then the Definition of Done including `scripts/local-patch-report.sh` |

**Rollback.** Revert the PR; no stored data changes. Restarting Charon is the workaround until the release.

---

## 6. PR 3: Detect an Untrusted Proxy

After PR 1 and PR 2.

### 6.1 Requirements (EARS)

| ID | Requirement |
| --- | --- |
| R1 | When most requests from an untrusted private address carry `X-Forwarded-For`, the system shall show that address to administrators. |
| R2 | When such an address is classed as a proxy, the system shall offer to add it and state the consequence next to the button. It shall raise the bell alert only when the address belongs to a network the container is attached to. |
| R3 | If the address is a network gateway or cannot be classed, then the system shall show information only: no button and no bell alert. |
| R4 | The system shall never change the trust list without an administrator saving it. |
| R5 | When the address becomes trusted, or 24 hours pass without such a request, the system shall clear the notice. |
| R6 | The login protection card shall suggest adding an address only when it is classed as a proxy. |

### 6.2 How it works

`LogWatcher` already receives the connection address and request headers of every proxied request, so the proxy configuration needs no marker.

1. Remove the country-list rewrite (section 3.5), so the logged header is what the peer sent. Apps on those hosts then receive the full chain, like any other host.
2. A new `services.ProxyObserver` gets each entry's peer and whether it carried the header.
3. The card and the bell read from it, filtered by the trust list in force.

**Evidence needed:** at least 20 requests from the peer since its first forwarded one, and the header on at least 95% of them. A real proxy adds it every time. A gateway or a device that sends it now and then does not reach that share.

**Memory:** private peers only, at most 64, in memory, dropped 24 hours after the last forwarded request. When full, a newcomer may replace only a peer that has not reached the evidence threshold, lowest count first. An established peer is never pushed out.

**Kind** (one helper, also used by the login card):

| Kind | When |
| --- | --- |
| `gateway` | The default gateway from `/proc/net/route` or `/proc/net/ipv6_route`, the first address of a network the container is attached to, or a known NAT address of a container runtime (Docker Desktop, rootless Docker, Podman), kept in one commented list |
| `unknown` | Either route table or the interface list could not be read |
| `proxy` | Anything else |

### 6.3 API and interface

`GET`, `PUT` and `DELETE /api/v1/security/trusted-proxies` gain one administrator-only field (added to `trustedProxyHiddenFields`), `[]` when empty:

```json
{ "detected_proxies": [{ "address": "172.18.0.5", "kind": "proxy", "attached": true, "requests": 415, "forwarded_requests": 412, "last_seen": "2026-12-26T10:00:00Z" }] }
```

The login protection status gains `last_peer_kind` beside `last_peer_scope`.

| Kind | Trusted proxies card | Bell |
| --- | --- | --- |
| `proxy` | "Requests arrive through 172.18.0.5, which is not trusted, so Charon shows its address instead of your visitors'." Button **Add to list**, with "Charon will then believe every visitor address that 172.18.0.5 sends. Add it only if it is your proxy." | Warning, without the address |
| `proxy`, outside every attached network | As above, plus "If visitors reach Charon through it, do not add it." | None |
| `gateway` | "Requests with a forwarded address arrive through 172.17.0.1, a network gateway. Trust it only if your proxy runs on the server itself and visitors cannot reach Charon another way." | None |
| `unknown` | "Requests with a forwarded address arrive through 172.18.0.5. Charon could not tell whether it is a proxy." | None |

- The API entry gains `"attached": true` or `false` for that second row.
- **Add to list** fills the text box. The administrator still presses **Save**, so validation and the lock-out check apply.
- The card also shows a caution when the list in force covers a gateway address.
- The bell uses the existing `alerts.Source` pattern with the key `untrusted_proxy`, so it clears itself.
- New text goes into all 28 locales. `notificationCenterLocales.test.ts` should require issue-link text only when `showIssueLink` is true.

No database changes.

**Known limit.** Charon cannot recognise every address that hides visitors. A NAT router or load balancer inside an attached network, a runtime with custom network settings, and a gateway that is not the first address of its network can still be classed as `proxy`. The evidence threshold, the text beside the button and the administrator's own decision are what remain.

### 6.4 Tests

- Observer: threshold, share, expiry, cap, replacement rule, public peers ignored, filter by trust, concurrent use.
- Kind: IPv4 and IPv6 route tables, several networks, known NAT addresses, private peers outside every attached network, unreadable files.
- Version guard: `Dockerfile` pins caddy-geoip2 v1.4.0 or newer, in the style of `caddy_version_guard_test.go`, because older versions may need the removed rewrite.
- Handlers: field present for administrators only; alert only for `proxy`.
- Country lists: decisions unchanged without the rewrite. The full chain is asserted on the built image in the PR 1 script.
- Vitest: four card states, Add does not save, login card follows the kind.
- Playwright (`tests/security/trusted-proxies.spec.ts`, `--project=security-tests`, Firefox engine locally): with a mocked reply, the notice appears and **Add to list** fills the box without saving.

### 6.5 Risks

| Risk | Handling |
| --- | --- |
| A device imitates a proxy to be offered for trust | Private peers only, high share needed, the consequence is shown, and an administrator must save |
| An administrator chooses not to trust a proxy | The warning stays. A dismiss option can follow if people ask |
| Advanced host settings change the header before it is logged | Affects detection only |

### 6.6 Commit Slicing Strategy (PR 3)

| # | Commit | Files | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `test: add specs for the untrusted proxy notice` | `trusted-proxies.spec.ts`, as `test.fixme` | none | Playwright lists them |
| 2 | `fix: pass the full forwarded chain to apps with a country list` | `config.go`, `caddymatchtest`, the caddy-geoip2 version guard, tests, `ARCHITECTURE.md`, script | none | Scoped Go tests; script on the built image |
| 3 | `feat: detect a proxy that is not trusted` | Observer, kind helper, `log_watcher.go`, `alerts.go`, handlers, `routes.go`, tests | 2 | Scoped Go tests with `-race`, `make lint-fast` |
| 4 | `feat: show administrators which proxy to trust` | Both cards, API types, 28 locales, tests | 3 | Scoped Vitest, type check |
| 5 | `docs: describe the untrusted proxy notice` | `trusted-proxies.md`, `login-protection.md`, `docs/api.md`, `docs/features.md`, `ARCHITECTURE.md`; enable the E2E specs | 4 | Targeted E2E, then the Definition of Done including `scripts/local-patch-report.sh` and local CodeQL and Trivy scans |

`./scripts/scan-gorm-security.sh --check` is a gate for any commit, in any of the PRs, that changes a file under `backend/internal/models/`, such as `log_entry.go`.

**Rollback.** Revert the PR; nothing is stored.

---

## 7. Priorities & Ordering

| Order | Item | Severity | Why here |
| --- | --- | --- | --- |
| 1 | #2456, PR 1 | Critical, user-submitted | The wrong address feeds access lists, rate limits, bans and logs. The user also asked for it first |
| 2 | #2455, PR 2 | High, user-submitted | Entries missed while it is frozen are lost for good |
| 3 | #2459 (uploaded certificate overwritten) | High, own finding | Data loss, already filed, its own PR |
| 4 | PR 3, detection | Follow-up to #2456 | Not needed for the fix. The upgrade note covers the gap |

PR 1 and PR 2 are independent and can be built at the same time. If the user wants PR 3 in the first release, it moves ahead of #2459.

**Other findings**

| Finding | Severity | Action |
| --- | --- | --- |
| Country-list hosts pass a shortened forwarded chain to apps (3.5) | Low | Fixed in PR 3, commit 2. File an issue if PR 3 is dropped |
| The login protection card should class an address before suggesting it | Low | Part of PR 3 (R6) |
| #2138, watcher ignores the shutdown context | Low | Closed by PR 2 |
| #1572, misleading warning when the log file is created | Low | Stays open |

---

## 8. Draft Questions for the Reporter

Not posted. For the user to review and send.

**#2456**

> Thanks for the report. We found two causes, both introduced in v0.51.0, and are working on a fix. To check that it covers your setup:
>
> 1. What sits in front of Charon (for example nginx, Traefik, Cloudflare, a tunnel, or nothing)? Does it run in the same Docker network, on the same server, or elsewhere?
> 2. What is in **Security > Trusted proxies**, and which sentence does the card show about the list in use? Do you set `CHARON_TRUSTED_PROXIES`?
> 3. Where do you see the wrong address: in Charon's security log, in the app behind Charon, or on the Login Protection card?
> 4. Is the wrong address your proxy's, a Docker address such as `172.17.0.1`, or something else? Are you visiting from the same network as the proxy, or from the internet?
> 5. Which version did you use when it last worked?
>
> Until the fix is out: list only the exact address of your proxy, not a whole network such as `192.168.0.0/16`. If there are several proxies in a row, list each one.

**#2455**

> Thanks. We can reproduce this: the numbers stop when Charon's access log starts a new file. Restarting Charon gets them moving again until the next time.
>
> 1. Does a restart fix it for you, at least for a while?
> 2. Which log view freezes: the live view on the Security page, or **Tasks > Logs**?

---

## 9. Acceptance Criteria

**PR 1**

- [ ] Every vector gives the expected address in Go and on the built image, in `X-Real-IP` and the log.
- [ ] The access-list host and the admin allow-list host follow the same address.
- [ ] A visitor outside every trusted range cannot replace the address their proxy recorded. A vector records the exactly listed gateway case, and the docs warn against listing a gateway.
- [ ] A forwarded loopback address, in any form, never stands for a visitor unless the connection itself is loopback, except for requests that arrive before the TLS handshake finishes.
- [ ] With only loopback trusted, no client-address route is generated.
- [ ] A resumed HTTP/3 request is not answered with 425 because of this route.
- [ ] The upgrade note is published and the release note text is in the release.

**PR 2**

- [ ] Numbers and the live log keep moving after a roll, without a restart.
- [ ] No line is lost or repeated across a single roll. A half-written line arrives once, whole.
- [ ] Charon holds only the current file open.
- [ ] The watcher stops with the application.

**PR 3**

- [ ] A steady untrusted proxy is shown to administrators and can be added; saving it clears the notice and the alert.
- [ ] A gateway or unknown address never gets a button, a bell alert or a suggestion to add it. A proxy outside every attached network gets no bell alert.
- [ ] Non-administrators never receive the address.
- [ ] Country-list hosts pass on the full forwarded chain, and country decisions are unchanged.
- [ ] All 28 locales have the new text.

**All**

- [ ] The Definition of Done in `CLAUDE.md` passes, including 85% coverage, the local patch report and `make lint-backend`. CodeQL and Trivy run in CI for PRs 1 and 2, and also locally for PR 3.
- [ ] The release PR lists `a00fbc83b`, `aefa47253` and `59893d111`.
