/**
 * Notification Generated Provider Form E2E Tests
 *
 * Covers the settings form generated from a provider type's Hermes
 * description (`GeneratedProviderFields`). Matrix is used as the example
 * generated type throughout, because it is new and has a required `secret`
 * setting (`access_token`) with no dedicated screen. Matrix's real settings,
 * per the Hermes description the server returns, are `base_url` (the
 * homeserver address, a required, non-advanced `url` setting),
 * `room_id`, `access_token` (secret) and `msg_type` (an `advanced`,
 * non-required `select`).
 *
 * Fields are named `settings.<key>` with test id `provider-setting-<key>`.
 *
 * Covers:
 *  - Selecting "matrix" renders fields generated from its description,
 *    including a password-style `access_token` field, and the provider
 *    can be created.
 *  - Editing a provider with a saved secret shows "Saved. Leave blank to
 *    keep it." instead of the value, and leaving it blank keeps the
 *    stored value.
 *  - Changing the homeserver's origin shows a client-side hint that other
 *    stored secrets must be re-entered. Nothing blocks the save client-side;
 *    the server refuses it and the refusal is mapped onto the field.
 *  - A server error with `field: "settings.<key>"` is mapped onto that
 *    specific field and focuses it, rather than a generic toast.
 *  - Fields marked `advanced` render inside a closed `<details>` that
 *    auto-opens when a field inside it has a validation error.
 */

import type { Page } from '@playwright/test';

import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const PROVIDERS_ENDPOINT = '/api/v1/notifications/providers';
const PROVIDER_TYPES_ENDPOINT = '/api/v1/notifications/provider-types';

function generateProviderName(prefix: string): string {
  return `${prefix}-${Date.now()}`;
}

/** Switches a provider type on through the API, so the test does not depend on the catalogue's default. */
async function enableProviderType(page: Page, token: string, type: string): Promise<void> {
  const response = await page.request.put(`${PROVIDER_TYPES_ENDPOINT}/${type}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { enabled: true },
  });
  expect(response.ok()).toBeTruthy();
}

/** Creates a saved Matrix provider through the API, with a stored access_token, for the edit-form tests. */
async function createMatrixProvider(page: Page, token: string, name: string): Promise<string> {
  const response = await page.request.post(PROVIDERS_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
    data: {
      name,
      type: 'matrix',
      enabled: true,
      settings: {
        base_url: 'https://example.com',
        room_id: '!room:example.com',
        access_token: 'not-a-real-access-token',
      },
    },
  });
  expect(response.ok()).toBeTruthy();
  return ((await response.json()) as { id: string }).id;
}

async function deleteProvider(page: Page, token: string, id: string): Promise<void> {
  await page.request.delete(`${PROVIDERS_ENDPOINT}/${id}`, {
    headers: { Authorization: `Bearer ${token}` },
  });
}

/** Opens Add Provider and selects the Matrix type. */
async function openAddProviderFormWithMatrix(page: Page): Promise<void> {
  await page.getByRole('button', { name: /add.*provider/i }).click();
  await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
  await page.getByTestId('provider-type').selectOption('matrix');
}

test.describe('Generated notification provider form', () => {
  test.describe.configure({ mode: 'serial' });

  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    // Matrix is off by default; switching it on is a precondition every test here shares, not something
    // under test itself (that belongs to the Notification Provider Types screen's own specs).
    await enableProviderType(page, adminUser.token, 'matrix');
    await page.goto('/settings/notifications');
    await waitForLoadingComplete(page);
  });

  test.describe('Add Matrix', () => {
    test('renders fields generated from the matrix description, with access_token as a secret field', async ({ page }) => {
      await test.step('Open Add Provider and select Matrix', async () => {
        await openAddProviderFormWithMatrix(page);
      });

      await test.step('Generated fields for the homeserver and room appear', async () => {
        await expect(page.getByTestId('provider-setting-base_url')).toBeVisible();
        await expect(page.getByTestId('provider-setting-room_id')).toBeVisible();
      });

      await test.step('access_token is Secret, so it renders as a password-style input', async () => {
        const accessToken = page.getByTestId('provider-setting-access_token');
        await expect(accessToken).toHaveAttribute('type', 'password');
        await expect(accessToken).toHaveValue('');
      });
    });

    test('creates a Matrix provider from the generated form', async ({ page }) => {
      const providerName = generateProviderName('matrix-create');

      await test.step('Open Add Provider and select Matrix', async () => {
        await openAddProviderFormWithMatrix(page);
      });

      await test.step('Fill the generated fields', async () => {
        await page.getByTestId('provider-name').fill(providerName);
        await page.getByTestId('provider-setting-base_url').fill('https://example.com');
        await page.getByTestId('provider-setting-room_id').fill('!room:example.com');
        await page.getByTestId('provider-setting-access_token').fill('not-a-real-access-token');
      });

      await test.step('Save and verify the provider is created', async () => {
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              resp.url().includes(PROVIDERS_ENDPOINT) &&
              resp.request().method() === 'POST' &&
              resp.status() === 201
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
        const created = (await response.json()) as { settings?: Record<string, unknown>; stored_secrets?: string[] };
        expect(created.stored_secrets).toContain('access_token');
        expect(created.settings).not.toHaveProperty('access_token');
        await expect(page.getByRole('heading', { name: providerName, exact: true })).toBeVisible({ timeout: 10000 });
      });
    });
  });

  test('MQTT takes a broker address, and refuses a web address before saving', async ({ page, adminUser }) => {
    const providerName = generateProviderName('mqtt-create');
    let providerId = '';

    await test.step('Switch MQTT on and select it', async () => {
      await enableProviderType(page, adminUser.token, 'mqtt');
      await page.reload();
      await waitForLoadingComplete(page);
      await page.getByRole('button', { name: /add.*provider/i }).click();
      await page.getByTestId('provider-type').selectOption('mqtt');
    });

    await test.step('A web address is refused in the form', async () => {
      await page.getByTestId('provider-name').fill(providerName);
      await page.getByTestId('provider-setting-topic').fill('home/charon');
      await page.getByTestId('provider-setting-broker_url').fill('https://example.com');
      await page.getByTestId('provider-save-btn').click();
      await expect(page.getByTestId('provider-setting-broker_url-error')).toContainText('mqtts://');
    });

    await test.step('A secure broker address is saved', async () => {
      await page.getByTestId('provider-setting-broker_url').fill('mqtts://example.com');
      const [response] = await Promise.all([
        page.waitForResponse(
          (resp) => resp.url().includes(PROVIDERS_ENDPOINT) && resp.request().method() === 'POST' && resp.status() === 201
        ),
        page.getByTestId('provider-save-btn').click(),
      ]);
      providerId = ((await response.json()) as { id: string }).id;
      await expect(page.getByRole('heading', { name: providerName, exact: true })).toBeVisible({ timeout: 10000 });
    });

    await deleteProvider(page, adminUser.token, providerId);
  });

  test.describe('Stored secret stays hidden on edit', () => {
    let providerId = '';

    test.beforeEach(async ({ page, adminUser }) => {
      providerId = await createMatrixProvider(page, adminUser.token, generateProviderName('matrix-stored'));
      await page.reload();
      await waitForLoadingComplete(page);
    });

    test.afterEach(async ({ page, adminUser }) => {
      if (providerId) {
        await deleteProvider(page, adminUser.token, providerId);
        providerId = '';
      }
    });

    test('shows "Saved. Leave blank to keep it." instead of the stored access_token value', async ({ page }) => {
      await test.step('Open the edit form of the Matrix provider with a stored secret', async () => {
        await page.getByTestId(`provider-row-${providerId}`).getByRole('button', { name: 'Edit', exact: true }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
      });

      await test.step('The access_token field is empty and shows the stored-secret hint', async () => {
        const accessToken = page.getByTestId('provider-setting-access_token');
        await expect(accessToken).toHaveValue('');
        await expect(page.getByText('Saved. Leave blank to keep it.')).toBeVisible();
      });
    });

    test('keeps the stored secret value when the field is left blank on submit', async ({ page }) => {
      let updatePayload: Record<string, unknown> | null = null;

      await test.step('Open the edit form and change an unrelated field only', async () => {
        await page.route(`**${PROVIDERS_ENDPOINT}/${providerId}`, async (route, request) => {
          if (request.method() === 'PUT') {
            updatePayload = (await request.postDataJSON()) as Record<string, unknown>;
          }
          await route.continue();
        });

        await page.getByTestId(`provider-row-${providerId}`).getByRole('button', { name: 'Edit', exact: true }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        const nameInput = page.getByTestId('provider-name');
        await nameInput.clear();
        await nameInput.fill('Matrix Home v2');
      });

      await test.step('Save without touching access_token', async () => {
        await Promise.all([
          page.waitForResponse(
            (resp) =>
              resp.url().includes(`${PROVIDERS_ENDPOINT}/${providerId}`) &&
              resp.request().method() === 'PUT' &&
              resp.status() === 200
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
      });

      await test.step('The request omits access_token so the stored value is kept', async () => {
        expect(updatePayload).not.toBeNull();
        const settings = (updatePayload as Record<string, unknown>).settings as Record<string, unknown> | undefined;
        expect(settings === undefined || !('access_token' in settings)).toBe(true);
        expect((updatePayload as Record<string, unknown>).clear_settings).not.toContain('access_token');
      });
    });
  });

  test.describe('Changing the server asks for the token again', () => {
    let providerId = '';

    test.beforeEach(async ({ page, adminUser }) => {
      providerId = await createMatrixProvider(page, adminUser.token, generateProviderName('matrix-reenter'));
      await page.reload();
      await waitForLoadingComplete(page);
    });

    test.afterEach(async ({ page, adminUser }) => {
      if (providerId) {
        await deleteProvider(page, adminUser.token, providerId);
        providerId = '';
      }
    });

    test('changing the homeserver origin prompts that other stored secrets must be re-entered, and the server refuses a save that omits them', async ({ page }) => {
      await test.step('Open the edit form of the Matrix provider with a stored access_token', async () => {
        await page.getByTestId(`provider-row-${providerId}`).getByRole('button', { name: 'Edit', exact: true }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
      });

      await test.step('Change the homeserver address to a different origin', async () => {
        const homeserver = page.getByTestId('provider-setting-base_url');
        await homeserver.clear();
        await homeserver.fill('https://example.org');
        // Client-side hint only: the form does not know the saved secret's value, so it cannot validate
        // it client-side. The hint tells the admin it must be entered again.
        await expect(page.getByTestId('provider-setting-access_token-reenter-hint')).toBeVisible();
      });

      await test.step('Saving without re-entering access_token submits, and the server refuses it on that field', async () => {
        const [response] = await Promise.all([
          page.waitForResponse(
            (resp) =>
              resp.url().includes(`${PROVIDERS_ENDPOINT}/${providerId}`) &&
              resp.request().method() === 'PUT'
          ),
          page.getByTestId('provider-save-btn').click(),
        ]);
        expect(response.status()).toBe(400);
        expect(await response.json()).toMatchObject({
          code: 'PROVIDER_VALIDATION_FAILED',
          field: 'settings.access_token',
        });
        await expect(page.getByTestId('provider-setting-access_token')).toHaveAttribute('aria-invalid', 'true');
        await expect(page.getByTestId('provider-setting-access_token-error')).toHaveText(/enter.*again/i);
        await expect(page.getByTestId('toast-error')).toHaveCount(0);
      });
    });
  });

  test.describe('Server error lands on the field', () => {
    test('a settings.<key> server validation error focuses and marks the specific field, not a generic toast', async ({ page }) => {
      const serverMessage = 'Room ID must start with "!"';

      await test.step('Mock the create endpoint to return a field-level 400 for settings.room_id', async () => {
        await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
          if (request.method() === 'POST') {
            await route.fulfill({
              status: 400,
              contentType: 'application/json',
              body: JSON.stringify({
                error: serverMessage,
                code: 'PROVIDER_VALIDATION_FAILED',
                category: 'validation',
                field: 'settings.room_id',
                request_id: 'req-matrix-400',
              }),
            });
            return;
          }
          await route.continue();
        });
      });

      await test.step('Fill a Matrix form the client accepts and submit', async () => {
        await openAddProviderFormWithMatrix(page);
        await page.getByTestId('provider-name').fill(generateProviderName('matrix-server-400'));
        await page.getByTestId('provider-setting-base_url').fill('https://example.com');
        await page.getByTestId('provider-setting-room_id').fill('bad-room-id');
        await page.getByTestId('provider-setting-access_token').fill('not-a-real-access-token');
        await page.getByTestId('provider-save-btn').click();
      });

      await test.step('The error lands on the room_id field, focused, not a generic toast', async () => {
        const roomIdField = page.getByTestId('provider-setting-room_id');
        await expect(roomIdField).toHaveAttribute('aria-invalid', 'true');
        await expect(roomIdField).toBeFocused();
        await expect(page.getByTestId('provider-setting-room_id-error')).toHaveText(serverMessage);
        await expect(page.getByTestId('toast-error')).toHaveCount(0);
      });
    });
  });

  test.describe('Advanced section', () => {
    test('renders advanced fields inside a closed details element', async ({ page }) => {
      await test.step('Open Add Provider and select Matrix', async () => {
        await openAddProviderFormWithMatrix(page);
      });

      await test.step('The advanced details element is closed by default', async () => {
        const advanced = page.getByTestId('provider-matrix-advanced');
        await expect(advanced).toHaveJSProperty('open', false);
      });
    });

    test('auto-opens the advanced details element when a field inside it has a validation error', async ({ page }) => {
      await test.step('Mock a server error on an advanced setting (msg_type)', async () => {
        await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
          if (request.method() === 'POST') {
            await route.fulfill({
              status: 400,
              contentType: 'application/json',
              body: JSON.stringify({
                error: 'Message type is not recognized',
                code: 'PROVIDER_VALIDATION_FAILED',
                category: 'validation',
                field: 'settings.msg_type',
                request_id: 'req-matrix-advanced-400',
              }),
            });
            return;
          }
          await route.continue();
        });
      });

      await test.step('Submit a form with a bad advanced-section value while Advanced is still closed', async () => {
        await openAddProviderFormWithMatrix(page);
        const advanced = page.getByTestId('provider-matrix-advanced');
        await expect(advanced).toHaveJSProperty('open', false);
        await page.getByTestId('provider-name').fill(generateProviderName('matrix-advanced-error'));
        await page.getByTestId('provider-setting-base_url').fill('https://example.com');
        await page.getByTestId('provider-setting-room_id').fill('!room:example.com');
        await page.getByTestId('provider-setting-access_token').fill('not-a-real-access-token');
        await page.getByTestId('provider-save-btn').click();
      });

      await test.step('The Advanced details element opens itself to reveal the errored field', async () => {
        const advanced = page.getByTestId('provider-matrix-advanced');
        await expect(advanced).toHaveJSProperty('open', true);
        await expect(page.getByTestId('provider-setting-msg_type')).toHaveAttribute('aria-invalid', 'true');
      });
    });
  });
});
