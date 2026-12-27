# Notification Providers Drawn From Hermes Descriptions

**Status:** Draft 3, approved by the supervisor and by the user (2026-12-26, A1-A7 all accepted as recommended); ready for implementation. #2459 ships first as its own PR per A6.
**Type:** `feat`
**Branch:** `feat/described-notification-providers`, one PR into `development`
**Closes:** #2439
**Priority:** Ahead of all other work, by explicit user instruction (see section 6)
**Related:** Hermes #198 (provider descriptions), #116 (provider epic)

---

## 1. Introduction

### 1.1 Goal

Hermes v0.12.1, already pinned in `backend/go.mod`, publishes a `Description` for every provider: its settings, their input types, and which are secret. Charon ignores this today and hand-wires every provider in Go and TypeScript. After this work:

- Charon draws the settings form for ordinary providers from the description.
- Admins choose which provider types are offered, on a searchable screen.
- A provider added by a Hermes update appears on that screen, switched off, without Charon application code.
- Every setting Hermes marks as secret is write-only and encrypted at rest.

### 1.2 Decisions already made (not reopened here)

| # | Decision |
| --- | --- |
| D1 | The form is plain and generated. Custom screens are Charon's job, only where needed. |
| D2 | Email, Web Push, Apprise and Pinglet keep their screens, storage and send paths. |
| D3 | Admin screen: a searchable list of provider types. Current ones start on. Only enabled types appear in "Add provider". |
| D4 | A new type arrives switched off. |
| D5 | Switching a type off keeps its saved providers and stops them sending. |

### 1.3 Terms

- **Dedicated type:** `email`, `webpush`, `apprise`, `pinglet`.
- **Generated type:** every other type Charon can offer. Today `discord`, `slack`, `gotify`, `webhook`, `telegram`, `pushover`, `ntfy`, plus two that become available: `matrix` and `notifiarr`.
- **Address setting:** a setting with `Destination == true` that is not on Charon's reviewed list of recipient settings (3.1). It can decide which server gets the request or a credential. All of today's are of type `url`.
- **Version 0 / version 1 row:** settings in the old `url` and `token` columns / settings in the new form (3.2).

### 1.4 Requirements

| # | Requirement |
| --- | --- |
| R1 | WHEN an admin adds a provider, THE SYSTEM SHALL offer only types that are switched on. Web Push stays in its own card. |
| R2 | WHEN a generated type is chosen, THE SYSTEM SHALL draw one field per offered setting. |
| R3 | WHEN a setting is `Secret`, THE SYSTEM SHALL store it with the existing credential encryption and never return it in a response, to any role. |
| R4 | IF a setting is `HostProvided`, THEN THE SYSTEM SHALL NOT show it, and SHALL refuse it in a request. |
| R5 | IF an update moves an address setting to another origin, THEN THE SYSTEM SHALL require each other stored secret to be entered again or removed. |
| R6 | WHEN any provider sends, THE SYSTEM SHALL use the existing guarded transport for its type. |
| R7 | WHEN a type is switched off, THE SYSTEM SHALL keep its saved providers, stop sending to them, and refuse new ones. |
| R8 | WHEN Charon starts after the update, THE SYSTEM SHALL move saved generated-type providers to the new storage with no user action and no change in what is delivered. |

### 1.5 Non-goals

- Any Hermes change.
- New dedicated screens, or changes to the four existing ones.
- Matrix end-to-end encryption. It needs an `Encryptor` that Charon does not have.
- Translating the texts Hermes supplies (see 3.6.4).

---

## 2. Research Findings

### 2.1 How a provider type is wired today

| Layer | Where | What it holds |
| --- | --- | --- |
| Go allowlist | `backend/internal/services/notification_provider_types.go:29` | Static table of 11 types with token, template, self-hosted and flag policy |
| Linking | `notify_providers_import.go` | One blank import per type, deliberately not `providers/all` |
| Settings mapping | `notify_provider_adapter.go:113` (`providerConfigMap`) | A `switch` that maps the `url` and `token` columns to Hermes keys |
| Preview | `notify_preview.go:28` (`previewPlaceholders`) | Fake destination per type |
| Save checks | `notification_service.go` (`CreateProviderContext`, `UpdateProviderContext`) | Per-type branches for Discord, Slack, Pinglet, Apprise, ntfy |
| Frontend | `frontend/src/api/notificationProviderMeta.ts`, `pages/Notifications.tsx` | A second static table, a hardcoded `<option>` list and per-type labels |
| Parity | `testdata/notification_provider_types.json` | Shared fixture that keeps the two tables equal |

Adding a type means editing all of these. That is what this work removes for ordinary providers.

### 2.2 Storage

`models.NotificationProvider` has one plain `url` column, one encrypted credential (`token_enc`, `token_key_version`, or `token` when no key is configured), and `service_config`, a JSON text column. Pinglet, Apprise and Web Push already use `service_config` for typed settings. No other type may write it.

Two columns cannot hold an arbitrary set of settings, but `service_config` and the encrypted credential column can (section 3.2).

### 2.3 Secrets

The mechanism to reuse already exists:

- `sealValue` / `openValue` (`stored_secret.go`), built on `encryptSecret` / `decryptSecret` (`secret_cipher.go`).
- `sealProviderToken`, `openProviderToken`, `providerWithCredential` (`notification_service.go:1659-1687`).
- `crypto.EncryptedStores` (`backend/internal/crypto/stores.go`) registers `notification_provider_tokens`, so key rotation, key status and the backup key check cover the column.
- `SealStoredSecrets` (`stored_secret_seal.go`) encrypts values that were saved before a key was configured. It runs at start-up and after a restore.

Compared with Hermes' `Secret` flags, these generated-type values are stored in `url` today, unencrypted and visible to admins:

| Type | Setting | Encrypted and write-only today |
| --- | --- | --- |
| discord | `webhook_url` | No |
| webhook | `url` | No |
| ntfy | `url` (the topic works as a password) | No |
| pushover | `user_key` | No |
| slack | `webhook_url` | Yes |
| gotify, ntfy, telegram, pushover | token | Yes |

`ReconcileNotificationProviderStates` also copies `url` into `legacy_url`, so that column must be cleared too. Nothing else in Charon reads `legacy_url`.

This answers the open question from the decision session: the four "No" rows are the gap, and `Setting.Secret` closes it.

### 2.4 The feature flags fit, with three gaps

`GET/PUT /api/v1/feature-flags` holds `feature.notifications.service.<type>.enabled` in the `settings` table. Its meaning today: when off, `providerReceives` skips the type and Send Test refuses, while saved rows are untouched. **That is exactly D5**, so a second store would only duplicate it and could disagree with it.

| Gap | Fix |
| --- | --- |
| Discord has no flag | Add one, on by default, **under a new key** (see below) |
| Creating a provider ignores the flag | Refuse creation while the type is off |
| Defaults are all "on", and changes are not audited | New types default to off. The new endpoint writes an audit entry |

**The old Discord key must not come back.** `feature.notifications.service.discord.enabled` existed through v0.55.0, with a reported default of `false`, but sending always ignored it. Commit `de03912db` removed it in v0.56.0. An installation can still hold a stored `false` row. Using that key again would silently switch Discord off on update. `TestFeatureFlags_RemovedSwitchesAreNotStoredOrListed` guards this and must keep passing unedited. The stale row is left alone, not deleted.

**Conclusion:** build the admin screen on the existing flags, with a purpose-built endpoint in front.

### 2.5 Hermes facts, checked against v0.12.1

- `providers/all` adds only `matrix` and `notifiarr` and brings in no third-party module.
- For all nine generated types, `notify.New` accepts a config built from each required setting's `Example`, and `Send` posts a body through a capturing transport. Descriptions can therefore replace `previewPlaceholders`.
- `notify.New` checks settings offline and returns `*notify.SettingError` with the setting key and a message that never holds the value. It includes the Slack URL pattern and the Discord host list, so Charon's copies are redundant.
- Hermes' `SelfHosted` equals Charon's `SelfHostedServer` for every current generated type.
- `ExactlyOne` is used only by Apprise. No generated type has a setting of type `list`, `number` or `bool` that Charon can offer. The form supports them because upcoming providers will use them.
- `matrix.encrypt` needs the host-provided `encryptor`, so it is not offered.
- `telegram`, `pushover` and `notifiarr` have an optional `base_url` that redirects a public service "for testing" and sends the credential there. Charon does not expose it today for Telegram and Pushover.
- Notifiarr's docs say delivery has not been confirmed against a live account.

### 2.6 Patterns to reuse

- `DNSProviderForm.tsx:227-300` already draws fields from backend metadata (`DNSProviderField`). It uses `useState` and has no concept of stored secrets, dependencies or lists. Reuse the idea, not the component: the notification form is built on `react-hook-form`.
- `components/ui/Input.tsx` has a show/hide toggle for `type="password"`.
- `PrivateNetworkCard.tsx`, `useNotificationNetworkSettings.ts` and `notification_settings_handler.go` are the model for an admin-only switch with an audit entry.

### 2.7 Earlier specs

`docs/plans/notify_provider_registry_spec.md` section 3.6 made the static allowlist the gate for what Charon offers. This spec replaces that part. Its registry and `buildNotifySender` remain. No partial spec from the 2026-12-24 session exists in `docs/plans/archive/`.

---

## 3. Technical Specification

### 3.1 Provider catalogue (backend)

New file `backend/internal/services/notification_provider_catalog.go`. `notify_providers_import.go` imports `providers/all` instead of a list. The catalogue is built once from `notify.RegisteredTypes()` and `notify.Describe()`, plus a small Charon policy table. This is its final shape; section 5 says which fields exist at which commit.

```go
type providerTypeSpec struct {
    Type, DisplayName  string
    Categories         []notify.Category
    Dedicated          bool             // email, webpush, apprise, pinglet
    SelfHosted         bool             // decides the outbound address policy
    JSONTemplates      bool
    FlagKey            string
    DefaultEnabled     bool
    LegacyDetailed     bool             // keeps the flat "detailed" payload shape
    Settings           []notify.Setting // offered settings only; empty for dedicated types
    ExactlyOne         [][]string
    HasToken, TokenOptional, TypedSettings bool // dedicated types only
}

func lookupProviderType(providerType string) (providerTypeSpec, bool)
```

**A type is a generated type only if all of these hold.** Otherwise it is left out, logged once at info level, and recorded with its reason in the golden file:

1. It has a description and is not dedicated.
2. `Connection` is `http` and `HostCode` is empty.
3. `transport` is its only setting that is both `Required` and `HostProvided`.
4. Every offered setting has a known `InputType` other than `object`, and a key matching `^[a-z0-9_]+$`.
5. Hiding settings does not leave an `ExactlyOne` group without a choice.

**A setting is offered only if all of these hold:**

1. It is not `HostProvided`.
2. `Needs` is empty or names something Charon supplies (`transport` only).
3. It is not `template` or `custom_template`. Charon's own template controls cover those, including saved templates.
4. It is not a public-service address override: an address setting that is not required, has a `Default`, and belongs to a type that is not `SelfHosted`. This hides `base_url` for Telegram, Pushover and Notifiarr.

**Charon policy that Hermes does not know:**

| Policy | Value |
| --- | --- |
| `FlagKey` | The ten existing keys stay as they are. **Every other type**, so Discord, Matrix, Notifiarr and all future ones, uses `feature.notifications.provider_type.<type>.enabled` |
| `DefaultEnabled` | The 11 types supported today |
| `LegacyDetailed` | discord, slack, gotify, webhook, telegram, pushover, ntfy |
| Reviewed recipient settings | `telegram.chat_id`, `pushover.user_key`, `matrix.room_id`, `notifiarr.channel_id`, `gotify.token`. Added during commit 2: Hermes v0.12.1 marks `gotify.token` as a destination even though it is a secret, not a URL; without review it would fail closed into "address" and get URL/origin-change treatment it was never designed for |
| Dedicated rows, with today's token and template values | email, webpush, apprise, pinglet |

The recipient list makes R5 fail closed. A future `server` or `region` setting that is text or a select, and that Hermes marks as a destination, counts as an address until someone reviews it.

Dedicated types keep their security policy from Charon's table, not from Hermes. For example, Pinglet stays self-hosted for the address policy although Hermes says `false`.

**Guard against silent changes.** A golden test, `testdata/notification_provider_catalog.json`, records:

| Recorded | Catches |
| --- | --- |
| Every registered type: `generated`, `dedicated`, or `excluded` with the reason | A new type that is silently left out |
| `self_hosted` | A wider network policy |
| Every setting, offered or hidden with the reason: key, type, `secret`, `required`, `destination`, and whether it counts as address or recipient | A changed secret flag, or a non-URL setting that redirects a credential |
| `default` of every address setting, **including hidden ones** | A new default address that redirects a stored credential |
| `former_keys` | A renamed setting |

A Hermes update that changes any of this fails until the file is updated in the same PR, so a person sees it.

**Renamed settings.** `notify.New` refuses a former key. If a Hermes update renames a setting of a generated type, the PR that takes the update must also migrate stored values, following `FormerKey.Note`. There is no automatic renaming, because a rename can change the value's meaning, as Gotify's `url` to `base_url` did.

### 3.2 Storage

**One new column, no new table and no new encrypted store.**

```go
// SettingsVersion is 0 while settings are in url/token, and 1 when they are in service_config and the sealed credential.
SettingsVersion int `gorm:"not null;default:0" json:"-"`

OpenedSettings map[string]any `gorm:"-" json:"-"`                       // in memory only, holds secrets
Settings      map[string]any `gorm:"-" json:"settings,omitempty"`       // non-secret values, for responses
StoredSecrets []string       `gorm:"-" json:"stored_secrets,omitempty"` // keys only
ClearSettings []string       `gorm:"-" json:"-"`                        // request only
```

For generated types:

| Data | Column | Content |
| --- | --- | --- |
| Non-secret settings | `service_config` | `{"values":{"base_url":"https://gotify.example.com"},"secret_keys":["token"]}` |
| Secret settings | `token_enc` + `token_key_version`, or `token` without a key | One sealed JSON object with a marker: `{"v":1,"settings":{"token":"..."}}` |
| `url`, `legacy_url` | | Always empty |
| `template`, `config` | | Unchanged |

- Reusing the credential column brings sealing, key rotation, backup handling, the `ErrSecretNotSealed` guard and the conflict check in `writeProviderUpdate` along unchanged. Values saved without an encryption key behave as today: stored as entered, one start-up warning, encrypted once a key is set.
- `secret_keys` lets the list endpoint report stored secrets without decrypting anything. It holds names, never values.
- Placement always follows `Setting.Secret`. No generated-type code names a secret setting.
- The marker tells the new form apart from a plain credential written by an older version (3.2.2).
- When building a response, keys the current description marks secret are filtered out of `settings`, whatever is stored.
- Dedicated types keep `settings_version = 0` and their current columns.

New file `notification_provider_settings.go`:

```go
func legacyProviderSettings(providerType, url, token string) map[string]any
// readProviderSettings merges service_config, the opened credential (either form) and url. No I/O, no writes.
func readProviderSettings(p models.NotificationProvider, credential string) (map[string]any, error)
// providerWithCredential (existing) also fills OpenedSettings.
func providerSettings(p models.NotificationProvider) (map[string]any, error)
func (s *NotificationService) storeProviderSettings(p *models.NotificationProvider, values map[string]any) error
func normalizeProviderSettings(spec providerTypeSpec, raw map[string]any) (map[string]any, error)
```

#### 3.2.1 One way to read settings

Several paths read `URL` or `Token` straight from the row. On a version 1 row they would see an empty address and fail quietly or wrongly. **For generated types, every reader goes through `providerSettings`**, which returns `OpenedSettings`. For a version 0 row that was not opened it maps the row's `URL` and in-memory `Token`. For a version 1 row that was not opened it returns an error, so a forgotten call fails in tests.

This is every production reader of `URL`, `Token` and `ServiceConfig`:

| Reader | Change for generated types | If the secret cannot be opened |
| --- | --- | --- |
| `dispatchViaNotify` | Already opens the row first | Not sent, warning logged, as today |
| `TestProviderContext` | Open the row **before** the ntfy topic check. Remove the Discord check (commit 4), since `notify.New` covers it | `PROVIDER_CREDENTIAL_UNREADABLE`, nothing sent |
| `testProviderViaNotify` | Uses the row already opened above | Same |
| `providerDestinationURL`, `diagnosePrivateTestDestination` | Address setting from `providerSettings`, so the "turn on private networks" hint stays | Not reached |
| `providerConfigMap`, `buildNotifySender` | Loop over offered settings | Not reached |
| `checkNtfyTopic`, `checkNtfyTopicOnSave` | `url` from `providerSettings`. Must return the "row was not opened" error (see below) | See the callers |
| `checkSavedTemplateText` (template edit) | Open each linked ntfy row before its topic check | Skip that provider and log its ID. It cannot send, so it must not block the edit |
| `startupTemplateFailure` | Open ntfy rows before the topic check | No topic warning. Log the fixed reason "saved settings cannot be read" |
| `CheckProviderTopic` (preview) | Typed address, otherwise the saved one (3.3.4) | `PROVIDER_CREDENTIAL_UNREADABLE` |
| `previewProviderFor`, `previewProviderForForm` | Examples plus the request's settings | Not opened |
| `CreateProviderContext`, `UpdateProviderContext`, `checkProviderDestination` | New save flow (3.4) | 3.4, rule 3 |
| `writeProviderUpdate` | Still compares the raw columns, which is correct for conflicts. Adds `settings_version` | Not opened |
| Handler `Test`, "is it configured" | Required settings from `settings` and `stored_secrets` | Not opened |
| `presentProvider`, `has_url` | 3.3.3 | Not opened |
| `ReconcileNotificationProviderStates` | No longer copies `url` to `legacy_url` for generated types | Not opened |
| `SealStoredSecrets`, key rotation | None. They treat the credential as opaque | Unchanged |
| `ListProviders` row text in `Notifications.tsx` | Uses `settings` | Not opened |

**`checkNtfyTopic` must not hide a forgotten open.** Today it returns `nil` for every build error that is not an ntfy URL error, so an unopened row would read as "topic is fine". Give the unopened-row error its own sentinel (`errProviderSettingsNotOpened`), and return it from `checkNtfyTopic` before that fallback. Other build errors keep today's behaviour.

**The `generic` alias.** `buildNotifySender` treats `generic` as Hermes' `webhook`, and `TestBuildNotifySenderWebhookGeneric` covers it. Both `legacyProviderSettings` and the loop over offered settings resolve `generic` to the `webhook` description. `lookupProviderType` does **not** resolve it: `generic` stays an unsupported type with the strict address policy, so it is not offered, not sent and not migrated. `presentProvider` blanks its address like a webhook's.

Email recipients (`URL`) and the Pinglet, Apprise and Web Push readers of `ServiceConfig` and `Token` belong to dedicated types and do not change.

#### 3.2.2 Migrating saved providers

`MigrateProviderSettings(ctx, db, cipher)` runs right after `sealStoredSecrets` in `routes.go`, and is added to `credentialRestoreFixups` after `stored_secrets` so a restored older backup is converted too. It uses `database.WithSecureDelete` and `database.WithWriteLock`.

| Type | From `url` | From a plain credential |
| --- | --- | --- |
| discord | `webhook_url` | |
| webhook | `url` | |
| slack | dropped (an unused channel label, never sent) | `webhook_url` |
| gotify | `base_url` | `token` |
| ntfy | `url` | `token` |
| telegram | `chat_id` | `bot_token` |
| pushover | `user_key` | `api_token` |

**Which rows are converted.** Every generated-type row is examined at each start. It is rewritten if any of these hold:

1. `settings_version` is 0.
2. `url` or `legacy_url` is not empty.
3. The opened credential is not empty and lacks the new-form marker.
4. A value in `service_config` is now marked secret, or `secret_keys` does not match the sealed object.

**Why version 1 rows are examined.** An older Charon does not know `settings_version`. If a provider is edited there after a downgrade, plain values are written but the row still says version 1. `readProviderSettings` resolves this in one order: start with the new-form values if the row is version 1, then let a non-empty `url` and a plain credential override them, because an older version can only have written those later.

| Edited on the older version | Row found on re-upgrade | Result |
| --- | --- | --- |
| Gotify, ntfy | `url` and a plain token | Both used |
| Slack | Plain credential only, perhaps a label in `url` | New webhook address used, label dropped |
| Telegram or Pushover, with "keep saved token" | `url` set, credential still in the new form | New chat ID or user key, token kept from the sealed object |
| Discord, webhook | `url` set, credential column cleared | New address used |

Sending uses the same function, so these rows work even before the rewrite succeeds.

**Rules:**

1. Values are copied exactly, without validation. A provider that fails today fails the same way afterwards.
2. `url` and `legacy_url` are cleared in the same row update.
3. An unreadable credential leaves the row untouched, logs a warning with the row ID only, and is retried at the next start.
4. One bad row never stops the others, start-up or a restore. Each row is written in its own savepoint; a failure is logged and the loop continues. **Do not copy the loop from `SealStoredSecrets`**, which stops at the first write error. The function returns an error only if the table cannot be read or the transaction cannot be committed.
5. Rows are written with `UpdateColumns` and a `WHERE` on the ID and every column that was read. **Every nullable column is compared through `COALESCE`** (`COALESCE(token_enc, '') = ?`, `COALESCE(token_key_version, 0) = ?`), as `writeProviderUpdate` does. Columns added later by `ALTER TABLE` are NULL on older rows. GORM reads NULL as `""`, but `token_enc = ''` does not match it in SQL, so a bare comparison would skip old Discord and webhook rows at every start and leave them unencrypted. A row that still matches nothing was changed meanwhile: it is skipped, logged with its ID, and retried at the next start. Leaving `updated_at` alone matters because `repairStartUpDisable` compares it with `last_migrated_at` within two seconds.
6. The pass is idempotent: a second run writes nothing.
7. Stored keys the provider's type does not offer are never used.

#### 3.2.3 Going back to an older version

An older Charon does not understand the new form. The latest release, v0.56.0, uses Hermes v0.7.2.

| Type | What the older version does |
| --- | --- |
| Gotify, ntfy, webhook, Discord, Pushover | Nothing is sent: `url`, which held the address or user key, is empty |
| Slack | Nothing is sent: the sealed object is not a valid webhook address |
| Telegram | A request does go out. That version does not check the chat ID, so it puts the sealed object where the bot token belongs, and `api.telegram.org` refuses it. The credential goes only to the service it belongs to |
| Matrix, Notifiarr | Skipped when sending, as an unsupported type. The row normally stays enabled. A provider created after the last restart has no state recorded yet and is disabled instead |

No alert arrives for the seven ordinary types until a backup is restored or each provider's details are entered again. Decision A7 asks the user to accept this. After entering them again, a later update keeps the new details (3.2.2). The docs tell users to take a backup before updating.

**A migrated webhook can be lost on the older version.** On v0.56.0, an API update that sends a blank `url` for a migrated webhook provider passes the address check, because blank equals blank, and then clears the credential columns. The saved address is gone, and only a backup can bring it back. The older version cannot be fixed, so the docs warn about it.

### 3.3 API

All routes are in the existing `management` group.

#### 3.3.1 `GET /api/v1/notifications/provider-types`

Any management user. Contains no saved setting value. Sorted by `display_name`. Replaces a "descriptions" endpoint: the list, the switches and the form metadata are needed together.

```json
{
  "types": [
    {
      "type": "matrix",
      "display_name": "Matrix",
      "categories": ["chat"],
      "form": "generated",
      "enabled": false,
      "saved_count": 0,
      "self_hosted": true,
      "supports_templates": true,
      "legacy_detailed": false,
      "settings": [
        {
          "key": "access_token",
          "label": "Access token",
          "type": "string",
          "required": true,
          "secret": true,
          "destination": false,
          "advanced": false,
          "help": "Access token of the sending user. It is not refreshed.",
          "example": "not-a-real-access-token",
          "default": "",
          "choices": []
        }
      ],
      "exactly_one": []
    },
    { "type": "pinglet", "form": "dedicated", "settings": [], "exactly_one": [] }
  ]
}
```

- `form` is `generated` or `dedicated`. Dedicated entries carry the same top-level fields and an empty `settings`.
- `settings` contains offered settings only, so `host_provided` and `needs` are never sent. The frontend cannot get them wrong.
- An unknown category is reported as `other`.
- `saved_count` comes from one grouped query.

#### 3.3.2 `PUT /api/v1/notifications/provider-types/:type`

Admin only (`middleware.RequireRole` plus `requireAdmin`), body `{"enabled": true}`.

| Case | Status | Code |
| --- | --- | --- |
| Saved, or already that value | 200, returns `{"type","enabled"}` | |
| `enabled` missing or not a boolean | 400 | `INVALID_REQUEST` |
| Unknown type | 404 | `UNSUPPORTED_PROVIDER_TYPE` |

It upserts the flag row and writes one audit entry (`notifications_provider_type`, type and new value) when the value changed. `GET/PUT /feature-flags` keeps working on the same rows and now also lists the new keys for Discord, Matrix and Notifiarr (2.4). The old Discord key stays unlisted and unread.

#### 3.3.3 Provider create and update

The existing endpoints stay. Generated types use `settings`:

```json
{
  "name": "Home Gotify",
  "type": "gotify",
  "settings": { "base_url": "https://gotify.example.com", "token": "..." },
  "clear_settings": [],
  "template": "minimal",
  "enabled": true
}
```

| Input on update | Meaning |
| --- | --- |
| Non-secret key absent or blank | Unset. `settings` replaces all non-secret values. |
| Secret key absent or blank | Keep the stored value |
| Key in `clear_settings` | Remove the stored secret. Refused if it is required, or also sent. A swap inside an `ExactlyOne` group is allowed. |
| `settings` absent | Keep everything |

**Older clients.** For the seven existing generated types, `url`, `token` and `clear_token` are still accepted when `settings` is absent, and mapped with `legacyProviderSettings`. Blank means "not sent", so a client that reads a provider and writes it back does not erase anything. Sending both shapes is a 400. Matrix and Notifiarr accept only `settings`. This reuses the migration mapping and protects scripts using API keys.

**Responses** for generated types carry `settings`, `stored_secrets` and `has_token` (true if any secret is stored).

- `presentProvider` **blanks `url`, `legacy_url` and `service_config`** for every generated type at any `settings_version`, and for any row at version 1. Without this, the raw columns would bypass the secret filter, an update would echo the submitted `url`, and a row whose migration failed would still show its address.
- Create and update build the answer from what was stored, never from the request.
- For a version 0 row, `settings` and `stored_secrets` come from the same mapping, without opening the credential.
- Add `settings` and `stored_secrets` to `notificationProviderRedactedFields`, so non-admins see neither. `has_url` is computed before blanking and is true if any address or recipient is stored.

This is a visible change for API clients too: `url` is now always empty for all seven existing generated types.

#### 3.3.4 Test and preview

- **Test** still sends the stored row by ID. Its "is it configured" check uses required settings instead of `url`.
- **Preview** accepts `settings`. It refuses a non-blank secret with `TOKEN_WRITE_ONLY`, except an address setting, which is accepted today as `url` and is never dialled. Values not supplied come from each setting's `Example`.
- **Editing a saved ntfy provider** leaves the address blank, so the example topic would hide a broken saved one. When the form has an ID and no typed address, the topic check uses the saved address of the stored row. The preview itself still shows the example topic, because showing the real one would reveal a secret. A short note under the preview says so. If the type in the request differs from the stored type, the request is refused.
- `rejectCredentialInBody` is extended accordingly, using the stored or claimed type's description. If the type is unknown, any `settings` content is refused.

#### 3.3.5 Errors

Existing envelope and codes. `field` is `settings.<key>` for a setting.

| Situation | Status | Code / field |
| --- | --- | --- |
| Unknown, host-provided or not offered key | 400 | `PROVIDER_VALIDATION_FAILED`, `settings.<key>` |
| Wrong JSON type, or value not in `choices` | 400 | same |
| Required setting missing, or `ExactlyOne` violated | 400 | same, first key of the group |
| Hermes refuses the setting | 400 | same, using the Hermes text |
| Address refused by the network policy | 400 | same, existing messages |
| Secret must be entered again (R5) | 400 | same, on the secret |
| Type switched off, on create | 400 | `PROVIDER_TYPE_DISABLED` |
| Row changed while saving | 409 | `PROVIDER_CHANGED` |

`providerTypeDisabledError` must stop telling users to call the feature flag API. New text: `Notifications to <name> are switched off. An admin can switch them on under Settings > Notifications > Provider types.`

### 3.4 Save flow

For generated types this replaces the per-type branches:

```mermaid
flowchart TD
    A[Request] --> B{Create and type off?}
    B -- yes --> X[400 PROVIDER_TYPE_DISABLED]
    B -- no --> C[Normalise and type-check settings]
    C --> D[Merge with stored settings]
    D --> E{Settings changed?}
    E -- no --> J[Template checks]
    E -- yes --> F[Required and ExactlyOne]
    F --> G[notify.New: offline check]
    G --> H[Address check]
    H --> I[Origin change: secrets again?]
    I --> J
    J --> K[Split by Secret, seal, write]
```

1. **Normalise.** Trim strings except `multiline`. Lists drop blank items. Numbers must be whole. Blank means unset. Compare with `Choices` exactly.
2. **Skip when unchanged.** A rename, or switching a provider off, does not re-check settings. This keeps today's rule that a provider with an old invalid value can still be edited.
3. **Unreadable stored secrets.** An edit that does not change settings is allowed and leaves the sealed value alone. A settings change must account for **every** stored secret, required or optional: each key in `secret_keys` is either sent again or listed in `clear_settings`. Otherwise the save is refused on that field, with a message that the saved value could not be read. An optional Gotify or ntfy token is therefore never dropped silently.
4. **Template checks** are unchanged (`validateCustomProviderTemplate`, the ntfy topic check), now fed from settings.

Step `notify.New` closes #2439: a bad Telegram token or blank chat ID is refused on save. The Web Push part of that issue needs nothing, because the server creates those keys and already checks the contact address.

### 3.5 Sending and network safety

`buildNotifySender` stays. For generated types `providerConfigMap` becomes one loop over the **offered** settings. Dedicated types keep their branches.

- `transport` always comes from `wrapperFor(p.Type)`. A stored or requested key can never replace it, because only offered keys are copied.
- `wrapperFor` → `addressPolicyFor` → `newNotifyTransportWrapper` is untouched. URL validation, the dial guard, the private-only rule for plain HTTP, the reserved-port guard, `resolveNotifyAllowHTTP`, retries and redirects therefore apply to every generated type, including Matrix.
- The policy comes from `SelfHosted`. Only self-hosted types can use the private-network opt-in. Unknown types get the strict policy.

**On save**, every address setting of type `url` is checked:

| Check | Applies to |
| --- | --- |
| Structure: host present, no user name, no `#`, no credential in the query (`validateProviderDestination`) | All |
| Scheme, DNS and address policy | Self-hosted types, as today for webhook, Gotify and ntfy, now also Matrix |
| Fixed host rules (Discord, Slack) | Hermes, through `notify.New` |

`validateProviderDestination` and `normalizeProviderBaseURL` keep their messages. The former gains a `field` parameter.

**Origin change (R5).** The trigger is a different origin for a `url` address setting (`originChanged`, using `Default` when unset), or any changed value for an address setting of another type. Then every *other* stored secret that is neither sent nor cleared is refused. This generalises the Gotify/ntfy rule and covers Matrix's access token. A changed room, chat or channel ID does not trigger it, because the credential still goes to the same server.

**Failure messages.** Hermes scrubs configured secrets from its own errors. Existing log helpers never log settings; new code logs setting keys only.

### 3.6 Frontend

#### 3.6.1 Data

- `api/notificationProviderTypes.ts`: types plus `getProviderTypes`, `setProviderTypeEnabled`.
- `hooks/useNotificationProviderTypes.ts`: query and mutation. On success, invalidate `notificationProviderTypes`.
- `notificationProviderMeta.ts` keeps only the four dedicated types. `resolveProviderTypeOrThrow` and the silent fallback to `discord` go away.
- An unknown-type label is shown only after the types query succeeded and the type is missing. While loading, or on error, rows show no such label.

#### 3.6.2 `GeneratedProviderFields`

New `components/notifications/GeneratedProviderFields.tsx`, on the page's `react-hook-form` instance. Fields are named `settings.<key>`, with test ID `provider-setting-<key>`.

| `type` | Control | Value sent |
| --- | --- | --- |
| `string` | Text input | string |
| `url` | Text input, `inputMode="url"` | string |
| `multiline` | Textarea | string, not trimmed |
| `select` | Native select. "Default" option if not required | string |
| `list` | Textarea, one entry per line | string array |
| `number` | Number input, `step=1` | number |
| `bool` | Checkbox | boolean |

| Property | Behaviour |
| --- | --- |
| `required` | Marked with `*` and checked before submit. A stored secret satisfies it. |
| `secret` | `type="password"` with the show/hide toggle and `autocomplete="new-password"`. Never filled in. When stored: "Saved. Leave blank to keep it." Optional secrets get a "Remove the saved value" checkbox. Secret `multiline` and `list` fields are plain textareas that stay empty after saving. |
| `advanced` | Inside a closed `<details>`, as on the Pinglet form. It opens by itself if a field in it has an error. |
| Address setting of type `url` | Client-side check for `http`/`https`. If the origin changes from the stored non-secret value, the form shows that other secrets are needed again. For a secret address the server decides. |
| `exactly_one` | Radio group choosing which setting to fill in. Only that one is shown and sent. A stored secret of the other goes into `clear_settings`. |
| `help`, `example`, `default` | Help text, placeholder, and "Default: ..." text |

Labels are tied to inputs, errors use `aria-describedby`, and a server error with `field: settings.<key>` is set on that field and focused. Other errors stay a toast.

Changing the type clears the previous type's settings, so nothing typed for one provider reaches another.

#### 3.6.3 `Notifications.tsx`

- The type `<select>` lists enabled types from the API, sorted by name, without Web Push. The type cannot be changed when editing.
- Preselect Discord if enabled, otherwise the first type. If none is enabled, show one line with a link to the provider types screen.
- Move `ProviderForm` to its own file in `components/notifications/`. The page is 1,167 lines and this work rewrites most of the form.
- `PingletProviderFields`, `AppriseProviderFields`, the email fields and `WebPushCard` render exactly as before, chosen by `form === 'dedicated'`.
- A provider row shows the display name and the first non-secret destination value (for example a chat ID), otherwise "Address saved". A row whose type is off shows "Type switched off, not sending".
- For types without `legacy_detailed`, choosing Minimal or Detailed does not fill the custom text box, because Charon's flat preset is not valid for them.

#### 3.6.4 Texts

Keep the existing translations for the seven current types through a map such as `telegram.chat_id` → `notificationProviders.telegramChatId`. Other labels and all help and choice texts are Hermes' English. New screen texts go into all 28 locale files.

#### 3.6.5 Provider types screen

New `pages/NotificationProviderTypes.tsx` at `/settings/notifications/provider-types`, wrapped in `RequireRole allowed={['admin']}`, and reached by a "Manage provider types" button on the Notifications page.

- Search box over name, type and category, with an accessible result count and an empty state.
- Rows grouped by first category: name, number of saved providers, switch.
- Switching off a type with saved providers asks first: "2 saved providers will stop sending. They are kept and can send again when you switch this back on."
- No badges or prompts about new types. The page only informs.
- Settings navigation keeps "Notifications" highlighted on this sub-page.

### 3.7 The four dedicated types

| Aspect | Guarantee |
| --- | --- |
| Screens, request shape (`url`, `token`, `pinglet`, `apprise`), columns, send paths | Unchanged |
| Migration and generated-form code | Skipped, by `Dedicated` in the catalogue |
| Template checks, transport profile, error texts | Unchanged |
| Type switch | Same flag keys and defaults, now also shown on the new screen |
| **New:** creating one while its type is off | Refused, including Web Push set-up, which maps the error to a 400 with the new text |

A test asserts that a dedicated type is never classified as generated, whatever Hermes describes.

### 3.8 Code removed

`previewPlaceholders`, `providerConfigMap` branches for generated types, `requiredTokenMessages`, `providerTokenRequired`, `providerTokenRemovable`, `providerBindsTokenToOrigin`, `providerChecksDestinationOnSave`, the Discord and Slack validators with their test hooks (`validateDiscordProviderURLFunc`, `WithSlackURLValidator`), the per-type `Flag...ServiceEnabled` constants, the shared provider type fixture, and the seven frontend metadata rows. Section 5 gives the commit for each.

---

## 4. Implementation Plan

### Phase 1: Playwright

New specs in `tests/settings/` (already in the CI shard paths), project `firefox`, first as `test.fixme`:

- `notification-provider-types.spec.ts`: search; switch on makes a type available; switch off with confirmation; non-admin has no access.
- `notification-generated-form.spec.ts`: add Matrix; stored secret stays hidden on edit; changing the server asks for the token; server error lands on the field; Advanced section.

The specs for Slack, Telegram, ntfy, Pushover and the shared `notifications*.spec.ts` files use `provider-url` and `provider-gotify-token` about 65 times. Update them with the form commit. The email, Pinglet, Apprise and Web Push specs must pass **without edits**. That is the regression check for section 3.7.

### Phase 2: Backend tests

| Area | Cases |
| --- | --- |
| Catalogue | Golden file; every exclusion rule using fake descriptions; dedicated never generated; public `base_url` hidden; an unreviewed non-URL destination counts as an address |
| Storage | Round trip for each of the nine types; every `Secret` setting absent from `url`, `legacy_url`, `service_config`, logs and responses, tested in a loop over descriptions |
| Migration | Each type; second run writes nothing; no key; key added later; unreadable credential; old backup restored; newly secret setting; delivered request identical before and after; a write error on one row leaves the others converted; `updated_at` unchanged; **a row whose nullable columns are really NULL**, created with raw SQL because GORM would write empty strings; a row that matches nothing is logged by ID |
| Downgrade and return | For each of the seven types: migrate, apply the exact column writes of an older `UpdateProviderContext`, migrate again, compare the delivered request. Includes the Slack credential-only case, and Telegram and Pushover with the token kept |
| Migrated rows, per reader in 3.2.1 | Send Test for ntfy and Discord; template edit still refused when it breaks a linked ntfy provider; no false ntfy start-up warning, and a true one still logged; private-network hint for Gotify, ntfy, webhook and Matrix; each path with an unreadable secret; `checkNtfyTopic` on an unopened version 1 row returns an error; the `generic` alias still builds a webhook sender |
| Responses | Create, update, list and an unmigrated row: no secret in the body, and `url`, `legacy_url`, `service_config` blank. Loop over every type |
| Key rotation | A generated provider still sends after rotation |
| Update | Keep, replace, clear, both sent and cleared, unreadable required and optional secrets, rename with an old invalid value, concurrent edit |
| Security | Host-provided and unknown keys refused; `transport` in `service_config` ignored; private, loopback and reserved-port addresses refused at save and send for Matrix; origin change |
| Compatibility | Old request shape for the seven types; read then write back changes nothing; both shapes refused |
| Switches | Defaults; **a stored `false` under the old Discord key leaves Discord on and listed as on**; create refused; dispatch skipped; both endpoints agree; audit entry only on change |

Existing service tests build rows through `url` and `Token`. They still work through the version 0 path. Convert those that assert stored columns.

### Phase 3: Frontend tests

Each input type and property from 3.6.2, using invented metadata so `list`, `number`, `bool` and `exactly_one` are covered. Payload building, type switching, loading and error states, the types screen, and locale completeness.

### Phase 4: Manual check

Update a copy of a database that has one provider of each type, send a test from each, rotate the key, restore an old backup. Then run v0.56.0 on it, enter the details of each provider again, update once more, and test each. Test Matrix against a real homeserver.

### Phase 5: Documentation

- `docs/features/notifications.md`: supported services, basic set-up, "Keeping Your Tokens and Passwords Safe", address changes, downgrade note. State that **backups made before this update still hold the old unencrypted addresses**, so they should be stored safely or deleted. The downgrade note also warns that, on the older version, saving a webhook provider with a blank address through the API permanently erases its saved address. Replace the terminal steps under "Turning a Provider Type On or Off" (lines 756-863) with the new screen. Add short Matrix and Notifiarr sections; the Matrix one says messages are not end-to-end encrypted.
- `docs/features.md`: one line.
- `ARCHITECTURE.md`: module version (says v0.12.0), provider list, storage, redaction table.

No new docs page, so no navigation change. No change expected to `.gitignore`, `.dockerignore` or `codecov.yml`.

### Complexity

| Component | Size |
| --- | --- |
| Catalogue | Medium |
| Storage, migration, save flow | **Large**, highest risk |
| Types endpoint and switches | Small |
| Form renderer and page refactor | Large |
| Types screen | Medium |
| E2E updates | Medium |

---

## 5. Commit Slicing Strategy

**Decision:** one PR, eight ordered commits. Every subject is published in the changelog, so internal steps use `refactor`, `test` or `docs`.

| # | Commit | Scope | Depends on |
| --- | --- | --- | --- |
| 1 | `test: add specs for described notification providers` | The two new specs as `test.fixme` | none |
| 2 | `refactor: build a notification provider catalogue from provider descriptions` | Catalogue and golden file, **beside** the existing table. Nothing in production uses it yet. Same imports | none |
| 3 | `refactor: read notification provider settings in one place` | `legacyProviderSettings`, `providerSettings`, `OpenedSettings`, and every reader in 3.2.1 moved to them. Still version 0 storage. One small behaviour change, listed below | 2 |
| 4 | `feat(security): encrypt more notification provider settings at rest` | Column, sealed form, migration, save flow, request/response shape, blanked columns, old request mapping, removal of the old policy fields. **Landed early, because the save flow needed them:** the read-only `GET provider-types` endpoint, refusing to create a provider while its type is off (all types, including dedicated and Web Push set-up), and Discord's new switch key (already in the catalogue policy since commit 2) | 3 |
| 5 | `feat: let admins choose which notification provider types are offered` | Production `providers/all` import (brings Matrix and Notifiarr into the running app; the golden file has covered them since commit 2's test-only import), `PUT provider-types/:type` switch endpoint and its audit entry, flags for all types. `GET provider-types` and create-refusal already shipped in commit 4 | 4 |
| 6 | `feat: draw notification provider forms from provider descriptions` | API client, hook, `GeneratedProviderFields`, `ProviderForm` extraction, page, existing E2E specs updated | 5 |
| 7 | `feat: add a screen to switch notification provider types on and off` | Page, route, link, locale files | 5, 6 |
| 8 | `docs: explain notification provider types and saved settings` | Enable the new specs, documentation | 1-7 |

Commit 3 is split out of the storage change so the highest-risk commit is easier to review.

**Behaviour change in commit 3.** It affects only a saved ntfy provider whose token cannot be read. Today its topic is still checked. From commit 3:

- a template edit skips it and logs its ID;
- the start-up check logs "saved settings cannot be read" instead of a topic warning;
- Send Test reports the unreadable credential first.

Such a provider cannot send either way. Commit 3 adds tests for all three.

**Names.** `providerTypeSpec` and `lookupProviderType` already exist in `notification_provider_types.go`. Commits 2 and 3 therefore call the new ones `catalogEntry` and `lookupCatalogEntry`. Commit 4 removes the old type and function and renames the new ones to the names used in 3.1.

**Validation gates**

| # | Gate |
| --- | --- |
| 1 | Playwright lists the new specs |
| 2, 3 | `go test ./internal/services/... ./internal/api/...` with **no existing test edited**, plus `make lint-fast` |
| 4 | Same packages, `./scripts/scan-gorm-security.sh --check`, `make lint-fast`. Existing frontend unit tests still pass unedited |
| 5 | Same packages, route and role tests, `make lint-fast` |
| 6 | Scoped Vitest, `npm run type-check`, touched E2E specs; dedicated-type E2E specs unedited |
| 7 | Scoped Vitest, type-check |
| 8 | New specs pass, docs build |

**What stays until when**

| Item | Lives until |
| --- | --- |
| `notificationProviderTypes` table with all current fields (`HasToken`, `OriginBoundToken`, `SelfHostedServer` and so on) | Commit 4. It then becomes the policy table, keeping `FlagKey`, its default and the dedicated rows |
| `previewPlaceholders`, Discord and Slack validators with their hooks | Commit 4 |
| Discord without a switch (`FlagKey: ""`) | Commit 5 |
| `Flag...ServiceEnabled` constants | Commit 5 |
| `testdata/notification_provider_types.json` | Content unchanged through commit 5, because `notificationProviderMeta.test.ts` reads it. Deleted in commit 6 |

**Existing tests that change**

| Commit | Tests |
| --- | --- |
| 2, 3 | None |
| 4 | `notification_provider_types_fixture_test.go` is deleted; the golden test replaces its Go half. `TestPreviewPlaceholders_BuildUnderHermesConstructionChecks` loops over the catalogue. Tests of removed helpers and hooks: `notification_provider_types_test.go`, `notification_provider_discord_only_test.go`, `notification_provider_blocker3_test.go`, `notification_service_json_test.go`, `notify_destination_save_test.go`, parts of `notification_service_test.go`. Tests that assert stored `url` or `token` columns, or `url` in a response |
| 5 | `notification_feature_flags_test.go`, the type switch tests, and `TestFeatureFlags_EndpointAgreesWithDispatchWhenEnvFalseAndNoRow`, which derives keys from the old pattern. **`TestFeatureFlags_RemovedSwitchesAreNotStoredOrListed` stays unedited** |
| 6 | `notificationProviderMeta.test.ts`, `Notifications*.test.tsx`, and the seven types' E2E specs |

After commit 4 the old form still saves, through the old request mapping, but no longer pre-fills addresses. That state exists only inside the PR.

Then the full Definition of Done once, by `qa-security`, including CodeQL and Trivy because this is a feature.

**Rollback:** revert the merge **before** it reaches users. Once an instance has migrated, reverting the code alone leaves its generated providers unable to send (3.2.3). Fix forward, or restore a backup taken before the update.

**Contingency:** if migration problems appear in review, commits 1 to 3 stand alone. The feature still merges only when complete.

---

## 6. Priorities & Ordering

**This work comes first**, by explicit user instruction on 2026-12-26.

**Paused:** the approved certificate clean-up feature (#2357), at `docs/plans/archive/2026-12-26_delete-unused-certificates_spec.md`. It is ready to resume unchanged, except for its removal deadline and code line references, which need a fresh check. Its prerequisites #2459 and #2460 are paused with it unless the user decides otherwise.

> **Needs a user decision: #2459 is open and rated high.** An uploaded certificate can be overwritten when an automatic one exists for the same domain. `CLAUDE.md` puts high-severity fixes ahead of work in progress. The instruction to put this feature first overrides that, but it may not have been given with #2459 in mind. **Recommendation:** ship #2459 as its own small PR first. It shares no files with this work and does not need the rest of the certificate feature. They must not be implemented at the same time in one working tree.

| Order | Item | Severity | Decision |
| --- | --- | --- | --- |
| 1 | #2459, uploaded certificate overwritten | **High** | Own PR. Recommended first; user decides |
| 2 | This feature | | One PR |
| 2 | N1: some provider addresses are not treated as secret (2.3) | Medium | In this PR, commit 4 |
| 2 | N2 = #2439, invalid settings accepted on save | Low | In this PR, commit 4. Closes it |
| 2 | N3: provider type switches can be changed only by API call, unaudited | Low | In this PR, commit 5. `/feature-flags` itself stays unaudited, see N5 |
| 2 | N4: `ARCHITECTURE.md` names an older module version | Low | In this PR, commit 8 |
| Later | N5: `PUT /feature-flags` writes no audit entry for flags other than Cerberus | Low | Out of scope. File as an issue |
| Later | N6: hardening for one setting on a dedicated screen | Low | Out of scope because of D2. Track in a private advisory, not a public issue |
| Later | #2440, #2370, #2365, #2140 | Low | Already open. Take #2140 along if the moved form code touches those labels |
| Later | #2357 with #2460 | Medium | Resume after this PR |

No new critical or high finding came out of this research. #2376 (possible data races) is also labelled high; it was already open and does not affect this work.

---

## 7. Risks

| Risk | Mitigation |
| --- | --- |
| Migration breaks saved providers | Exact copy, no validation, per-row failure, in-memory reading of old rows, request-equality tests |
| A code path still reads the old columns | Full reader list (3.2.1); an unopened version 1 row is an error; tests on migrated rows |
| Downgrade stops providers | Documented; backup advised; edits made on the older version survive a later update. Needs acceptance (A7) |
| Admins miss seeing the saved address | The name identifies a provider. Slack's webhook address is already hidden today; its optional channel label is removed, so its name is the only identifier left |
| A Hermes update changes security behaviour | Golden catalogue test; new types arrive off |
| Generic code weakens network safety | No new transport; self-hosted flag pinned; Matrix covered by address tests |
| Dedicated types affected | Unedited E2E specs as the regression check |
| Mixed-language forms | Existing translations kept; English only for new providers |
| Notifiarr delivery unconfirmed upstream | Off by default; docs say so |

---

## 8. Decisions for Approval

| # | Question | Recommendation |
| --- | --- | --- |
| A1 | Move the seven existing ordinary types to the generated form too, not only new ones? | **Yes.** It is the only way to close the secret gap and to retire the static list. |
| A2 | Stop showing these saved values to admins, in the UI and the API: **Discord webhook URLs, custom webhook URLs, the full ntfy URL including server and topic, and the Pushover user key**? | **Yes.** Follows from `Setting.Secret`. To change one, it must be entered again in full. API clients get an empty `url` for all seven existing ordinary types. Gotify's address and Telegram's chat ID stay visible, now under `settings`. **Slack's optional channel name is removed**; it was only a label and was never sent. |
| A3 | "Current ones start on": the 11 types supported today, or only those with a saved provider? | **All 11.** Same as today, so nothing disappears from "Add provider" after an update. |
| A4 | Hide the "for testing" address of Telegram, Pushover and Notifiarr? | **Yes.** Not exposed for Telegram and Pushover today, and it receives the credential. |
| A5 | Offer Matrix and Notifiarr now? | **Yes, switched off.** Notifiarr was deferred earlier. To keep deferring it, exclude it in the policy table. |
| A6 | Fix #2459 before starting? | **Yes** (section 6). |
| A7 | Accept that **going back to an older version stops alerts from all seven ordinary types** until a backup from before the update is restored, or every provider is entered again? | **Yes**, with a clear note in the docs. Keeping the old columns filled would avoid it, but would keep the secrets unencrypted. |

---

## 9. Acceptance Criteria

1. "Add provider" lists exactly the enabled types. After an update from the current version, those are today's types.
2. Matrix can be switched on, added, tested and edited without a Matrix-specific form or send branch.
3. For every generated type, no `Secret` value appears in any API response, log line or unencrypted column when an encryption key is set.
4. Host-provided and hidden settings are absent from the API and refused in requests.
5. All seven existing types send identical requests before and after migration, and after restoring an older backup.
6. Changing a server address never sends a stored secret to the new server unless it is entered again.
7. Private, loopback and reserved-port destinations are refused for generated types exactly as for existing ones.
8. Switching a type off stops sending, keeps its providers, and blocks new ones. Switching it on again resumes sending.
9. Email, Web Push, Apprise and Pinglet E2E specs pass unedited.
10. A Hermes update that changes the catalogue fails the golden test.
11. #2439's example (a Telegram token with invalid characters) is refused on save, on the right field.
12. A leftover `false` row under the old Discord key does not switch Discord off.
13. A provider repaired on an older version after a downgrade sends to its new details after updating again.
14. Send Test, template edits, the start-up template check, preview and the private-network hint work on migrated providers, and behave as listed in 3.2.1 when a secret cannot be read.
15. The Definition of Done passes: targeted E2E, GORM scan, patch coverage, CodeQL, Trivy, lint including `make lint-backend`, at least 85% coverage, type-check and builds.
