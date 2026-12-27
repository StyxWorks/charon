/**
 * Wildcard host save with a DNS provider (regression for GitHub #1361)
 *
 * Covers choosing a DNS provider in the proxy host form and saving a wildcard
 * host, plus the refusal of a provider that cannot issue certificates
 * automatically (GitHub #2489).
 *
 * It does not check the DNS provider settings Charon sends to Caddy: the E2E
 * environment has no ACME email, so no provider config is built here. That is
 * covered for every provider by the contract test
 * backend/integration/dns_provider_caddy_config_test.go.
 */

import { test, expect, loginUser } from '../fixtures/auth-fixtures';
import { generateDomain } from '../fixtures/test-data';
import { generateProxyHost } from '../fixtures/proxy-hosts';
import { waitForLoadingComplete, waitForDebounce } from '../utils/wait-helpers';
import { WELL_FORMED_CLOUDFLARE_TOKEN } from '../utils/dns-provider-form';

/**
 * Dismiss the "New Base Domain Detected" dialog if it appears after typing
 * a domain into the proxy host form — same helper pattern as
 * tests/core/proxy-hosts.spec.ts.
 */
async function dismissDomainDialog(page: import('@playwright/test').Page): Promise<void> {
  const noThanksBtn = page.getByRole('button', { name: /No, thanks/i });
  if (await noThanksBtn.isVisible({ timeout: 2000 }).catch(() => false)) {
    await noThanksBtn.click();
    await waitForDebounce(page, { delay: 300 });
  }
}

const getAddHostButton = (page: import('@playwright/test').Page) =>
  page.getByRole('button', { name: /add.*proxy.*host/i }).first();

const getSaveButton = (page: import('@playwright/test').Page) =>
  page.getByRole('button', { name: 'Save', exact: true });

test.describe('Wildcard Host Save with a DNS Provider (Regression #1361)', () => {
  test('should save a wildcard proxy host after choosing a Cloudflare DNS provider', async ({
    page,
    adminUser,
    testData,
  }) => {
    await loginUser(page, adminUser);

    let dnsProvider: { id: string; name: string };
    await test.step('Create a Cloudflare DNS provider via API', async () => {
      dnsProvider = await testData.createDNSProvider({
        providerType: 'cloudflare',
        name: 'Wildcard-Save-Cloudflare',
        // Fake, but well formed: the server refuses a malformed token on create.
        credentials: { api_token: WELL_FORMED_CLOUDFLARE_TOKEN },
      });
      expect(dnsProvider.id).toBeTruthy();
    });

    const wildcardBaseDomain = generateDomain('dns1361');
    const wildcardDomain = `*.${wildcardBaseDomain}`;
    const proxyInput = generateProxyHost({ scheme: 'https' });

    await test.step('Navigate to Proxy Hosts and open the create form', async () => {
      await page.goto('/proxy-hosts');
      await waitForLoadingComplete(page);

      await getAddHostButton(page).click();
      await expect(page.getByRole('dialog')).toBeVisible();
    });

    const dialog = page.getByRole('dialog');

    await test.step('Fill in a wildcard domain and forward target', async () => {
      const nameInput = page.locator('#proxy-name');
      await nameInput.fill(`Wildcard DNS-01 Test ${Date.now()}`);

      const domainCombobox = page.locator('#domain-names');
      await domainCombobox.click();
      await page.keyboard.type(wildcardDomain);
      await page.keyboard.press('Tab');

      await dismissDomainDialog(page);

      const forwardHostInput = page.locator('#forward-host');
      await forwardHostInput.fill(proxyInput.forwardHost);

      const forwardPortInput = page.locator('#forward-port');
      await forwardPortInput.clear();
      await forwardPortInput.fill(String(proxyInput.forwardPort));
    });

    await test.step('Verify the wildcard DNS-01 challenge notice is shown', async () => {
      const dnsProviderSection = page.locator('[data-testid="dns-provider-section"]');
      await expect(dnsProviderSection).toBeVisible();
      await expect(dnsProviderSection.getByRole('alert')).toContainText(
        /wildcard certificate required/i
      );
    });

    await test.step('Select the Cloudflare DNS provider', async () => {
      const providerCombobox = dialog.getByRole('combobox', { name: /dns provider/i });
      await providerCombobox.click();
      await page.getByRole('option', { name: new RegExp(dnsProvider.name, 'i') }).click();
    });

    await test.step('Submit the form', async () => {
      await dismissDomainDialog(page);

      await getSaveButton(page).click();

      await dismissDomainDialog(page);

      const confirmDialog = page.getByRole('button', { name: /yes.*save/i });
      if (await confirmDialog.isVisible({ timeout: 2000 }).catch(() => false)) {
        await confirmDialog.click();
      }

      await waitForLoadingComplete(page);
    });

    await test.step('Verify the host is saved and listed without an error', async () => {
      const saveError = page.getByText(/unknown module|failed to save host|failed to (apply|load)/i);
      await expect(saveError).toHaveCount(0);

      await waitForDebounce(page, { delay: 1000 });

      const hostInList = page.getByText(wildcardDomain);
      await page.waitForURL(/\/proxy-hosts(?!\/)/, { timeout: 5000 }).catch(() => {});
      await waitForLoadingComplete(page);
      await expect(hostInList).toBeVisible();
    });
  });
});

test.describe('Wildcard host with a DNS provider that cannot automate (GitHub #2489)', () => {
  test('should refuse to save a wildcard proxy host with a Manual provider', async ({
    page,
    adminUser,
    testData,
  }) => {
    await loginUser(page, adminUser);

    const provider = await testData.createDNSProvider({
      providerType: 'manual',
      name: 'Wildcard-Refused-Manual',
      credentials: {},
    });
    const wildcardDomain = `*.${generateDomain('dns2489')}`;

    await test.step('The API refuses the save and says why', async () => {
      const token = await page.evaluate(() => localStorage.getItem('charon_auth_token'));
      const proxyInput = generateProxyHost({ scheme: 'https' });

      const response = await page.request.post('/api/v1/proxy-hosts', {
        data: {
          name: `Refused wildcard ${Date.now()}`,
          domain_names: wildcardDomain,
          forward_scheme: 'http',
          forward_host: proxyInput.forwardHost,
          forward_port: proxyInput.forwardPort,
          enabled: true,
          dns_provider_id: provider.id,
        },
        headers: { Authorization: `Bearer ${token}` },
      });

      expect(response.status()).toBe(400);
      const { error } = (await response.json()) as { error: string };
      expect(error).toMatch(/certificate/i);
    });

    await test.step('The host form does not allow choosing the provider', async () => {
      await page.goto('/proxy-hosts');
      await waitForLoadingComplete(page);
      await getAddHostButton(page).click();
      const dialog = page.getByRole('dialog');

      await page.locator('#domain-names').click();
      await page.keyboard.type(wildcardDomain);
      await page.keyboard.press('Tab');
      await dismissDomainDialog(page);

      await dialog.getByRole('combobox', { name: /dns provider/i }).click();
      await expect(
        page.getByRole('option', { name: new RegExp(provider.name, 'i') })
      ).toHaveAttribute('aria-disabled', 'true');
    });
  });
});
