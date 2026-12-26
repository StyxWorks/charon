/**
 * Notification Generated Provider Form E2E Tests
 *
 * Commit 1 of the "Notification Providers Drawn From Hermes Descriptions"
 * feature (GitHub #2439). These specs describe the
 * settings form that will be generated from a provider type's Hermes
 * description, once `GeneratedProviderFields` and the rest of commits 2-7
 * land. None of this exists yet. Every test here is `test.fixme` until
 * commit 8 un-skips it.
 *
 * Fields are named `settings.<key>` with test id `provider-setting-<key>`.
 * Matrix is used as the example generated type throughout,
 * because it is new and has a required `secret` setting
 * (`access_token`) with no dedicated screen.
 *
 * Covers:
 *  - Selecting "matrix" renders fields generated from its description,
 *    including a password-style `access_token` field, and the provider
 *    can be created.
 *  - Editing a provider with a saved secret shows "Saved. Leave blank to
 *    keep it." instead of the value, and leaving it blank keeps the
 *    stored value.
 *  - Changing an address setting's origin prompts that other stored
 *    secrets must be re-entered.
 *  - A server error with `field: "settings.<key>"` is mapped onto that
 *    specific field and focuses it, rather than a generic toast.
 *  - Fields marked `advanced` render inside a closed `<details>` that
 *    auto-opens when a field inside it has a validation error.
 */

import type { Page } from '@playwright/test';

import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const PROVIDERS_ENDPOINT = '/api/v1/notifications/providers';

const FIXME_DETAILS = {
  annotation: {
    type: 'fixme',
    description:
      'Depends on the generated-provider-forms feature (PR for #2439, commit 8 of the described-notification-providers plan)',
  },
};

function generateProviderName(prefix: string): string {
  return `${prefix}-${Date.now()}`;
}

/** Opens Add Provider and selects the Matrix type, once Matrix is offered as a generated type. */
async function openAddProviderFormWithMatrix(page: Page): Promise<void> {
  await page.getByRole('button', { name: /add.*provider/i }).click();
  await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
  await page.getByTestId('provider-type').selectOption('matrix');
}

test.describe('Generated notification provider form', () => {
  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    await page.goto('/settings/notifications');
    await waitForLoadingComplete(page);
  });

  test.describe('Add Matrix', () => {
    test.fixme(
      'renders fields generated from the matrix description, with access_token as a secret field',
      FIXME_DETAILS,
      async ({ page }) => {
        await test.step('Open Add Provider and select Matrix', async () => {
          await openAddProviderFormWithMatrix(page);
        });

        await test.step('Generated fields for homeserver and room appear', async () => {
          await expect(page.getByTestId('provider-setting-homeserver_url')).toBeVisible();
          await expect(page.getByTestId('provider-setting-room_id')).toBeVisible();
        });

        await test.step('access_token is Secret, so it renders as a password-style input', async () => {
          const accessToken = page.getByTestId('provider-setting-access_token');
          await expect(accessToken).toHaveAttribute('type', 'password');
          await expect(accessToken).toHaveValue('');
        });
      }
    );

    test.fixme(
      'creates a Matrix provider from the generated form',
      FIXME_DETAILS,
      async ({ page }) => {
        const providerName = generateProviderName('matrix-create');

        await test.step('Open Add Provider and select Matrix', async () => {
          await openAddProviderFormWithMatrix(page);
        });

        await test.step('Fill the generated fields', async () => {
          await page.getByTestId('provider-name').fill(providerName);
          await page.getByTestId('provider-setting-homeserver_url').fill('https://matrix.example.com');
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
      }
    );
  });

  test.describe('Stored secret stays hidden on edit', () => {
    test.fixme(
      'shows "Saved. Leave blank to keep it." instead of the stored access_token value',
      FIXME_DETAILS,
      async ({ page }) => {
        await test.step('Open the edit form of a Matrix provider with a stored secret', async () => {
          await page.getByTestId('provider-row-matrix-provider-1').getByRole('button', { name: 'Edit', exact: true }).click();
          await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        });

        await test.step('The access_token field is empty and shows the stored-secret hint', async () => {
          const accessToken = page.getByTestId('provider-setting-access_token');
          await expect(accessToken).toHaveValue('');
          await expect(page.getByText('Saved. Leave blank to keep it.')).toBeVisible();
        });
      }
    );

    test.fixme(
      'keeps the stored secret value when the field is left blank on submit',
      FIXME_DETAILS,
      async ({ page }) => {
        let updatePayload: Record<string, unknown> | null = null;

        await test.step('Open the edit form and change an unrelated field only', async () => {
          await page.route(`**${PROVIDERS_ENDPOINT}/matrix-provider-1`, async (route, request) => {
            if (request.method() === 'PUT') {
              updatePayload = (await request.postDataJSON()) as Record<string, unknown>;
            }
            await route.continue();
          });

          await page.getByTestId('provider-row-matrix-provider-1').getByRole('button', { name: 'Edit', exact: true }).click();
          await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
          const nameInput = page.getByTestId('provider-name');
          await nameInput.clear();
          await nameInput.fill('Matrix Home v2');
        });

        await test.step('Save without touching access_token', async () => {
          await Promise.all([
            page.waitForResponse(
              (resp) =>
                resp.url().includes(`${PROVIDERS_ENDPOINT}/matrix-provider-1`) &&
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
      }
    );
  });

  test.describe('Changing the server asks for the token again', () => {
    test.fixme(
      'changing the homeserver origin prompts that other stored secrets must be re-entered',
      FIXME_DETAILS,
      async ({ page }) => {
        await test.step('Open the edit form of a Matrix provider with a stored access_token', async () => {
          await page.getByTestId('provider-row-matrix-provider-1').getByRole('button', { name: 'Edit', exact: true }).click();
          await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        });

        await test.step('Change the homeserver URL to a different origin', async () => {
          const homeserver = page.getByTestId('provider-setting-homeserver_url');
          await homeserver.clear();
          await homeserver.fill('https://matrix.other-example.com');
          // Client-side hint, per §3.6.2: changing the address setting's origin from the
          // stored non-secret value means other secrets must be entered again.
          await expect(page.getByTestId('provider-setting-access_token-reenter-hint')).toBeVisible();
        });

        await test.step('Saving without re-entering access_token is refused inline', async () => {
          await page.getByTestId('provider-save-btn').click();
          await expect(page.getByTestId('provider-setting-access_token')).toHaveAttribute('aria-invalid', 'true');
          await expect(page.getByTestId('provider-setting-access_token-error')).toHaveText(/enter.*again/i);
        });
      }
    );
  });

  test.describe('Server error lands on the field', () => {
    test.fixme(
      'a settings.<key> server validation error focuses and marks the specific field, not a generic toast',
      FIXME_DETAILS,
      async ({ page }) => {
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
          await page.getByTestId('provider-setting-homeserver_url').fill('https://matrix.example.com');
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
      }
    );
  });

  test.describe('Advanced section', () => {
    test.fixme(
      'renders advanced fields inside a closed details element',
      FIXME_DETAILS,
      async ({ page }) => {
        await test.step('Open Add Provider and select Matrix', async () => {
          await openAddProviderFormWithMatrix(page);
        });

        await test.step('The advanced details element is closed by default', async () => {
          const advanced = page.getByTestId('provider-matrix-advanced');
          await expect(advanced).toHaveJSProperty('open', false);
        });
      }
    );

    test.fixme(
      'auto-opens the advanced details element when a field inside it has a validation error',
      FIXME_DETAILS,
      async ({ page }) => {
        await test.step('Mock a server error on an advanced setting', async () => {
          await page.route(`**${PROVIDERS_ENDPOINT}`, async (route, request) => {
            if (request.method() === 'POST') {
              await route.fulfill({
                status: 400,
                contentType: 'application/json',
                body: JSON.stringify({
                  error: 'Base URL must use https',
                  code: 'PROVIDER_VALIDATION_FAILED',
                  category: 'validation',
                  field: 'settings.proxy_base_url',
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
          await page.getByTestId('provider-setting-homeserver_url').fill('https://matrix.example.com');
          await page.getByTestId('provider-setting-room_id').fill('!room:example.com');
          await page.getByTestId('provider-setting-access_token').fill('not-a-real-access-token');
          await page.getByTestId('provider-save-btn').click();
        });

        await test.step('The Advanced details element opens itself to reveal the errored field', async () => {
          const advanced = page.getByTestId('provider-matrix-advanced');
          await expect(advanced).toHaveJSProperty('open', true);
          await expect(page.getByTestId('provider-setting-proxy_base_url')).toHaveAttribute('aria-invalid', 'true');
        });
      }
    );
  });
});
