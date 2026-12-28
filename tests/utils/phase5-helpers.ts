/**
 * Phase 5: Tasks & Monitoring - Test Helper Functions
 *
 * Provides mock data setup, API mocking utilities, and test helpers
 * for backup, logs, import, and monitoring E2E tests.
 */

import { expect, Page } from '@playwright/test';

// ============================================================================
// Type Definitions
// ============================================================================

export interface BackupFile {
  filename: string;
  size: number;
  time: string;
  // Optional fields added by the Issue #32 backup v2 format (see docs/plans/archive/current_spec.backup-remote-s3-sftp_2026-07-13.md §3.3.1).
  // Kept optional so existing mocks/tests that only set filename/size/time keep passing unmodified.
  uuid?: string;
  type?: 'manual' | 'scheduled' | 'pre_restore' | 'uploaded';
  encrypted?: boolean;
  format_version?: number;
  status?: string;
  remote_copies?: Array<{
    target_uuid: string;
    target_name: string;
    status: string;
    uploaded_at?: string;
  }>;
}

interface ImportSession {
  id: string;
  state: 'pending' | 'reviewing' | 'completed' | 'failed' | 'transient';
  created_at: string;
  updated_at: string;
  source_file?: string;
}

export interface ImportPreview {
  session: ImportSession;
  preview: {
    hosts: Array<{ domain_names: string; [key: string]: unknown }>;
    conflicts: string[];
    errors: string[];
  };
  caddyfile_content?: string;
  conflict_details?: Record<string, {
    existing: {
      forward_scheme: string;
      forward_host: string;
      forward_port: number;
      ssl_forced: boolean;
      websocket: boolean;
      enabled: boolean;
    };
    imported: {
      forward_scheme: string;
      forward_host: string;
      forward_port: number;
      ssl_forced: boolean;
      websocket: boolean;
    };
  }>;
}

// ============================================================================
// Backup Helpers
// ============================================================================

/**
 * BackupJobPollResponse mirrors GET /api/v1/backups/jobs/:job_id (spec
 * §3.2.3).
 */
export interface BackupJobPollResponse {
  job_id: string;
  type: 'create' | 'restore';
  status: 'pending' | 'running' | 'completed' | 'failed';
  stage?: string;
  created_at: string;
  started_at?: string | null;
  finished_at?: string | null;
  result?: unknown;
  error?: { message: string; error_code?: string } | null;
}

/**
 * Mocks GET /api/v1/backups/jobs/:job_id so it reports "running" for the
 * first `pollsBeforeTerminal` polls, then reports a terminal
 * "completed"/"failed" status carrying `result`/`error` (spec §3.2.3). Used
 * alongside a mocked POST /api/v1/backups or
 * POST /api/v1/backups/:filename/restore route that returns
 * BackupJobStartResponse's 202 body with a matching jobId, so tests can
 * exercise the new async job-polling contract without a real backend.
 */
export async function mockBackupJobPolling(
  page: Page,
  jobId: string,
  options: {
    type: 'create' | 'restore';
    result?: unknown;
    error?: { message: string; error_code?: string };
    pollsBeforeTerminal?: number;
    stage?: string;
  }
): Promise<void> {
  let pollCount = 0;
  const pollsBeforeTerminal = options.pollsBeforeTerminal ?? 1;

  await page.route(`**/api/v1/backups/jobs/${jobId}`, async (route) => {
    pollCount += 1;
    const terminal = pollCount > pollsBeforeTerminal;
    const base = {
      job_id: jobId,
      type: options.type,
      created_at: new Date().toISOString(),
      started_at: new Date().toISOString(),
    };

    if (!terminal) {
      const running: BackupJobPollResponse = {
        ...base,
        status: 'running',
        stage: options.stage ?? (options.type === 'create' ? 'archiving_files' : 'applying_files'),
        finished_at: null,
        result: null,
        error: null,
      };
      await route.fulfill({ status: 200, json: running });
      return;
    }

    const terminalResponse: BackupJobPollResponse = {
      ...base,
      status: options.error ? 'failed' : 'completed',
      finished_at: new Date().toISOString(),
      result: options.error ? null : options.result ?? null,
      error: options.error ?? null,
    };
    await route.fulfill({ status: 200, json: terminalResponse });
  });
}

/**
 * Polls `GET /api/v1/backups/jobs/:job_id` via a raw `page.request` call
 * against the REAL backend until the job reaches a terminal status
 * (`"completed"`/`"failed"`) — for tests that drive the backup/restore API
 * directly (`page.request.post('/api/v1/backups', ...)`) rather than through
 * `page.route` mocks (spec §3.2.3). Companion to `mockBackupJobPolling`
 * above, which serves the mocked-route case instead. Uses Playwright's
 * `expect.poll` (not a hardcoded `page.waitForTimeout`) so a stuck job fails
 * with a clear timeout message instead of hanging indefinitely.
 */
export async function pollBackupJobViaAPI(
  page: Page,
  headers: Record<string, string>,
  jobId: string,
  options: { timeout?: number } = {}
): Promise<BackupJobPollResponse> {
  let job: BackupJobPollResponse | undefined;

  await expect
    .poll(
      async () => {
        const response = await page.request.get(`/api/v1/backups/jobs/${jobId}`, { headers });
        expect(response.ok()).toBe(true);
        job = (await response.json()) as BackupJobPollResponse;
        return job.status;
      },
      {
        timeout: options.timeout ?? 60000,
        message: `Backup job ${jobId} did not reach a terminal status`,
      }
    )
    .toMatch(/^(completed|failed)$/);

  return job as BackupJobPollResponse;
}

/**
 * Sets up mock backup list for testing
 */
export async function setupBackupsList(page: Page, backups?: BackupFile[]): Promise<void> {
  const defaultBackups: BackupFile[] = backups || [
    { filename: 'backup_2024-01-15_120000.zip', size: 1048576, time: '2024-01-15T12:00:00Z' },
    { filename: 'backup_2024-01-14_120000.zip', size: 2097152, time: '2024-01-14T12:00:00Z' },
  ];

  await page.route('**/api/v1/backups', async (route) => {
    if (route.request().method() === 'GET') {
      await route.fulfill({ status: 200, json: defaultBackups });
    } else {
      await route.continue();
    }
  });
}

// ============================================================================
// Remote Storage Target — OAuth Helpers (Issue #32 Phase 2: WebDAV / Dropbox /
// Google Drive)
//
// See PR #1136 (config/secrets shapes, OAuth API contracts, frontend two-step
// create->connect lifecycle, error paths). Consumed by
// tests/tasks/backups-remote-targets.spec.ts.
//
// Written in Commit 1 to back `test.fixme` specs — no backend/frontend code
// implementing these routes exists yet (lands in Commits 2-4). Flipped to live
// assertions in Commit 5.
// ============================================================================

/** Mirrors backend `WebDAVConfig` (spec §3.2) — no OAuth, single-step save. */
export interface WebDAVTargetConfig {
  url: string;
  username?: string;
  base_path?: string;
  insecure_skip_verify?: boolean;
  /** Opt-in for plain http:// addresses. */
  allow_insecure_http?: boolean;
}

/** Mirrors backend `DropboxConfig` (spec §3.2) — `app_key` is not secret. */
export interface DropboxTargetConfig {
  app_key: string;
  folder_path?: string;
}

/** Mirrors backend `GoogleDriveConfig` (spec §3.2) — `client_id` is not secret. */
export interface GoogleDriveTargetConfig {
  client_id: string;
  folder_path?: string;
}

/** Mirrors the new `RemoteTarget.oauth_status` enum (spec §3.4) — `''` for s3/sftp/webdav. */
export type RemoteTargetOAuthStatus = 'not_connected' | 'connected' | 'revoked' | '';

/** Fields every `RemoteTarget` API response gains regardless of provider type (spec §3.4). */
export interface RemoteTargetOAuthFields {
  oauth_status: RemoteTargetOAuthStatus;
  oauth_connected_at: string | null;
}

/** `error_code` values the OAuth surface can return (spec §3.3, §3.9). */
export type RemoteTargetOAuthErrorCode =
  | 'oauth_not_connected'
  | 'oauth_revoked'
  | 'public_url_not_configured';

/**
 * Mocks `POST /api/v1/backups/remote-targets/:uuid/oauth/start` — the
 * "Save & Connect" step that returns the provider's `authorize_url` (spec §3.3).
 */
export async function setupRemoteTargetOAuthStart(
  page: Page,
  targetUuid: string,
  response: { authorize_url: string },
  status: number = 200
): Promise<void> {
  await page.route(`**/api/v1/backups/remote-targets/${targetUuid}/oauth/start`, async (route) => {
    if (route.request().method() === 'POST') {
      await route.fulfill({ status, json: response });
    } else {
      await route.continue();
    }
  });
}

/**
 * Mocks a failed `oauth/start` call — e.g. `400 public_url_not_configured` when
 * the admin hasn't set `app.public_url` yet (spec §3.3 R10, §3.9).
 */
export async function setupRemoteTargetOAuthStartError(
  page: Page,
  targetUuid: string,
  errorCode: RemoteTargetOAuthErrorCode,
  message: string,
  status: number = 400
): Promise<void> {
  await page.route(`**/api/v1/backups/remote-targets/${targetUuid}/oauth/start`, async (route) => {
    if (route.request().method() === 'POST') {
      await route.fulfill({ status, json: { error: message, error_code: errorCode } });
    } else {
      await route.continue();
    }
  });
}

/**
 * Mocks `POST /api/v1/backups/remote-targets/:uuid/test` returning one of the
 * OAuth-specific `409` sentinel errors (spec §3.3, §3.9) — surfaced through the
 * existing generic `toast.error(error.message)` path already used by
 * `ErrEncryptionKeyMissing` today, so no new UI concept is required.
 */
export async function setupRemoteTargetOAuthTestError(
  page: Page,
  targetUuid: string,
  errorCode: Extract<RemoteTargetOAuthErrorCode, 'oauth_not_connected' | 'oauth_revoked'>,
  message: string
): Promise<void> {
  await page.route(`**/api/v1/backups/remote-targets/${targetUuid}/test`, async (route) => {
    await route.fulfill({ status: 409, json: { error: message, error_code: errorCode } });
  });
}

/**
 * Real provider consent-screen hosts are not reachable in CI (spec §4 Phase 1,
 * §6 Commit 1) — glob patterns used to intercept the full-page redirect instead.
 */
const OAUTH_PROVIDER_AUTHORIZE_HOST_PATTERNS: Record<'dropbox' | 'google_drive', string> = {
  dropbox: 'https://www.dropbox.com/oauth2/authorize**',
  google_drive: 'https://accounts.google.com/o/oauth2/v2/auth**',
};

export interface MockOAuthRoundTripOptions {
  provider: 'dropbox' | 'google_drive';
  /** UUID of the already-saved (not-yet-connected) target being connected. */
  targetUuid: string;
  /** Whether the mocked consent screen "approves" or "denies" the request. */
  outcome: 'approved' | 'denied';
  /** Only used when outcome === 'denied' — becomes the callback's `message` query param. */
  denyMessage?: string;
}

/**
 * Simulates the full OAuth round trip a real browser makes for the Dropbox/
 * Google Drive Connect flow: full-page redirect to the provider's
 * `authorize_url` -> (mocked) consent screen -> Charon's
 * `oauth/:provider/callback` -> final redirect back into the app with
 * `oauth_result` on the query string (spec §3.3, §3.7).
 *
 * Both hops are intercepted via Playwright route interception rather than
 * driven for real, since real Dropbox/Google consent screens aren't reachable
 * in CI (spec §6 Commit 1).
 */
export async function mockOAuthProviderRoundTrip(page: Page, options: MockOAuthRoundTripOptions): Promise<void> {
  const { provider, targetUuid, outcome, denyMessage } = options;

  // playwright.config.js guarantees process.env.PLAYWRIGHT_BASE_URL is
  // always set (it back-fills its own default), so this is safe to read
  // directly rather than threading the base URL through every call site.
  const appBaseURL = process.env.PLAYWRIGHT_BASE_URL || 'http://127.0.0.1:8080';
  const callbackUrl = `${appBaseURL}/api/v1/backups/remote-targets/oauth/${provider}/callback?code=mock-auth-code&state=mock-state`;
  const finalRedirectUrl =
    outcome === 'approved'
      ? `/backups?oauth_result=success&provider=${provider}&target=${targetUuid}`
      : `/backups?oauth_result=error&message=${encodeURIComponent(denyMessage ?? 'authorization_denied')}`;

  // Hop 1: the provider's consent screen, standing in for a real user
  // clicking "Allow"/"Deny". Fulfilled as an HTML document that immediately
  // navigates onward via a client-side script rather than an HTTP 3xx
  // redirect: browser engines' same-navigation redirect-follow for a
  // *cross-origin* Location target does not reliably re-enter Playwright's
  // request interception in this harness (verified empirically — the
  // follow-up request bypasses every registered page/context route and
  // hits the real backend directly), whereas a JS-driven
  // `window.location.href` navigation — exactly how the app itself got here
  // (spec §3.6's full-page-redirect design) — is reliably intercepted.
  await page.route(OAUTH_PROVIDER_AUTHORIZE_HOST_PATTERNS[provider], async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'text/html',
      body: `<script>window.location.href = ${JSON.stringify(callbackUrl)};</script>`,
    });
  });

  // Hop 2: Charon's own callback route, which (once implemented) validates
  // `state`, exchanges `code` for tokens, and 302s back into the app (spec §3.3).
  // Mocked the same way as Hop 1 (200 + JS navigation, not a real 3xx fulfill):
  // WebKit's route implementation throws "Cannot fulfill with redirect status"
  // for any fulfill() in the 300-399 range (Chromium/Firefox allow it), so a
  // real redirect status here would pass locally (--project=firefox) but fail
  // deterministically in CI's WebKit shard.
  await page.route(`**/api/v1/backups/remote-targets/oauth/${provider}/callback**`, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'text/html',
      body: `<script>window.location.href = ${JSON.stringify(finalRedirectUrl)};</script>`,
    });
  });
}

/** Builds a mock WebDAV `RemoteTarget` fixture (no OAuth — `oauth_status: ''`, spec §3.4). */
export function buildWebDAVTargetFixture(
  overrides: Partial<{ uuid: string; name: string; enabled: boolean; config: WebDAVTargetConfig }> = {}
) {
  return {
    uuid: overrides.uuid ?? 'wd1',
    name: overrides.name ?? 'Nextcloud',
    type: 'webdav' as const,
    enabled: overrides.enabled ?? true,
    config: {
      webdav: overrides.config ?? {
        url: 'https://nas.example.com/remote.php/dav/files/charon/',
        username: 'charon',
        base_path: '/charon-backups',
        insecure_skip_verify: false,
      },
    },
    secrets_set: true,
    oauth_status: '' as RemoteTargetOAuthStatus,
    oauth_connected_at: null,
    last_test_at: null,
    last_test_status: 'never' as const,
    last_error: '',
    created_at: '2026-07-01T00:00:00Z',
    updated_at: '2026-07-01T00:00:00Z',
  };
}

/** Builds a mock Dropbox `RemoteTarget` fixture in a given OAuth lifecycle state (spec §3.3). */
export function buildDropboxTargetFixture(
  overrides: Partial<{
    uuid: string;
    name: string;
    enabled: boolean;
    config: DropboxTargetConfig;
    oauth_status: RemoteTargetOAuthStatus;
    oauth_connected_at: string | null;
  }> = {}
) {
  return {
    uuid: overrides.uuid ?? 'db1',
    name: overrides.name ?? 'Dropbox',
    type: 'dropbox' as const,
    enabled: overrides.enabled ?? true,
    config: {
      dropbox: overrides.config ?? { app_key: 'abc123', folder_path: '/charon-backups' },
    },
    secrets_set: true,
    oauth_status: overrides.oauth_status ?? ('not_connected' as RemoteTargetOAuthStatus),
    oauth_connected_at: overrides.oauth_connected_at ?? null,
    last_test_at: null,
    last_test_status: 'never' as const,
    last_error: '',
    created_at: '2026-07-01T00:00:00Z',
    updated_at: '2026-07-01T00:00:00Z',
  };
}

/** Builds a mock Google Drive `RemoteTarget` fixture in a given OAuth lifecycle state (spec §3.3). */
export function buildGoogleDriveTargetFixture(
  overrides: Partial<{
    uuid: string;
    name: string;
    enabled: boolean;
    config: GoogleDriveTargetConfig;
    oauth_status: RemoteTargetOAuthStatus;
    oauth_connected_at: string | null;
  }> = {}
) {
  return {
    uuid: overrides.uuid ?? 'gd1',
    name: overrides.name ?? 'Google Drive',
    type: 'google_drive' as const,
    enabled: overrides.enabled ?? true,
    config: {
      google_drive: overrides.config ?? {
        client_id: 'client-abc123.apps.googleusercontent.com',
        folder_path: 'Charon/Backups',
      },
    },
    secrets_set: true,
    oauth_status: overrides.oauth_status ?? ('not_connected' as RemoteTargetOAuthStatus),
    oauth_connected_at: overrides.oauth_connected_at ?? null,
    last_test_at: null,
    last_test_status: 'never' as const,
    last_error: '',
    created_at: '2026-07-01T00:00:00Z',
    updated_at: '2026-07-01T00:00:00Z',
  };
}
