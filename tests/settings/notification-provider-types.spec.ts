/**
 * Notification Provider Types E2E Tests
 *
 * Covers the admin-only "provider types" screen at
 * `/settings/notifications/provider-types`. The screen lets an admin search
 * provider types, see how many saved providers each has, and switch a type
 * on or off. Switching off a type with saved providers asks for
 * confirmation: the providers are kept and resume sending once the type is
 * switched back on. The screen is reached from a "Manage provider types"
 * link on the main Notifications page and is guarded by
 * `RequireRole allowed={['admin']}` (`frontend/src/components/RequireRole.tsx`).
 *
 * Covers:
 *  - Search box filters by name, type or category, with an accessible
 *    result count and an empty state.
 *  - Switching a type on makes it appear in the "Add provider" type list
 *    on the Notifications page.
 *  - Switching off a type with saved providers shows a confirmation
 *    dialog; cancelling leaves it on.
 *  - A non-admin cannot reach the screen.
 */

import type { Page } from '@playwright/test';

import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { clickSwitch } from '../utils/ui-helpers';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const PROVIDER_TYPES_PATH = '/settings/notifications/provider-types';
const PROVIDER_TYPES_ENDPOINT = '/api/v1/notifications/provider-types';
const PROVIDERS_ENDPOINT = '/api/v1/notifications/providers';

function generateProviderName(prefix: string): string {
  return `${prefix}-${Date.now()}`;
}

/** Switches a provider type on or off directly through the API, so a test controls its own starting state. */
async function setProviderTypeEnabled(page: Page, token: string, type: string, enabled: boolean): Promise<void> {
  const response = await page.request.put(`${PROVIDER_TYPES_ENDPOINT}/${type}`, {
    headers: { Authorization: `Bearer ${token}` },
    data: { enabled },
  });
  expect(response.ok()).toBeTruthy();
}

/** Creates a saved Gotify provider through the API, so a test has a real saved provider to switch off. */
async function createGotifyProvider(page: Page, token: string, name: string): Promise<string> {
  const response = await page.request.post(PROVIDERS_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
    data: {
      name,
      type: 'gotify',
      enabled: true,
      settings: { base_url: 'https://example.com/hooks/charon', token: 'fixture-gotify-token' },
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

async function gotoProviderTypes(page: Page): Promise<void> {
  await page.goto(PROVIDER_TYPES_PATH);
  await waitForLoadingComplete(page);
}

test.describe('Notification Provider Types screen', () => {
  test.describe.configure({ mode: 'serial' });

  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
  });

  test.describe('Search', () => {
    test.beforeEach(async ({ page }) => {
      await gotoProviderTypes(page);
    });

    test('filters the provider type list by name, type or category and reports an accessible result count', async ({ page }) => {
      await test.step('Verify the full list and an accessible count are shown initially', async () => {
        await expect(page.getByRole('list', { name: /provider types/i })).toBeVisible();
        await expect(page.getByRole('status').filter({ hasText: /\d+ (type|types)/i })).toBeVisible();
      });

      await test.step('Search by display name', async () => {
        await page.getByRole('searchbox', { name: /search provider types/i }).fill('matrix');
        await expect(page.getByRole('listitem').filter({ hasText: 'Matrix' })).toHaveCount(1);
        await expect(page.getByRole('status')).toHaveText(/1 type/i);
      });

      await test.step('Search by raw type key', async () => {
        await page.getByRole('searchbox', { name: /search provider types/i }).fill('notifiarr');
        await expect(page.getByRole('listitem').filter({ hasText: 'Notifiarr' })).toHaveCount(1);
      });

      await test.step('Search by category', async () => {
        await page.getByRole('searchbox', { name: /search provider types/i }).fill('chat');
        const count = await page.getByRole('listitem').count();
        expect(count).toBeGreaterThan(1);
      });
    });

    test('shows an empty state when no provider type matches the search', async ({ page }) => {
      await test.step('Search for a term that matches nothing', async () => {
        await page.getByRole('searchbox', { name: /search provider types/i }).fill('not-a-real-provider-xyz');
      });

      await test.step('Verify the empty state replaces the list', async () => {
        await expect(page.getByRole('list', { name: /provider types/i })).toHaveCount(0);
        await expect(page.getByText(/no provider types match/i)).toBeVisible();
        await expect(page.getByRole('status')).toHaveText(/0 types/i);
      });
    });
  });

  test.describe('Switching a type on', () => {
    test.beforeEach(async ({ page, adminUser }) => {
      // Matrix defaults to off, but set it explicitly so the test does not depend on that default
      // never having been changed by another test run against the same server.
      // Notifiarr, not Matrix, so this test never contends with notification-generated-form.spec.ts over
      // Matrix's switch: that spec relies on Matrix staying enabled throughout its own run.
      await setProviderTypeEnabled(page, adminUser.token, 'notifiarr', false);
      await gotoProviderTypes(page);
    });

    test('switching a type on makes it appear in the Add provider type list on the Notifications page', async ({ page }) => {
      const notifiarrRow = page.getByTestId('provider-type-row-notifiarr');

      await test.step('Notifiarr starts switched off (§3.6.1 D4: a new type arrives off)', async () => {
        await expect(notifiarrRow.getByRole('switch', { name: 'Notifiarr' })).not.toBeChecked();
      });

      await test.step('Switch Notifiarr on', async () => {
        const putResponse = page.waitForResponse(
          (resp) =>
            resp.url().includes(`${PROVIDER_TYPES_ENDPOINT}/notifiarr`) &&
            resp.request().method() === 'PUT' &&
            resp.status() === 200
        );
        await clickSwitch(notifiarrRow.getByRole('switch', { name: 'Notifiarr' }));
        await putResponse;
        await expect(notifiarrRow.getByRole('switch', { name: 'Notifiarr' })).toBeChecked();
      });

      await test.step('Notifiarr now appears in the Add provider type list', async () => {
        await page.goto('/settings/notifications');
        await waitForLoadingComplete(page);
        await page.getByRole('button', { name: /add.*provider/i }).click();
        await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
        await expect(page.getByTestId('provider-type').getByRole('option', { name: 'Notifiarr', exact: true })).toHaveCount(1);
      });
    });
  });

  test.describe('Switching a type off with confirmation', () => {
    let gotifyId = '';

    test.beforeEach(async ({ page, adminUser }) => {
      await setProviderTypeEnabled(page, adminUser.token, 'gotify', true);
      gotifyId = await createGotifyProvider(page, adminUser.token, generateProviderName('provider-types-gotify'));
      await gotoProviderTypes(page);
    });

    test.afterEach(async ({ page, adminUser }) => {
      if (gotifyId) {
        await deleteProvider(page, adminUser.token, gotifyId);
        gotifyId = '';
      }
    });

    test('switching off a type with saved providers asks for confirmation naming the saved count', async ({ page }) => {
      const gotifyRow = page.getByTestId('provider-type-row-gotify');

      await test.step('Gotify has saved providers and starts switched on', async () => {
        await expect(gotifyRow.getByText(/\d+ saved provider/i)).toBeVisible();
        await expect(gotifyRow.getByRole('switch', { name: 'Gotify' })).toBeChecked();
      });

      await test.step('Switching off shows a confirmation dialog naming the saved count', async () => {
        await clickSwitch(gotifyRow.getByRole('switch', { name: 'Gotify' }));
        const dialog = page.getByRole('dialog', { name: /switch off/i });
        await expect(dialog).toBeVisible();
        await expect(dialog).toContainText(/saved providers? will stop sending/i);
        await expect(dialog).toContainText(/kept and can send again when you switch this back on/i);
      });

      await test.step('Confirming switches the type off', async () => {
        const putResponse = page.waitForResponse(
          (resp) =>
            resp.url().includes(`${PROVIDER_TYPES_ENDPOINT}/gotify`) &&
            resp.request().method() === 'PUT' &&
            resp.status() === 200
        );
        await page.getByRole('dialog').getByRole('button', { name: /switch off/i }).click();
        await putResponse;
        await expect(gotifyRow.getByRole('switch', { name: 'Gotify' })).not.toBeChecked();
      });
    });

    test('cancelling the confirmation leaves the type switched on', async ({ page }) => {
      const gotifyRow = page.getByTestId('provider-type-row-gotify');

      let putCalled = false;
      await page.route(`**${PROVIDER_TYPES_ENDPOINT}/gotify`, async (route, request) => {
        if (request.method() === 'PUT') {
          putCalled = true;
        }
        await route.continue();
      });

      await test.step('Start switching Gotify off and then cancel', async () => {
        await clickSwitch(gotifyRow.getByRole('switch', { name: 'Gotify' }));
        const dialog = page.getByRole('dialog', { name: /switch off/i });
        await expect(dialog).toBeVisible();
        await dialog.getByRole('button', { name: /cancel/i }).click();
      });

      await test.step('The type remains switched on, with no request sent', async () => {
        await expect(gotifyRow.getByRole('switch', { name: 'Gotify' })).toBeChecked();
        expect(putCalled).toBeFalsy();
      });
    });
  });

  test.describe('Access control', () => {
    test('a non-admin user cannot reach the provider types screen', async ({ page, regularUser }) => {
      await test.step('Sign in as a non-admin user and navigate directly to the screen', async () => {
        await loginUser(page, regularUser);
        await waitForLoadingComplete(page);
        await page.goto(PROVIDER_TYPES_PATH);
      });

      await test.step('The RequireRole guard redirects away rather than rendering the screen', async () => {
        await expect(page).not.toHaveURL(new RegExp(PROVIDER_TYPES_PATH.replace(/\//g, '\\/')));
        await expect(page.getByRole('heading', { name: /provider types/i })).toHaveCount(0);
      });
    });
  });
});
