/**
 * Notifications: Private Network Servers E2E Tests
 *
 * Covers the admin "Allow notification servers on my private network" setting:
 * - Default state, admin toggle, read-only card for non-admins
 * - Gotify, ntfy, webhook and Pinglet reaching a private destination over HTTP once on
 * - Public-service types (Discord, Slack, Telegram, Pushover) unaffected by the setting
 * - The "private and off" test-send diagnosis and the Pinglet save message
 * - Refusals that stay in force with the setting on (link-local, privileged port)
 * - Admin-only write, generic settings refusal and the audit entry on change
 *
 * Every test is test.fixme until the feature lands. Later commits on the same PR enable them
 * one at a time. Private destinations use the upstream-main compose service, a Docker-bridge
 * address in the RFC 1918 range, so no extra container is needed.
 */

import type { APIRequestContext } from '@playwright/test';

import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { getAuthTokenFromPage } from '../utils/api-helpers';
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
    test.fixme('admin sees the Private network servers card with the switch off by default', async ({ page }) => {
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

    test.fixme('admin turns the setting on and it persists across a reload', async ({ page }) => {
      const toggle = page.getByRole('switch', { name: SWITCH_NAME });

      await test.step('Turn the switch on', async () => {
        await toggle.click();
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

    test.fixme('non-admin sees the card read-only with the current value and an explanation', async ({ page, regularUser }) => {
      await test.step('Set the value as admin first', async () => {
        await setPrivateDestinations(page.request, adminToken, true);
      });

      await test.step('Log in as a non-admin and open the Notifications page', async () => {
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
    test.fixme('non-admin PUT is refused with 403 and the value is unchanged', async ({ page, regularUser }) => {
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

    test.fixme('PUT with a non-boolean value returns 400 with the typed error code', async ({ page }) => {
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

    test.fixme('generic settings endpoint refuses the key, including a differently cased spelling', async ({ page }) => {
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

    test.fixme('a change writes one audit entry, and a no-op write writes none', async ({ page }) => {
      const countEntries = async (): Promise<number> => {
        const response = await page.request.get(
          `${AUDIT_LOGS_ENDPOINT}?action=${AUDIT_ACTION}&event_category=notifications&limit=100`,
          { headers: { Authorization: `Bearer ${adminToken}` } }
        );
        expect(response.status()).toBe(200);
        const body = (await response.json()) as { audit_logs: Array<{ details?: string }> };
        return body.audit_logs.length;
      };

      const before = await countEntries();

      await test.step('Turning the setting on writes one entry with the new value', async () => {
        await setPrivateDestinations(page.request, adminToken, true);
        const response = await page.request.get(
          `${AUDIT_LOGS_ENDPOINT}?action=${AUDIT_ACTION}&event_category=notifications&limit=100`,
          { headers: { Authorization: `Bearer ${adminToken}` } }
        );
        const body = (await response.json()) as { audit_logs: Array<{ details?: string }> };
        expect(body.audit_logs).toHaveLength(before + 1);
        expect(body.audit_logs[0].details).toContain('"allow_private_destinations":true');
      });

      await test.step('Writing the same value again writes nothing', async () => {
        await setPrivateDestinations(page.request, adminToken, true);
        expect(await countEntries()).toBe(before + 1);
      });
    });
  });

  test.describe('Test send with the setting off', () => {
    test.fixme('webhook to a private address fails with PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED and sends nothing', async ({ page }) => {
      const name = uniqueName('webhook-off');
      const providerId = await createProviderViaApi(page.request, adminToken, {
        name,
        type: 'webhook',
        url: `${PRIVATE_UPSTREAM}/hook`,
      });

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
        const row = page.getByTestId(`provider-row-${providerId}`);
        await row.getByRole('button', { name: /send test/i }).click();
        await expect(page.getByText(PRIVATE_DISABLED_MESSAGE)).toBeVisible();
      });
    });
  });

  test.describe('Test send with the setting on', () => {
    test.fixme('Gotify, ntfy and webhook reach a private HTTP destination', async ({ page }) => {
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
          const result = await sendTestViaApi(page.request, adminToken, { id: providerId, name, type, ...data });
          expect(result.status, `${type} body ${JSON.stringify(result.body)}`).toBe(200);
        });
      }
    });

    test.fixme('webhook to a private address succeeds in the UI with the setting on', async ({ page }) => {
      await setPrivateDestinations(page.request, adminToken, true);
      const name = uniqueName('webhook-on');
      const providerId = await createProviderViaApi(page.request, adminToken, {
        name,
        type: 'webhook',
        url: `${PRIVATE_UPSTREAM}/hook`,
      });

      await page.reload();
      await waitForLoadingComplete(page);

      const row = page.getByTestId(`provider-row-${providerId}`);
      await row.getByRole('button', { name: /send test/i }).click();
      await expect(page.getByText('Test notification sent')).toBeVisible();
    });

    test.fixme('Pinglet custom server URL accepts http:// to a private address only when the setting is on', async ({ page }) => {
      await test.step('With the setting off, the form rejects http:// and shows the private-network message on save', async () => {
        await page.getByRole('button', { name: /add.*provider/i }).click();
        await page.getByTestId('provider-type').selectOption('pinglet');
        const fields = page.getByTestId('provider-pinglet-fields');
        await fields.getByLabel(/^namespace/i).fill('acme');
        await fields.getByLabel(/^topic/i).fill('charon-alerts');
        await fields.getByLabel(/^api key/i).fill(VALID_PINGLET_KEY);
        await fields.getByLabel(/^custom server url/i).fill(PRIVATE_UPSTREAM);
        await page.getByRole('button', { name: /save/i }).click();
        await expect(
          page.getByText('This server is on a private network. Turn on "Allow notification servers on my private network" on the Notifications page to use it.')
        ).toBeVisible();
      });

      await test.step('With the setting on, the same URL saves', async () => {
        await setPrivateDestinations(page.request, adminToken, true);
        await page.reload();
        await waitForLoadingComplete(page);
        await page.getByRole('button', { name: /add.*provider/i }).click();
        await page.getByTestId('provider-type').selectOption('pinglet');
        const fields = page.getByTestId('provider-pinglet-fields');
        await fields.getByLabel(/^namespace/i).fill('acme');
        await fields.getByLabel(/^topic/i).fill('charon-alerts');
        await fields.getByLabel(/^api key/i).fill(VALID_PINGLET_KEY);
        await fields.getByLabel(/^custom server url/i).fill(PRIVATE_UPSTREAM);
        await page.getByRole('button', { name: /save/i }).click();
        await expect(page.getByText('Provider saved')).toBeVisible();
      });
    });
  });

  test.describe('Public-service types and refusals that stay in force', () => {
    test.fixme('Discord, Slack, Telegram and Pushover give the same test result with the setting on or off', async ({ page }) => {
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
          await setPrivateDestinations(page.request, adminToken, false);
          const off = await sendTestViaApi(page.request, adminToken, { name: uniqueName(type), type, ...data });
          await setPrivateDestinations(page.request, adminToken, true);
          const on = await sendTestViaApi(page.request, adminToken, { name: uniqueName(type), type, ...data });

          expect(off.body.code).not.toBe('PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED');
          expect(on.body.code).not.toBe('PROVIDER_TEST_PRIVATE_DESTINATION_DISABLED');
          expect(on.status).toBe(off.status);
          expect(on.body.code).toBe(off.body.code);
        });
      }
    });

    test.fixme('link-local metadata address stays refused with the setting on', async ({ page }) => {
      await setPrivateDestinations(page.request, adminToken, true);
      const result = await sendTestViaApi(page.request, adminToken, {
        name: uniqueName('metadata'),
        type: 'webhook',
        url: 'http://169.254.169.254/latest/meta-data/',
      });
      expect(result.status).toBe(400);
      expect(result.body.code).toBe('PROVIDER_TEST_URL_INVALID');
    });

    test.fixme('non-standard privileged port stays refused with the setting on', async ({ page }) => {
      await setPrivateDestinations(page.request, adminToken, true);
      const result = await sendTestViaApi(page.request, adminToken, {
        name: uniqueName('privileged-port'),
        type: 'webhook',
        url: 'http://upstream-main:81/hook',
      });
      expect(result.status).toBe(400);
      expect(result.body.code).toBe('PROVIDER_TEST_URL_INVALID');
    });
  });
});
