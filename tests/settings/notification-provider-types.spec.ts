/**
 * Notification Provider Types E2E Tests
 *
 * Commit 1 of the "Notification Providers Drawn From Hermes Descriptions"
 * feature (GitHub #2439). These specs describe the
 * new admin-only "provider types" screen at
 * `/settings/notifications/provider-types`, which does not exist yet — it is
 * built across commits 5-7 of the PR. Every test here is `test.fixme` until
 * commit 8 un-skips it.
 *
 * The screen lets an admin search provider types, see how many saved
 * providers each has, and switch a type on or off. Switching off a type
 * with saved providers asks for confirmation: the providers
 * are kept and resume sending once the type is switched back on. The
 * screen itself is reached from a "Manage provider types" button on the
 * main Notifications page and is guarded by `RequireRole allowed={['admin']}`
 * (`frontend/src/components/RequireRole.tsx`).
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

import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const PROVIDER_TYPES_PATH = '/settings/notifications/provider-types';
const PROVIDER_TYPES_ENDPOINT = '/api/v1/notifications/provider-types';

const FIXME_DETAILS = {
  annotation: {
    type: 'fixme',
    description:
      'Depends on the generated-provider-forms feature (PR for #2439, commit 8 of the described-notification-providers plan)',
  },
};

test.describe('Notification Provider Types screen', () => {
  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    await page.goto(PROVIDER_TYPES_PATH);
    await waitForLoadingComplete(page);
  });

  test.describe('Search', () => {
    test.fixme(
      'filters the provider type list by name, type or category and reports an accessible result count',
      FIXME_DETAILS,
      async ({ page }) => {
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
      }
    );

    test.fixme(
      'shows an empty state when no provider type matches the search',
      FIXME_DETAILS,
      async ({ page }) => {
        await test.step('Search for a term that matches nothing', async () => {
          await page.getByRole('searchbox', { name: /search provider types/i }).fill('not-a-real-provider-xyz');
        });

        await test.step('Verify the empty state replaces the list', async () => {
          await expect(page.getByRole('list', { name: /provider types/i })).toHaveCount(0);
          await expect(page.getByText(/no provider types match/i)).toBeVisible();
          await expect(page.getByRole('status')).toHaveText(/0 types/i);
        });
      }
    );
  });

  test.describe('Switching a type on', () => {
    test.fixme(
      'switching a type on makes it appear in the Add provider type list on the Notifications page',
      FIXME_DETAILS,
      async ({ page }) => {
        const matrixRow = page.getByTestId('provider-type-row-matrix');

        await test.step('Matrix starts switched off (§3.6.1 D4: a new type arrives off)', async () => {
          await expect(matrixRow.getByRole('switch', { name: 'Matrix' })).not.toBeChecked();
        });

        await test.step('Switch Matrix on', async () => {
          const putResponse = page.waitForResponse(
            (resp) =>
              resp.url().includes(`${PROVIDER_TYPES_ENDPOINT}/matrix`) &&
              resp.request().method() === 'PUT' &&
              resp.status() === 200
          );
          await matrixRow.getByRole('switch', { name: 'Matrix' }).click();
          await putResponse;
          await expect(matrixRow.getByRole('switch', { name: 'Matrix' })).toBeChecked();
        });

        await test.step('Matrix now appears in the Add provider type list', async () => {
          await page.goto('/settings/notifications');
          await waitForLoadingComplete(page);
          await page.getByRole('button', { name: /add.*provider/i }).click();
          await expect(page.getByTestId('provider-name')).toBeVisible({ timeout: 5000 });
          await expect(page.getByTestId('provider-type').getByRole('option', { name: 'Matrix', exact: true })).toHaveCount(1);
        });
      }
    );
  });

  test.describe('Switching a type off with confirmation', () => {
    test.fixme(
      'switching off a type with saved providers asks for confirmation naming the saved count',
      FIXME_DETAILS,
      async ({ page }) => {
        const gotifyRow = page.getByTestId('provider-type-row-gotify');

        await test.step('Gotify has saved providers and starts switched on', async () => {
          await expect(gotifyRow.getByText(/\d+ saved provider/i)).toBeVisible();
          await expect(gotifyRow.getByRole('switch', { name: 'Gotify' })).toBeChecked();
        });

        await test.step('Switching off shows a confirmation dialog naming the saved count', async () => {
          await gotifyRow.getByRole('switch', { name: 'Gotify' }).click();
          const dialog = page.getByRole('dialog', { name: /switch off/i });
          await expect(dialog).toBeVisible();
          await expect(dialog).toContainText(/saved providers will stop sending/i);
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
      }
    );

    test.fixme(
      'cancelling the confirmation leaves the type switched on',
      FIXME_DETAILS,
      async ({ page }) => {
        const gotifyRow = page.getByTestId('provider-type-row-gotify');

        await test.step('Start switching Gotify off and then cancel', async () => {
          await gotifyRow.getByRole('switch', { name: 'Gotify' }).click();
          const dialog = page.getByRole('dialog', { name: /switch off/i });
          await expect(dialog).toBeVisible();
          await dialog.getByRole('button', { name: /cancel/i }).click();
        });

        await test.step('The type remains switched on, with no request sent', async () => {
          let putCalled = false;
          await page.route(`**${PROVIDER_TYPES_ENDPOINT}/gotify`, async (route, request) => {
            if (request.method() === 'PUT') {
              putCalled = true;
            }
            await route.continue();
          });
          await expect(gotifyRow.getByRole('switch', { name: 'Gotify' })).toBeChecked();
          expect(putCalled).toBeFalsy();
        });
      }
    );
  });

  test.describe('Access control', () => {
    test.fixme(
      'a non-admin user cannot reach the provider types screen',
      FIXME_DETAILS,
      async ({ page, regularUser }) => {
        await test.step('Sign in as a non-admin user and navigate directly to the screen', async () => {
          await loginUser(page, regularUser);
          await waitForLoadingComplete(page);
          await page.goto(PROVIDER_TYPES_PATH);
        });

        await test.step('The RequireRole guard redirects away rather than rendering the screen', async () => {
          await expect(page).not.toHaveURL(new RegExp(PROVIDER_TYPES_PATH.replace(/\//g, '\\/')));
          await expect(page.getByRole('heading', { name: /provider types/i })).toHaveCount(0);
        });
      }
    );
  });
});
