/**
 * Matrix Notification Encryption E2E Tests
 *
 * Optional, experimental end-to-end encryption for a Matrix notification
 * provider: turning it on in the generated provider form, the setup panel of a
 * saved encrypted provider, and what happens when an alert cannot be
 * encrypted.
 *
 * No homeserver is mocked as a container. The tests that send use the real
 * backend against an address that answers nothing useful; the panel states
 * (setup success and errors, skipped recipients, start over, trust again) are
 * stubbed with `page.route`, since a real setup needs cross-signing and key
 * claiming (covered by the Go fake homeserver test).
 */

import type { Locator, Page, Route } from '@playwright/test';

import { test, expect, loginUser, TEST_PASSWORD } from '../fixtures/auth-fixtures';
import { suppressChangelogModal } from '../utils/api-helpers';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const PROVIDERS_ENDPOINT = '/api/v1/notifications/providers';
const PROVIDER_TYPES_ENDPOINT = '/api/v1/notifications/provider-types';
const DOMAINS_ENDPOINT = '/api/v1/domains';

/** A documentation address (RFC 5737): saving needs no DNS lookup, and nothing real is ever contacted. */
const HOMESERVER = 'https://203.0.113.10';
const ROOM_ID = '!room:example.com';
const ACCESS_TOKEN = 'not-a-real-access-token';
const RECOVERY_KEY = 'EsTc not a real recovery key';
const ALICE = '@alice:example.org';
const BOB = '@bob:example.org';
const CAROL = '@carol:example.org';

type FailureMode = 'skip' | 'notice' | 'plain';

interface EncryptionView {
  enabled: boolean;
  status: 'off' | 'not_set_up' | 'ready' | 'needs_attention';
  setup_at: string | null;
  last_error: { code: string; message: string; at: string } | null;
  skipped: { user_id: string; device_id: string; reason: string; can_reset: boolean }[];
  skipped_total: number;
}

const NOT_SET_UP_VIEW: EncryptionView = {
  enabled: true,
  status: 'not_set_up',
  setup_at: null,
  last_error: null,
  skipped: [],
  skipped_total: 0,
};

const READY_VIEW: EncryptionView = {
  ...NOT_SET_UP_VIEW,
  status: 'ready',
  setup_at: '2026-01-01T00:00:00Z',
};

function generateProviderName(prefix: string): string {
  return `${prefix}-${Date.now()}`;
}

function authHeaders(token: string): Record<string, string> {
  return { Authorization: `Bearer ${token}` };
}

async function enableProviderType(page: Page, token: string, type: string): Promise<void> {
  const response = await page.request.put(`${PROVIDER_TYPES_ENDPOINT}/${type}`, {
    headers: authHeaders(token),
    data: { enabled: true },
  });
  expect(response.ok()).toBeTruthy();
}

/** Creates a saved Matrix provider through the API, encrypted unless `onFailure` is null. */
async function createMatrixProvider(
  page: Page,
  token: string,
  name: string,
  onFailure: FailureMode | null = 'notice'
): Promise<string> {
  const response = await page.request.post(PROVIDERS_ENDPOINT, {
    headers: authHeaders(token),
    data: {
      name,
      type: 'matrix',
      enabled: true,
      notify_domains: true,
      settings: { base_url: HOMESERVER, room_id: ROOM_ID, access_token: ACCESS_TOKEN },
      ...(onFailure && {
        encryption: {
          enabled: true,
          allowed_users: [ALICE],
          on_failure: onFailure,
          ...(onFailure === 'plain' && { acknowledge_plaintext: true }),
        },
      }),
    },
  });
  expect(response.status()).toBe(201);
  return ((await response.json()) as { id: string }).id;
}

async function deleteProviderByName(page: Page, token: string, name: string): Promise<void> {
  const response = await page.request.get(PROVIDERS_ENDPOINT, { headers: authHeaders(token) });
  const providers = (await response.json()) as { id: string; name: string }[];
  for (const provider of providers.filter((candidate) => candidate.name === name)) {
    await page.request.delete(`${PROVIDERS_ENDPOINT}/${provider.id}`, { headers: authHeaders(token) });
  }
}

async function openNotificationsPage(page: Page): Promise<void> {
  await page.goto('/settings/notifications');
  await waitForLoadingComplete(page);
}

async function openAddProviderFormWithMatrix(page: Page): Promise<void> {
  await page.getByRole('button', { name: /add.*provider/i }).click();
  await expect(page.getByTestId('provider-name')).toBeVisible();
  await page.getByTestId('provider-type').selectOption('matrix');
}

async function fillMatrixSettings(page: Page, name: string): Promise<void> {
  await page.getByTestId('provider-name').fill(name);
  await page.getByTestId('provider-setting-base_url').fill(HOMESERVER);
  await page.getByTestId('provider-setting-room_id').fill(ROOM_ID);
  await page.getByTestId('provider-setting-access_token').fill(ACCESS_TOKEN);
}

/** Saves the open edit form and returns the accepted update request body. */
async function saveProvider(page: Page, providerId: string): Promise<{ settings?: Record<string, unknown> }> {
  const [response] = await Promise.all([
    page.waitForResponse(
      (resp) => resp.url().endsWith(`${PROVIDERS_ENDPOINT}/${providerId}`) && resp.request().method() === 'PUT'
    ),
    page.getByTestId('provider-save-btn').click(),
  ]);
  expect(response.status()).toBe(200);
  return response.request().postDataJSON() as { settings?: Record<string, unknown> };
}

async function openEditForm(page: Page, providerId: string): Promise<void> {
  await page.getByTestId(`provider-row-${providerId}`).getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(page.getByTestId('provider-name')).toBeVisible();
}

const encryptCheckbox = (page: Page): Locator => page.getByRole('checkbox', { name: /encrypt messages/i });
const allowedUsersBox = (page: Page): Locator => page.getByRole('textbox', { name: /who may read the alerts/i });
const failureGroup = (page: Page): Locator => page.getByRole('group', { name: /if a message can.t be encrypted/i });
const failureRadio = (page: Page, name: RegExp): Locator => failureGroup(page).getByRole('radio', { name });
const acknowledgeCheckbox = (page: Page): Locator => page.getByRole('checkbox', { name: /i understand/i });
const recoveryKeyField = (page: Page): Locator => page.getByLabel(/^recovery key/i);
const setUpButton = (page: Page): Locator => page.getByRole('button', { name: 'Set up', exact: true });
const startOverButton = (page: Page): Locator => page.getByRole('button', { name: /^start over$/i });
const encryptionStatus = (page: Page, text: RegExp): Locator => page.getByRole('status').filter({ hasText: text });

const SHORT_NOTICE = /send a short notice without details/i;
const SEND_PLAIN = /send the whole alert without encryption/i;

/** Stubs `GET /:id/encryption` with whatever `view()` returns at request time. */
async function stubEncryptionView(page: Page, providerId: string, view: () => EncryptionView): Promise<void> {
  await page.route(`**${PROVIDERS_ENDPOINT}/${providerId}/encryption`, async (route, request) => {
    if (request.method() !== 'GET') {
      await route.continue();
      return;
    }
    await route.fulfill({ json: view() });
  });
}

async function fulfillEncryptionError(route: Route, status: number, code: string, message: string): Promise<void> {
  await route.fulfill({
    status,
    json: { error: message, code, category: 'validation', request_id: `req-${code.toLowerCase()}` },
  });
}

test.describe('Matrix notification encryption', () => {
  test.describe.configure({ mode: 'serial' });

  let providerName = '';

  test.beforeEach(async ({ page, adminUser }) => {
    providerName = generateProviderName('matrix-e2ee');
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    await enableProviderType(page, adminUser.token, 'matrix');
  });

  test.afterEach(async ({ page, adminUser }) => {
    await deleteProviderByName(page, adminUser.token, providerName);
  });

  test.describe('Turning encryption on', () => {
    test('shows the encryption fields only once Encrypt messages is ticked', async ({ page }) => {
      await test.step('Open Add Provider and select Matrix', async () => {
        await openNotificationsPage(page);
        await openAddProviderFormWithMatrix(page);
      });

      await test.step('Encryption is off and marked Experimental', async () => {
        await expect(encryptCheckbox(page)).not.toBeChecked();
        await expect(encryptCheckbox(page)).toHaveAccessibleName(/experimental/i);
        await expect(allowedUsersBox(page)).toBeHidden();
        await expect(failureGroup(page)).toBeHidden();
      });

      await test.step('Ticking it shows the allowed users and the failure choice', async () => {
        await encryptCheckbox(page).check();
        await expect(page.getByRole('link', { name: /how to prepare/i })).toBeVisible();
        await expect(allowedUsersBox(page)).toBeVisible();
        await expect(failureRadio(page, SHORT_NOTICE)).toBeChecked();
        await expect(failureGroup(page)).toMatchAriaSnapshot(`
          - group /If a message can.t be encrypted/:
            - radio /Don.t send/
            - radio "Send a short notice without details" [checked]
            - radio "Send the whole alert without encryption"
        `);
      });

      await test.step('The setup panel is not offered before the provider is saved', async () => {
        await expect(setUpButton(page)).toBeHidden();
      });
    });

    test('saves an encrypted provider and shows "not set up" in the panel', async ({ page }) => {
      await test.step('Fill a Matrix provider with encryption on', async () => {
        await openNotificationsPage(page);
        await openAddProviderFormWithMatrix(page);
        await fillMatrixSettings(page, providerName);
        await encryptCheckbox(page).check();
        await allowedUsersBox(page).fill(`${ALICE}\n${BOB}`);
      });

      await test.step('Save and check the request and response shape', async () => {
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) => resp.url().endsWith(PROVIDERS_ENDPOINT) && resp.request().method() === 'POST'
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
        expect(response.status()).toBe(201);
        expect(response.request().postDataJSON()).toMatchObject({
          encryption: { enabled: true, allowed_users: [ALICE, BOB], on_failure: 'notice' },
        });
        expect(await response.json()).toMatchObject({
          encryption: { enabled: true, allowed_users: [ALICE, BOB], on_failure: 'notice' },
        });
      });

      await test.step('The form stays reachable and asks for setup', async () => {
        await expect(page.getByText(/now set up encryption/i)).toBeVisible();
        await expect(encryptionStatus(page, /not set up yet/i)).toBeVisible();
        await expect(recoveryKeyField(page)).toHaveAttribute('type', 'password');
        await expect(recoveryKeyField(page)).toHaveAttribute('autocomplete', 'off');
        await expect(setUpButton(page)).toBeEnabled();
      });
    });

    test('disables setup while encryption fields have unsaved changes', async ({ page, adminUser }) => {
      const id = await createMatrixProvider(page, adminUser.token, providerName);

      await test.step('Open the saved encrypted provider', async () => {
        await openNotificationsPage(page);
        await openEditForm(page, id);
        await expect(setUpButton(page)).toBeEnabled();
      });

      await test.step('Change the allowed users without saving', async () => {
        await allowedUsersBox(page).fill(`${ALICE}\n${BOB}`);
        await expect(setUpButton(page)).toBeDisabled();
      });
    });

    test('disables setup while a new access token is not saved', async ({ page, adminUser }) => {
      const id = await createMatrixProvider(page, adminUser.token, providerName);
      const accessToken = page.getByTestId('provider-setting-access_token');
      await openNotificationsPage(page);
      await openEditForm(page, id);
      await expect(setUpButton(page)).toBeEnabled();

      await accessToken.fill(`${ACCESS_TOKEN}-2`);
      await expect(setUpButton(page)).toBeDisabled();

      await saveProvider(page, id);
      await expect(setUpButton(page)).toBeEnabled();
    });

    test('turning encryption on for a saved provider keeps the form open for setup', async ({ page, adminUser }) => {
      const id = await createMatrixProvider(page, adminUser.token, providerName, null);

      await test.step('Edit the unencrypted provider and turn encryption on', async () => {
        await openNotificationsPage(page);
        await openEditForm(page, id);
        await expect(setUpButton(page)).toBeHidden();
        await encryptCheckbox(page).check();
        await allowedUsersBox(page).fill(ALICE);
        await saveProvider(page, id);
      });

      await test.step('The form stays open and asks for setup', async () => {
        await expect(page.getByTestId('provider-name')).toBeVisible();
        await expect(page.getByText('Now set up encryption below.')).toBeVisible();
        await expect(encryptionStatus(page, /not set up yet/i)).toBeVisible();
        await expect(setUpButton(page)).toBeEnabled();
      });
    });

    test('a new access token keeps the form open to check setup again', async ({ page, adminUser }) => {
      const id = await createMatrixProvider(page, adminUser.token, providerName);
      const accessToken = page.getByTestId('provider-setting-access_token');
      const recheckMessage = page.getByText(/setup must be checked again/i);

      await test.step('Edit the encrypted provider and save a new access token', async () => {
        await openNotificationsPage(page);
        await openEditForm(page, id);
        await accessToken.fill(`${ACCESS_TOKEN}-2`);
        const body = await saveProvider(page, id);
        expect(body.settings).toHaveProperty('access_token', `${ACCESS_TOKEN}-2`);
      });

      await test.step('The form stays open with the recheck message and an empty token field', async () => {
        await expect(recheckMessage).toBeVisible();
        await expect(accessToken).toHaveValue('');
        await expect(encryptionStatus(page, /not set up yet/i)).toBeVisible();
      });

      await test.step('Saving again without changes closes the form', async () => {
        const body = await saveProvider(page, id);
        expect(body.settings ?? {}).not.toHaveProperty('access_token');
        await expect(page.getByTestId('provider-name')).toBeHidden();
        await expect(recheckMessage).toBeHidden();
      });
    });
  });

  test.describe('A message that cannot be encrypted', () => {
    test('a test send reports an encryption error and the failure appears in the bell', async ({ page, adminUser }) => {
      const id = await createMatrixProvider(page, adminUser.token, providerName, 'skip');
      await openNotificationsPage(page);

      await test.step('Send a test and read the reported error', async () => {
        const dialogMessage = page.waitForEvent('dialog').then(async (dialog) => {
          const message = dialog.message();
          await dialog.accept();
          return message;
        });
        const [response] = await Promise.all([
          page.waitForResponse((resp) => resp.url().endsWith(`${PROVIDERS_ENDPOINT}/test`)),
          page.getByTestId(`provider-row-${id}`).getByRole('button', { name: /send test/i }).click(),
        ]);
        expect(response.status()).toBe(400);
        expect(((await response.json()) as { code: string }).code).toMatch(/^E2EE_/);
        expect(await dialogMessage).toMatch(/failed to send test/i);
      });

      await test.step('The bell holds the record of the failed test', async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await page.getByRole('button', { name: /^notifications, \d+ new$/i }).click();
        await expect(page.getByText(`Provider ${providerName} test failed`)).toBeVisible();
      });
    });

    test('an alert that cannot be encrypted is kept in the bell', async ({ page, adminUser }) => {
      await createMatrixProvider(page, adminUser.token, providerName, 'skip');
      const headers = authHeaders(adminUser.token);

      await test.step('Adding a domain raises an alert', async () => {
        const response = await page.request.post(DOMAINS_ENDPOINT, {
          headers,
          data: { name: `${providerName}.example.com` },
        });
        expect(response.status()).toBe(201);
        const { uuid } = (await response.json()) as { uuid: string };
        await page.request.delete(`${DOMAINS_ENDPOINT}/${uuid}`, { headers });
      });

      await test.step('The bell shows the alert under the name of the provider', async () => {
        await expect(async () => {
          await page.reload();
          await waitForLoadingComplete(page);
          await page.getByRole('button', { name: /^notifications, \d+ new$/i }).click();
          await expect(page.getByText(`Alert not encrypted: ${providerName}`).first()).toBeVisible({ timeout: 2000 });
          await expect(page.getByText(/a new domain was successfully added/i).first()).toBeVisible({ timeout: 2000 });
        }).toPass({ timeout: 30000 });
      });
    });
  });

  test.describe('Confirmations', () => {
    test('sending without encryption needs the "I understand" confirmation', async ({ page }) => {
      await test.step('Fill an encrypted provider and choose the plain failure mode', async () => {
        await openNotificationsPage(page);
        await openAddProviderFormWithMatrix(page);
        await fillMatrixSettings(page, providerName);
        await encryptCheckbox(page).check();
        await allowedUsersBox(page).fill(ALICE);
        await failureRadio(page, SEND_PLAIN).check();
      });

      await test.step('A warning explains the risk and the box is unticked', async () => {
        await expect(page.getByText(/your matrix server could cause this on purpose/i)).toBeVisible();
        await expect(acknowledgeCheckbox(page)).not.toBeChecked();
      });

      await test.step('Saving without the confirmation creates nothing', async () => {
        const posts: string[] = [];
        page.on('request', (request) => {
          if (request.method() === 'POST' && request.url().endsWith(PROVIDERS_ENDPOINT)) {
            posts.push(request.url());
          }
        });
        await page.getByTestId('provider-save-btn').click();
        await expect(page.getByRole('alert').filter({ hasText: /understand|confirm/i })).toBeVisible();
        expect(posts).toHaveLength(0);
      });

      await test.step('With the confirmation the request carries acknowledge_plaintext', async () => {
        await acknowledgeCheckbox(page).check();
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) => resp.url().endsWith(PROVIDERS_ENDPOINT) && resp.request().method() === 'POST'
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
        expect(response.status()).toBe(201);
        expect(response.request().postDataJSON()).toMatchObject({
          encryption: { on_failure: 'plain', acknowledge_plaintext: true },
        });
      });
    });

    test('the API refuses the plain failure mode without the acknowledgement', async ({ page, adminUser }) => {
      const response = await page.request.post(PROVIDERS_ENDPOINT, {
        headers: authHeaders(adminUser.token),
        data: {
          name: providerName,
          type: 'matrix',
          enabled: true,
          settings: { base_url: HOMESERVER, room_id: ROOM_ID, access_token: ACCESS_TOKEN },
          encryption: { enabled: true, allowed_users: [ALICE], on_failure: 'plain' },
        },
      });
      expect(response.status()).toBe(400);
      expect(await response.json()).toMatchObject({ field: 'encryption.acknowledge_plaintext' });
    });

    test('turning encryption off asks for confirmation', async ({ page, adminUser }) => {
      const id = await createMatrixProvider(page, adminUser.token, providerName);
      await openNotificationsPage(page);
      await openEditForm(page, id);

      await test.step('Unticking opens a confirmation, and cancelling keeps encryption on', async () => {
        await encryptCheckbox(page).click();
        const dialog = page.getByRole('dialog');
        await expect(dialog).toBeVisible();
        await dialog.getByRole('button', { name: /cancel/i }).click();
        await expect(dialog).toBeHidden();
        await expect(encryptCheckbox(page)).toBeChecked();
      });

      await test.step('Confirming turns it off and the save sends enabled: false', async () => {
        await encryptCheckbox(page).click();
        await page.getByRole('dialog').getByRole('button', { name: /turn off/i }).click();
        await expect(encryptCheckbox(page)).not.toBeChecked();

        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) => resp.url().endsWith(`${PROVIDERS_ENDPOINT}/${id}`) && resp.request().method() === 'PUT'
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
        expect(response.status()).toBe(200);
        expect(response.request().postDataJSON()).toMatchObject({ encryption: { enabled: false } });
      });
    });
  });

  test.describe('Non-admin', () => {
    test('sees no encryption controls and is refused by the encryption endpoints', async ({ page, adminUser, regularUser }) => {
      const id = await createMatrixProvider(page, adminUser.token, providerName);

      await test.step('Log in as a non-admin and open the Notifications page', async () => {
        await suppressChangelogModal(page, regularUser.email, TEST_PASSWORD);
        await loginUser(page, regularUser);
        await waitForLoadingComplete(page);
        await openNotificationsPage(page);
      });

      await test.step('The provider row offers no edit and no encryption controls', async () => {
        const row = page.getByTestId(`provider-row-${id}`);
        await expect(row).toBeVisible();
        await expect(row.getByRole('button', { name: 'Edit', exact: true })).toHaveCount(0);
        await expect(encryptCheckbox(page)).toHaveCount(0);
        await expect(setUpButton(page)).toHaveCount(0);
      });

      await test.step('The provider list leaves out the encryption settings', async () => {
        const response = await page.request.get(PROVIDERS_ENDPOINT, { headers: authHeaders(regularUser.token) });
        const providers = (await response.json()) as { id: string }[];
        const listed = providers.find((provider) => provider.id === id);
        expect(listed).toBeDefined();
        expect(listed).not.toHaveProperty('encryption');
      });

      await test.step('All three encryption endpoints answer 403', async () => {
        const headers = authHeaders(regularUser.token);
        const base = `${PROVIDERS_ENDPOINT}/${id}/encryption`;
        expect((await page.request.get(base, { headers })).status()).toBe(403);
        expect((await page.request.post(`${base}/setup`, { headers, data: {} })).status()).toBe(403);
        expect((await page.request.post(`${base}/reset-user`, { headers, data: { user_id: ALICE } })).status()).toBe(403);
      });
    });
  });

  test.describe('Setup panel', () => {
    let providerId = '';

    test.beforeEach(async ({ page, adminUser }) => {
      providerId = await createMatrixProvider(page, adminUser.token, providerName);
    });

    async function openPanel(page: Page): Promise<void> {
      await openNotificationsPage(page);
      await openEditForm(page, providerId);
    }

    test('a successful setup shows ready and clears the recovery key', async ({ page }) => {
      let view = NOT_SET_UP_VIEW;
      let body: unknown = null;
      await stubEncryptionView(page, providerId, () => view);
      await page.route(`**${PROVIDERS_ENDPOINT}/${providerId}/encryption/setup`, async (route, request) => {
        body = request.postDataJSON();
        view = READY_VIEW;
        await route.fulfill({ json: view });
      });

      await test.step('Enter the recovery key and set up', async () => {
        await openPanel(page);
        await expect(encryptionStatus(page, /not set up yet/i)).toBeVisible();
        await recoveryKeyField(page).fill(RECOVERY_KEY);
        await setUpButton(page).click();
      });

      await test.step('The status is ready and the key is gone from the field', async () => {
        await expect(encryptionStatus(page, /ready/i)).toBeVisible();
        await expect(recoveryKeyField(page)).toHaveValue('');
        expect(body).toMatchObject({ recovery_key: RECOVERY_KEY });
        expect((body as { start_over?: boolean }).start_over ?? false).toBe(false);
      });
    });

    test('a setup error is announced and the recovery key is cleared', async ({ page }) => {
      const message = 'That recovery key does not belong to this account.';
      await stubEncryptionView(page, providerId, () => NOT_SET_UP_VIEW);
      await page.route(`**${PROVIDERS_ENDPOINT}/${providerId}/encryption/setup`, (route) =>
        fulfillEncryptionError(route, 400, 'E2EE_RECOVERY_KEY_MISMATCH', message)
      );

      await openPanel(page);
      await recoveryKeyField(page).fill(RECOVERY_KEY);
      await setUpButton(page).click();

      await expect(page.getByRole('alert').filter({ hasText: message })).toBeVisible();
      await expect(recoveryKeyField(page)).toHaveValue('');
      await expect(encryptionStatus(page, /not set up yet/i)).toBeVisible();
    });

    test('a device mismatch offers Start over, which is confirmed first', async ({ page }) => {
      const message =
        'This access token belongs to a different device than the one set up. Get a new token for the bot (one per encrypted provider), save it, then choose Set up. If this message appears again, choose Start over.';
      const bodies: unknown[] = [];
      let view = NOT_SET_UP_VIEW;
      await stubEncryptionView(page, providerId, () => view);
      await page.route(`**${PROVIDERS_ENDPOINT}/${providerId}/encryption/setup`, async (route, request) => {
        const body = request.postDataJSON() as { start_over?: boolean };
        bodies.push(body);
        if (!body.start_over) {
          await fulfillEncryptionError(route, 409, 'E2EE_DEVICE_MISMATCH', message);
          return;
        }
        view = READY_VIEW;
        await route.fulfill({ json: view });
      });

      await test.step('Set up fails with a device mismatch', async () => {
        await openPanel(page);
        await expect(startOverButton(page)).toBeHidden();
        await recoveryKeyField(page).fill(RECOVERY_KEY);
        await setUpButton(page).click();
        await expect(page.getByRole('alert').filter({ hasText: /different device/i })).toBeVisible();
      });

      await test.step('Start over asks for confirmation and cancelling sends nothing', async () => {
        await recoveryKeyField(page).fill(RECOVERY_KEY);
        await startOverButton(page).click();
        const dialog = page.getByRole('dialog');
        await expect(dialog).toContainText('Charon will trust whatever identity each person shows next.');
        await dialog.getByRole('button', { name: /cancel/i }).click();
        expect(bodies).toHaveLength(1);
      });

      await test.step('Confirming sends start_over with the recovery key', async () => {
        await startOverButton(page).click();
        await page.getByRole('dialog').getByRole('button', { name: /start over/i }).click();
        await expect(encryptionStatus(page, /ready/i)).toBeVisible();
        expect(bodies).toHaveLength(2);
        expect(bodies[1]).toMatchObject({ recovery_key: RECOVERY_KEY, start_over: true });
        await expect(recoveryKeyField(page)).toHaveValue('');
      });
    });

    test('lists the people who did not get the last message and can trust one again', async ({ page }) => {
      let view: EncryptionView = {
        ...READY_VIEW,
        status: 'needs_attention',
        skipped: [
          { user_id: BOB, device_id: 'BOBDEVICE', reason: 'unverified', can_reset: false },
          { user_id: CAROL, device_id: 'CAROLDEVICE', reason: 'identity changed', can_reset: true },
        ],
        skipped_total: 2,
      };
      let body: unknown = null;
      await stubEncryptionView(page, providerId, () => view);
      await page.route(`**${PROVIDERS_ENDPOINT}/${providerId}/encryption/reset-user`, async (route, request) => {
        body = request.postDataJSON();
        view = READY_VIEW;
        await route.fulfill({ json: view });
      });

      const list = page.getByRole('list', { name: /people who did not get the last message/i });
      const bob = list.getByRole('listitem').filter({ hasText: BOB });
      const carol = list.getByRole('listitem').filter({ hasText: CAROL });

      await test.step('Each skipped person has a plain reason', async () => {
        await openPanel(page);
        await expect(encryptionStatus(page, /needs attention/i)).toBeVisible();
        await expect(bob).toContainText(/device not verified/i);
        await expect(carol).toContainText(/identity changed/i);
      });

      await test.step('Trust again is offered only for a changed identity or device key', async () => {
        await expect(bob.getByRole('button', { name: /trust again/i })).toHaveCount(0);
        await carol.getByRole('button', { name: /trust again/i }).click();
        await page.getByRole('dialog').getByRole('button', { name: /trust again/i }).click();
      });

      await test.step('The request names the user and the list empties', async () => {
        await expect(list).toBeHidden();
        expect(body).toEqual({ user_id: CAROL });
      });
    });
  });
});
