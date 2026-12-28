/**
 * Certificate Settings E2E Tests (Settings > System)
 *
 * Pending until the settings ship: ACME email field (#2503), certificate authority
 * warnings (#2500) and the ZeroSSL free plan warning (#2530).
 *
 * The settings are global, so the tests run serially and put the saved email back.
 * A saved ACME email can be changed but not removed: an install that had none keeps
 * the last test address.
 */

import type { Page, Request } from '@playwright/test';
import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const EMAIL_KEY = 'caddy.acme_email';

const emailField = (page: Page) => page.getByRole('textbox', { name: 'ACME Email' });
const providerSelect = (page: Page) => page.getByRole('combobox', { name: 'SSL Provider' });
// The General Configuration card comes before the Application URL card, which has the same button.
const saveButton = (page: Page) => page.getByRole('button', { name: 'Save Settings' }).first();
const warning = (page: Page, text: RegExp) => page.getByRole('alert').filter({ hasText: text });

const zeroSslNeedsEmail = /ZeroSSL.*(needs|requires).*email/i;
const zeroSslFreePlan = /free.*(3|three) certificates.*wildcard/i;
const stagingUntrusted = /browsers.*(not|n't) trust/i;

async function selectProvider(page: Page, name: string): Promise<void> {
  await providerSelect(page).click();
  await page.getByRole('option', { name }).click();
}

async function readSettings(page: Page): Promise<Record<string, string>> {
  const response = await page.request.get('/api/v1/settings');
  expect(response.ok()).toBeTruthy();
  return response.json();
}

async function writeSetting(page: Page, key: string, value: string): Promise<void> {
  const response = await page.request.post('/api/v1/settings', {
    data: { key, value, category: 'caddy', type: 'string' },
  });
  expect(response.ok()).toBeTruthy();
}

/** Clicks Save and returns the single settings request it sends, with the response status. */
async function save(page: Page): Promise<{ request: Request; status: number }> {
  const responsePromise = page.waitForResponse(
    (response) =>
      response.url().endsWith('/api/v1/config') && response.request().method() === 'PATCH'
  );
  await saveButton(page).click();
  const response = await responsePromise;
  return { request: response.request(), status: response.status() };
}

async function openSystemSettings(page: Page): Promise<void> {
  await page.goto('/settings/system');
  await waitForLoadingComplete(page);
}

test.describe.fixme('Certificate settings', () => {
  test.describe.configure({ mode: 'serial' });

  let original: Record<string, string> = {};

  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    original = await readSettings(page);
    await openSystemSettings(page);
  });

  test.afterEach(async ({ page }) => {
    if (original[EMAIL_KEY]) {
      await writeSetting(page, EMAIL_KEY, original[EMAIL_KEY]);
    }
  });

  test('should show the ACME email field under SSL Provider', async ({ page }) => {
    await expect(emailField(page)).toBeVisible();
    await expect(page.getByRole('main')).toMatchAriaSnapshot(`
      - combobox "SSL Provider"
      - textbox "ACME Email"
      - combobox "Domain Link Behavior"
    `);
  });

  test('should set and then change the ACME email, keeping it after a reload', async ({ page }) => {
    for (const address of ['certs-first@charon-e2e.net', 'certs-second@charon-e2e.net']) {
      await test.step(`Save ${address}`, async () => {
        await emailField(page).fill(address);
        const { request, status } = await save(page);
        expect(status).toBe(200);
        // Only the changed field is sent.
        expect(request.postDataJSON()).toEqual({ caddy: { acme_email: address } });
      });

      await test.step('Value survives a reload', async () => {
        await openSystemSettings(page);
        await expect(emailField(page)).toHaveValue(address);
      });
    }
  });

  test('should refuse to clear a saved ACME email', async ({ page }) => {
    const address = 'certs-kept@charon-e2e.net';
    await writeSetting(page, EMAIL_KEY, address);
    await openSystemSettings(page);

    await test.step('Clear the field and save', async () => {
      await emailField(page).clear();
      const { status } = await save(page);
      expect(status).toBe(400);
    });

    await test.step('The reason is shown and the address is kept', async () => {
      await expect(page.getByText(/changed.*not (be )?removed/i).last()).toBeVisible();
      await openSystemSettings(page);
      await expect(emailField(page)).toHaveValue(address);
    });
  });

  test('should refuse an invalid ACME email', async ({ page }) => {
    const address = 'certs-valid@charon-e2e.net';
    await writeSetting(page, EMAIL_KEY, address);
    await openSystemSettings(page);

    await test.step('Save an address with braces', async () => {
      // Passes the browser's own email check, so the server has to refuse it.
      await emailField(page).fill('certs{x}@charon-e2e.net');
      const { status } = await save(page);
      expect(status).toBe(400);
    });

    await test.step('The error is shown and the old address is kept', async () => {
      await expect(page.getByText(/(invalid|valid).*email|email.*(invalid|valid)/i).last()).toBeVisible();
      await openSystemSettings(page);
      await expect(emailField(page)).toHaveValue(address);
    });
  });

  test('should warn that ZeroSSL needs an ACME email when none is set', async ({ page }) => {
    // A saved address cannot be removed, so the empty state is served to the page instead.
    await page.route('**/api/v1/settings', async (route) => {
      if (route.request().method() !== 'GET') {
        await route.fallback();
        return;
      }
      const response = await route.fetch();
      const settings = await response.json();
      await route.fulfill({ response, json: { ...settings, [EMAIL_KEY]: '' } });
    });
    await openSystemSettings(page);

    await selectProvider(page, 'ZeroSSL');
    await expect(warning(page, zeroSslNeedsEmail)).toBeVisible();

    await test.step('Typing an address removes the warning', async () => {
      await emailField(page).fill('certs@charon-e2e.net');
      await expect(warning(page, zeroSslNeedsEmail)).toBeHidden();
    });
  });

  test('should warn about the ZeroSSL free plan limits only for ZeroSSL', async ({ page }) => {
    await selectProvider(page, 'ZeroSSL');
    await expect(warning(page, zeroSslFreePlan)).toBeVisible();

    await selectProvider(page, "Let's Encrypt (Prod)");
    await expect(warning(page, zeroSslFreePlan)).toBeHidden();
  });

  test('should warn that staging certificates are not trusted', async ({ page }) => {
    await selectProvider(page, "Let's Encrypt (Staging)");
    await expect(warning(page, stagingUntrusted)).toBeVisible();

    await selectProvider(page, "Let's Encrypt (Prod)");
    await expect(warning(page, stagingUntrusted)).toBeHidden();
  });
});
