# Delete Unused Certificates (GitHub #2357)

**Status:** Revision 6, approved by supervisor (all rounds); ready for implementation
**Type:** `feat` (user-submitted issue)
**Branch:** `feat/delete-unused-certificates`, PR into `development`
**Closes:** #2357, #2230
**Depends on:** two prerequisite PRs that merge first

- #2459, keep uploaded certificates (section 6.1)
- #2460, complete Caddy backups (section 6.2)

---

## 1. Introduction

### 1.1 Request

> It would be great if users could delete certificates that are no longer in use directly from the certificates page. At the moment, I have to use the command line and delete them manually, which is quite a hassle.

### 1.2 Summary

Charon already has single delete, bulk delete, a pre-delete backup and confirmation dialogs. Two things are missing:

1. **Leftover valid Let's Encrypt / ZeroSSL certificates cannot be deleted in the UI.** The frontend hides delete for them, whether or not a host still needs them. This is the case that sends users to the command line.
2. **Charon cannot tell whether an automatic certificate is in use.** `in_use` looks only at `certificate_id`, which automatic certificates never set. Every one of them reports `in_use: false`, including those serving live sites.

Simply showing the button would therefore let users delete live certificates. The core of this work is a correct backend usage check. The button is the small part.

### 1.3 Goals

| # | Goal |
|---|---|
| G1 | The backend decides whether a certificate is unused, and enforces it atomically at delete time. |
| G2 | One button on the Certificates page opens a review dialog listing unused certificates. One confirmation deletes them. |
| G3 | When a certificate is in use, the UI and API name the hosts that need it. |
| G4 | If usage cannot be determined, the certificate is treated as in use. |
| G5 | A deleted certificate stays deleted, including wildcard certificates. |

### 1.4 Non-goals

- Automatic or scheduled cleanup, and badges or banners prompting users to clean up.
- A force-delete option for certificates in use.
- Revoking certificates at the CA.
- Deleting certificates automatically when a proxy host is deleted.

---

## 2. Research Findings

### 2.1 Where certificates live

| Kind | `provider` | Source of truth | How Caddy uses it |
|---|---|---|---|
| Uploaded | `custom` | `ssl_certificates` row (PEM and encrypted key) | Loaded with `load_pem`, only when an enabled host references it by `certificate_id` (`backend/internal/caddy/config.go:433-460`) |
| Automatic | `letsencrypt`, `letsencrypt-staging` | Files under `<CaddyConfigDir>/data/certificates/<issuer>/<name>/` | Managed by Caddy **by domain name**, never by `certificate_id` |

- `CertificateService.SyncFromDisk` (`certificate_service.go:167`) walks the `.crt` files and mirrors them into `ssl_certificates`, one row per certificate name. Every non-staging issuer is labelled `letsencrypt`, including ZeroSSL and Caddy's internal issuer.
- A start-up sweep clears any `certificate_id` that points to a `letsencrypt` row (`routes.go:175-196`). A foreign key can therefore never prove that a production automatic certificate is in use.

### 2.2 References to certificates

`models.ProxyHost` and `models.RedirectionHost` are the only models with a `CertificateID`. Both also have a comma-separated `DomainNames`, which drives automatic issuance.

### 2.3 What exists and is reused

| Piece | Location |
|---|---|
| `DELETE /api/v1/certificates/:uuid`, `POST /api/v1/certificates/bulk-delete` (admin only) | `routes.go:1404-1405`, `certificate_handler.go:440,654` |
| One backup per request, disk-space check, 409 while a backup runs | `backupBeforeDelete`, `certificate_handler.go:528` |
| Backup of the database and `<database directory>/caddy/**`, best effort for the latter (see F9) | `backup_service.go:1361-1391` |
| Atomic "delete only if no foreign key" SQL | `deleteIfUnreferenced`, `certificate_service.go:763` |
| Database-wide write lock, also taken by host writes | `database.WithWriteLock` |
| Foreign key error detection | `database.IsForeignKeyViolation`, `database/fk.go` |
| Domain normalization | `domainname.NormalizeDomain` |
| "Exactly one extra label" wildcard match | `coversOneLabel`, `proxyhost_match.go` |
| Page, list and dialogs | `pages/Certificates.tsx`, `components/CertificateList.tsx`, `components/dialogs/*CertificateDialog.tsx` |
| Chunked bulk client | `bulkDeleteCertificates`, `api/certificates.ts` |

### 2.4 Defects in the affected path

| ID | Defect | Evidence | Effect |
|---|---|---|---|
| F1 | Automatic certificates of live hosts report `in_use: false`. The UI offers delete for them when they are `expiring`, `expired` or staging. | `certificate_service.go:340-348,699`; `frontend/src/utils/certificateUtils.ts` | A live certificate and its key can be deleted. |
| F2 | The list and detail ignore redirection hosts when computing `in_use`. | `certificate_service.go:343,591` | The UI offers a delete that the server refuses. |
| F3 | The list and detail ignore the error from the host query. | `certificate_service.go:343,591` | A database error makes everything look unused. |
| F4 | File removal looks for `<domains>.crt`. Caddy stores `*.example.com` as `wildcard_.example.com.crt`. | `certificate_service.go:794`; certmagic v0.25.6 `KeyBuilder.Safe` | The row is deleted, the file stays, and the next sync recreates the row. |
| F5 | File removal errors are logged but reported as success. | `certificate_service.go:796-809` | Same as F4 when permissions are wrong. |
| F6 | Redirection host writes do not invalidate the certificate cache. | Only `ProxyHostService` has the hook | Usage can be stale for up to 5 minutes. |
| F7 | The detail dialog has no `path_prefix` (#2230). | `AssignedHostInfo`, `certificate_service.go:104` | Two hosts on one domain look the same. |
| F8 | `docs/features/ssl-certificates.md` says deleting a host also removes its certificate. No code does this. | "Smart Certificate Cleanup" section | Explains why users find leftovers. |
| F9 | The pre-delete backup can omit certificate files and still succeed. A failure in the `caddy` directory is only logged, the walk stops at its first error, and a custom `CHARON_CADDY_CONFIG_DIR` is not backed up. | `backup_service.go:1387-1391,1527` | The promised safety copy may not exist. **General fix in a separate PR, see 6.2.** |
| F10 | The certificate sync can overwrite an uploaded certificate. | `certificate_service.go:226` | Data loss. **Separate PR, see 6.1.** |
| F11 | After a restore, the safety backup made just before it loses its type and can be deleted by cleanup. | `rehydrateOnConnection`, `CleanupOldBackups` | The way back from a bad restore can disappear. **Fixed with F9, see 6.2.** |

### 2.5 Caddy behaviour relied on

Checked against Caddy v2.11.9 (the version pinned in `Dockerfile`) and certmagic v0.25.6 sources:

- When a config reload drops a name, Caddy evicts that managed certificate from memory (`caddytls/tls.go`, `RemoveManaged`). An orphaned file is not being served.
- By default, a managed wildcard also covers its one-level subdomains, and Caddy skips individual certificates for them (`managingWildcardFor`). A wildcard can therefore be needed by a host that never mentions it.
- If a managed certificate's files are missing at renewal, certmagic requests a new one. Deleting a live certificate is usually recoverable, but it consumes CA rate limits and causes an outage if issuance fails.
- Caddy's storage cleanup removes automatic certificates about 14 days after expiry. Anything the conservative rules keep will go away on its own.
- Caddy renews when about a third of the lifetime remains. For 90-day certificates that is day 30, which is also when Charon starts showing `expiring`.
- Let's Encrypt has announced shorter default lifetimes: 64 days from 2027-02-10 and 45 days from 2028-02-16. Renewal then happens with about 21 and 15 days left, so healthy live certificates will show as `expiring` for days before renewal.

---

## 3. Technical Specification

### 3.1 Definition of "unused"

Usage has three states: `in_use`, `unused`, `unknown`. **Only `unused` can be deleted.**

A certificate is `in_use` if any rule matches. Disabled hosts count, because they can be turned back on.

| Rule | Applies to | Condition | `match` |
|---|---|---|---|
| R1 | All | A proxy or redirection host has `certificate_id` equal to this certificate | `assigned` |
| R2 | Automatic | A host lists a domain equal to one of the certificate's names | `domain` |
| R3 | Automatic | The certificate has a wildcard name and a host lists a domain exactly one label below it | `domain` |

**Uploaded or automatic:** a row counts as uploaded if its provider is `custom`, or if it has an encrypted private key, a fingerprint, or a key in the legacy plaintext `private_key` column. The sync never fills these, so on a `letsencrypt*` row they mark an upload that the #2459 defect converted. Every other row is automatic. This rule lives in one backend helper, added by the #2459 fix, and the API exposes the result as `uploaded`.

The certificate's names are the union of its `Domains` column and the common name and DNS names in the stored PEM, normalized with `domainname.NormalizeDomain`.

It is `unknown` if:

- the host tables cannot be read, or
- an automatic certificate yields no names, or
- an automatic certificate has a name with `*` anywhere except as a single leading label (such as `*.*.example.com`). Host validation rejects these, but old rows may contain them.

Otherwise it is `unused`.

**Worked examples**

| Certificate | Hosts | Result | Why |
|---|---|---|---|
| Auto `app.example.com` | None on that domain | `unused` | The #2357 case |
| Auto `app.example.com`, any status | `app.example.com` | `in_use` | R2 |
| Auto `app.example.com` | `app.example.com`, disabled | `in_use` | Needed when re-enabled |
| Auto `*.example.com` | `app.example.com` only | `in_use` | R3 |
| Auto `*.example.com` | `a.b.example.com` only | `unused` | Wildcards cover one label |
| Auto `app.example.com` | `*.example.com` only | `unused` | Caddy manages only the wildcard name |
| Auto `app.example.com` | `app.example.com` using an uploaded certificate | `in_use` | Conservative: Caddy falls back to automatic if the upload cannot load |
| Uploaded, not attached | A host whose domain it covers | `unused` | Caddy never loads unattached uploads |
| Uploaded | Redirection host references it | `in_use` | R1 |
| Auto `*.*.example.com` | Any | `unknown` | Coverage cannot be judged with a one-label rule |
| Upload converted by the #2459 defect, not attached | A host on its domain | `unused`, `uploaded: true` | Caddy does not load it; never preselected |

**Behaviour change:** expiring, expired and staging certificates for a domain that still has a host were deletable and are now protected. This is the F1 fix.

### 3.2 Database and model

No schema change or migration.

SQLite foreign keys **are** enforced on every connection (`connectionPragmas` in `database/database.go`), and both `certificate_id` references are declared (`database/integrity.go`). The explicit usage check is still needed for two reasons: automatic certificates have no such reference, and the user must be told which hosts are affected.

- Keep the `NOT EXISTS` conditions on the DELETE as defence in depth.
- If the DELETE still fails with `database.IsForeignKeyViolation`, return `ErrCertInUse` (409), not a 500. The host list may then be empty, and the UI falls back to a generic message.
- Correct the comment at `certificate_service.go:65-68`, which says foreign keys are not enforced.

### 3.3 Backend design

New file `backend/internal/services/certificate_usage.go`:

```go
type CertificateUsage string // "in_use" | "unused" | "unknown"

// usageSubject is what the usage rules need to know about one certificate.
type usageSubject struct {
    id       uint
    uploaded bool
    names    []string
}

func newUsageSubject(cert *models.SSLCertificate) usageSubject

// loadCertificateUsageIndex reads both host tables through db, which may be a transaction.
func loadCertificateUsageIndex(db *gorm.DB) (*certificateUsageIndex, error)

func (i *certificateUsageIndex) lookup(s usageSubject) (CertificateUsage, []AssignedHostInfo)
```

- Keep the `HasTable(&models.RedirectionHost{})` guard used by `IsCertificateInUse`.
- Select only the needed columns.
- Return each host once. `assigned` wins over `domain`.

Extended host type, used by every response that names hosts:

```go
type AssignedHostInfo struct {
    UUID        string `json:"uuid"`
    Name        string `json:"name"`
    DomainNames string `json:"domain_names"`
    PathPrefix  string `json:"path_prefix,omitempty"`
    Kind        string `json:"kind"`    // "proxy_host" | "redirection_host"
    Match       string `json:"match"`   // "assigned" | "domain"
    Enabled     bool   `json:"enabled"`
}
```

**`CertificateService` changes**

| Method | Change |
|---|---|
| `ListCertificates` | Certificate data stays cached. Usage is computed from the database on every call and applied to the returned copy (fixes F2, F6). The cache keeps each entry's `usageSubject` in an unexported field. If the index cannot load, log it and return every entry as `unknown` with `in_use: true` (fixes F3), so the page still opens. |
| `GetCertificate` | Uses the same index, with the same fallback. |
| `IsCertificateInUse`, `IsCertificateInUseByUUID` | Replaced by `CertificateUsageByUUID(uuid) (CertificateUsage, []AssignedHostInfo, error)`. Remove the old methods and move their tests. |
| `DeleteCertificate` | Takes the verified file list. See 3.4. |
| `UpdateCertificate` | Fills usage from the index instead of discarding the error. |
| `deleteIfUnreferenced` | Kept for `SyncFromDisk` only. There the file is already gone, so the foreign-key check alone is correct. The cleanup skips names in the removal area (3.4). |
| `removeACMEFiles` | Replaced by the move-aside steps in 3.4. |
| `CertificateFiles(uuids)` (new) | Returns the files that a delete would remove, for the backup check in 3.4. Empty for uploaded certificates. |
| `RecoverRemovedCertificates()` (new) | Start-up cleanup after a crash. See 3.4. |

New sentinel errors: `ErrCertUsageUnknown`, `ErrCertFileRemoval`. `ErrCertInUse` is returned through a type carrying the hosts, and `errors.Is(err, ErrCertInUse)` must keep working:

```go
type CertificateInUseError struct{ Hosts []AssignedHostInfo }
```

### 3.4 Delete sequence

```text
Handler
  1. Usage pre-check
       single: not found -> 404, in use / unknown -> 409, no backup
       bulk:   record those items as failed and continue with the rest;
               if none remain, answer 200 without a backup
  2. List the files of the remaining certificates, then make one backup
     that must contain them      files missing    -> 500, nothing deleted
  3. Service.DeleteCertificate(uuid, verifiedFiles), for each certificate:

     a. Locate the certificate's directories (outside the lock)
                                 a file not in verifiedFiles -> abort
     b. WithWriteLock {
          load row               missing -> not found
          re-read located dirs   no longer this certificate, or a file
                                 not in verifiedFiles -> abort
          usage check            in use / unknown -> abort
          delete row (NOT EXISTS conditions kept)
          rename each directory into the removal area
        } commit
     c. Any error, failed commit or panic -> rename everything back
        Success -> delete the removal area, InvalidateCache
```

#### Files are moved, not deleted, until the commit succeeds

Caddy needs the `.crt`, `.key` and `.json` together, and one name can have both a production and a staging copy. Deleting files one by one could destroy a key and then fail. Renaming whole directories is reversible.

- **From:** `<caddy data>/certificates/<issuer>/<name>/`
- **To:** `<caddy data>/charon-removed-certificates/<operation id>/<issuer>/<name>/`, created with mode `0700`. It is outside `certificates/`, so neither the sync nor Caddy reads it.
- If a rename fails, including across filesystems, undo the earlier ones, roll back the row and return `ErrCertFileRemoval`. Do not fall back to copying.
- **Undo when the original path exists again** (Caddy requested a new certificate meanwhile): keep the new directory and delete the moved one.
- **Run the undo in a `defer`** set up outside the transaction before the first rename, and skipped only after a successful commit. It then also covers a panic between the rename and the commit.
- **If the undo itself fails:** log an error and leave the moved files in place for start-up recovery. Never delete them.
- **Protect such files while Charon keeps running.** The next sync would find no `.crt` under `certificates/` and delete the row as stale (`certificate_service.go:300-318`). Start-up recovery would then see no row and delete the files too. The stale-row cleanup must therefore skip every certificate name present in the removal area. If the removal area cannot be read, or a certificate in it cannot be identified, skip the whole stale-row cleanup for that sync.
- **If the user deletes that certificate again:** `CertificateFiles` also lists its files in the removal area, so the backup check covers them. After the commit they are deleted with the rest.
- **If the final cleanup fails after the commit:** the delete still succeeds. Log a warning; start-up recovery retries.

**Start-up recovery** runs once, before the first sync and before requests are served. For each leftover directory:

| Automatic row for that name | Meaning | Action |
|---|---|---|
| Exists, original path is free | Stopped before the commit, or the undo failed | Move the directory back |
| Exists, original path exists again | Caddy requested a new certificate meanwhile | Keep the new directory and delete the moved one, as the undo does |
| Missing | Stopped after the commit | Delete the directory |
| Cannot be read | Unknown | Leave it and log |

#### Finding the files

- Extract the name derivation in `SyncFromDisk` (common name, else first DNS name) into one helper. Walk the certificate root, parse each `.crt` and match on that name. This handles wildcards without copying certmagic's naming rules.
- Move every issuer's copy. An unused name is unused for all of them.
- Paths come only from this walk, never from input. Move a directory only if it is exactly `<issuer>/<name>` below the root and has no `.crt` for another name. Otherwise return `ErrCertFileRemoval`.
- Usage is checked against the names in the files about to be moved as well as those in the row.
- Uploaded certificates, including converted ones, have no files. Skip these steps, so that a live automatic certificate for the same domain is not touched.

#### The backup must contain the files

`BackupServiceInterface` gets a method for this delete:

```go
// CreatePreDeleteBackup makes a pre_delete backup and fails with ErrBackupIncomplete
// unless every file in requiredFiles is listed in the archive's manifest.
CreatePreDeleteBackup(requiredFiles []string) (*models.BackupRecord, error)
```

- The handler passes `CertificateFiles(uuids)`, which lists every regular file in the directories that would be moved. The service maps each path to its archive path and checks the in-memory manifest before it reports success.
- Map paths with the backup service's own `CaddyDir`, which #2460 takes from the configuration and makes absolute. **Its symlinks are not resolved.** The certificate service also uses the configured path unresolved, so make each required path absolute and take it relative to `CaddyDir`. A path outside `CaddyDir` counts as missing. Resolved paths are used only inside the backup, to walk folders and to guard against overlap.
- **The delete accepts only verified files.** The handler passes the same list to `DeleteCertificate(uuid, verifiedFiles)`. Every file located for the move must be in it. If another file has appeared since, such as a second issuer's copy, abort that certificate with `ErrBackupIncomplete` and move nothing. A retry makes a new backup. Files on the list that have since disappeared are not an error.
- An incomplete archive is removed and not recorded, and nothing is deleted. For a bulk request this applies to the whole batch.
- **What #2460 already solves:** a custom `CHARON_CADDY_CONFIG_DIR` is backed up, and one unreadable file no longer hides the files after it. A healthy instance should therefore not fail this check. The exception is a folder link inside the Caddy folder (6.2, known limits): its certificates are not in the backup, so deleting them is refused.
- **Why the check stays:** it is the last safeguard before a permanent delete, and it does not depend on the cause. It catches a certificate file that cannot be read completely, one that vanished during the backup, a storage directory that is not mounted, and any later regression in the backup code.
- **Unrelated gaps do not block a delete.** #2460 makes a `pre_delete` backup fail if any file is missing. `CreatePreDeleteBackup` replaces that with this narrower rule: fail if a required file is missing, otherwise keep the archive and mark it incomplete. This holds for every read problem, including one part way through a file, because #2460 records that file as missing instead of failing the backup. Only database errors and errors writing the archive still stop the delete.
- Files that vanish between listing and reading are skipped. If a required file vanished, the check catches it.

#### Locking

- Host writes take the same write lock. A host for this domain is either saved first and seen by the check, or saved afterwards, in which case Caddy requests a new certificate.
- All queries inside must use `tx`. The pool has one connection, so other requests wait. For that reason the directory walk runs before the lock, and only the located files are re-read inside it.
- Do not take `cacheMu` inside the transaction. `SyncFromDisk` holds it while writing to the database.

### 3.5 API contract

No new endpoint. The client sends the exact UUIDs the user confirmed. An endpoint meaning "delete whatever is unused now" could delete something the user never saw.

#### `GET /api/v1/certificates`

Three added fields per item: `usage`, `uploaded` and `assigned_hosts`. `in_use` is `true` for both `in_use` and `unknown`, so existing clients stay safe.

```json
{
  "uuid": "3f2b8c1e-5a4d-4e7f-9b1a-2c3d4e5f6a7b",
  "domains": "app.example.com",
  "provider": "letsencrypt",
  "status": "valid",
  "in_use": true,
  "usage": "in_use",
  "uploaded": false,
  "assigned_hosts": [
    {
      "uuid": "9a8b7c6d-1e2f-4a3b-8c4d-5e6f7a8b9c0d",
      "name": "My App",
      "domain_names": "app.example.com",
      "kind": "proxy_host",
      "match": "domain",
      "enabled": true
    }
  ]
}
```

`assigned_hosts` is always an array. `GET /api/v1/certificates/:uuid` gains `usage`, `uploaded` and the extra host fields.

#### `DELETE /api/v1/certificates/:uuid`

| Status | `error_code` | When |
|---|---|---|
| 200 | | `{"message": "certificate deleted"}` |
| 400 | | Invalid ID |
| 404 | | Certificate not found |
| 409 | `certificate_in_use` | In use. Includes `assigned_hosts` |
| 409 | `certificate_usage_unknown` | Usage could not be determined |
| 409 | `backup_in_progress` | Unchanged, with `Retry-After` |
| 500 | `certificate_file_removal_failed` | Files could not be moved aside. The certificate and its files are kept |
| 500 | `certificate_backup_incomplete` | The backup does not contain the certificate's files. Nothing is deleted |
| 500 | | Other backup or database failure |
| 507 | | Not enough disk space for the backup |

```json
{
  "error": "certificate is in use by one or more hosts",
  "error_code": "certificate_in_use",
  "assigned_hosts": [
    { "uuid": "...", "name": "My App", "domain_names": "app.example.com", "kind": "proxy_host", "match": "domain", "enabled": true }
  ]
}
```

A wildcard needed by other hosts returns `certificate_in_use` and lists those hosts. Error bodies never include file paths or raw errors.

The numeric ID form stays supported. Resolve it to a UUID first so both forms share one code path.

#### `POST /api/v1/certificates/bulk-delete`

The request and response shape are unchanged. `reason` gains `usage_unknown`; file removal failures report `error`. An incomplete backup fails the whole request with `certificate_backup_incomplete`. A file that appears after the backup fails only its own certificate, as `error`. Items that are already in use, unknown or missing before the backup are reported in `failed`, and no backup is made if nothing remains. Each remaining certificate is re-checked in its own transaction. No restriction is added for "unused only" because the server already enforces it for every delete.

### 3.6 Frontend design

#### Certificates page

```text
SSL Certificates                 [ Delete unused ]  [ + Add Certificate ]
```

- "Delete unused" is a secondary button in the page header. It has no count and no highlight.
- With no unused certificates it is disabled with the tooltip "No unused certificates". Use `aria-disabled` so the tooltip stays reachable by keyboard.
- Show it only to admins (`useAuth().user?.role === 'admin'`), matching the endpoint.

#### `DeleteUnusedCertificatesDialog.tsx` (new, in `components/dialogs/`)

```text
Delete unused certificates
No proxy host or redirection host needs these certificates.

  Automatic certificates
  [x] old.example.com        Let's Encrypt    Expires 3/14/2027
  [x] *.retired.example      Let's Encrypt    Expired

  Uploaded certificates
  Charon cannot get these back for you. Select only the ones you no longer need.
  [ ] Company wildcard       Custom           Expires 6/1/2027

! This cannot be undone from this page. Charon makes a backup first.

                                   [ Cancel ]  [ Delete 2 certificates ]
```

1. **Fresh data:** opening the dialog refetches the list and shows a spinner until it finishes. If the refetch fails, show an error with Retry and no delete button.
2. **Defaults:** certificates with `uploaded: false` are selected. Uploaded ones are not, because their private key may exist nowhere else. Group and preselect by `uploaded`, never by `provider`. For a converted upload (`uploaded` is true but the provider is not `custom`), add: "Charon replaced this uploaded certificate by mistake. The original can only be recovered from a backup."
3. **Confirm:** the button states the number selected and is disabled at zero. Initial focus is on Cancel. No typed confirmation.
4. **While deleting:** buttons are disabled and the dialog cannot be closed.
5. **Result:** full success closes with the existing success toast. Partial failure closes with the existing partial toast. The refetched list then shows which hosts need the remaining certificates. If the whole request fails, the dialog stays open with the server's message.

Use the existing `Dialog`, `Checkbox`, `Button` and `useBulkDeleteCertificates`.

#### `CertificateList.tsx` and `certificateUtils.ts`

- `isDeletable(cert)` becomes `cert.usage === 'unused'`. A missing `usage` is not deletable.
- Every row gets a checkbox and a trash button, enabled only if deletable. Remove `isInUseDeletableCategory` and the repeated provider and status conditions.
- The disabled tooltip names what needs the certificate:
  - "Needed by My App, Blog and 2 more", with "(turned off)" after disabled hosts. Show at most three names, falling back to the domain when a host has no name.
  - `unknown`: "Charon could not check whether this certificate is in use, so it cannot be deleted right now."
- `DeleteCertificateDialog`: add text for a valid unused automatic certificate: "No host uses this certificate. If you add a host for this domain later, Charon will request a new one." Rewrite the expiring text, since it now applies only to unused certificates.
- `CertificateDetailDialog`: show `path_prefix` (already supported by the component) and the host kind. Change the empty text to "Not needed by any host".

#### API client and errors

- `api/certificates.ts`: add `usage`, `uploaded` and `assigned_hosts` on `Certificate`, the new `AssignedHost` fields, and `usage_unknown` in `BulkDeleteFailureReason`.
- `api/errorBody.ts`: add `certificateDeleteErrorMessage(err, t, fallback)`, following the existing coded-message helpers. It names hosts for `certificate_in_use` and has text for the incomplete-backup and file-removal codes. Use it for single delete here and in `ProxyHosts.tsx`.
- Add new strings to all 28 locales, with a locale key test like `pathPrefixLocales.test.ts`. Update `certificates.noteText`, `deleteInUse` and `deleteConfirmExpiring` in every locale.

### 3.7 Requirements (EARS)

| ID | Requirement |
|---|---|
| R-1 | WHEN certificates are listed, THE SYSTEM SHALL report each one's usage computed from current host data. |
| R-2 | WHILE a proxy or redirection host, enabled or not, needs a certificate under R1 to R3, THE SYSTEM SHALL refuse to delete it and name the hosts. |
| R-3 | IF usage cannot be determined, THEN THE SYSTEM SHALL report the certificate as in use and refuse to delete it. |
| R-4 | WHEN an admin confirms the unused-certificates dialog, THE SYSTEM SHALL make one backup per request and delete only the selected certificates that are still unused. |
| R-5 | IF the backup fails or does not contain the files of every automatic certificate in the request, THEN THE SYSTEM SHALL delete nothing. |
| R-6 | WHEN an automatic certificate is deleted, THE SYSTEM SHALL remove its files for every issuer, so that it does not reappear. |
| R-7 | IF a certificate's files cannot all be moved aside, or the database change fails, THEN THE SYSTEM SHALL put the files back, keep the certificate usable and report the failure. |
| R-8 | WHEN the dialog opens, THE SYSTEM SHALL leave uploaded certificates unselected, including those converted by the #2459 defect. |
| R-9 | WHEN Charon starts after an interrupted delete, THE SYSTEM SHALL put back or finish removing the moved files, according to whether the certificate still exists. |

### 3.8 Edge cases

| Case | Behaviour |
|---|---|
| Host created after the dialog opened | Reported as `in_use` in the bulk result; the certificate is kept |
| All selected certificates came into use before the backup | 200 with every item in `failed`; no backup |
| Certificate already deleted by another admin | `not_found`; the rest continue |
| Uploaded certificate not attached yet | Listed as unused but not selected |
| Host domain renamed | The old name's certificate becomes unused |
| More than 200 selected | Existing client chunking; one backup per chunk |
| Backup or restore running | 409; the dialog stays open and shows the message |
| Domain case or trailing dot differs | Normalized before comparing |
| Production and staging files for one name | Both moved together, or neither |
| Deleted file reappears because a sync had already read it | The next sync removes the stale row |
| Non-admin | Button hidden; server returns 403 |
| A host is deleted, its certificate is deleted, then Caddy rejects the new configuration and the host is put back (`ReinsertDeleted`) | The certificate stays deleted. The host returns without its `certificate_id`, which is already logged. An automatic certificate is requested again. An uploaded one must be uploaded again or restored from the pre-delete backup. Accepted: the window is short, and closing it would mean holding the lock during a Caddy reload |
| A restore runs after the pre-delete backup but before the delete takes the lock | The delete re-reads the row and hosts from the restored database. It answers 404, 409 or deletes, depending on that data |
| A restore runs after the delete | The restored data wins, so the certificate can return |
| A backup runs while files are moved aside | The archive may contain the removal area. Start-up recovery handles it after a restore, using the table in 3.4 |

### 3.9 Risks

| Risk | Severity | Mitigation |
|---|---|---|
| A live certificate is judged unused | High | Conservative rules, `unknown` state, re-check under the write lock, table-driven tests, verified backup |
| Charon's rules drift from Caddy's | Medium | The rules only need to be stricter than Caddy's. Add a test that runs `GenerateConfig` on shared fixtures and asserts every generated policy subject is reported as `in_use` |
| Users cannot delete a certificate they consider unused | Low | The tooltip names the host. Caddy removes expired leftovers on its own |
| Large batches hold up other requests | Low | The directory walk is outside the lock, and each certificate has its own short transaction |
| A delete is interrupted | Low | Files are moved, not deleted, and start-up recovery finishes or undoes the work |
| The backup check blocks a legitimate delete | Low | #2460 removes the common causes; only the certificate's own files count; the error is clear and a retry is safe |

`services` already imports `caddy`, so the drift test must use the external `caddy_test` package in `backend/internal/caddy`, as `nameless_forward_generation_test.go` does. Its fixtures must include: a wildcard host, a wildcard plus a covered subdomain, a disabled host, a path-prefixed host sharing a domain, a redirection host, mixed case and a trailing dot, a DNS-challenge host, a multi-credential provider and an IP address host. Policy subjects that are IP addresses are excluded from the assertion, because the sync does not list those certificates.

---

## 4. Implementation Plan

### Phase 1: Playwright

New file `tests/certificate-delete-unused.spec.ts`, run with `--project=firefox`:

1. The button opens a dialog listing an unattached uploaded certificate, unselected (real API).
2. Selecting it and confirming deletes it; it stays gone after reload.
3. Cancel changes nothing.
4. A certificate attached to a proxy host is absent from the dialog, and its row tooltip names the host.
5. An unused automatic certificate is preselected, a converted upload is not, and a certificate covered by a host is absent (mocked list response, since CI does not issue ACME certificates).
6. A mocked partial failure shows the partial toast.

The test database is shared. Real-API tests must deselect everything except the certificate they created.

Update tests that assert the old rule: "should not show delete button for valid production LE cert" (`certificate-delete.spec.ts:455`), "No checkbox for valid LE" (`certificate-bulk-delete.spec.ts:211`), and the in-use tooltip checks there and in `tests/core/certificates.spec.ts`.

### Phase 2: Backend

| Task | Complexity |
|---|---|
| Usage index, rules and table-driven tests covering every row in 3.1 | Medium |
| Apply usage to list, detail and update; `unknown` fallback | Medium |
| Backup that verifies required files | Medium |
| Locked delete; move aside, undo and start-up recovery | High |
| Handler codes, host names in 409, merged numeric and UUID paths | Low |
| Drift test against `GenerateConfig` | Low |

**Required tests**

| Area | Test |
|---|---|
| Stays deleted | `TestDeleteCertificate_UnusedAutomaticStaysDeletedAfterSync`, subtests `normal` and `wildcard`: real certificate files in certmagic's layout, delete, sync, then assert that no row or file returns |
| File failure | Two issuer copies, the second rename fails: both directories are complete and unchanged, and the row remains |
| File failure | An unreadable or unremovable file inside a directory: either everything is moved or nothing is |
| Commit failure | A forced commit error puts all files back |
| Undo conflict | The original path exists again: the new files are kept |
| Recovery | Each row of the recovery table in 3.4 |
| Failed undo | The undo fails, a sync runs, Charon restarts: the row survived the sync and the certificate is back in place |
| Panic | A panic between the rename and the commit puts all files back |
| Unverified file | A second issuer's copy appears after the backup: nothing is moved, and `ErrBackupIncomplete` is returned |
| Bulk pre-check | Mixed batch: failed items are reported and the rest deleted with one backup. Nothing deletable: no backup |
| Isolation | Other domains' files, and automatic files sharing a domain with an uploaded certificate, are untouched |
| Backup check fails | Required file unreadable, or gone before it is archived: `ErrBackupIncomplete`, and nothing is deleted |
| Backup check passes | Custom Caddy path: the delete succeeds. Unrelated file that cannot be opened, or fails part way through reading: the delete succeeds and the backup is marked incomplete |
| Symlinked Caddy folder | `CHARON_CADDY_CONFIG_DIR` is a symlink: the certificate's files are found in the backup and the delete succeeds |
| Folder link inside it | `caddy/data` is a link: `ErrBackupIncomplete`, and nothing is deleted |
| Foreign keys | With enforcement on (`openReferenceEnforcedDB`), a violation on DELETE returns `ErrCertInUse` |

**Concurrency tests:** use a fake backup service whose `CreatePreDeleteBackup` inserts a host. That places the write between the handler's pre-check and the write lock, where a real one can happen. The host has a matching domain and **no** `certificate_id`. Cover R2 (exact name) and R3 (wildcard certificate, one-label host), for proxy and redirection hosts, on single and bulk delete. Expect `certificate_in_use` for single and `in_use` for bulk, with the row and files intact.

For the bulk test to reach the locked check, the bulk loop must call only `DeleteCertificate` for each item. Remove today's `checkCertificateUsage` call inside the loop (`certificate_handler.go:677`). It runs after the backup and would catch the inserted host first. The bulk pre-check runs once, before the backup.

Keep `TestDeleteCertificate_BlocksReferenceAddedAfterLookup` as a test of the `NOT EXISTS` conditions only.

**Existing fixtures:** several delete tests write the text `pem` to a flat `<root>/<domain>.crt`. Matching by parsed identity ignores such files, so these tests would pass without testing anything. Add a helper that writes a real certificate, key and JSON in certmagic's layout, and convert them.

### Phase 3: Frontend

| Task | Complexity |
|---|---|
| Types, `isDeletable`, coded error helper | Low |
| List simplification and tooltips | Medium |
| New dialog and header button | Medium |
| 28 locales and key test | Medium |

### Phase 4: Integration

Run the Definition of Done from `CLAUDE.md`. The GORM scan applies because queries change. CodeQL and Trivy run locally because this is a `feat`.

Manual check on the local E2E stack (`CHARON_ENV=e2e`), where Caddy's internal issuer writes real files:

1. Create a host, wait for its certificate, and confirm it is protected.
2. Delete the host and confirm the certificate becomes unused.
3. Delete the certificate and confirm the files and the removal area are gone and it does not return after a restart.
4. Repeat with a wildcard domain.

### Phase 5: Documentation

- `docs/features/ssl-certificates.md`: replace the incorrect "Smart Certificate Cleanup" section (F8), rewrite the deletion table, and describe "Delete unused".
- `docs/features/backup-restore.md` (after the #2460 changes): say that a certificate is deleted only if its files are in the backup.
- `docs/api.md`: new fields, codes and reasons. Correct the DELETE parameter, which is documented as numeric only.
- `docs/features.md`: one sentence under Automatic HTTPS Certificates.
- `ARCHITECTURE.md`: one sentence on the usage rule in the `CertificateService` entry.

No changes are needed to `.gitignore`, `.dockerignore` or `.codecov.yml`.

---

## 5. Commit Slicing Strategy

**Decision:** one feature PR with seven ordered commits, opened after the #2459 and #2460 PRs are both merged (sections 6.1 and 6.2). Merge with a merge commit. Each subject appears in the public changelog.

| # | Commit | Scope | Depends on | Gate |
|---|---|---|---|---|
| 1 | `test: add E2E specs for deleting unused certificates` | New spec as `test.fixme` | None | Playwright lists the tests |
| 2 | `fix: recognize automatic certificates that hosts still need` | `certificate_usage.go`, list, detail, update, `path_prefix`, handler callers, drift test (F1, F2, F3, F6, F7) | #2459 | `go build ./...`, `go test ./internal/services/... ./internal/caddy/... ./internal/api/handlers/...` |
| 3 | `fix: check that a backup contains the certificates being deleted` | `CreatePreDeleteBackup`, `CertificateFiles`, bulk pre-check before the backup, mocks (F9) | 2, #2460 | `go build ./...`, `go test ./internal/services/... ./internal/api/handlers/...` |
| 4 | `fix: remove certificate files reliably when deleting a certificate` | Locked delete limited to verified files, no usage check in the bulk loop, move aside, undo, recovery, stale-row cleanup guard, foreign key mapping, comment fix (F4, F5) | 2, 3 | `go build ./...`, `go test ./internal/services/... ./internal/api/...`, `make lint-fast` |
| 5 | `fix: show which hosts need a certificate` | Types, `isDeletable`, list, tooltips, existing dialogs, error helper, locales, updates to existing E2E tests | 2, 4 | Scoped Vitest, type-check, the two existing certificate delete specs |
| 6 | `feat: delete unused certificates from the Certificates page` | New dialog, header button, locales, enable E2E specs | 5 | Scoped Vitest, type-check, new spec under `firefox` |
| 7 | `docs: explain how to delete unused certificates` | Docs listed in Phase 5 | 6 | `bash docs-site/scripts/sync-docs.sh` and the strict docs build |

Commit 2 removes the old usage methods, so it must also switch the handler's callers.

**Rollback:** there is no schema change and the API changes are additive, so the PR can be reverted. Doing so brings back F1. Before rolling back the binary, check that `charon-removed-certificates` is empty, because older versions do not recover it. Deleted certificates return only by restoring a backup.

**If the fixes must ship before the feature** (section 6.3): move commits 2 to 5 into their own PR with their documentation. If #2460 is not merged by then, ship only commits 2 and 5, which fix F1 and need only #2459. The messages for the backup and file-removal codes then stay with commits 3 and 4. Leave out commit 1, so that no `test.fixme` specs land without their feature. It then becomes the first commit of the feature PR.

---

## 6. Priorities & Ordering

**Order:** #2459 and #2460 first, each in its own PR, then #2357.

- **#2459** is high severity, so `CLAUDE.md` puts it before the user-submitted issue.
- **#2460** is medium and would normally follow #2357. The user decided to make it a prerequisite, because the feature promises a backup before a permanent delete.

**#2459 and #2460 are independent** and can merge in either order. #2459 changes the certificate sync and delete in `certificate_service.go`. #2460 changes `backup_service.go`, `backup_restore_safe.go`, `backup_remote_service.go`, the backup handler, the Backups page and one error mapping in `certificate_handler.go`. Neither uses the other's code. Start with #2459 because it is more severe. If both are developed in the same working tree, finish one, including QA, before starting the other.

| Order | Finding | Severity | Decision |
|---|---|---|---|
| 1 | F10 = #2459 Sync overwrites uploaded certificates | **High** | **Own PR, ships first.** See 6.1 |
| 1 | F9 = #2460 Backups can omit Caddy files | Medium | **Own PR, ships first** (user decision). See 6.2 |
| 1 | F11 Pre-restore safety backups can be deleted after a restore | Medium | In the #2460 PR (commit 3). The file name that carries completeness also carries the type, so one mechanism fixes both |
| 2 | F1 Live automatic certificates can be deleted | Medium | In the feature PR, commits 2 and 5. Has a deadline, see 6.3 |
| 2 | F2, F3, F6 Usage incomplete, fails open or stale | Medium | In the feature PR (commit 2) |
| 2 | F9 Final check that the backup holds the certificate | Medium | In the feature PR (commit 3), in addition to #2460 |
| 2 | F4, F5 Deleted certificates come back | Medium | In the feature PR (commit 4). Without it the feature fails for wildcards |
| 2 | F7 = #2230 Missing path prefix | Low | In the feature PR. One field on a struct being changed. Closes #2230 and removes it from planned batch B8-31 |
| 2 | F8 Incorrect documentation | Low | In the feature PR (commit 7) |
| Later | #2457 Untranslated text in the certificate list and cleanup dialog | Low | Out of scope, filed |
| Later | #2458 Dashboard expiry widget omits automatic certificates | Low | Out of scope, filed |
| Later | #2461 Healthy short-lived certificates show as expiring | Low | Out of scope, filed |

#2376 (possible data races, labelled high) was already open and is unrelated. It was not found by this work and does not block it.

### 6.1 Prerequisite PR: keep uploaded certificates (#2459)

**Branch:** `fix/cert-sync-keeps-uploads`, PR into `development`
**Commit:** `fix: keep uploaded certificates when an automatic one exists for the same domain`

**Defect.** `SyncFromDisk` matches rows by `domains` alone (`certificate_service.go:226`). If the first match is an uploaded certificate, its contents are replaced and its provider becomes `letsencrypt`. At the next start, hosts lose the assignment. When the automatic file later disappears, the sync deletes the row and its private key, without a backup.

**Trigger.** The upload covers exactly one domain, an automatic file exists for it, and the upload has the lowest row ID for that domain. A temporary test confirmed this. It also showed that an older automatic row protects the upload, because `First` then returns the automatic row.

**Changes**

1. Add the shared "uploaded" helper from 3.1.
   - Compare with `COALESCE(<column>, '') = ''` in SQL. `private_key_enc` and `fingerprint` can be `NULL` on older rows, and `= ''` alone would miss those automatic rows and create duplicates.
   - The legacy `private_key` column is not mapped in the model and exists only on older databases. Read it with raw SQL behind the `HasColumn` guard that `MigratePrivateKeys` uses. Read only whether it is empty; never load, log or return the key.
2. The sync looks up only automatic rows. If there is none, it creates one beside the upload.
3. The stale-row cleanup skips uploaded rows, so a remaining private key is never deleted automatically.
4. `DeleteCertificate` does not remove Caddy files for an uploaded row, including a converted one.
5. At start-up, log one warning with the number of converted rows.

**Already converted rows** cannot be repaired. The uploaded certificate is gone, and the stored key does not match the automatic one. Do not set the provider back to `custom`: Caddy would then be given a mismatched pair if the row were attached. Keep the row for the user to review, and recommend uploading the certificate again or restoring a backup.

**Rows from old versions.** Before commit `1a2cf09db`, keys were stored in the plaintext `private_key` column and there was no fingerprint. `MigratePrivateKeys` encrypts them only if an encryption key is configured, so a converted row can still hold a recoverable key there. The third marker covers this case. An upload stored with no key and no fingerprint cannot be recognized after conversion, but it holds no private key to lose.

**Tests:** upload older than the automatic file; automatic row older than the upload; attached upload keeps its assignment after a sync and the start-up sweep; converted row survives the stale cleanup; deleting a converted row leaves the automatic files; an automatic row with `NULL` in both columns is updated, not duplicated; a converted row with only a legacy plaintext key is recognized and kept; a database without the `private_key` column works.
**Gate:** `go build ./...`, `go test ./internal/services/... ./internal/api/...`, `make lint-fast`, then the Definition of Done.

### 6.2 Prerequisite PR: complete Caddy backups (#2460)

**Branch:** `fix/backup-caddy-directory-completeness`, PR into `development`

#### Defect

| Part | Today | Evidence |
|---|---|---|
| Wrong source | The backup reads `<database directory>/caddy`. Caddy's storage, the certificate service and the Caddy manager use `cfg.CaddyConfigDir`. | `backup_service.go:1387`; `config.go:176`; `routes.go:202,1383`; `manager.go:573` |
| Wrong target | A restore extracts every entry below the database directory, so `caddy/**` also goes to `<database directory>/caddy`. | `backup_restore_safe.go:306,309` |
| Stops early | The directory walk ends at its first error. | `addDirToZipTracked`, `backup_service.go:1527` |
| Silent | The error is only logged, and the record says `completed`. | `backup_service.go:1388-1391,1324` |
| Type is lost (F11) | A restore replaces `backup_records`. The safety backup made just before it has no row afterwards, so cleanup treats it as a regular backup and can delete it. The docs promise it is never removed. | `backup_service.go` `rehydrateOnConnection`, `CleanupOldBackups`; `docs/features/backup-restore.md` |

The paths match in the shipped images (`/app/data/charon.db` and `/app/data/caddy`), so the path defect affects only custom setups. The others can affect anyone.

`NewBackupService` already receives the full configuration and takes the CrowdSec directory from it. The Caddy directory was never passed on, so no new plumbing is needed.

#### Change 1: use the configured directory

- Add `CaddyDir` to `BackupService`, set in `NewBackupService` from `cfg.CaddyConfigDir` with `filepath.Abs` (the default is relative). If it is empty, as in many tests, fall back to `<DataDir>/caddy`. Make `CrowdSecDir` absolute the same way.
- **`CaddyDir` is absolute but its symlinks are not resolved.** Use it as the restore target and to map the certificate service's own paths (`routes.go:1383`, section 3.4), which are also unresolved.
- **The backup walk is different.** It walks the resolved root, so take each walked path relative to the **resolved** root and then add the `caddy/` prefix. Taking it relative to `CaddyDir` would give `../..` paths when `CaddyDir` is a symlink. The CrowdSec walk works the same way with `crowdsec/`.
- Archive paths stay `caddy/**`, so old archives still restore and archives can move between instances with different paths.
- On restore, choose the target by the first part of the cleaned archive path:

| Archive path | Target |
|---|---|
| `caddy/**` | `CaddyDir` |
| `crowdsec/**` | `CrowdSecDir`, or `DataDir` if it is not set |
| Anything else | `DataDir`, as today |

- Use the same mapping for the restore and for its rollback, which re-applies the safety backup.
- The CrowdSec row is a small addition. Its backup already reads the configured directory, but its restore has the same wrong target. One mapping fixes both.
- Keep every existing extraction safeguard. Clean the path and reject escapes before choosing the target, then call `SafeJoinPath` with that target.

#### Change 2: never archive or overwrite Charon's own files

A custom folder may contain the database, the backups or the other folder. Without a guard, archives would contain themselves, and a restore could overwrite the live database.

**Protected locations:**

- The live database, plus `-wal` and `-shm`
- `<database>.pending-restore`, plus `-wal` and `-shm`
- `BackupDir` and everything in it

**How locations are compared.** One helper, `isSameOrInside(path, protected)`, makes every comparison:

- It resolves symlinks on both sides. For a path that does not exist yet, it resolves the closest existing parent and adds the rest.
- It also compares existing files and each parent folder with `os.SameFile`. This catches a folder mounted at two paths, which resolving symlinks does not.

**During a backup**, the same rules apply to the Caddy and CrowdSec walks:

| Situation | Result |
|---|---|
| The configured folder is a symlink | Resolve it, then walk. `filepath.Walk` does not follow it |
| Protected file or folder found in the walk | Skip it |
| Symlinked file whose target is protected | Skip it |
| The other configured folder is inside this one | Skip it. It is archived under its own name |
| Both settings point to the same folder | Archive it once, as `caddy/**` |
| The configured folder is `BackupDir` or inside it | Not supported. Archive nothing from it, record the folder as missing and log an error |

Skips from the second to the fifth row are deliberate. They do **not** count as missing files.

**During a restore**, check during validation (`validateBackupArchive`), before the safety backup and before anything changes:

- Map every non-database entry to its target. If the resolved target is protected, refuse the archive with `ErrBackupValidationFailed`.
- This also covers uploads and the validate endpoint, and archives without a manifest, because it reads the zip's own entry list.
- Repeat the check just before each file is written, in case a folder changed in between.

**Known limit:** before this fix, a CrowdSec folder that contained the data folder put the database and backups into the archive under `crowdsec/**`. Such an archive is refused while that folder layout is configured. It can be restored once the CrowdSec folder no longer contains the data folder. The error names the entry.

#### Change 3: one bad file must not fail the backup

Copy each file to a temporary file first, and start its zip entry only when it has been read completely. A read error then leaves nothing in the archive.

- **Opening:** check with `os.Stat` that the target is a regular file, open it with `O_NONBLOCK`, then check the open file again with `Stat`. A named pipe cannot hang the backup, even if it replaces the file between the check and the open.
- **Reading:** read at most the size reported at open, so a growing log cannot keep the copy going.
- **Temporary file:** one file with mode `0600`, reused for all entries and removed on every exit path. It can hold private keys. Create it in `BackupDir`, not in the system temporary folder, where a large CrowdSec database could fill a small `/tmp` and fail every backup. Use a working name (Change 4).
- **Telling errors apart:** an error from the source is a missing file. An error from the temporary file or the archive fails the backup. Wrap the reader so that the two cannot be confused.

| Situation | Result |
|---|---|
| File cannot be opened | Missing; continue |
| Read fails part way | Missing; continue. No partial entry is written |
| Directory cannot be read | Missing; skip it and continue |
| File or subdirectory vanished during the walk | Ignore. Caddy creates and removes files all the time |
| Socket, pipe, device, or a link to one | Ignore |
| Link to a regular file | Archive its content under the link's path, as today |
| Link whose target does not exist | Ignore |
| Link that cannot be resolved for another reason, such as a loop | Missing; continue |
| Link to a directory | Missing; not followed. Today it is lost without notice |
| Configured Caddy folder does not exist | Missing. Start-up creates it, so its absence usually means a volume is not mounted |
| Caddy folder missing when no path is configured | Ignore, as today |
| CrowdSec folder unset or absent | Ignore. CrowdSec is optional |
| Database error | Fail the backup, as today |
| Error writing the temporary file or the archive | Fail the backup and delete the archive |

Links to directories are not followed because that would need loop protection and could pull in unrelated trees. The shipped entrypoint creates no such link inside either folder. An E2E check confirms that a backup from the shipped image is complete.

#### Change 4: record completeness and type in the file name

Each backup is `complete`, `incomplete` or `unknown`. The state and the backup type become part of the archive's name:

```text
backup_<timestamp>-<id>-<type>-<complete|incomplete>.zip[.age]
uploaded_<timestamp>-<id>-<complete|incomplete>.zip[.age]

backup_2027-01-05_03-00-00-a1b2c3d4-scheduled-complete.zip
backup_2027-01-05_09-12-44-d4e5f6a7-pre_restore-incomplete.zip
```

**Why the file name and not a database column.** A restore replaces `backup_records` with the rows from the archive, both live and at the next start. A column would lose the state of every backup made since then. Adding a column would also make a live restore of any older backup need a restart (`errRestoreColumnsDiffer`). The name survives both kinds of restore and a failed record insert, can be read for encrypted archives without the passphrase, and is visible to remote cleanup. Existing code accepts it: listing checks only the `.zip` or `.zip.age` ending, and remote cleanup checks for `backup_` and `.zip`. **There is no schema change.**

**Writing the name**

- Build, and if needed encrypt, under a working name that `isBackupArchiveFilename` does not match, such as `.charon-backup-<id>.partial`. The per-file temporary file uses the same pattern. Working files are never listed, cleaned up as backups or uploaded.
- When the archive is finished, sync it to disk, rename it to its final name with type and state, then sync the folder. The checksum and record come after the rename.
- **After a crash** only working files remain, so a truncated file can never look `complete` or be kept as the newest `unknown` backup. Remove leftover working files at start-up and before each backup, while holding the backup lock, because they can hold private keys.

**Reading the name.** One strict parser, `parseBackupFilename`, returns type and state. All callers use it.

| File | State | Type |
|---|---|---|
| Name with a state | From the name | From the name; `uploaded` for `uploaded_` |
| Older name with a record | `unknown` | From the record |
| Older `backup_*.zip` without a record | `unknown` | `backup_type` from its manifest, if it can be read |
| Older `backup_*.zip.age` without a record | `unknown` | Regular, as today |

- **`unknown` is never treated or shown as complete.** Every archive made before this change is `unknown`.
- Reading `backup_type` from the manifest protects `pre_restore` archives that already exist. They are never encrypted, so it can always be read. If the file cannot be opened, skip it in this cleanup. If it is not a valid archive, treat it as regular.

**Manifest:** add `missing_count` as a pointer, so that an absent value (`unknown`) differs from 0 (`complete`). Add `missing`, a list of up to 100 archive paths. Older versions ignore unknown fields. Keep `format_version` at 2.

**Uploads:** after validation, take the state from the manifest, rename the file, then compute the checksum and create the record. If the rename fails, keep the file as `unknown` and log it. A raw database upload has no Caddy files and stays `unknown`. The uploaded file's own name is ignored, as today.

#### Change 5: never treat an incomplete backup as a normal one

An incomplete archive still holds the database and every readable file. For a scheduled backup that is better than nothing, so keep it and say what is wrong.

| Backup type | If files are missing |
|---|---|
| `manual`, `scheduled` | Keep, mark incomplete |
| `pre_restore` | Keep, mark incomplete, and continue the restore with a warning (D5) |
| `pre_delete` | Fail with `ErrBackupIncomplete`, remove the archive, delete nothing. The feature PR narrows this (3.4) |

- **Log:** one error per backup with the count and the first few paths, cleaned with `util.SanitizeForLog`.
- **API**, all additive:

| Place | New fields |
|---|---|
| `GET /backups` (`backupListEntry`) | `completeness`. `type` falls back to the parsed type when there is no record |
| Create job result | `completeness`, `missing_count`, `missing`, stored in the existing `result_json` column |
| Upload response | `completeness` |
| Validate response | `completeness`, `missing_count`, and an entry in `warnings` |
| Restore result | Entries in `warnings` if the restored archive or the safety backup is incomplete |

- **Create job status** stays `completed`.
- **Certificate delete:** answer 500 with `certificate_backup_incomplete`, the code used in 3.5.
- **Local cleanup:** keep the configured number, as today. If none of those is a `complete` manual or scheduled backup, also keep the newest older one that is. If there is no such backup at all, keep the newest `unknown` one instead, because it may be the last good copy. Uploads do not satisfy this rule, since they can come from another instance.
- **Remote cleanup** (`pruneRemoteRetention`): the same rule for each target, using the object's name. Any `complete` copy satisfies it. Both use one shared function.
- **Safety backups** keep their type after a restore, so `pre_restore` archives are never removed automatically and `pre_delete` archives keep their own limit of 7.

#### Change 6: say what happened when a restore fails

Today every failure while applying files reports "previous state restored", even if putting the files back also failed. Report the real outcome:

| Outcome | `error_code` | Message |
|---|---|---|
| Files put back, safety backup complete | `backup_restore_rolled_back` | The restore failed. Your previous files were put back. |
| Files put back, safety backup incomplete | `backup_restore_rolled_back_incomplete` | The restore failed. Your previous files were put back, except for some that could not be read before the restore. Check them. Names the safety backup |
| Putting files back also failed | `backup_restore_rollback_failed` | The restore failed and your previous files could not all be put back. Restore the safety backup by hand. Names the safety backup |

- Each wraps the original error, so the cause stays in the job's message and the permission audit still works. Match these three first in `backupErrorCode`.
- The database is not touched before this point, so the messages speak only about files.
- `ErrRestoreUnrecoverable` also says so if its safety backup is incomplete.

#### Change 7: show it

- The Backups page shows an "Incomplete" label for `incomplete` with this tooltip: "Some files could not be read and are missing from this backup. Check the file permissions in Charon's data folder, then make a new backup."
- `unknown` gets no label. Every older backup has this state, and there is nothing to act on.
- After a manual backup, show a warning toast with the number of missing files instead of the success toast.
- Show the three restore outcomes from Change 6 as translated text.
- Add the text to all 28 locales, with a key test.
- No banner and no notification.

#### Known limits

- **Certificate deletes before the feature ships.** Until #2357 merges, any unreadable file in the Caddy or CrowdSec folder blocks **every** certificate delete, including uploaded ones. Such files were skipped silently before. State this in the PR description. Merge the two PRs close together if possible.
- **Old archives on custom paths** may hold stale files from the unused default folder. Restoring one now overwrites the live Caddy storage with them. When a custom Caddy folder is configured and the archive's state is `unknown` and it contains `caddy/**`, add a warning to validation and to the restore result. Explain it in `docs/features/disaster-recovery.md`.
- **A folder link inside the Caddy folder**, such as `caddy/data` linked to another disk, makes every backup incomplete. Mount the disk there or set `CHARON_CADDY_CONFIG_DIR` instead. A link for the whole Caddy folder works.
- **A failed restore does not remove files it added.** It only puts the previous ones back. This is unchanged.

#### Commits

| # | Commit | Changes | Gate |
|---|---|---|---|
| 1 | `fix: back up and restore the configured Caddy directory` | 1, 2 | `go build ./...`, `go test ./internal/services/...`, `make lint-fast` |
| 2 | `fix: keep backups usable and marked when files cannot be read` | 3, 4, and 5 without cleanup | `go build ./...`, `go test ./internal/services/... ./internal/api/...`, `make lint-fast` |
| 3 | `fix: keep safety backups and the newest complete backup during cleanup` | Local and remote cleanup from 5 | `go build ./...`, `go test ./internal/services/...` |
| 4 | `fix: report what happened to existing files when a restore fails` | 6 | `go build ./...`, `go test ./internal/services/... ./internal/api/...` |
| 5 | `fix: show incomplete backups on the Backups page` | 7 | Scoped Vitest, type-check, the backup E2E specs under `firefox` |
| 6 | `docs: explain incomplete backups` | Docs | Docs sync and strict build |

No model changes. The GORM scan runs only if a query changes.

Docs: `docs/features/backup-restore.md`, `docs/features/disaster-recovery.md`, `docs/api.md`, and the backup section of `ARCHITECTURE.md` if it names the path. The full Definition of Done applies to the PR.

#### Required tests

| Area | Test |
|---|---|
| Custom path | Database and Caddy directory in separate places: back up, change the files, restore, and find them in the configured directory, with nothing written to `<database directory>/caddy` |
| Default path | The archive contents and restore result match today's |
| Relative path | The default relative path works |
| Older archive | An archive made before this change restores into a custom directory, with the stale-files warning |
| Rollback path | A failed restore puts files back in the configured directory |
| CrowdSec | A custom CrowdSec directory is restored to the right place |
| Symlinked root | `CaddyDir` is a symlink: its files are archived as `caddy/**`, with no `..` in any entry, and restored through it |
| Overlap, data folder | Caddy folder equal to the data folder: no database, sidecar, pending file or backup in `caddy/**`, and the backup is `complete` |
| Overlap, symlinked parent | The Caddy folder reaches the data folder through a symlinked parent: same result |
| Overlap, CrowdSec | CrowdSec folder containing the data folder: no database, backup or Caddy file in `crowdsec/**`, and the backup is `complete` |
| Overlap, file link | A link in the tree to the database, and one to a backup: both are skipped, and the backup is `complete` |
| Overlap, same or nested folders | Both settings equal, and the Caddy folder inside `BackupDir` |
| Refusal | A crafted `caddy/charon.db`, and an entry for each pending-restore file, are refused in validation. No safety backup is made and no file changes |
| Traversal | Existing `caddy/../../evil.txt` tests still pass |
| Continue | Several unreadable entries: all are recorded, and the files after them are archived |
| Read fails part way | The archive is valid, has no entry for that file, lists it as missing, and passes validation |
| Write fails | Errors from the temporary file and from the archive fail the backup, and no archive or temporary file remains |
| Links | One test for each link row in Change 3 |
| Named pipe | A pipe, a link to a pipe, and a pipe swapped in between the check and the open: the backup finishes within a time limit |
| Vanished file | The backup is `complete` |
| Missing root | A configured but missing Caddy folder gives an incomplete backup |
| Restore with a bad file | The safety backup hits a read error: the restore finishes and warns |
| Restore outcomes | Each row of Change 6, including the audit entry for a permission error |
| Types | Each row of the backup type table |
| Name parser | Every type and state, `.age`, older names, uploads and invalid names |
| Marker, live restore | Make an incomplete backup, then restore an older one: it is still `incomplete` and has its type, with no record |
| Marker, restart | The same through the pending restore applied at start-up |
| Marker, encrypted | The state is listed without the passphrase |
| Crash while archiving or encrypting | Stop at each stage, one test unencrypted and one encrypted: no file is listed as a backup, cleanup ignores the leftover, and the next start or backup removes it |
| Temporary file location | With an unusable system temporary folder, the per-file copies still work |
| Record insert fails | The state and type are still listed |
| Older archives | Always `unknown`, never `complete`, in the list, validation and cleanup |
| Uploads | Complete, incomplete and older archives, and a raw database, get the right state |
| Cleanup | Incomplete backups never remove the newest complete one. With none complete, the newest `unknown` one stays. An upload does not count |
| Cleanup after a restore | Repeat the cleanup test after a live restore. The newest complete backup and `pre_restore` archives remain, for both new and older names |
| Remote cleanup | Incomplete copies never remove the newest complete one |
| Shipped image (E2E) | A manual backup is `complete`, with and without CrowdSec enabled |

Permission tests have no effect when run as root. Inject the file opener and reader instead of relying on file modes.

**Rollback:** the PR can be reverted, and no database change needs undoing. An older version still lists and restores the new files, and it ignores the new manifest fields. It has these limits:

- It shows incomplete backups as normal and can delete the last complete one during cleanup.
- After a restore, it can again delete safety backups.
- On custom paths, it again restores to the wrong directory.

### 6.3 F1: why medium, and why it has a deadline

**Medium** because an admin must choose the certificate and confirm, only that name is affected, and Caddy normally requests a replacement.

It is not low, and the reasons matter:

- **The replacement is least reliable where delete is offered today.** With 90-day certificates, `expiring` starts when Caddy should already be renewing. A certificate that stays `expiring` often means renewal is failing, so a replacement would probably fail too.
- **The outage is delayed.** Caddy keeps serving from memory, and the site breaks at a later restart or reload. The admin may not connect it to the delete.
- **Staging certificates of live hosts can be deleted at any time.**
- **The backup is not guaranteed today** (F9, fixed by #2460).
- **The exposure is about to grow.** From 2027-02-10, default Let's Encrypt certificates last 64 days and renew with about 21 days left. Healthy live certificates will then be deletable for about 9 days in every cycle, and for about 15 days from 2028-02-16.

**Deadline:** commits 2 to 5 must be in a release before **2027-02-10**, whether or not the feature is ready. If the feature PR is not merged into `development` by **2027-01-18**, split them out as described in section 5. That leaves time for the weekly promotion and a nightly soak. #2460 adds a second PR ahead of the feature, so check progress against this date when #2459 merges.

---

## 7. Decisions for Approval

D1 to D4 were approved by the user. D5 was confirmed in principle by the review, on the conditions stated in it.

| ID | Question | Recommendation |
|---|---|---|
| D1 | Preselect uploaded certificates? | No. Their keys may be irreplaceable |
| D2 | Keep an automatic certificate if a host on that domain now uses an uploaded one? | Yes. It is the fallback, and it cleans itself up after expiry |
| D3 | Allow single-row delete for valid automatic certificates that are unused? | Yes, using the same rule as the bulk action |
| D4 | How to handle backups that might not contain a certificate? | **Decided.** #2460 ships first and fixes the common causes, including custom Caddy paths. The check before each delete stays as a safety net for any other backup problem |
| D5 | Continue a restore if the safety backup made just before it is incomplete? (#2460) | Yes, with a warning. Refusing could block recovery because of one unreadable file. The cost is that a failed restore may not be able to put that file back. This depends on two parts of 6.2: a read error no longer fails the safety backup (Change 3), and a failed restore reports whether the files were put back, put back in part, or not put back (Change 6) |

---

## 8. Acceptance Criteria

- [ ] An unused, valid automatic certificate can be deleted from the page, and it does not return after a sync or restart. Proven by `TestDeleteCertificate_UnusedAutomaticStaysDeletedAfterSync` (`normal`, `wildcard`), plus the manual check in Phase 4.
- [ ] No certificate matching R1 to R3 can be deleted through any endpoint, whatever its status.
- [ ] A database error while checking usage never results in a deletable certificate.
- [ ] Refusals name the hosts in both the API and the UI.
- [ ] Uploaded certificates, including converted ones, are never preselected.
- [ ] The #2459 and #2460 fixes are both merged before the feature PR.
- [ ] With a custom Caddy directory, certificates are backed up and restored to that directory, and unused ones can be deleted.
- [ ] A file that cannot be read never stops a scheduled or manual backup, and that backup is still marked incomplete after a restore and a restart.
- [ ] Cleanup never removes the newest complete backup or a pre-restore safety backup, including after a restore.
- [ ] No restore overwrites the live database, a pending restore or a backup through an overlapping folder.
- [ ] After a failed backup, file move or commit, the certificate row and all files of every issuer copy are present and unchanged.
- [ ] No automatic certificate is deleted unless its files are in the backup, including files that appear after the backup.
- [ ] A failed undo followed by a sync and a restart does not lose the certificate.
- [ ] A host saved after the pre-check, matching only by domain, blocks the delete under R2 and R3.
- [ ] The usage fixes are released before 2027-02-10.
- [ ] Every example in 3.1 has a test.
- [ ] New text exists in all 28 locales.
- [ ] Targeted E2E passes, backend and frontend coverage are at least 85%, and the full Definition of Done passes.
