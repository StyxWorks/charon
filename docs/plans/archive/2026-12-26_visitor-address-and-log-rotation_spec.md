# Wrong Visitor Address (#2456) and Frozen Stats and Logs (#2455): Implementation Spec

Date: 2026-12-26. Status: **Rev 3. PR 1 merged as #2468 and PR 2 as #2470. Section 6 (PR 3) revised after the supervisor's review against the merged code.**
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

It is not a cause of #2456. No PR here removes it: detection does not need that (section 6.2), and apps would then also receive the entries a visitor sent, so it needs its own review. Tracked by [#2464](https://github.com/styxworks/charon/issues/2464).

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

**As built.** A peer is `attached` only if Charon also runs under Docker or Podman (`/.dockerenv` or `/run/.containerenv`), because a `veth` interface alone can be bridged to a home network. The known NAT list includes Podman Machine (192.168.127.x).

PR 1 (#2468) and PR 2 (#2470) are merged. Branch: `feat/detect-untrusted-proxy`, one PR into `development`.

### 6.1 Requirements (EARS)

| ID | Requirement |
| --- | --- |
| R1 | When an untrusted private address is *established* (6.2), the system shall show it to administrators. |
| R2 | When such an address is classed as a proxy, the system shall offer to add it and state the consequence next to the button. It shall raise the bell alert only when the address is also *attached* (6.3). |
| R3 | If the address is a network gateway or cannot be classed, then the system shall show information only: no button and no bell alert. |
| R4 | The system shall never change the trust list without an administrator saving it. |
| R5 | When the address becomes trusted, is no longer established, or has sent no forwarded request for 24 hours, the system shall clear the notice and the alert. |
| R6 | The login protection card shall suggest adding an address only when it is private and classed as a proxy. |
| R7 | The system shall send detected addresses and gateways only to administrators. The alert shall carry no address. |
| R8 | While the list in force covers one of Charon's network gateways, the system shall show administrators a caution. |

### 6.2 Observing peers

Caddy logs a copy of the request taken before any handler runs (`caddyhttp/server.go`), so the access log holds the header as the peer sent it. The proxy configuration does not change.

New file `backend/internal/services/proxy_observer.go`:

```go
// PeerObservation is what the observer needs from one access log line.
type PeerObservation struct {
    RemoteIP  string
    Forwarded bool // at least one non-blank X-Forwarded-For value
    Time      time.Time
}

func NewProxyObserver(now func() time.Time) *ProxyObserver
func (o *ProxyObserver) Observe(p PeerObservation)
func (o *ProxyObserver) SetTrusted(trusted []netip.Prefix)
func (o *ProxyObserver) Established(trusted []netip.Prefix) []ObservedPeer

func (w *LogWatcher) RegisterPeerObserver(o peerObserver) // before Start
```

**Log watcher.** `handleLine` decodes the line once into `models.CaddyAccessLog`, passes the observation to the observer, then builds and broadcasts the entry from the same decoded value. `ParseLogEntry(line)` stays as a thin wrapper over the same two helpers, because existing tests use it. `SecurityLogEntry` gets no new field, since every management user can read that stream.

**Each observation**

1. Normalise the peer with `netip.ParseAddr`, `WithZone("")` and `Unmap()`. Drop it if it does not parse.
2. Drop it unless `ratelimit.ClassifyAddr` returns `ScopePrivate`.
3. Drop it if the peer is in the observer's copy of the trust list. No database read happens per line.
4. Start a record only on a forwarded request. After that, count every request and every forwarded one.
5. When `requests` reaches 1,000, halve both counters, so recent traffic decides.

**Established** means at least 20 counted requests, with the header on at least 95% of them. It is computed from the current counters, not stored. The threshold is a noise filter, not a security control. The protection is that an administrator decides and saves.

**Trust copy.** `SetTrusted` replaces the copy and removes records that are now trusted, so trusted peers never hold a slot. It is called once at start, after every read of the list by the handler or the alert source, and so also after a save or reset. `Established` filters again with the list its caller just read.

**Memory.** At most 64 records, in memory only. When full, a newcomer replaces the record with the fewest requests that is not established. If all are established, the newcomer is dropped.

**Expiry.** Records are removed 24 hours after their last forwarded request, using the injected clock, on every read and before a full table refuses a newcomer. A log time in the future counts as now.

### 6.3 Classifying a peer

**Shared network helper.** New file `backend/internal/network/host_networks.go`, moved out of `orthrus/bind.go`. `orthrus` already depends on `internal/network`, so there is no import cycle.

| Part | Behaviour |
| --- | --- |
| Interfaces | Name, address and prefix of every address on running interfaces. Returns an error when the list cannot be read |
| Gateways | Every route with a gateway in `/proc/net/route` and `/proc/net/ipv6_route`, not only default routes. Returns an error when a table cannot be read |
| Missing `ipv6_route` | An empty table when no non-loopback interface has an IPv6 address. Otherwise an error |
| First address | The first address of each attached network, IPv4 and IPv6. Skipped for `/31`, `/32`, `/127` and `/128` |
| Host network | `isDockerHostNetwork`, moved and exported |
| Interface driver | Linux `ETHTOOL_GDRVINFO` through `golang.org/x/sys/unix`, already a dependency. Other systems return an error |

`orthrus.HostSideAddrs` and the automatic bind call the helper. **Their results must stay the same.** `HostSideAddrs` also feeds the forward-target and dial checks in `services` (`isThisMachineAddr`), so it keeps today's selection: IPv4 default gateways and IPv4 first addresses, each source read independently. The wider set is used only by the classifier. Existing tests stay unchanged, and a test pins the result for a table with a non-default gateway, an IPv6 network and a `/32`.

**Classifier.** New file `backend/internal/services/proxy_peer.go`. It reads the helper on demand and caches the result for 30 seconds, errors included. Injected sources make it testable.

| Order | Kind | When |
| --- | --- | --- |
| 1 | `unknown` | The address is one of Charon's own (`selfhop.LocalAddrs`) |
| 2 | `unknown` | A route table or the interface list could not be read. This also covers `LocalAddrs`, which reports no error itself |
| 3 | `gateway` | A gateway or first address from the helper, or a known NAT address of a container runtime (Docker Desktop, rootless Docker, Podman), kept in one commented list |
| 4 | `proxy` | Anything else |

**Attached** is true only when all of these hold:

- Charon is not on the host network.
- An interface's network contains the peer.
- That interface's driver is `veth`, the normal bridge connection of a container.

Everything else, including an unreadable driver, is not attached. Checked on 2026-12-26 without privileges: the driver reads `veth`, `macvlan`, `ipvlan` or `tun` as expected. `/sys/class/net/<name>/uevent` does not tell macvlan from veth, so it is not used.

### 6.4 API

`GET`, `PUT` and `DELETE /api/v1/security/trusted-proxies` gain two fields. Both are added to `trustedProxyHiddenFields` and are `[]` when empty:

```json
{
  "detected_proxies": [{ "address": "172.18.0.5", "kind": "proxy", "attached": true, "requests": 415, "forwarded_requests": 412, "last_seen": "2026-12-26T10:00:00Z" }],
  "trusted_gateways": ["172.18.0.1"]
}
```

- `detected_proxies` holds at most five entries: attached proxies first, then other proxies, gateways and unknown ones. Within a group the order is by `requests`, highest first, then by address. The counters are the current, possibly halved ones.
- `trusted_gateways` lists the gateways and first addresses from the helper that the list in force covers, leaving out Charon's own addresses. The known NAT addresses are not included, because a wide range would match them on installs that do not use them. If the network state cannot be read, it is `[]`.

`GET /api/v1/security/login-protection`: `ForwardedHeaderObservation` gains `last_peer_kind` on both the `local` and the `public` record. The middleware leaves it empty. `LoginProtectionHandler` fills it through an injected classifier: `proxy`, `gateway` or `unknown` for a private peer, and `""` for loopback, public or no peer.

**Alert.** `TrustedProxyHandler.UntrustedProxyAlertSource()` returns an `alerts.Source` with the key `untrusted_proxy` and severity `warning`. It raises one alert, however many attached proxies are established, and carries no address or count. If the trust list cannot be read, it returns an error, so the service logs it and leaves the alert out.

**Wiring in `routes.go`.** Create the observer and classifier, then the trusted proxy handler, before `alerts.NewService`. Today the handler is created after it, so it moves up. Give the observer to the handler with a setter, like `SetGeoIPService`, and to the log watcher with `RegisterPeerObserver` before `Start`. A handler without an observer answers `[]`.

**Log line.** `logUntrustedForwardedHeaders` no longer says to add `<peer>/32`, because the middleware cannot class the peer. It still names the peer and `CHARON_TRUSTED_PROXIES`: "If this is your reverse proxy, and not a network gateway, list its exact address in CHARON_TRUSTED_PROXIES." The assertions in `auth_rate_limit_test.go` change with it.

No database changes.

### 6.5 Interface

| Kind | Trusted proxies card | Bell |
| --- | --- | --- |
| `proxy`, attached | "Requests arrive through 172.18.0.5, which is not trusted, so Charon shows its address instead of your visitors'." Button **Add to list**, with "Charon will then believe every visitor address that 172.18.0.5 sends. Add it only if it is your proxy." | Warning |
| `proxy`, not attached | As above, plus "Do not add it if it is a router or another device that only passes visitors on." | None |
| `gateway` | "Requests with a forwarded address arrive through 172.17.0.1, a network gateway. Trust it only if your proxy runs on the server itself and visitors cannot reach Charon another way." | None |
| `unknown` | "Requests with a forwarded address arrive through 172.18.0.5. Charon could not tell whether it is a proxy." | None |

- **Gateway caution**, when `trusted_gateways` is not empty: "Your list includes a network gateway (172.18.0.1). Visitors who arrive through it can choose the address Charon records. Keep it only if your proxy runs on the server itself and visitors cannot reach Charon another way."
- **Add to list** appends the address as a new line to the draft and keeps unsaved text. It is `type="button"` and does not submit. It is disabled while a save runs, and when the draft already has the address, with or without `/32` or `/128`. The administrator still presses **Save**, so validation and the lock-out check apply.
- **Save and reset** also invalidate `ACTIVE_ALERTS_QUERY_KEY`, so the bell clears without waiting for its next poll.
- **Bell text** must suit users who cannot change the list: "Charon may be showing a proxy's address instead of your visitors'. An administrator can check this under Security > Trusted proxies." It links to the trusted proxies page and has `showIssueLink: false`.
- **`constants/alerts.ts` and `notificationCenterLocales.test.ts`** change together: `docsLink` is required for every alert, `issueHint` and `issueLink` only when `showIssueLink` is true. Update the comment that says all are required.
- **Login protection card.** Only a private peer of kind `proxy` keeps the suggestion with `/32` or `/128`. A gateway, unknown or loopback peer gets a text without a suggestion, and the public text stays. The text keeps naming `CHARON_TRUSTED_PROXIES`, because this card is about Charon's own port, which the saved list does not govern.
- New text goes into all 28 locales.

### 6.6 Known limits

| Limit | Effect |
| --- | --- |
| A gateway that is not in Charon's routes and is not the first address of its network, for example a custom gateway on a second network | Shown as an attached proxy, with the button and the bell |
| A NAT device, load balancer or container runtime with custom settings | Can also be classed as `proxy` |
| Charon runs without a container, or on a network without `veth` | No bell alert. The card still works |
| A container gets a new address, or its old one goes to another container | The saved entry no longer names the proxy. The docs link to [Keep the Address from Changing](../../configuration/trusted-proxies.md#keep-the-address-from-changing) |
| The proxy also sends health checks or other requests without the header | On a quiet site they can lower the share, so the proxy is not shown |
| Charon restarts | Counting starts again |

The text beside the button and the administrator's decision cover the first two.

### 6.7 Tests

| Area | Cases |
| --- | --- |
| Observer | Threshold and share; halving keeps the share; cap and replacement; an established record is never replaced; trusted peers hold no slot; a peer that stops being trusted is counted afresh; expiry with the injected clock; blank and repeated headers; mapped and zoned addresses; loopback and public peers dropped; concurrent use with `-race` |
| Log watcher | One decode per line; observer called for each parsed line; unregistered observer; the JSON of `SecurityLogEntry` is unchanged |
| Network helper | IPv4 and IPv6 tables; non-default gateways; several networks; `/31`, `/32`, `/127`, `/128`; missing `ipv6_route` with and without IPv6; unreadable sources; `HostSideAddrs` and automatic bind unchanged |
| Classifier | Order of the rules; own address on each interface; known NAT addresses; host network; `macvlan`, `ipvlan`, `tun` and unreadable drivers are not attached; cache expiry |
| Handlers | Both fields for administrators and `[]` when empty; absent for other users on `GET`; order and cap of five; `trusted_gateways` with a range and an exact entry; `last_peer_kind` for private, loopback, public and no peer |
| Alert | Attached proxy only; one alert for several; no address in the JSON; an unreadable trust list returns an error |
| Vitest | Four card states and the caution; **Add to list** appends, keeps unsaved text, does not submit, is disabled when present; alerts invalidated on save and reset; login card per kind; locale test |
| Playwright | `tests/security/trusted-proxies.spec.ts` (`--project=security-tests`), with a mocked reply: the notice appears, and **Add to list** fills the box without a `PUT`. Add `last_peer_kind` to the stubs in `tests/core/auth-rate-limit.spec.ts` (`--project=firefox`) |

### 6.8 Risks

| Risk | Handling |
| --- | --- |
| An address that is not the user's proxy is offered | Private peers only, gateways and Charon's own addresses never offered, the consequence stands beside the button, and an administrator must save |
| Moving the network code changes a forward-target check or a bind address | Results pinned by tests in commit 2, which has no behaviour change |
| Extra work per log line | One decode as today, then a short in-memory update |
| An administrator chooses not to trust a proxy | The warning stays. A dismiss option can follow if people ask |

### 6.9 Commit Slicing Strategy (PR 3)

One PR. Each commit passes its own gate.

| # | Commit | Files | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `test: add specs for the untrusted proxy notice` | `trusted-proxies.spec.ts`, as `test.fixme` | none | Playwright lists them |
| 2 | `refactor: share the network lookup helpers` | `network/host_networks.go`, `orthrus/bind.go`, tests | none | Go tests of `network`, `orthrus` and `services`; `make lint-fast` |
| 3 | `feat: recognise a proxy that is not trusted` | `proxy_observer.go`, `proxy_peer.go`, `log_watcher.go`, tests | 2 | Scoped Go tests with `-race`; `make lint-fast` |
| 4 | `feat: report an untrusted proxy to administrators` | `security_trust_handler.go`, `login_protection_handler.go`, `auth_rate_limit.go`, `alerts.go`, `routes.go`, tests | 3 | Go tests of `handlers`, `middleware`, `alerts` and `routes`; `make lint-fast` |
| 5 | `feat: show administrators which proxy to trust` | Both cards, `useSecurity.ts`, `api/security.ts`, `constants/alerts.ts`, 28 locales, tests; stubs in `auth-rate-limit.spec.ts`; enable the specs of commit 1 | 4 | Scoped Vitest, type check, targeted E2E |
| 6 | `docs: describe the untrusted proxy notice` | `trusted-proxies.md`, `login-protection.md`, `docs/api.md`, `docs/features.md`, `ARCHITECTURE.md` | 5 | Strict docs build |

Then `make lint-backend`, and after it the Definition of Done by QA, including `scripts/local-patch-report.sh` and local CodeQL and Trivy scans. Run `make lint-backend` again after any edit made during QA. The GORM scan is needed only if a file under `backend/internal/models/` changes; none is planned.

**Wording.** User docs, the PR description and the release text say what the notice means and what to do. They do not give the thresholds or describe how an address comes to be offered. No commit uses the `(security)` scope.

**Rollback.** Revert the PR; nothing is stored.

---

## 7. Priorities & Ordering

| Order | Item | Severity | Why here |
| --- | --- | --- | --- |
| 1 | #2456, PR 1 | Critical, user-submitted | Merged as #2468. The wrong address feeds access lists, rate limits, bans and logs. The user also asked for it first |
| 2 | #2455, PR 2 | High, user-submitted | Merged as #2470. Entries missed while it is frozen are lost for good |
| 3 | #2459 (uploaded certificate overwritten) | High, own finding | Fix merged as #2467. Data loss, already filed, its own PR |
| 4 | PR 3, detection | Follow-up to #2456 | Next. Everything ranked above it is merged |

PR 3 starts now. #2464 follows it as its own change.

**Other findings**

| Finding | Severity | Action |
| --- | --- | --- |
| Country-list hosts pass a shortened forwarded chain to apps (3.5) | Low | Not part of PR 3. Tracked by #2464 |
| The login protection card should class an address before suggesting it | Low | Part of PR 3 (R6) |
| #2138, watcher ignores the shutdown context | Low | Closed by PR 2 (#2470) |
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
- [ ] A gateway, an unknown address or one of Charon's own addresses never gets a button, a bell alert or a suggestion to add it. A proxy that is not attached gets no bell alert.
- [ ] Non-administrators never receive `detected_proxies` or `trusted_gateways`, and the alert contains no address. `SecurityLogEntry` has no new field.
- [ ] A trusted gateway gives administrators a caution.
- [ ] The login protection card and the log line suggest no exact entry for a peer that is not classed as a proxy.
- [ ] Forward-target checks and the automatic bind address give the same results as before.
- [ ] User docs and the PR description contain no thresholds.
- [ ] All 28 locales have the new text.

**All**

- [ ] The Definition of Done in `CLAUDE.md` passes, including 85% coverage, the local patch report and `make lint-backend`. CodeQL and Trivy run in CI for PRs 1 and 2, and also locally for PR 3.
- [ ] The release PR lists `a00fbc83b`, `aefa47253` and `59893d111`.
