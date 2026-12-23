/**
 * Notifications: Private Network Servers E2E Tests
 *
 * Covers the admin "Allow notification servers on my private network" setting:
 * - Default state, admin toggle, read-only card for non-admins
 * - Gotify, ntfy, webhook and Pinglet reaching a private destination over HTTP once on
 * - Public-service types (Discord, Slack, Telegram, Pushover) unaffected by the setting
 * - The "private and off" test-send diagnosis and the Pinglet save message
 * - Refusals that stay in force whatever the setting (link-local metadata addresses)
 * - Admin-only write, generic settings refusal and the audit entry on change
 *
 * Private destinations use the upstream-main compose service, a Docker-bridge address in the
 * RFC 1918 range, so no extra container is needed.
 */

import type { APIRequestContext, Page } from '@playwright/test';

import { test, expect, loginUser, TEST_PASSWORD } from '../fixtures/auth-fixtures';
import { getAuthTokenFromPage, suppressChangelogModal } from '../utils/api-helpers';
import { waitForLoadingComplete } from '../utils/wait-helpers';

const NETWORK_SETTINGS_ENDPOINT = '/api/v1/notifications/settings/network';
const PROVIDERS_ENDPOINT = '/api/v1/notifications/providers';
const PROVIDERS_TEST_ENDPOINT = '/api/v1/notifications/providers/test';
const GENERIC_SETTINGS_ENDPOINT = '/api/v1/settings';
const AUDIT_LOGS_ENDPOINT = '/api/v1/audit-logs';
const AUDIT_ACTION = 'notifications_private_destinations';

const SWITCH_NAME = 'Allow notification servers on my private network';
const PRIVATE_DISABLED_MESSAGE =
  'This server is on a private network. An admin can turn on "Allow notification servers on my private network" on the Notifications page.';
const PRIVATE_UPSTREAM = 'http://upstream-main:8080';
const TEST_NAME_PREFIX = 'private-net-e2e';
const VALID_PINGLET_KEY = 'pinglet_0123456789abcdef';

type ProviderRecord = { id: string | number; name: string };

function uniqueName(suffix: string): string {
  return `${TEST_NAME_PREFIX}-${suffix}-${Date.now()}`;
}

async function setPrivateDestinations(request: APIRequestContext, token: string, allow: boolean): Promise<void> {
  const response = await request.put(NETWORK_SETTINGS_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
    data: { allow_private_destinations: allow },
  });
  expect(response.status()).toBe(200);
}

async function createProviderViaApi(
  request: APIRequestContext,
  token: string,
  data: Record<string, unknown>
): Promise<string> {
  const response = await request.post(PROVIDERS_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
    data: {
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
      ...data,
    },
  });
  expect(response.status()).toBe(201);
  const created = (await response.json()) as ProviderRecord;
  return String(created.id);
}

async function sendTestViaApi(
  request: APIRequestContext,
  token: string,
  data: Record<string, unknown>
): Promise<{ status: number; body: { code?: string; error?: string } }> {
  const response = await request.post(PROVIDERS_TEST_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
    data,
  });
  return {
    status: response.status(),
    body: (await response.json()) as { code?: string; error?: string },
  };
}

// The row "Send Test" button reports its result through window.alert, so the assertion
// has to capture the dialog rather than look for DOM text.
async function clickRowSendTest(page: Page, providerId: string): Promise<string> {
  const dialogShown = page.waitForEvent('dialog');
  await page.getByTestId(`provider-row-${providerId}`).getByRole('button', { name: /send test/i }).click();
  const dialog = await dialogShown;
  const message = dialog.message();
  await dialog.dismiss();
  return message;
}

// The API refuses a credential in a test-send body (TOKEN_WRITE_ONLY). A test send resolves a
// saved provider's credentials by id, so the payload keeps every non-secret field and drops tokens.
function sendPayloadFor(
  name: string,
  type: string,
  data: Record<string, unknown>,
  providerId?: string
): Record<string, unknown> {
  const nonSecret = Object.fromEntries(Object.entries(data).filter(([key]) => key !== 'token'));
  return { ...(providerId ? { id: providerId } : {}), name, type, ...nonSecret };
}

async function deleteTestProviders(request: APIRequestContext, token: string): Promise<void> {
  const listResponse = await request.get(PROVIDERS_ENDPOINT, {
    headers: { Authorization: `Bearer ${token}` },
  });
  if (!listResponse.ok()) {
    return;
  }
  const providers = (await listResponse.json()) as ProviderRecord[];
  await Promise.all(
    providers
      .filter((provider) => provider.name.startsWith(TEST_NAME_PREFIX))
      .map((provider) =>
        request.delete(`${PROVIDERS_ENDPOINT}/${provider.id}`, {
          headers: { Authorization: `Bearer ${token}` },
        })
      )
  );
}

test.describe('Notifications - Private Network Servers', () => {
  // The setting is global and the tests toggle it, so they must not run in parallel.
  test.describe.configure({ mode: 'serial' });

  let adminToken = '';

  test.beforeEach(async ({ page, adminUser }) => {
    await loginUser(page, adminUser);
    await waitForLoadingComplete(page);
    adminToken = await getAuthTokenFromPage(page);
    await setPrivateDestinations(page.request, adminToken, false);
    await page.goto('/settings/notifications');
    await waitForLoadingComplete(page);
  });

  test.afterEach(async ({ page }) => {
    await setPrivateDestinations(page.request, adminToken, false);
    await deleteTestProviders(page.request, adminToken);
  });

  test.describe('Card and default state', () => {
    test('admin sees the Private network servers card with the switch off by default', async ({ page }) => {
      await test.step('Card is rendered after the provider list', async () => {
        const card = page.getByTestId('private-network-card');
        await expect(card).toBeVisible();
        await expect(card).toMatchAriaSnapshot(`
          - heading "Private network servers" [level=3]
          - switch "${SWITCH_NAME}"
        `);
      });

      await test.step('Switch is enabled and off', async () => {
        const toggle = page.getByRole('switch', { name: SWITCH_NAME });
        await expect(toggle).toBeEnabled();
        await expect(toggle).not.toBeChecked();
      });

      await test.step('API reports the default as off', async () => {
        const response = await page.request.get(NETWORK_SETTINGS_ENDPOINT, {
          headers: { Authorization: `Bearer ${adminToken}` },
        });
        expect(response.status()).toBe(200);
        await expect(response.json()).resolves.toEqual({ allow_private_destinations: false });
      });
    });

    test('admin turns the setting on and it persists across a reload', async ({ page }) => {
      const toggle = page.getByRole('switch', { name: SWITCH_NAME });

      await test.step('Turn the switch on', async () => {
        // The input is visually hidden behind its wrapping <label>, which is what a user clicks.
        await toggle.locator('xpath=..').click();
        await expect(toggle).toBeChecked();
      });

      await test.step('Value persists after reload', async () => {
        await page.reload();
        await waitForLoadingComplete(page);
        await expect(page.getByRole('switch', { name: SWITCH_NAME })).toBeChecked();
      });

      await test.step('GET reports the stored value', async () => {
        const response = await page.request.get(NETWORK_SETTINGS_ENDPOINT, {
          headers: { Authorization: `Bearer ${adminToken}` },
        });
        await expect(response.json()).resolves.toEqual({ allow_private_destinations: true });
      });
    });

    test('non-admin sees the card read-only with the current value and an explanation', async ({ page, regularUser }) => {
      await test.step('Set the value as admin first', async () => {
        await setPrivateDestinations(page.request, adminToken, true);
      });

      await test.step('Log in as a non-admin and open the Notifications page', async () => {
        // regularUser keeps the "What's New" modal eligible; dismiss it or it blocks the page.
        await suppressChangelogModal(page, regularUser.email, TEST_PASSWORD);
        await loginUser(page, regularUser);
        await waitForLoadingComplete(page);
        await page.goto('/settings/notifications');
        await waitForLoadingComplete(page);
      });

      await test.step('Card shows the current value but cannot be changed', async () => {
        const card = page.getByTestId('private-network-card');
        await expect(card).toBeVisible();
        const toggle = page.getByRole('switch', { name: SWITCH_NAME });
        await expect(toggle).toBeChecked();
        await expect(toggle).toBeDisabled();
        await expect(card.getByText('Only an admin can change this.')).toBeVisible();
      });
    });
  });

  test.describe('Admin-only write and generic refusal', () => {
    test('non-admin PUT is refused with 403 and the value is unchanged', async ({ page, regularUser }) => {
      await test.step('Non-admin attempts the change', async () => {
        const response = await page.request.put(NETWORK_SETTINGS_ENDPOINT, {
          headers: { Authorization: `Bearer ${regularUser.token}` },
          data: { allow_private_destinations: true },
        });
        expect(response.status()).toBe(403);
      });

      await test.step('Value is still off', async () => {
        const response = await page.request.get(NETWORK_SETTINGS_ENDPOINT, {
          headers: { Authorization: `Bearer ${adminToken}` },
        });
        await expect(response.json()).resolves.toEqual({ allow_private_destinations: false });
      });
    });

    test('PUT with a non-boolean value returns 400 with the typed error code', async ({ page }) => {
      const response = await page.request.put(NETWORK_SETTINGS_ENDPOINT, {
        headers: { Authorization: `Bearer ${adminToken}` },
        data: { allow_private_destinations: 'yes' },
      });
      expect(response.status()).toBe(400);
      await expect(response.json()).resolves.toEqual(
        expect.objectContaining({
          error: 'allow_private_destinations must be true or false',
          error_code: 'invalid_notification_network_setting',
        })
      );
    });

    test('generic settings endpoint refuses the key, including a differently cased spelling', async ({ page }) => {
      for (const key of ['notifications.allow_private_destinations', 'Notifications.Allow_Private_Destinations']) {
        const response = await page.request.post(GENERIC_SETTINGS_ENDPOINT, {
          headers: { Authorization: `Bearer ${adminToken}` },
          data: { key, value: 'true', category: 'notifications', type: 'bool' },
        });
        expect(response.status(), `key ${key}`).toBe(400);
        await expect(response.json()).resolves.toEqual(
          expect.objectContaining({ error_code: 'use_typed_notification_network_settings_endpoint' })
        );
      }
    });

    test('a change writes one audit entry, and a no-op write writes none', async ({ page }) => {
      // The audit list is capped at 100 and keeps entries from earlier runs, so the count is
      // limited to entries written after this test starts (start_date is RFC 3339, ms included).
      const since = new Date().toISOString();
      const listEntries = async (): Promise<Array<{ details?: string }>> => {
        const params = new URLSearchParams({
          action: AUDIT_ACTION,
          event_category: 'notifications',
          start_date: since,
          limit: '100',
        });
        const response = await page.request.get(`${AUDIT_LOGS_ENDPOINT}?${params.toString()}`, {
          headers: { Authorization: `Bearer ${adminToken}` },
        });
        expect(response.status()).toBe(200);
        const body = (await response.json()) as { audit_logs: Array<{ details?: string }> };
        return body.audit_logs;
      };

      await test.step('Turning the setting on writes one entry with the new value', async () => {
        await setPrivateDestinations(page.request, adminToken, true);
        const entries = await listEntries();
        expect(entries).toHaveLength(1);
        expect(entries[0].details).toContain('"allow_private_destinations":true');
      });

      await test.step('Writing the same value again writes nothing', async () => {
        await setPrivateDestinations(page.request, adminToken, true);
        expect(await listEntries()).toHaveLength(1);
      });
    });
  });

  test.describe('Test send with the setting off', () => {
    test('webhook to a private address fails with PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED and sends nothing', async ({ page }) => {
      const name = uniqueName('webhook-off');
      // The address is checked on save, so the provider is created while the setting is on and the setting is
      // turned off afterwards, before the test send is asserted.
      await setPrivateDestinations(page.request, adminToken, true);
      const providerId = await createProviderViaApi(page.request, adminToken, {
        name,
        type: 'webhook',
        url: `${PRIVATE_UPSTREAM}/hook`,
      });
      await setPrivateDestinations(page.request, adminToken, false);

      await test.step('API test send returns the specific code', async () => {
        const result = await sendTestViaApi(page.request, adminToken, {
          id: providerId,
          name,
          type: 'webhook',
          url: `${PRIVATE_UPSTREAM}/hook`,
        });
        expect(result.status).toBe(400);
        expect(result.body.code).toBe('PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED');
        expect(result.body.error).toBe(PRIVATE_DISABLED_MESSAGE);
      });

      await test.step('UI shows the same message from Send Test', async () => {
        expect(await clickRowSendTest(page, providerId)).toContain(PRIVATE_DISABLED_MESSAGE);
      });
    });
  });

  test.describe('Test send with the setting on', () => {
    test('Gotify, ntfy and webhook reach a private HTTP destination', async ({ page }) => {
      await setPrivateDestinations(page.request, adminToken, true);

      const cases: Array<{ type: string; data: Record<string, unknown> }> = [
        { type: 'gotify', data: { url: PRIVATE_UPSTREAM, token: 'gotify-e2e-token-0001' } },
        { type: 'ntfy', data: { url: `${PRIVATE_UPSTREAM}/e2e-topic` } },
        { type: 'webhook', data: { url: `${PRIVATE_UPSTREAM}/hook` } },
      ];

      for (const { type, data } of cases) {
        await test.step(`${type} test send succeeds`, async () => {
          const name = uniqueName(type);
          const providerId = await createProviderViaApi(page.request, adminToken, { name, type, ...data });
          const result = await sendTestViaApi(page.request, adminToken, sendPayloadFor(name, type, data, providerId));
          expect(result.status, `${type} body ${JSON.stringify(result.body)}`).toBe(200);
        });
      }
    });

    test('webhook to a private address succeeds in the UI with the setting on', async ({ page }) => {
      await setPrivateDestinations(page.request, adminToken, true);
      const name = uniqueName('webhook-on');
      const providerId = await createProviderViaApi(page.request, adminToken, {
        name,
        type: 'webhook',
        url: `${PRIVATE_UPSTREAM}/hook`,
      });

      await page.reload();
      await waitForLoadingComplete(page);

      expect(await clickRowSendTest(page, providerId)).toContain('Test notification sent');
    });

    test('Pinglet custom server URL accepts http:// to a private address only when the setting is on', async ({ page }) => {
      await test.step('With the setting off, the form rejects http:// and shows the private-network message on save', async () => {
        await page.getByRole('button', { name: /add.*provider/i }).click();
        await page.getByTestId('provider-type').selectOption('pinglet');
        const fields = page.getByTestId('provider-pinglet-fields');
        await fields.getByLabel(/^namespace/i).fill('acme');
        await fields.getByLabel(/^topic/i).fill('charon-alerts');
        await fields.getByLabel(/^api key/i).fill(VALID_PINGLET_KEY);
        await fields.getByText('Advanced', { exact: true }).click();
        await fields.getByLabel(/^custom server url/i).fill(PRIVATE_UPSTREAM);
        await page.getByRole('button', { name: /save/i }).click();
        await expect(
          page.getByText('Plain http:// is only allowed for a server on your own network, and only after an admin turns on "Allow notification servers on my private network" on the Notifications page.')
        ).toBeVisible();
      });

      await test.step('With the setting on, the same URL saves', async () => {
        const name = uniqueName('pinglet-on');
        await setPrivateDestinations(page.request, adminToken, true);
        await page.reload();
        await waitForLoadingComplete(page);
        await page.getByRole('button', { name: /add.*provider/i }).click();
        await page.getByTestId('provider-form').getByRole('textbox', { name: 'Name', exact: true }).fill(name);
        await page.getByTestId('provider-type').selectOption('pinglet');
        const fields = page.getByTestId('provider-pinglet-fields');
        await fields.getByLabel(/^namespace/i).fill('acme');
        await fields.getByLabel(/^topic/i).fill('charon-alerts');
        await fields.getByLabel(/^api key/i).fill(VALID_PINGLET_KEY);
        await fields.getByText('Advanced', { exact: true }).click();
        await fields.getByLabel(/^custom server url/i).fill(PRIVATE_UPSTREAM);
        await page.getByRole('button', { name: /save/i }).click();
        // A successful create closes the form without a toast; the new provider appears in the list.
        await expect(page.getByRole('heading', { name: 'Add New Provider' })).toBeHidden();
        await expect(page.getByRole('heading', { name, level: 3 })).toBeVisible();
      });
    });
  });

  test.describe('Public-service types and refusals that stay in force', () => {
    test('Discord, Slack, Telegram and Pushover give the same test result with the setting on or off', async ({ page }) => {
      // Public-service types never use the private policy, so the result must match exactly
      // whichever way the setting is set. Telegram and Pushover target public hosts, so the
      // private-destination code must never appear for them.
      const publicTypes: Array<{ type: string; data: Record<string, unknown> }> = [
        { type: 'discord', data: { url: `${PRIVATE_UPSTREAM}/discord` } },
        { type: 'slack', data: { url: `${PRIVATE_UPSTREAM}/slack` } },
        { type: 'telegram', data: { token: 'telegram-e2e-token', chat_id: '12345' } },
        { type: 'pushover', data: { token: 'pushover-e2e-token', url: `${PRIVATE_UPSTREAM}/pushover` } },
      ];

      for (const { type, data } of publicTypes) {
        await test.step(`${type} result is identical with the setting off and on`, async () => {
          // No saved provider is created: these hosts are public and cannot be reached from CI,
          // and the send is compared by its response alone.
          const payload = sendPayloadFor(uniqueName(type), type, data);
          await setPrivateDestinations(page.request, adminToken, false);
          const off = await sendTestViaApi(page.request, adminToken, payload);
          await setPrivateDestinations(page.request, adminToken, true);
          const on = await sendTestViaApi(page.request, adminToken, payload);

          expect(off.body.code).not.toBe('PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED');
          expect(on.body.code).not.toBe('PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED');
          expect(on.status).toBe(off.status);
          expect(on.body.code).toBe(off.body.code);
        });
      }
    });

    test('link-local metadata address is refused on save whatever the private-network setting', async ({ page }) => {
      // Refused at save time, so no provider can be stored with this address and the send path is not reached.
      const url = 'http://169.254.169.254/latest/meta-data/';
      const settingName = 'Allow notification servers on my private network';

      for (const allow of [true, false]) {
        await test.step(`setting ${allow ? 'on' : 'off'}`, async () => {
          await setPrivateDestinations(page.request, adminToken, allow);
          const response = await page.request.post(PROVIDERS_ENDPOINT, {
            headers: { Authorization: `Bearer ${adminToken}` },
            data: { name: uniqueName(`metadata-${allow ? 'on' : 'off'}`), type: 'webhook', url, enabled: true },
          });
          expect(response.status()).toBe(400);
          const body = await response.json();
          expect(body).toMatchObject({ code: 'PROVIDER_VALIDATION_FAILED', field: 'url' });
          expect(JSON.stringify(body)).not.toContain(settingName);
        });
      }
    });
  });
});
