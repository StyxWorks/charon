/**
 * Apprise Notification Provider E2E Tests
 *
 * Tests the Apprise notification provider type: a self-hosted Apprise API
 * server that Charon forwards notifications to. Covers form rendering, CRUD
 * operations, Basic Auth handling, credential security, private-network
 * opt-in behavior, custom-template guidance, and validation.
 *
 * Selectors follow the `data-testid` names in AppriseProviderFields.tsx.
 * Server responses in mocks mirror notification_provider_handler.go.
 * Mocked tests intercept the providers API. Tests that save through the real API
 * (the create-and-read security checks) use hostnames that resolve in the E2E container.
 *
 * Follows the structure of pinglet-notification-provider.spec.ts.
 */

import type { Page } from '@playwright/test';

import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const PROVIDERS_ENDPOINT = '/api/v1/notifications/providers';
const NETWORK_SETTINGS_ENDPOINT = '/api/v1/notifications/settings/network';
const APPRISE_SERVER_URL = 'https://apprise.example.com';
/**
 * Server URL for providers created through the real API. The backend resolves the host at save time,
 * and apprise.example.com does not resolve in the E2E container, so this one must be a real public name.
 */
const API_CREATED_SERVER_URL = 'https://example.com';
/** Origin of the stored provider in the edit fixtures. It must differ from APPRISE_SERVER_URL for the origin-change case. */
const STORED_SERVER_URL = 'https://notify.example.net';
const LAN_SERVER_URL = 'http://192.168.1.20:8000';
const CONFIG_KEY = 'charon';
const BASIC_AUTH_USERNAME = 'charon';
const BASIC_AUTH_PASSWORD = 'apprise-s3cret-pass';
const STORED_PASSWORD = 'apprise-stored-s3cret';

type ProviderRecord = Record<string, unknown>;

interface WriteCapture {
  created: ProviderRecord[];
  updated: ProviderRecord[];
  deleted: string[];
}

function generateProviderName(prefix: string = 'apprise-test'): string {
  return `${prefix}-${Date.now()}`;
}

/** An Apprise provider as the admin list returns it: no token, has_token, the typed apprise object and the derived url. */
function appriseProvider(id: string, name: string, overrides: ProviderRecord = {}): ProviderRecord {
  return {
    id,
    name,
    type: 'apprise',
    url: `${STORED_SERVER_URL}/notify/${CONFIG_KEY}`,
    has_token: true,
    apprise: {
      base_url: STORED_SERVER_URL,
      config_key: CONFIG_KEY,
      tag: 'ops',
      notify_type: 'warning',
      format: '',
    },
    enabled: true,
    notify_proxy_hosts: true,
    notify_remote_servers: false,
    notify_domains: false,
    notify_certs: true,
    notify_uptime: false,
    notify_security_waf_blocks: false,
    notify_security_acl_denies: false,
    notify_security_rate_limit_hits: false,
    notify_security_crowdsec_decisions: false,
    ...overrides,
  };
}

/** Creates an Apprise provider with stored Basic Auth through the real API and returns its id. */
async function createAppriseProviderViaApi(page: Page, token: string, name: string, password: string): Promise<string> {
  const response = await page.request.post(PROVIDERS_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
    data: {
      name,
      type: 'apprise',
      token: `${BASIC_AUTH_USERNAME}:${password}`,
      apprise: {
        base_url: API_CREATED_SERVER_URL,
        config_key: CONFIG_KEY,
        tag: '',
        notify_type: '',
        format: '',
      },
      enabled: true,
      notify_proxy_hosts: true,
      notify_remote_servers: false,
      notify_domains: false,
      notify_certs: true,
      notify_uptime: false,
      notify_security_waf_blocks: false,
      notify_security_acl_denies: false,
      notify_security_rate_limit_hits: false,
      notify_security_crowdsec_decisions: false,
    },
  });
  expect(response.status()).toBe(201);
  const created = (await response.json()) as { id: string };
  return String(created.id);
}

/**
 * Mocks the providers collection and item endpoints and records every write.
 * GET returns the current `providers` list. The list is kept in step with the writes, as the real
 * API does: POST appends (201, key never returned, has_token reports it), PUT replaces the item and
 * DELETE removes it, so a saved provider appears in the list the page reloads.
 */
async function mockProviderApi(page: Page, providers: ProviderRecord[]): Promise<WriteCapture> {
  const capture: WriteCapture = { created: [], updated: [], deleted: [] };

  await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
    if (request.method() === 'GET') {
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(providers) });
      return;
    }
    if (request.method() === 'POST') {
      const payload = (await request.postDataJSON()) as ProviderRecord;
      capture.created.push(payload);
      const { token, ...rest } = payload;
      const created: ProviderRecord = {
        id: 'apprise-provider-new',
        ...rest,
        url: `${APPRISE_SERVER_URL}/notify/${CONFIG_KEY}`,
        has_token: token !== undefined,
      };
      providers.push(created);
      await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) });
      return;
    }
    await route.continue();
  });

  await page.route(`**${PROVIDERS_ENDPOINT}/*`, async (route, request) => {
    if (request.method() === 'PUT') {
      const payload = (await request.postDataJSON()) as ProviderRecord;
      capture.updated.push(payload);
      const id = request.url().split('/').pop() ?? '';
      const updated: ProviderRecord = { id, ...payload, has_token: payload.token !== undefined };
      const index = providers.findIndex((provider) => String(provider.id) === id);
      if (index !== -1) {
        providers[index] = { ...providers[index], ...updated };
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(updated) });
      return;
    }
    if (request.method() === 'DELETE') {
      const id = request.url().split('/').pop() ?? '';
      capture.deleted.push(id);
      const index = providers.findIndex((provider) => String(provider.id) === id);
      if (index !== -1) {
        providers.splice(index, 1);
      }
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ message: 'Provider deleted' }) });
      return;
    }
    await route.continue();
  });

  return capture;
}

/** Mocks the private-network setting that Apprise's base URL check reads. */
async function mockNetworkSettings(page: Page, allowPrivateDestinations: boolean): Promise<void> {
  await page.route(`**${NETWORK_SETTINGS_ENDPOINT}`, async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ allow_private_destinations: allowPrivateDestinations }),
    });
  });
}

/** Opens Add Provider and selects the Apprise type. The Apprise fields container holds the Apprise controls. */
async function openAddProviderFormWithApprise(page: Page): Promise<void> {
  await page.getByRole('button', { name: /add.*provider/i }).click();
  await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
  await page.getByTestId('provider-type').selectOption('apprise');
  await expect(page.getByTestId('provider-apprise-base-url')).toBeVisible();
}

/** Fills the required fields that every Apprise save needs. */
async function fillRequiredAppriseFields(page: Page, name: string, baseUrl: string): Promise<void> {
  await page.getByTestId('provider-name').fill(name);
  await page.getByTestId('provider-apprise-base-url').fill(baseUrl);
  await page.getByTestId('provider-apprise-config-key').fill(CONFIG_KEY);
}

/** Expands the Advanced disclosure inside the Apprise fields if it is closed. Opening is idempotent. */
async function ensureAdvancedOpen(page: Page): Promise<void> {
  const advanced = page.getByTestId('provider-apprise-advanced');
  const isOpen = await advanced.evaluate((element) => (element as HTMLDetailsElement).open);
  if (!isOpen) {
    await advanced.getByText('Advanced', { exact: true }).click();
  }
  await expect(advanced).toHaveJSProperty('open', true);
}

/**
 * Clicks "Send test" on a provider row and returns the native dialog it opens. The row action reports
 * both success and failure with `alert()`, not a toast. The listener is registered before the click.
 */
async function sendTestFromRow(page: Page, providerId: string): Promise<{ type: string; message: string }> {
  const dialogShown = new Promise<{ type: string; message: string }>((resolve) => {
    page.once('dialog', async (dialog) => {
      resolve({ type: dialog.type(), message: dialog.message() });
      await dialog.accept();
    });
  });
  await page.getByTestId(`provider-row-${providerId}`).getByRole('button', { name: /send test/i }).click();
  return dialogShown;
}

test.describe('Apprise Notification Provider', () => {
  test.describe.configure({ mode: 'serial' });

  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    await page.goto('/settings/notifications');
    await waitForLoadingComplete(page);
  });

  test.describe('Form Rendering', () => {
    test('should list Apprise as a provider type', async ({ page }) => {
      await test.step('Open Add Provider form', async () => {
        await page.getByRole('button', { name: /add.*provider/i }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
      });

      await test.step('Verify Apprise option exists in the type select', async () => {
        const typeSelect = page.getByTestId('provider-type');
        await expect(typeSelect.getByRole('option', { name: 'Apprise API', exact: true })).toHaveCount(1);
      });
    });

    test('should show the intro, base URL and config key fields and hide the generic URL and token blocks', async ({ page }) => {
      await test.step('Open Add Provider form and select Apprise', async () => {
        await openAddProviderFormWithApprise(page);
      });

      await test.step('Verify the intro line explains that Apprise is not built in', async () => {
        await expect(page.getByTestId('provider-apprise-intro')).toBeVisible();
      });

      await test.step('Verify base URL and config key inputs are visible', async () => {
        await expect(page.getByTestId('provider-apprise-base-url')).toBeVisible();
        await expect(page.getByTestId('provider-apprise-config-key')).toBeVisible();
      });

      await test.step('Verify generic URL and token blocks are hidden', async () => {
        await expect(page.getByTestId('provider-url')).toHaveCount(0);
        await expect(page.getByTestId('provider-gotify-token')).toHaveCount(0);
      });
    });

    test('should keep Advanced closed and reveal tag, type, format and Basic Auth fields when opened', async ({ page }) => {
      const advanced = page.getByTestId('provider-apprise-advanced');

      await test.step('Open Add Provider form and select Apprise', async () => {
        await openAddProviderFormWithApprise(page);
      });

      await test.step('Verify Advanced section is collapsed by default', async () => {
        await expect(advanced).toHaveJSProperty('open', false);
        await expect(page.getByTestId('provider-apprise-tag')).toBeHidden();
        await expect(page.getByTestId('provider-apprise-notify-type')).toBeHidden();
        await expect(page.getByTestId('provider-apprise-format')).toBeHidden();
        await expect(page.getByTestId('provider-apprise-auth-username')).toBeHidden();
        await expect(page.getByTestId('provider-apprise-auth-password')).toBeHidden();
      });

      await test.step('Open Advanced and verify the tag, type, format and Basic Auth controls', async () => {
        await ensureAdvancedOpen(page);
        await expect(page.getByTestId('provider-apprise-tag')).toBeVisible();
        await expect(page.getByTestId('provider-apprise-notify-type')).toBeVisible();
        await expect(page.getByTestId('provider-apprise-format')).toBeVisible();
        await expect(page.getByTestId('provider-apprise-auth-username')).toBeVisible();
        await expect(page.getByTestId('provider-apprise-auth-password')).toBeVisible();
      });
    });
  });

  test.describe('CRUD Operations', () => {
    test('should create an Apprise provider with typed settings and Basic Auth packed into token', async ({ page }) => {
      const providerName = generateProviderName('apprise-create');
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock providers API to capture the create payload', async () => {
        capture = await mockProviderApi(page, []);
      });

      await test.step('Open form and select Apprise type', async () => {
        await openAddProviderFormWithApprise(page);
      });

      await test.step('Fill required fields', async () => {
        await fillRequiredAppriseFields(page, providerName, APPRISE_SERVER_URL);
      });

      await test.step('Set tag, type and format in Advanced and fill Basic Auth', async () => {
        await ensureAdvancedOpen(page);
        await page.getByTestId('provider-apprise-tag').fill('ops');
        await page.getByTestId('provider-apprise-notify-type').selectOption('warning');
        await page.getByTestId('provider-apprise-format').selectOption('markdown');
        await page.getByTestId('provider-apprise-auth-username').fill(BASIC_AUTH_USERNAME);
        await page.getByTestId('provider-apprise-auth-password').fill(BASIC_AUTH_PASSWORD);
      });

      await test.step('Save provider', async () => {
        await Promise.all([
          page.waitForResponse(
            (resp) => resp.url().includes(PROVIDERS_ENDPOINT) && resp.request().method() === 'POST' && resp.status() === 201
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
      });

      await test.step('Verify provider appears in list', async () => {
        await expect(page.getByRole('heading', { name: providerName, exact: true })).toBeVisible({ timeout: 10000 });
      });

      await test.step('Verify outgoing payload contract', async () => {
        expect(capture.created).toHaveLength(1);
        expect(capture.created[0]).toMatchObject({
          type: 'apprise',
          name: providerName,
          token: `${BASIC_AUTH_USERNAME}:${BASIC_AUTH_PASSWORD}`,
          apprise: {
            base_url: APPRISE_SERVER_URL,
            config_key: CONFIG_KEY,
            tag: 'ops',
            notify_type: 'warning',
            format: 'markdown',
          },
        });
        expect(capture.created[0]).not.toHaveProperty('url');
      });
    });

    test('should create an Apprise provider without Basic Auth and send no token', async ({ page }) => {
      const providerName = generateProviderName('apprise-noauth');
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock providers API to capture the create payload', async () => {
        capture = await mockProviderApi(page, []);
      });

      await test.step('Open form, select Apprise and fill required fields only', async () => {
        await openAddProviderFormWithApprise(page);
        await fillRequiredAppriseFields(page, providerName, APPRISE_SERVER_URL);
      });

      await test.step('Save provider', async () => {
        await Promise.all([
          page.waitForResponse(
            (resp) => resp.url().includes(PROVIDERS_ENDPOINT) && resp.request().method() === 'POST' && resp.status() === 201
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
      });

      await test.step('Verify the payload has no token', async () => {
        expect(capture.created).toHaveLength(1);
        expect(capture.created[0]).toMatchObject({ type: 'apprise', apprise: { base_url: APPRISE_SERVER_URL, config_key: CONFIG_KEY } });
        expect(capture.created[0]).not.toHaveProperty('token');
        expect(capture.created[0]).not.toHaveProperty('url');
      });
    });

    test('should edit an Apprise provider and send no token when the stored credentials are kept', async ({ page }) => {
      const providerName = 'Apprise Keep Creds';
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock an existing Apprise provider with stored credentials', async () => {
        capture = await mockProviderApi(page, [appriseProvider('apprise-edit-id', providerName)]);
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Open the edit form and verify the stored-credentials hint', async () => {
        await page.getByTestId('provider-row-apprise-edit-id').getByRole('button', { name: 'Edit', exact: true }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        await ensureAdvancedOpen(page);
        await expect(page.getByTestId('provider-apprise-auth-stored')).toBeVisible();
      });

      await test.step('Change only the tag and save', async () => {
        await page.getByTestId('provider-apprise-tag').fill('ops-updated');
        await Promise.all([
          page.waitForResponse((resp) => resp.url().includes('/apprise-edit-id') && resp.request().method() === 'PUT'),
          page.getByTestId('provider-save-btn').click(),
        ]);
      });

      await test.step('Verify the update keeps credentials (no token sent)', async () => {
        expect(capture.updated).toHaveLength(1);
        expect(capture.updated[0]).toMatchObject({ apprise: { tag: 'ops-updated' } });
        expect(capture.updated[0]).not.toHaveProperty('token');
      });
    });

    test('should require the Basic Auth credentials again when the server URL origin changes', async ({ page }) => {
      const providerName = 'Apprise Origin Change';
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock an existing Apprise provider on the default server', async () => {
        capture = await mockProviderApi(page, [appriseProvider('apprise-origin-id', providerName)]);
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Open the edit form and change the server URL', async () => {
        await page.getByTestId('provider-row-apprise-origin-id').getByRole('button', { name: 'Edit', exact: true }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        await page.getByTestId('provider-apprise-base-url').fill(APPRISE_SERVER_URL);
        // The re-entry hint appears as soon as the origin differs from the stored one, and Advanced opens so the inputs are visible.
        await expect(page.getByTestId('provider-apprise-auth-reenter-hint')).toBeVisible();
        await expect(page.getByTestId('provider-apprise-auth-username')).toBeVisible();
      });

      await test.step('Save without credentials and verify the form asks for them and sends no update', async () => {
        await page.getByTestId('provider-save-btn').click();
        await expect(page.getByTestId('provider-apprise-auth-error')).toContainText('Enter the Basic Auth username and password again');
        expect(capture.updated).toHaveLength(0);
      });

      await test.step('Re-enter credentials and save', async () => {
        await page.getByTestId('provider-apprise-auth-username').fill(BASIC_AUTH_USERNAME);
        await page.getByTestId('provider-apprise-auth-password').fill(BASIC_AUTH_PASSWORD);
        await Promise.all([
          page.waitForResponse((resp) => resp.url().includes('/apprise-origin-id') && resp.request().method() === 'PUT'),
          page.getByTestId('provider-save-btn').click(),
        ]);
      });

      await test.step('Verify the update carries the new credentials', async () => {
        expect(capture.updated).toHaveLength(1);
        expect(capture.updated[0]).toMatchObject({ token: `${BASIC_AUTH_USERNAME}:${BASIC_AUTH_PASSWORD}`, apprise: { base_url: APPRISE_SERVER_URL } });
      });
    });

    test('should remove stored credentials with clear_token and send no token', async ({ page }) => {
      const providerName = 'Apprise Clear Creds';
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock an existing Apprise provider with stored credentials', async () => {
        capture = await mockProviderApi(page, [appriseProvider('apprise-clear-id', providerName)]);
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Open the edit form and tick Remove credentials', async () => {
        await page.getByTestId('provider-row-apprise-clear-id').getByRole('button', { name: 'Edit', exact: true }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        await ensureAdvancedOpen(page);
        await page.getByTestId('provider-apprise-auth-clear').check();
        await expect(page.getByTestId('provider-apprise-auth-username')).toBeDisabled();
        await expect(page.getByTestId('provider-apprise-auth-password')).toBeDisabled();
      });

      await test.step('Save and verify the request asks the server to clear credentials', async () => {
        await Promise.all([
          page.waitForResponse((resp) => resp.url().includes('/apprise-clear-id') && resp.request().method() === 'PUT'),
          page.getByTestId('provider-save-btn').click(),
        ]);
        expect(capture.updated).toHaveLength(1);
        expect(capture.updated[0]).toMatchObject({ clear_token: true });
        expect(capture.updated[0]).not.toHaveProperty('token');
        expect(capture.updated[0].apprise).not.toHaveProperty('clear_basic_auth');
      });
    });

    test('should send a test notification for an Apprise provider', async ({ page }) => {
      const testBodies: ProviderRecord[] = [];

      await test.step('Mock existing Apprise provider and test endpoint', async () => {
        await mockProviderApi(page, [appriseProvider('apprise-test-id', 'Apprise Test Provider')]);
        await page.route(`**${PROVIDERS_ENDPOINT}/test`, async (route, request) => {
          if (request.method() === 'POST') {
            testBodies.push((await request.postDataJSON()) as ProviderRecord);
            await route.fulfill({
              status: 200,
              contentType: 'application/json',
              body: JSON.stringify({ message: 'Test notification sent' }),
            });
          } else {
            await route.continue();
          }
        });
      });

      await test.step('Reload to get mocked provider', async () => {
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Click send test on the Apprise provider row', async () => {
        const sendTestButton = page.getByTestId('provider-row-apprise-test-id').getByRole('button', { name: /send test/i });
        await expect(sendTestButton).toBeVisible({ timeout: 5000 });

        const testResponse = page.waitForResponse(
          (resp) => resp.url().includes(`${PROVIDERS_ENDPOINT}/test`) && resp.request().method() === 'POST' && resp.status() === 200
        );
        const dialog = await sendTestFromRow(page, 'apprise-test-id');
        await testResponse;

        expect(dialog.type).toBe('alert');
        expect(dialog.message).toBe('Test notification sent!');
      });

      await test.step('Verify test request references the provider by id without a token', async () => {
        expect(testBodies).toHaveLength(1);
        expect(testBodies[0]).toMatchObject({ id: 'apprise-test-id', type: 'apprise' });
        expect(testBodies[0]).not.toHaveProperty('token');
      });
    });

    test('should delete an Apprise provider', async ({ page }) => {
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock providers list and delete endpoint', async () => {
        capture = await mockProviderApi(page, [appriseProvider('apprise-delete-id', 'Apprise To Delete')]);
        await page.reload();
        await waitForLoadingComplete(page);
        await expect(page.getByRole('heading', { name: 'Apprise To Delete', exact: true })).toBeVisible({ timeout: 10000 });
      });

      await test.step('Confirm and delete the Apprise provider row', async () => {
        const providerRow = page.getByTestId('provider-row-apprise-delete-id');
        const deleteResponse = page.waitForResponse(
          (resp) => resp.url().includes(`${PROVIDERS_ENDPOINT}/apprise-delete-id`) && resp.request().method() === 'DELETE' && resp.status() === 200
        );
        // Delete asks for confirmation with a native confirm() dialog. The listener is registered before the click.
        const confirmedTypes: string[] = [];
        page.once('dialog', async (dialog) => {
          confirmedTypes.push(dialog.type());
          await dialog.accept();
        });
        await providerRow.getByRole('button', { name: 'Delete', exact: true }).click();
        await deleteResponse;

        expect(confirmedTypes).toEqual(['confirm']);
        expect(capture.deleted).toEqual(['apprise-delete-id']);
      });

      await test.step('Verify the row is gone', async () => {
        await expect(page.getByRole('heading', { name: 'Apprise To Delete', exact: true })).toHaveCount(0, { timeout: 10000 });
      });
    });
  });

  test.describe('Private Network', () => {
    test('should refuse a plain http LAN base URL with the private-network message when the setting is off', async ({ page }) => {
      let createCalled = false;

      await test.step('Mock the private-network setting as off and track create requests', async () => {
        await mockNetworkSettings(page, false);
        await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
          if (request.method() === 'POST') {
            createCalled = true;
          }
          await route.continue();
        });
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Fill the form with a plain http LAN address and submit', async () => {
        await openAddProviderFormWithApprise(page);
        await fillRequiredAppriseFields(page, generateProviderName('apprise-lan-off'), LAN_SERVER_URL);
        await page.getByTestId('provider-save-btn').click();
      });

      await test.step('Verify the private-network message appears on the base URL and nothing is created', async () => {
        await expect(page.getByTestId('provider-apprise-base-url')).toHaveAttribute('aria-invalid', 'true');
        await expect(page.getByTestId('provider-apprise-base-url-error')).toContainText(/private network/i);
        expect(createCalled).toBeFalsy();
      });
    });

    test('should accept the same plain http LAN base URL when the private-network setting is on', async ({ page }) => {
      const providerName = generateProviderName('apprise-lan-on');
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock the private-network setting as on and the providers API', async () => {
        await mockNetworkSettings(page, true);
        capture = await mockProviderApi(page, []);
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Fill the form with the same plain http LAN address and save', async () => {
        await openAddProviderFormWithApprise(page);
        await fillRequiredAppriseFields(page, providerName, LAN_SERVER_URL);
        await Promise.all([
          page.waitForResponse(
            (resp) => resp.url().includes(PROVIDERS_ENDPOINT) && resp.request().method() === 'POST' && resp.status() === 201
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
      });

      await test.step('Verify the save went through (the form closes and the provider is listed) and the base URL was sent', async () => {
        await expect(page.getByRole('heading', { name: providerName, exact: true })).toBeVisible({ timeout: 10000 });
        expect(capture.created).toHaveLength(1);
        expect(capture.created[0]).toMatchObject({ apprise: { base_url: LAN_SERVER_URL } });
      });
    });

    test('should show the private-destination message when a test send is refused by the server', async ({ page }) => {
      const refusalMessage = 'This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.';

      await test.step('Mock an existing Apprise provider and a refused test send', async () => {
        await mockProviderApi(page, [appriseProvider('apprise-private-test-id', 'Apprise Private Test')]);
        await page.route(`**${PROVIDERS_ENDPOINT}/test`, async (route, request) => {
          if (request.method() === 'POST') {
            // Mirrors the test endpoint's refusal for a private destination while the setting is off.
            await route.fulfill({
              status: 400,
              contentType: 'application/json',
              body: JSON.stringify({
                error: refusalMessage,
                code: 'PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED',
                category: 'validation',
                request_id: 'req-apprise-private-test',
              }),
            });
            return;
          }
          await route.continue();
        });
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Send a test notification from the row and read the refusal', async () => {
        const dialog = await sendTestFromRow(page, 'apprise-private-test-id');
        expect(dialog.type).toBe('alert');
        expect(dialog.message).toBe(`Failed to send test: ${refusalMessage}`);
      });
    });
  });

  test.describe('Custom Templates', () => {
    test('should show toJSON guidance when a custom template is selected', async ({ page }) => {
      await test.step('Open Add Provider form and select Apprise', async () => {
        await openAddProviderFormWithApprise(page);
      });

      await test.step('Select the custom template and verify the toJSON rule is shown', async () => {
        await page.getByRole('button', { name: 'Custom', exact: true }).click();
        await expect(page.getByTestId('provider-apprise-template-help')).toContainText('toJSON');
      });
    });

    test('should not block saving a custom template that lacks toJSON', async ({ page }) => {
      const providerName = generateProviderName('apprise-custom-raw');
      let capture: WriteCapture = { created: [], updated: [], deleted: [] };

      await test.step('Mock providers API to capture the create payload', async () => {
        capture = await mockProviderApi(page, []);
      });

      await test.step('Open form, select Apprise and fill required fields', async () => {
        await openAddProviderFormWithApprise(page);
        await fillRequiredAppriseFields(page, providerName, APPRISE_SERVER_URL);
      });

      await test.step('Select the custom template and type a body without toJSON', async () => {
        await page.getByRole('button', { name: 'Custom', exact: true }).click();
        await page.getByTestId('provider-config').fill('{"body": "{{.Message}}"}');
        // The toJSON rule is static help text, not a client-side block.
        await expect(page.getByTestId('provider-apprise-template-help')).toContainText('toJSON');
      });

      await test.step('Save and verify the save is not blocked client-side', async () => {
        await Promise.all([
          page.waitForResponse(
            (resp) => resp.url().includes(PROVIDERS_ENDPOINT) && resp.request().method() === 'POST' && resp.status() === 201
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
        expect(capture.created).toHaveLength(1);
        expect(capture.created[0]).toMatchObject({ type: 'apprise', template: 'custom' });
      });
    });

    test('should show the template validation message when a test send is refused for the custom template', async ({ page }) => {
      const refusalMessage = 'The custom template produced a payload that is not allowed for this message. Use toJSON for every inserted value and set only body, title, type, format, tag and template';

      await test.step('Mock an existing Apprise provider and a refused test send', async () => {
        await mockProviderApi(page, [appriseProvider('apprise-template-id', 'Apprise Template Provider')]);
        await page.route(`**${PROVIDERS_ENDPOINT}/test`, async (route, request) => {
          if (request.method() === 'POST') {
            // Mirrors the test endpoint's refusal when the template renders a disallowed payload.
            await route.fulfill({
              status: 400,
              contentType: 'application/json',
              body: JSON.stringify({
                error: refusalMessage,
                code: 'PROVIDER_TEST_VALIDATION_FAILED',
                category: 'validation',
                request_id: 'req-apprise-template-test',
              }),
            });
            return;
          }
          await route.continue();
        });
        await page.reload();
        await waitForLoadingComplete(page);
      });

      await test.step('Send a test notification from the row and read the template refusal', async () => {
        const dialog = await sendTestFromRow(page, 'apprise-template-id');
        expect(dialog.type).toBe('alert');
        expect(dialog.message).toBe(`Failed to send test: ${refusalMessage}`);
      });
    });
  });

  test.describe('Security', () => {
    test('GET response should NOT expose the Basic Auth password', async ({ page, adminUser }) => {
      const name = generateProviderName('apprise-sec');
      const providerId = await createAppriseProviderViaApi(page, adminUser.token, name, STORED_PASSWORD);

      await test.step('Reload and capture the provider list response', async () => {
        const [listResponse] = await Promise.all([
          page.waitForResponse(
            (resp) => /\/api\/v1\/notifications\/providers$/.test(resp.url()) && resp.request().method() === 'GET'
          ),
          page.reload(),
        ]);
        await waitForLoadingComplete(page);

        const body = await listResponse.text();
        expect(body).not.toContain(STORED_PASSWORD);
        expect(body).not.toContain(`${BASIC_AUTH_USERNAME}:${STORED_PASSWORD}`);
        expect(body).not.toContain('"token":');

        const providers = JSON.parse(body) as ProviderRecord[];
        expect(providers).toContainEqual(expect.objectContaining({ id: providerId, has_token: true }));
      });

      await test.step('Cleanup created provider', async () => {
        const deleteResponse = await page.request.delete(`${PROVIDERS_ENDPOINT}/${providerId}`, {
          headers: { Authorization: `Bearer ${adminUser.token}` },
        });
        expect(deleteResponse.ok()).toBeTruthy();
      });
    });

    test('Basic Auth password should not appear anywhere in the DOM', async ({ page, adminUser }) => {
      const name = generateProviderName('apprise-dom');
      const providerId = await createAppriseProviderViaApi(page, adminUser.token, name, STORED_PASSWORD);

      await test.step('Reload and open the edit form', async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await page.getByTestId(`provider-row-${providerId}`).getByRole('button', { name: 'Edit', exact: true }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        await ensureAdvancedOpen(page);
        await expect(page.getByTestId('provider-apprise-auth-stored')).toBeVisible();
      });

      await test.step('Verify the password is absent from the page HTML', async () => {
        const html = await page.content();
        expect(html).not.toContain(STORED_PASSWORD);
      });

      await test.step('Cleanup created provider', async () => {
        const deleteResponse = await page.request.delete(`${PROVIDERS_ENDPOINT}/${providerId}`, {
          headers: { Authorization: `Bearer ${adminUser.token}` },
        });
        expect(deleteResponse.ok()).toBeTruthy();
      });
    });

    test('Basic Auth password input should be a password field', async ({ page }) => {
      await test.step('Open Add Provider form, select Apprise and open Advanced', async () => {
        await openAddProviderFormWithApprise(page);
        await ensureAdvancedOpen(page);
      });

      await test.step('Verify the password input masks its value', async () => {
        await expect(page.getByTestId('provider-apprise-auth-password')).toHaveAttribute('type', 'password');
      });
    });
  });

  test.describe('Validation', () => {
    test('should block submit with an inline error for an invalid config key', async ({ page }) => {
      let createCalled = false;

      await test.step('Track create requests', async () => {
        await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
          if (request.method() === 'POST') {
            createCalled = true;
          }
          await route.continue();
        });
      });

      await test.step('Fill form with a config key containing a space', async () => {
        await openAddProviderFormWithApprise(page);
        await page.getByTestId('provider-name').fill('apprise-bad-key');
        await page.getByTestId('provider-apprise-base-url').fill(APPRISE_SERVER_URL);
        await page.getByTestId('provider-apprise-config-key').fill('bad key');
      });

      await test.step('Submit and verify inline error with no outbound create', async () => {
        await page.getByTestId('provider-save-btn').click();
        await expect(page.getByTestId('provider-apprise-config-key')).toHaveAttribute('aria-invalid', 'true');
        await expect(page.getByTestId('provider-apprise-config-key-error')).toBeVisible();
        expect(createCalled).toBeFalsy();
      });
    });

    test('should block submit with an inline error when the base URL is missing', async ({ page }) => {
      let createCalled = false;

      await test.step('Track create requests', async () => {
        await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
          if (request.method() === 'POST') {
            createCalled = true;
          }
          await route.continue();
        });
      });

      await test.step('Fill form without a base URL', async () => {
        await openAddProviderFormWithApprise(page);
        await page.getByTestId('provider-name').fill('apprise-no-url');
        await page.getByTestId('provider-apprise-config-key').fill(CONFIG_KEY);
      });

      await test.step('Submit and verify inline error with no outbound create', async () => {
        await page.getByTestId('provider-save-btn').click();
        await expect(page.getByTestId('provider-apprise-base-url')).toHaveAttribute('aria-invalid', 'true');
        await expect(page.getByTestId('provider-apprise-base-url-error')).toBeVisible();
        expect(createCalled).toBeFalsy();
      });
    });

    test('should block submit with an inline error when only one Basic Auth field is filled', async ({ page }) => {
      let createCalled = false;

      await test.step('Track create requests', async () => {
        await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
          if (request.method() === 'POST') {
            createCalled = true;
          }
          await route.continue();
        });
      });

      await test.step('Fill required fields and only the Basic Auth username', async () => {
        await openAddProviderFormWithApprise(page);
        await fillRequiredAppriseFields(page, 'apprise-half-auth', APPRISE_SERVER_URL);
        await ensureAdvancedOpen(page);
        await page.getByTestId('provider-apprise-auth-username').fill(BASIC_AUTH_USERNAME);
      });

      await test.step('Submit and verify the pair error with no outbound create', async () => {
        await page.getByTestId('provider-save-btn').click();
        await expect(page.getByTestId('provider-apprise-auth-error')).toContainText('Enter both username and password');
        expect(createCalled).toBeFalsy();
      });
    });

    test('should show a toast when the server rejects apprise.base_url with 400', async ({ page }) => {
      const serverMessage = 'Enter an HTTPS address, such as https://apprise.example.com.';

      await test.step('Mock create endpoint to return a field-level 400', async () => {
        await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
          if (request.method() === 'POST') {
            // Mirrors respondProviderValidationError: error text, stable code and category, and the field key.
            await route.fulfill({
              status: 400,
              contentType: 'application/json',
              body: JSON.stringify({
                error: serverMessage,
                code: 'PROVIDER_VALIDATION_FAILED',
                category: 'validation',
                field: 'apprise.base_url',
                request_id: 'req-apprise-400',
              }),
            });
            return;
          }
          await route.continue();
        });
      });

      await test.step('Fill a form the client accepts and submit', async () => {
        await openAddProviderFormWithApprise(page);
        await fillRequiredAppriseFields(page, 'apprise-server-400', APPRISE_SERVER_URL);
        await page.getByTestId('provider-save-btn').click();
      });

      await test.step('Verify error toast shows the server message and the form stays open', async () => {
        await expect(page.getByTestId('toast-error').filter({ hasText: serverMessage })).toBeVisible({ timeout: 5000 });
        await expect(page.getByTestId('provider-name')).toBeVisible();
      });
    });
  });
});
