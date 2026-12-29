# Optional Matrix end-to-end encryption for notifications (experimental)

Status: approved 2026-12-29. Branch: `feature/matrix-e2ee`. One feature, one PR into `development`.

## 1. Introduction

Charon can post alerts to a Matrix room, but only as plain text. Hermes publishes an optional module,
`github.com/styxworks/hermes/providers/matrix/e2ee` (v0.1.9, cgo-free, requires hermes v0.16.0, which
Charon already uses). This plan lets an admin turn encryption on for a Matrix provider. It is marked
**Experimental**, as Hermes marks it.

### Goals

- An admin can turn on encryption per Matrix provider and set it up from the UI.
- Unencrypted Matrix providers behave exactly as today.
- An encrypted provider never sends alert content in plain text unless the admin explicitly chose that.
- Every alert that could not be encrypted stays readable inside Charon, within the limits of 4.6.
- The recovery key is used once and never stored, logged or returned.

### Non-goals

- MQTT (a later, separate feature).
- Receiving or decrypting Matrix messages, `/sync`, key requests, device verification UI.
- Creating Matrix accounts, logging in with a password, refreshing tokens, creating cross-signing keys.
- Encryption for any other provider type.
- A general "delivery failed" history for all providers (listed under findings).

## 2. Research findings

### Hermes module (tag `providers/matrix/e2ee/v0.1.9`)

- `e2ee.New(Config{Wrapper, Store, PickleKey, OnSkipped, AllowedUsers})` makes no request. Config is fixed
  for the life of the `Encryptor`.
- `Setup(ctx, {HomeserverURL, AccessToken, RecoveryKey})`, `Encrypt(ctx, matrix.EncryptRequest)`,
  `ResetUser(ctx, userID)`. All calls on one `Encryptor` run one at a time.
- `Store` is `Load() (state, revision, err)` and `Save(state, revision)`, which is a compare-and-swap that
  returns `e2ee.ErrConflict`.
- The state is sealed with the pickle key. It holds the device's Olm account and the trust pins. It holds
  **no** Olm or Megolm session. Sessions live only in memory.
- Each operation gets its own HTTP client from `Wrapper.HTTPClient`, so the wrapper's `ClientFactory` is
  called per operation and its `URLValidator` per request.
- `matrix.Client.Send` calls `Encrypt` **before** the only post. If `Encrypt` returns an error, nothing was
  posted. It never falls back to plain text itself.
- mautrix errors are not wrapped, so a transport refusal inside `Setup` or `Encrypt` surfaces only as
  `e2ee: <step> failed: ...`. Charon must run its private-destination diagnosis before calling.
- A token from another device, or a lost state, gives `ErrDeviceMismatch`. Recovery needs a new token and
  an emptied store, which drops every pin.

### Charon

| Area | Fact that shapes the design |
| --- | --- |
| `services/notification_provider_catalog.go` | Hides `encrypt` (`Needs: "encryptor"`) and `encryptor` (host-provided). This plan leaves the catalogue unchanged. |
| `services/notification_provider_settings.go` | `readProviderSettings` rejects an unknown `SettingsVersion`. Older releases therefore send nothing for a version they do not know. |
| `services/notify_provider_adapter.go` | `buildNotifySender(provider, wrapper)` is used by dispatch, test, save checks and preview. |
| `services/notification_service.go` | `wrapperFor` builds a wrapper per dispatch from the current address policy. `SendExternal` gives each send 60 s (`notificationSendTimeout`). |
| `services/notify_preview.go` | `previewProviderFor` resets `SettingsVersion` to 0 and uses a capturing transport. |
| `crypto/stores.go` | `EncryptedStores` drives rotation, status and the backup key requirement. Rows are addressed by an `id` column. |
| `api/routes/routes.go` | Restore fix-ups run after a live restore; a live restore replaces table contents, and empties tables the backup lacks. |
| `services/notification_service.go` `Create` | In-app notifications (bell). `SendExternal` does **not** create one. |

**Verified: most alerts are not recorded in Charon today.** Only uptime events, certificate expiry and
provider test failures call `Create` (`uptime_service.go:859,1103,1156`, `certificate_service.go`,
`notification_provider_handler.go:701`). Proxy host, domain, remote server and security events go only to
`SendExternal`, and a failed send is only logged (`notify_template_guard.go:88-104`). A notice that says
"Open Charon to read it" is false unless this plan records the alert itself (section 4.6).

**Measured dependency impact** (scratch copy of `backend/`, `go get` v0.1.9, stripped `-trimpath` build with
the module linked): binary 58,804,216 to 62,434,232 bytes (+3.6 MB, about 6%). `govulncheck` (latest) on that
build: no vulnerabilities found.

## 3. Approaches

| | Approach | Pros | Cons |
| --- | --- | --- | --- |
| 1 | Offer Hermes' `encrypt` setting in the generated form (catalogue allows `Needs: "encryptor"` for Matrix) | Least UI code | Setup, status and failure mode still need their own UI. A settings replace that omits `encrypt` silently turns it off. Older Charon drops the unknown setting and **sends plain text** after a downgrade. |
| 2 | **Recommended.** A provider-level `encryption` object with its own storage, a setup panel in the Matrix form, and `SettingsVersion = 2` as the "encrypted" marker | One explicit switch; omitted means "keep". A downgrade sends nothing. Catalogue and generated form unchanged. | A small Matrix-specific path in save, send and UI. |
| 3 | A separate provider type `matrix_e2ee` with a dedicated screen | Fully isolated | Duplicates the Matrix form, settings and send path. Turning encryption on means recreating the provider. |

Recommendation: **2**. It is the only one that fails closed on downgrade and on a stale client.

## 4. Technical specification

### 4.1 Requirements (EARS)

- WHEN an admin saves a Matrix provider with `encryption.enabled = true`, THE SYSTEM SHALL store the provider
  as encrypted before any send can use it.
- WHILE a provider is encrypted, THE SYSTEM SHALL post alert content only as `m.room.encrypted`, except as
  set by its failure mode `plain`.
- IF encryption of an alert fails, THEN THE SYSTEM SHALL record the alert in Charon and apply the failure mode.
- IF posting fails or its outcome is unknown, THEN THE SYSTEM SHALL NOT send anything else.
- WHEN a request omits `encryption`, THE SYSTEM SHALL keep the stored encryption settings.
- THE SYSTEM SHALL NOT store, log or return a recovery key.

### 4.2 Data model

New model `backend/internal/models/matrix_e2ee_state.go`, table `matrix_e2ee_states`, added to
`schemaModels()` in `api/routes/migrate.go` after `NotificationProvider`.

| Column | Type | Notes |
| --- | --- | --- |
| `id` | TEXT PK | The notification provider's UUID. One row per provider. |
| `generation` | TEXT not null | New UUID on create, on "start over", and when the token, homeserver or on/off switch changes. Guards against writes and `setup_at` stamps from before the change. |
| `pickle_key_enc` | TEXT not null | 32 random bytes (`crypto/rand`), sealed by `VersionedCipher`. |
| `pickle_key_version` | INTEGER not null | Key version tag. |
| `state` | BLOB | Opaque, already sealed by the module with the pickle key. NULL until saved. |
| `revision` | INTEGER not null default 0 | Compare-and-swap counter. |
| `allowed_users` | TEXT | JSON array of Matrix user IDs. |
| `on_failure` | TEXT | `skip`, `notice` or `plain`. Empty or unknown is read as `skip`. |
| `setup_at` | DATETIME null | Set after a successful `Setup` with `WHERE id = ? AND generation = ?`. Cleared by "start over", by turning encryption off, and by a token or homeserver change. |
| `created_at`, `updated_at` | DATETIME | |

All fields that are never exposed directly carry `json:"-"`; API views are separate structs.

`NotificationProvider` changes: constant `encryptedSettingsVersion = 2` ("sealed form, encrypted"), and a
transient `Encryption *EncryptionRequest` (`gorm:"-" json:"-"`). No new column.

Rules for version 2:

- `readProviderSettings` reads 2 the same way as 1.
- **The version is always passed in, never read from the request model.** Today
  `prepareGeneratedSave` hands `storeProviderSettings` the request-built provider (version 0) and
  `sealSettingsIntoColumns` writes 1 unconditionally (`notification_provider_settings.go:230`), so any settings
  edit would turn encryption off. Add a `version int` parameter to both functions. On save the value is:
  2 if the type is Matrix and (`encryption.enabled` is true, or `encryption` is omitted and
  `existing.SettingsVersion == 2`); otherwise 1. The settings migration
  (`notification_provider_settings_migrate.go`) passes 2 for a row that is already 2, otherwise 1.
- A toggle counts as a settings change, so it forces a reseal of the merged settings, and is refused while a
  saved secret cannot be read (existing message).
- Any save of an encrypted provider that reseals settings needs an encryption key
  (`E2EE_NO_ENCRYPTION_KEY`), so secrets of an encrypted provider are never written in clear.
- `writeProviderUpdate` already compares `settings_version`, so a concurrent toggle yields `PROVIDER_CHANGED`.
- Older releases read 2 as unknown and send nothing (section 4.10).

**One transaction.** The provider row and the state row are written together. `UpdateProviderContext` wraps both
in `s.DB.Transaction`, and `writeProviderUpdate` takes that `tx` instead of using `s.DB`. The provider update
runs first; `ErrProviderChanged` rolls back and leaves the state row untouched. Create inserts the state row
inside the existing `CreateKeepingSent` transaction. The database has **one connection**, so sealing
(including a new pickle key), template checks and rendering, and the comparison of old and new token and
homeserver (opened values, not ciphertext; unreadable old values count as changed) happen before the
transaction, and everything inside it uses `tx`.

**What an edit writes to the state row:**

- An edit of encryption fields updates only the columns the request sent (`allowed_users`, `on_failure`),
  never a value read earlier. It does not touch `state`, `revision`, the pickle key, `generation` or
  `setup_at`.
- A token, homeserver or on/off change also assigns a new `generation` and clears `setup_at`. It keeps
  `state`, `revision` and the pickle key, so the device and pins survive.
- "Start over" assigns a new `generation` and a new pickle key, empties `state`, resets `revision` to 0 and
  clears `setup_at`.

`Notification` (in-app) gains two fields. Both need the database default, so `AutoMigrate` fills existing rows
instead of leaving them NULL, which the non-admin filter would hide:

```go
AdminOnly bool   `gorm:"not null;default:false" json:"-"`
Kind      string `gorm:"not null;default:'';index" json:"-"` // "encryption_failure" for the records in 4.6
```

### 4.3 Store, key sealing, rotation, deletion

`services/matrix_e2ee_store.go`: one `Store` value per `Encryptor`, bound to `(providerID, generation)`.

- `Load`: select by `id`. No row, or another `generation`, returns an error wrapping `e2ee.ErrConflict`
  (never "nothing saved"). Empty state with revision 0 returns `nil, 0, nil`.
- `Save`: one statement,
  `UPDATE ... SET state = ?, revision = ?+1, updated_at = ? WHERE id = ? AND generation = ? AND revision = ?`.
  `RowsAffected == 0` returns `e2ee.ErrConflict`. It never inserts, so a deleted provider cannot be
  recreated by an in-flight call, and an `Encryptor` of an old generation gets `ErrConflict`.
- The module restarts a call on `ErrConflict`. Because `Load` returns it too, the restarts end with
  `ErrConflict` (the admin sees `E2EE_CONFLICT`, "Try again"), not with an unrelated load error.
- Never call `Setup`, `Encrypt` or `ResetUser` inside a database transaction (the pool has one connection).

Sealing and rotation:

- Add to `crypto.EncryptedStores`:
  `{Name: "matrix_e2ee_keys", Table: "matrix_e2ee_states", CipherColumn: "pickle_key_enc", VersionColumn: "pickle_key_version"}`.
  Rotation rewrites only those two columns, so it cannot collide with the state revision. The state itself is
  not rewritten: the pickle key does not change.
- The registry also makes backups report that the encryption key is required. Add the label in
  `frontend/src/pages/EncryptionManagement.tsx`.
- **No encryption key configured:** turning encryption on is refused (`E2EE_NO_ENCRYPTION_KEY`). A pickle key
  stored in clear beside the state would protect nothing.
- **Key removed or wrong later:** the access token itself cannot be opened, so **nothing is sent in any failure
  mode**, including `notice` and `plain`. Each alert is recorded in Charon (4.5). This is not an encryption
  failure with a fallback. If only the pickle key cannot be opened while the token can, it is an encryption
  failure and the mode applies.

Deletion: `DeleteProvider` deletes the state row and the provider in one transaction, then evicts the cache.
Turning encryption off keeps the row, so turning it back on keeps the device and pins. Charon does not log the
Matrix device out; the docs say to remove it in Element.

### 4.4 Encryptor lifecycle

`services/matrix_e2ee_manager.go`, owned by `NotificationService`:

```go
func (m *matrixE2EEManager) encryptorFor(p models.NotificationProvider) (*e2ee.Encryptor, error)
func (m *matrixE2EEManager) evict(providerID string)
func (m *matrixE2EEManager) reset() // after a restore
```

- Map `providerID -> {encryptor, fingerprint, health}` under a mutex. Database reads and decryption happen
  outside the lock; insert-if-absent under it.
- Fingerprint: SHA-256 of generation, allowed users, `base_url` and access token. A different fingerprint
  discards the entry and builds a new one. This covers token, homeserver, allowed users and restored values
  without a hook in every writer.
- One `Encryptor` per provider, reused across sends. After a changed token for the same device, sending keeps working but
  setup must be confirmed again (4.6); a token of another device yields `ErrDeviceMismatch`.
- Two providers cannot share one access token when encrypted (one device, one state). The second setup
  returns `ErrDeviceMismatch`; its message says each encrypted provider needs its own token.
- Evict on delete and on "start over"; `reset()` as a restore fix-up.

**Queued sends.** The module serializes calls with its own lock, so a send already queued on an evicted
`Encryptor` would still run with the old allowed list. Charon therefore queues sends itself: each entry has a
one-slot, context-aware gate. After taking the gate and before calling `Encrypt`, the observed encryptor reads
the state row and then the provider row again and recomputes the fingerprint. If that read fails, the provider
is gone or no longer encrypted, or the fingerprint differs, it sends nothing and uses no fallback; the alert is
recorded with the reason "Settings changed while this alert was waiting" (or "could not be checked" for a failed
read). The same check runs again when `Encrypt` fails, before any fallback. The next alert uses the new settings, so a removed
reader gets no key for it (a new `Encryptor` has no room key to reuse).

Remaining window: a send that has already passed the check (inside `Encrypt` or posting) when the change is
saved can still reach a removed reader. It ends within the 60 s dispatch deadline. State this in the docs.

**Live address policy.** The module keeps one `Wrapper`, while Charon builds one per dispatch. Give the module
a wrapper whose factory and validator look the policy up at call time:

```go
transport.WithClientFactory(func(allow bool, redirects int) *http.Client {
    return notifyClientFactoryFor(s.addressPolicyFor("matrix"), s.reservedGuard.Check, matrixE2EETimeout)(allow, redirects)
}),
transport.WithURLValidator(func(raw string, _ bool) (string, error) {
    return validateNotifyDestination(raw, s.addressPolicyFor("matrix"))
}),
```

plus the same `WithAllowHTTP` and `WithMaxRedirects` as `newNotifyTransportWrapper`. Turning the private
destination switch off refuses the next request. The reserved-port guard applies to every dial. The test seam
`s.notifyWrapper` still wins. The post itself keeps using `wrapperFor("matrix")`.

### 4.5 Send path

```text
SendExternal -> dispatchViaNotify
  provider version 2?
    no  -> today's path, unchanged
    yes -> observed encryptor (records whether Encrypt returned an error, collects skips through ctx)
           config["encrypt"]=true, config["encryptor"]=observed
           Send
             ok                    -> health: ready (or needs attention if recipients were skipped)
             Encrypt returned error -> settings changed or unreadable? record, post nothing
                                       otherwise encryption failure -> 4.6
             any other error        -> post or render failure: log as today, no fallback
```

- `buildNotifySender` gains a variadic option for the encryptor. **Without it, a version-2 row gets a
  refusing encryptor** that returns `e2ee.ErrNotSetUp`, so a new caller cannot send plain text by accident.
- If the real encryptor cannot be built because the pickle key or state cannot be opened, pass a refusing
  encryptor that returns that error, so it is treated as an encryption failure. A missing state row sends
  nothing and is recorded.
- **Failures before a sender exists.** `dispatchViaNotify` returns early (`notification_service.go:419-429`)
  when the credential cannot be opened or `buildNotifySender` fails, so a missing or wrong Charon key would
  leave no trace. For a version-2 row both returns also create the in-app record of 4.6 with a fixed reason.
  Nothing is sent, in any mode. Version 0 and 1 rows behave as today.
- Preview: `previewProviderFor` already resets the version, so it renders the plain inner content with no
  network, no state access and no encryptor. Add a test that pins this. `checkSettingsOffline` sends nothing
  and uses the refusing default.

### 4.6 "If a message can't be encrypted" (decided, see section 9)

Per-provider `on_failure`:

| Value | UI label | Behavior |
| --- | --- | --- |
| `skip` (A) | Don't send | Nothing is posted. Record in Charon. |
| `notice` (B, recommended default) | Send a short notice without details | Post one fixed plain message. Record in Charon. |
| `plain` (C) | Send the whole alert without encryption | Post the full alert in plain text. Record in Charon. Never the default; needs an extra confirmation. |

**What counts as an encryption failure:** `Encrypt` returned an error. This is definite: nothing was posted.
It includes `ErrNotSetUp`, `ErrCrossSigningMissing`, `ErrRoomNotEncrypted`, `ErrNoRecipients`,
`ErrDeviceMismatch`, `ErrConflict`, an unreadable state or pickle key, a failed request made while
encrypting, and a recovered panic. The one exception: if the settings changed meanwhile (4.4), nothing is posted.

**What never triggers a fallback:**

- An error from the post itself (including timeouts and 5xx), because the message may have arrived.
- A cancelled or expired send context (`ctx.Err() != nil`), for example shutdown or a long queue. The alert
  is still recorded.
- Render or template errors, and an invalid result from the encryptor. They are not errors returned by
  `Encrypt`, so they are logged as today.
- A successful send where only some recipients were skipped.

**Limits of a fallback:** if the homeserver is down or rejects the token, the fallback fails too. Charon still
attempts it once (it cannot reliably tell these apart), logs the result and marks the record "nothing reached
the room".

**Read at failure time.** `on_failure` and `setup_at` are read from the database when the failure happens, not
from a cached entry. A read error or a missing row means `skip`.

**Special cases:**

- Setup not confirmed (`setup_at` empty): the chosen mode applies, except that `plain` behaves as `notice`, so a
  half-finished or outdated setup cannot leak content. After a token or homeserver change, or turning
  encryption back on, the admin presses "Set up" again. With an unchanged device no recovery key is needed: the
  module's `Setup` without a key only checks that the earlier setup still holds.
- `ErrRoomNotEncrypted`: the mode applies like any other failure. There is no automatic plain send: the
  homeserver supplies the room's encryption setting.

**Trust trade-off (state it in the UI and docs):** the homeserver can cause encryption failures. With `plain`
it can therefore make Charon send plain text, readable by the server and by every room member, including
people not in the allowed list. With `notice` it learns only that an alert exists.

**The fallback messages:**

- `notice` posts exactly body `Charon has a new alert that could not be encrypted. Open Charon to read it.`
  with no title, no formatted body, no event type, no data. Build it from a copy with encryption cleared,
  `Template = "minimal"`, `Config = ""`, and a fixed `notify.Message`. The user's template is not used. Only
  the message type setting is kept.
- `plain` uses a copy with encryption cleared and the provider's own template and original message.
- One helper, `unencryptedCopy`, is the only code that clears the marker (also used by preview).
- Each fallback is attempted once per alert, within the same send context.

**Recording (all modes).** For every encryption failure, including one cut short by cancellation or a
deadline, and every alert not sent for the reasons in 4.4 and 4.5, create an in-app notification. It is written
after any fallback attempt, so it can say what was sent, and does not use the send deadline. The insert and the
prune run in one transaction through `tx` (`tx.Create`, never `s.Create`, which would wait for the only
connection):

- Type `warning`; title `Alert not encrypted: <provider name>`; message: alert title, alert body, the fixed
  reason text, and what was sent (nothing, a notice, or the plain alert).
- `AdminOnly = true` for `security_*` events, because their text holds client addresses. The list,
  mark-read and mark-all-read handlers filter admin-only rows for non-admins.
- Limits: at most 60 new records per provider per hour (`ratelimit.WarnBudget`), then one "N more alerts could
  not be encrypted" record. After each insert, keep the newest **200** `encryption_failure` records, read or
  unread: `DELETE ... WHERE kind = 'encryption_failure' AND id NOT IN (SELECT id ... WHERE kind =
  'encryption_failure' ORDER BY created_at DESC LIMIT 200)`. The cap is **total across providers**, so one noisy
  provider can evict other providers' records. Older or dropped details are not kept, and the docs say so.
- `notice` posts at most once per 5 minutes per provider. `plain` sends each alert (they are the alerts).
  Server log warnings are rate limited.
- `NotificationCenter.tsx` shows the message with `whitespace-pre-line`.

**Test send:** always reports the encryption failure to the admin with its code and message, adding
"A short notice was sent instead" or "The test message was sent without encryption" when a fallback was
delivered. It bypasses the notice rate limit. The existing "Test Failed" record covers the in-app record.

### 4.7 Skipped recipients

- `OnSkipped` appends to a collector carried in the send context. It takes a short mutex, does no I/O and no
  logging.
- After the send, the provider's health keeps the last send's list (first 50, plus a total). In memory only;
  the next send refills it after a restart.
- One log line when the set changes, with counts by reason and no user or device IDs.
- Shown to admins in the panel with plain explanations; "Trust again" for "identity changed" and
  "device key changed".

### 4.8 API contracts

All under `/api/v1/notifications/providers`, all admin only, small JSON body limit.

**Create / update** (existing endpoints), Matrix only:

```json
"encryption": { "enabled": true, "allowed_users": ["@alice:example.org"], "on_failure": "plain",
                "acknowledge_plaintext": true }
```

- The whole object omitted: keep what is stored (create: not encrypted). Another provider type: 400 on field
  `encryption`.
- `enabled` is a `*bool`. An object without it is a 400; it never means "off".
- On update, an omitted `allowed_users` or `on_failure` keeps the stored value. With `enabled: false` both are
  ignored and the stored values are kept.
- When enabled, the resulting `allowed_users` needs 1 to 100 unique IDs of the form `@name:server`, each at most
  255 bytes. A sent empty list is a 400.
- On first enable, an omitted `on_failure` stores the recommended default (decision D1); an unknown
  value is a 400.
- `acknowledge_plaintext: true` is required whenever the save would leave the provider encrypted with `plain`
  and the stored row is not already so (switching to `plain`, or enabling with it, including a kept value).
  Otherwise 400 on field `encryption.acknowledge_plaintext`. It is not stored; the change is audited.
- Enabling requires an encryption key.

**Provider responses** add, for Matrix (redacted for non-admins via `notificationProviderRedactedFields`):

```json
"encryption": { "enabled": true, "allowed_users": ["@alice:example.org"], "on_failure": "notice" }
```

**GET `/:id/encryption`**

```json
{ "enabled": true, "status": "needs_attention", "setup_at": "2026-01-01T00:00:00Z",
  "last_error": { "code": "E2EE_NO_RECIPIENTS", "message": "...", "at": "..." },
  "skipped": [ { "user_id": "@bob:example.org", "device_id": "ABC", "reason": "unverified" } ],
  "skipped_total": 1 }
```

`status` is `off`, `not_set_up` (`setup_at` empty), `ready` or `needs_attention`.

**POST `/:id/encryption/setup`** `{ "recovery_key": "...", "start_over": false }` returns the view above.

- `recovery_key` is optional, at most 256 characters. Without it, `Setup` only checks an earlier setup and, on
  success, sets `setup_at`; if there is none to check, the answer is `E2EE_RECOVERY_KEY_REQUIRED`.
- `start_over: true` requires `recovery_key` (400 before anything is changed).
- Order: admin check, provider exists, is Matrix, type switched on, encryption enabled, private destination
  diagnosis on `base_url`, then `Setup`.
- `start_over: true`: apply the "start over" write of 4.2 (pickle key sealed before the transaction); evict;
  then `Setup`. This follows the module's procedure and drops every pin. A wrong recovery
  key afterwards is harmless: retry with the right one.
- Read the state row (its `generation`) **before** the provider row (token, homeserver), so a change between the
  two reads leaves an old `generation`. If the `setup_at` update matches no row, the settings changed meanwhile:
  answer `E2EE_CONFLICT`.
- Runs on a context detached from the request but bound to the service lifetime, limited to 60 s.
- The handler recovers a panic around `Setup` itself, answers `E2EE_FAILED` and does not log the panic value.

**POST `/:id/encryption/reset-user`** `{ "user_id": "@bob:example.org" }`. The ID must be in the allowed list.
Calls `ResetUser` with the same detached context and 60 s limit, returns the view.

**Route classification** (`api/middleware/credential_routes.go`): both POSTs `CredentialSessionOnly`; the GET
`CredentialAPIKeyOK` (read-only, no credential or secret; the admin check still applies). Both POSTs use
`LimitSmallJSONBody()` and are added to `bodyLimitedRoutes` in
`api/routes/request_body_limit_routes_test.go`.

**Errors** (`respondSanitizedProviderError`; also used by the test endpoint, checked before the generic
branches in `classifyProviderTestFailure`; match with `errors.Is`):

| Code | HTTP | Cause | Message to the admin |
| --- | --- | --- | --- |
| `E2EE_NOT_SET_UP` | 400 | `ErrNotSetUp` | Encryption is not set up yet, or the bot account's security keys changed. Run setup with the recovery key. |
| `E2EE_CROSS_SIGNING_MISSING` | 400 | `ErrCrossSigningMissing` | The bot account has no recovery key yet. Sign in as the bot in Element and create one. |
| `E2EE_RECOVERY_KEY_REQUIRED` | 400 | `ErrRecoveryKeyRequired` | Enter the recovery key. |
| `E2EE_RECOVERY_KEY_MISMATCH` | 400 | `ErrRecoveryKeyMismatch` | That recovery key does not belong to this account. |
| `E2EE_ROOM_NOT_ENCRYPTED` | 400 | `ErrRoomNotEncrypted` | Encryption is not turned on in this room. Turn it on in Element, or turn it off here. |
| `E2EE_NO_RECIPIENTS` | 400 | `ErrNoRecipients` | Nobody could read this message. Check the allowed users and that they have verified their devices. |
| `E2EE_DEVICE_MISMATCH` | 409 | `ErrDeviceMismatch` | This access token belongs to a different device than the one set up. Get a new token for the bot (one per encrypted provider), save it, then choose Start over. |
| `E2EE_CONFLICT` | 409 | `ErrConflict` | Something else changed the encryption data. Try again. |
| `E2EE_STATE_UNREADABLE` | 409 | Pickle key or state cannot be opened | The stored encryption data cannot be opened. Check Charon's encryption key, or start over. |
| `E2EE_NO_ENCRYPTION_KEY` | 409 | No key configured | Set Charon's encryption key before turning this on. |
| `E2EE_TOKEN_REJECTED` | 400 | Text holds `M_UNKNOWN_TOKEN` or `status 401` | The server rejected the access token. |
| `E2EE_TIMEOUT` | 400 | Context deadline | The server took too long. Try again. |
| `E2EE_FAILED` | 400 | Anything else | Could not talk to the server. Check the address and try again. |
| `PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED` | 400 | Diagnosis | Existing message. |

Messages are fixed text; no server text, token or key is echoed.

**Audit** (`logNotificationAudit`): `notifications_matrix_encryption` (enabled, mode), `..._setup`
(success or error code, start over), `..._reset_user` (user ID). Provider ID in each. Never the recovery key.

### 4.9 Timeouts

| What | Today | Encrypted |
| --- | --- | --- |
| Per homeserver request | 10 s, 3 attempts (post) | Encryption requests: 15 s (`matrixE2EETimeout`; mautrix retries twice). Post: unchanged. |
| Whole dispatch | 60 s | 60 s, unchanged. A send makes about 6 to 8 requests; the first after a restart also claims keys and shares the room key. Queued sends spend their budget waiting; an expired one is recorded, not retried. |
| Setup | none | 60 s overall (about 12 to 15 requests). |
| Reset user | none | 60 s. |
| Test send | no deadline | 60 s, bound to the service lifetime. |
| Frontend axios | 30 s | 75 s for setup, reset-user and test. |

### 4.10 Backup and restore

- The state holds no session, so restoring an older copy cannot reuse an encryption session.
- It does roll back pins: users seen since the backup are trusted on first use again, and a "Trust again"
  done after the backup must be repeated. It also restores the old allowed users and failure mode.
- If the restored token's device no longer exists, setup is needed with a new token and "Start over".
- A backup made before this feature has different `notifications` columns, so its restore finishes after a
  restart, where `AutoMigrate` adds the new columns with their defaults and creates the empty table.
- A version-2 provider without a state row sends nothing, in any mode, and each alert is recorded.
- Charon keeps the restored state (forcing a new setup would drop all pins, which is worse). The restore
  fix-up `matrix_e2ee_cache` calls `reset()` to drop in-memory sessions. A restart-required restore restarts
  the process anyway.
- The backup needs the same `CHARON_ENCRYPTION_KEY` to be usable.

**Downgrade** (user docs and release notes):

- An older release can only **delete** an encrypted provider. It cannot edit or disable it (every update reads
  the settings first and rejects version 2), and it sends nothing for it.
- An older release ignores `AdminOnly`, so **records of security alerts become visible to non-admins**. Delete
  or clear those records before downgrading.

### 4.11 Dependencies, licenses, updates, scanning

- `go get github.com/styxworks/hermes/providers/matrix/e2ee@v0.1.9`. New modules: mautrix v0.34.0,
  go.mau.fi/util v0.12.0, zerolog, tidwall gjson/match/pretty/sjson, petermattis/goid,
  filippo.io/edwards25519, go-colorable, x/exp.
- **MPL-2.0** (mautrix, go.mau.fi/util). Charon records no third-party licenses today (only `LICENSE`, which
  the image does not copy). Add `THIRD_PARTY_NOTICES.md` at the root with both modules, their versions, the
  license and source URLs (`github.com/mautrix/go`, `github.com/mautrix/go-util`); add it to `.dockerignore`
  exceptions; `COPY` it to `/app/` in `Dockerfile`; link it from `README.md`.
- A Go test asserts the versions in the
  file match `go.mod`, so bumps cannot leave it stale.
- **Renovate** (`renovate.json`, after the existing gomod rules): group `github.com/styxworks/hermes` and
  `github.com/styxworks/hermes/providers/matrix/e2ee` as `hermes`; disable updates for
  `maunium.net/go/mautrix` and `go.mau.fi/util`, so they move only when the e2ee module does (a newer mautrix
  is untested upstream). Vulnerability alerts still apply.
- Run the Trivy and Grype scans and `govulncheck` in QA (new feature).

### 4.12 UI

Plain words, no jargon beyond what the user must find in Element.

```text
Add / edit Matrix provider
  Homeserver address, Room ID, Access token        (unchanged generated fields)

  [ ] Encrypt messages (Experimental)
      Before you start: a separate bot account, a recovery key, a new access token. [How to prepare]

  (when ticked)
  Who may read the alerts *      [ @alice:example.org        ]  one per line
  If a message can't be encrypted
      ( ) Don't send
      (o) Send a short notice without details
      ( ) Send the whole alert without encryption
          Warning: your Matrix server could cause this on purpose and then read the alert.
          [ ] I understand

  Set up encryption                                  (saved, encrypted providers only)
      (after saving) "Now set up encryption below."
      Status: Not set up yet
      Recovery key  [ ••••••••••••••• ]  Charon uses it once and does not keep it.
                    Leave empty to check an earlier setup after a token or server change.
      [ Set up ]
      (after a device mismatch) [ Start over ] -> confirm dialog:
          "Charon will trust whatever identity each person shows next."
      People who did not get the last message
          @bob:example.org - device not verified
          @carol:example.org - identity changed   [ Trust again ]  (confirm dialog)
```

- New components `frontend/src/components/notifications/MatrixEncryptionFields.tsx` (form values) and
  `MatrixEncryptionPanel.tsx` (status, setup, skipped), used by `ProviderForm.tsx` for type `matrix`.
  API client `frontend/src/api/matrixEncryption.ts`; hook `frontend/src/hooks/useMatrixEncryption.ts`.
- No card badge: the panel shows the status, and failures appear in the bell. After saving a new encrypted
  provider the form stays reachable with the message "Now set up encryption".
- The "I understand" box sends `acknowledge_plaintext: true`.
- Setup is disabled while encryption fields have unsaved changes.
- Turning encryption off asks for confirmation.
- Recovery key: password input, `autocomplete="off"`, local state only, cleared after each attempt; call
  `mutation.reset()` so it does not stay in the React Query cache.
- i18n: keys under `notificationProviders.encryption.*` in every locale.
- Accessibility: labels tied to inputs, radio group in a `fieldset` with `legend`, warning and help linked by
  `aria-describedby`, status in a `role="status"` region, errors in `role="alert"`, status never by color
  alone, existing `Dialog` component for confirmations, full keyboard use.

**Settled interface details** (backend, frontend and browser tests follow the same text):

- After a new encrypted provider is created, the form stays open and switches to editing the saved provider, with
  the panel and "Now set up encryption below." visible.
- Status labels, always as text: "Not set up yet", "Ready", "Needs attention".
- Unticking "Encrypt messages" on a saved encrypted provider opens the confirmation at once, with "Cancel" and
  "Turn off encryption". Cancel leaves the box ticked. Nothing changes on the server until the form is saved.
- Start over and Trust again dialogs confirm with "Start over" and "Trust again", each beside "Cancel".
- "Start over" is offered for `E2EE_DEVICE_MISMATCH` and `E2EE_STATE_UNREADABLE`.
- Saving `plain` without "I understand" sends nothing and shows a `role="alert"` that asks the admin to confirm.
- The skipped list is a list named "People who did not get the last message". The API passes the module's
  `reason` text through; the interface maps each to a plain label, and an unknown one to "could not get the key".
- A non-admin response leaves `encryption` out; it is not null.
- A missing acknowledgement is a 400 with `field: "encryption.acknowledge_plaintext"`. Create still answers 201.
- The test endpoint accepts and ignores `encryption`: it uses the stored settings of a saved provider. A test of an
  unsaved provider with encryption on is refused with `E2EE_NOT_SET_UP`; it never sends plain text.
- A test send creates only the existing "test failed" record, not an "Alert not encrypted" one.

### 4.13 User documentation

`docs/features/notifications.md`, Matrix section (replace the "plain text only" warning and the table cell):

1. Marked Experimental: tried only against Synapse.
2. Make a dedicated bot account; invite it to the encrypted room and join.
3. In Element as the bot, create a recovery key and keep it.
4. Get a new access token with the login API (the `curl` example from Hermes); never copy Element's token.
   One token per encrypted provider.
5. In Element, "Remove this device" for the Element session.
6. Add the provider, tick encryption, list who may read, save, open it, set up, send a test.
7. Readers must have verified their devices.
8. The three failure choices and the trade-off; where to read alerts in Charon and the record limits; what the homeserver still
   sees (sender, room, time, size).
9. New device, changed identity, backup/restore, downgrade (encrypted providers send nothing on an older
   Charon).

Also: `docs/features.md` (one sentence in Notifications), `docs/features/backup-restore.md`,
`docs/features/key-rotation.md` (new store). No new docs-site pages, so no manifest or nav change.

`ARCHITECTURE.md`: Notifications row and NotificationService paragraph (module, manager, state table,
version 2, failure modes; also correct the stale `v0.13.0`), encryption stores count and list, dependency
list, security layer note on the live policy wrapper.

## 5. Implementation plan

| Phase | Content | Size |
| --- | --- | --- |
| 1 Playwright | Specs as `test.fixme` | S |
| 2 Backend | Model and store (S); manager and live wrapper (M); send path, failure modes, records (M); API (M) | L |
| 3 Frontend | Fields, panel, i18n | M |
| 4 Integration | Fake homeserver test, enable E2E, scans | M |
| 5 Docs | Docs, architecture, notices | S |

### Tests

**Go unit and integration** (`go test -race` for the manager):

- Store: first load, save, stale revision conflict, two concurrent saves (one wins), wrong generation,
  missing row, never inserts. After a new generation, the old `Encryptor`'s `Load` and `Save` give `ErrConflict`,
  and an in-flight setup ends in `E2EE_CONFLICT`.
- Crypto: rotation rewrites the pickle key and the state still opens; `encrypted_stores_test` passes;
  backup reports key required.
- Provider save: for **every kind of edit** (rename, enabled switch, event choices, template, room, homeserver,
  token, message type, allowed users, failure mode, omitted `encryption`, settings migration) assert that the
  stored version is 2 **and that the next send is encrypted**. Object without `enabled` is a 400; omitted fields
  keep their values; `plain` without acknowledgement is a 400; `PROVIDER_CHANGED` leaves the state row untouched;
  token, homeserver, on or off assigns a new generation, clears `setup_at` and keeps state, revision and pickle
  key; an encryption-field edit writes only the sent columns; enable, disable; no key refused;
  wrong type refused; allowed user validation; delete removes the row; restore fix-up resets the cache.
- State races: a setup that finishes after a token change or start over does not set `setup_at`, also when the
  change lands between its two reads; a failed or missing-row read of the failure mode behaves as `skip`.
- Queued send: change the allowed users while a send waits at the gate, or make the re-read fail; nothing is
  posted and it is recorded.
- Notification migration: a row created with the old schema reads `admin_only = false`, `kind = ''` after
  `AutoMigrate` and after restoring a pre-change backup (restart path); it stays in the non-admin list and
  non-admin mark-all-read marks it.
- Manager: reuse across sends; rebuild on token, address or allowed users change; eviction; policy switch
  off refuses the next request; reserved port refused.
- Fail closed: version-2 row through dispatch, test, and `buildNotifySender` without an option never posts
  plain content; missing row; unreadable key.
- Preview of an encrypted provider: no request, no state read, no encryptor.
- Fake homeserver test (`services/matrix_e2ee_e2e_test.go`, a reduced port of the module's `fake_test.go`,
  run through Charon's real store and wrapper): setup, encrypted send, skipped recipient, each sentinel,
  device mismatch then start over, reset user.
- Failure modes, each of `skip`, `notice`, `plain`, empty and unknown stored value:
  - request count and exact bytes posted; empty and unknown behave as `skip`;
  - `notice` payload equals the fixed content and holds no title, body, host, event type or data of the alert,
    even with a custom template;
  - no fallback on post error, post timeout, cancellation or deadline;
  - `plain` before first setup behaves as `notice`;
  - record created in every mode with the full title and body; admin-only for security events; non-admin list
    and mark-all exclude it;
  - hourly and notice rate limits; pruning keeps the newest 200 across providers and deletes no other kind;
  - test send returns the error code when the fallback was delivered.
- API: admin only (403), body limit, error table, audit entries, recovery key absent from response, logs,
  audit details and database. Through the real `middleware.BaseChain`, with debug on: request logging and an
  injected panic during setup (panic value containing the key) never write the key to the log. Route inventory and
  body limit tests pass with the new routes.

**Vitest:** field visibility, `plain` confirmation, request shape, panel states, recovery key cleared,
start over and trust again dialogs, locale parity (`src/__tests__`).

**Playwright** (`tests/settings/notifications-matrix-encryption.spec.ts`, firefox):

- Turn encryption on, save, see "not set up" in the panel; test send reports an encryption error; record appears in the
  bell (real backend, address that answers nothing useful).
- `plain` needs the confirmation; turning off asks for confirmation; non-admin sees no controls.
- Setup success, errors, skipped list, start over and trust again with `page.route` stubs.
- A mock homeserver container is **not** recommended: it must implement cross-signing and key claiming; the
  Go fake covers that path.

**GORM scan:** `./scripts/scan-gorm-security.sh --check` (new model and queries), zero CRITICAL/HIGH.

**QA:** also `make lint-backend`.

**Manual, before marking ready:** against a local Synapse with Element (commands in the module README).

### Cuttable

| Item | Effect of cutting | Recommendation |
| --- | --- | --- |
| "Trust again" (reset user) | A changed identity needs Start over, which drops all pins | Keep |
| Skipped recipient list | Partial delivery is visible only in logs | Keep, smallest form |
| `plain` mode | Less code, no plain-text path for encrypted providers | Keep (decision D1) |
| Notice file version test | Manual upkeep | Keep (small) |

## 6. Commit slicing strategy

Decision: one PR with these ordered commits.

| # | Message | Scope and files | Depends on | Gate |
| --- | --- | --- | --- | --- |
| 1 | `chore: add specs for matrix encryption` | `tests/settings/notifications-matrix-encryption.spec.ts` (`test.fixme`) | none | spec lists |
| 2 | `feat: add storage for notification encryption state` | `go.mod`/`go.sum`, model, store, `crypto/stores.go`, `migrate.go`, `renovate.json`, `THIRD_PARTY_NOTICES.md`, `.dockerignore`, `Dockerfile`, store label and locales | 1 | `go test ./...`, GORM scan, `renovate-config-validator` |
| 3 | `feat(security): add optional end-to-end encryption to a notification provider` | manager, live wrapper, adapter, send path, version 2, save, delete, restore fix-up, tests | 2 | scoped tests with `-race`, fake homeserver test |
| 4 | `feat: handle and record alerts that cannot be encrypted` | failure modes, records, `AdminOnly`, rate limits, tests | 3 | scoped tests, GORM scan |
| 5 | `feat: add notification encryption endpoints` | handler, routes, `credential_routes.go` classification, `bodyLimitedRoutes`, error mapping, audit, deadlines, log tests | 4 | handler, route inventory and body limit tests |
| 6 | `feat: add notification encryption setup to the interface` | frontend components, API, hook, locales, Vitest | 5 | type-check, Vitest, build |
| 7 | `docs: describe encrypted notifications` | enable E2E, user docs, `ARCHITECTURE.md`, `features.md`, `README.md` | 6 | targeted Playwright, docs-site strict build |

After commit 7 and QA (including `make lint-backend`) and the docs, the main session archives this spec to
`docs/plans/archive/YYYY-MM-DD_matrix-e2ee_spec.md` (Definition of Done 11), before the PR merges, as
commit 8 `docs: archive the matrix encryption spec`.

Commit 3 must not be released without commit 4; they ship in the same PR.

Rollback: revert the PR. The new table and columns stay unused. Providers with version 2 then send nothing
(fail closed) until deleted and recreated, or the PR is reapplied (see Downgrade in 4.10). Contingency if the module misbehaves in
live testing: keep the PR unmerged; unencrypted Matrix is untouched by design.

## 7. Risks

| Risk | Mitigation |
| --- | --- |
| Experimental module, only tried on Synapse | Label, opt-in per provider, manual live test |
| Silent plain text | Refusing default encryptor, version 2 marker, one `unencryptedCopy` helper, tests |
| `plain` abused by a homeserver | Not default, warning and confirmation, audit, decision D1 |
| Slow first send or burst of alerts | Serialized sends, 60 s budget, records for anything dropped |
| Memory or one-time key churn | One long-lived encryptor per provider; rebuild only on change |
| mautrix drifting | Renovate rule |

## 8. Priorities and ordering

No critical or high finding. This feature goes ahead. Out-of-scope findings are reported to the orchestrator
to file; this plan files nothing.

| Finding | Where | Severity | Handling |
| --- | --- | --- | --- |
| Test sends use `context.Background()` with no deadline | `services/notification_service.go` `testProviderViaNotify` | Low | Fixed here (needed for encrypted tests) |
| Stale Hermes version `v0.13.0` | `ARCHITECTURE.md:134,389` | Low | Fixed in commit 7 |
| Failed external sends are only logged; most event kinds leave no trace in Charon | `services/notify_template_guard.go:88-104` | Medium | File; not in this PR |
| `CLAUDE.md` says Renovate config is `.github/renovate.json` and emits `deps:`; the file is `renovate.json` and sets `fix(deps)` | `CLAUDE.md` CI/CD section, `renovate.json` | Low | File |
| Image ships no `LICENSE` and no dependency notices | `Dockerfile` | Low | File (this PR adds only the MPL notice) |

## 9. Decisions (approved by the maintainer on 2026-12-29, all as recommended)

| # | Question | Recommendation and reason |
| --- | --- | --- |
| D1 | Offer a failure choice, and which default? A don't send, B notice, C full plain text | Offer all three, default **B**: you learn something happened without exposing details. C only as explicit opt-in: the homeserver can force it. Missing or unknown values behave as A. |
| D2 | Should C apply while setup is not confirmed (first time, or after a token or server change)? | No, send the notice instead: avoids leaking during a half-finished setup. |
| D3 | Require Charon's encryption key to turn encryption on? | Yes: otherwise the key that protects the state sits in clear beside it. |
| D4 | Require a list of allowed users? | Yes, at least one: without it the homeserver can add a member who receives keys. |
| D5 | Hide security alert records from non-admins? | Yes: they hold client addresses. Cost: one column and a filter. |
| D6 | Accept +3.6 MB and two MPL-2.0 dependencies? | Yes. |

## 10. Acceptance criteria

- [ ] Unencrypted Matrix: same requests and payloads as before; existing tests unchanged and passing.
- [ ] An admin can enable, set up, test, turn off and delete an encrypted provider in the UI.
- [ ] No plain alert content leaves Charon for an encrypted provider unless the mode is `plain` and setup is
      confirmed (`setup_at` set).
- [ ] Every alert to an encrypted provider that fails to encrypt, or is not sent for a reason in 4.4 or 4.5
      (changed settings, missing or wrong key), is recorded in Charon (60 per provider per hour; the newest 200 in total are kept).
- [ ] No edit of an encrypted provider turns encryption off unless it sends `enabled: false`.
- [ ] A removed reader receives no key for alerts that had not yet started encrypting.
- [ ] Switching to `plain` is refused by the API without the acknowledgement.
- [ ] The notice holds no alert content.
- [ ] No fallback after a post attempt or cancellation; no duplicates.
- [ ] Notification rows from before this change stay visible to non-admins.
- [ ] Recovery key never stored, logged, audited or returned.
- [ ] State updates are compare-and-swap; pickle key is rotated by key rotation; deletion removes the row.
- [ ] Preview works without network or state access.
- [ ] Marked Experimental in UI and docs; MPL notice present in the image.
- [ ] Definition of Done in `CLAUDE.md` passes: targeted Playwright, GORM scan, patch coverage preflight,
      CodeQL and Trivy, lint, coverage at least 85%, type check, build.
