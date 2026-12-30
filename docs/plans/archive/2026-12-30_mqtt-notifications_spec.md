# MQTT notifications

Follow-up to PR #2576. One feature, one PR into `development`. The design was agreed with the maintainer on
2026-12-29.

## Goal

An admin can add an MQTT broker as a notification provider, held to the same address rules as every other
self-hosted type. Hermes moves to v0.17.1, its Matrix encryption module to v0.1.11, and
`github.com/styxworks/hermes/providers/mqtt` v0.1.1 is added.

Not included: receiving messages, client certificates, MQTT 5, Home Assistant discovery.

## Design

- **Catalogue:** MQTT is a generated type and starts switched off. Hermes calls it a *direct* connection, because it
  opens its own instead of using the HTTP transport. Charon offers a direct type only if it is listed in
  `directProviders`, so a later one stays hidden until it is reviewed.
- **Address policy:** `mqtts` and `wss` are treated as `https`, `mqtt` and `ws` as `http`, with the same host and
  port. The existing checks then apply unchanged on save, on test and on every send. A guarded dialer repeats them on
  the literal address, so a changed DNS answer gains nothing. Plaintext reaches only private addresses, and only with
  "Private network servers" on.
- **Safe default:** a sender built without the guarded dialer can check its settings but never connects.
- **Credentials:** another broker or CA certificate requires the password again. Another topic does not.
- **Preview:** the webhook sender renders the same JSON from the same template, so no broker is involved. A test
  compares it with what a broker receives.
- **Form:** the server names the URL schemes of an address setting (`schemes`), and the form checks them.

## Commit slicing

1. Backend: modules, catalogue, guarded dialer, test answers, tests.
2. Frontend: address schemes, translations, tests, browser test.
3. Docs, Renovate grouping, this spec.

## Priorities and ordering

No open finding blocks this work. PRs #2562 and #2579 (Hermes updates by Renovate) are covered by it.

## Validation

The touched packages run locally. The full suites, coverage, security scans and browser tests run in CI, as the
maintainer asked. Sends were also tried against a real Mosquitto broker: plain and TLS connections, WebSocket, both
quality of service levels, an untrusted certificate and a wrong password all behaved as designed. Mosquitto confirms
a message that its access rules then drop, so a test cannot detect that; the user documentation says so.
